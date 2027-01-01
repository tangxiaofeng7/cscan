package scanner

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"cscan/internal/egress"

	"github.com/praetorian-inc/fingerprintx/pkg/plugins"
)

// answerTimeout 等待目标应答的时间；代理先应答成功时，它连通目标的耗时也计入其中。仅测试替换。
var answerTimeout = 5 * time.Second

const (
	// answerStagger 上一个探测没有结论时，最多等这么久就补上下一个。
	answerStagger = time.Second
	dnsPort       = 53
	// unusedHost 文档保留地址（RFC 5737），不会有主机在此应答。
	unusedHost = "192.0.2.1"
)

// firstByteConn 在收到数据时通知，作为目标确实在该端口应答的证据。
type firstByteConn struct {
	net.Conn
	received func()
}

func (c *firstByteConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.received()
	}
	return n, err
}

// confirmThroughEgress 核实代理已应答成功、但其应答不能证明连通的端口：目标返回过数据才算开放，没有返回记为超时；
// 代理没有把探测送达目标时没有结论，记为执行失败。
func confirmThroughEgress(ctx context.Context, host string, port int) PortIdentifyResult {
	answered, asked := answersThroughEgress(ctx, host, port)
	if answered && port == dnsPort {
		// sing-box 等客户端默认劫持 DNS，应答可能出自代理；连不会有主机的地址也得到应答时不予采信。
		forged, _ := answersThroughEgress(ctx, unusedHost, port)
		answered = !forged && ctx.Err() == nil
	}
	result := PortIdentifyResult{Host: host, Port: port}
	switch {
	case answered:
		result.Outcome = PortOpen
	case ctx.Err() != nil:
		result.Outcome, result.ErrorCode = PortCanceled, NmapReasonCanceled
	case asked:
		result.Outcome, result.ErrorCode = PortTimeout, NmapReasonNoAnswer
	default:
		result.Outcome, result.ErrorCode = PortExecError, NmapReasonEgressFailure
	}
	return result
}

// answersThroughEgress 报告该地址是否经出口返回过数据；没有返回时，asked 为假表示有探测始终被代理拒绝，没有真正问到目标。
// 依次尝试该端口的默认协议、HTTP 与 TLS，各用一个连接，收到首个字节即有结论；前一个没有结论才补下一个，避免触发目标对并发连接的限制。
func answersThroughEgress(ctx context.Context, host string, port int) (answered, asked bool) {
	ctx, cancel := context.WithTimeout(ctx, answerTimeout)
	defer cancel()
	var hasAnswer, hasConn, hasRefusal atomic.Bool
	probes := answerProbes(ctx, answerTarget(host, port))
	steps := make([]func(), len(probes))
	for i, probe := range probes {
		steps[i] = func() {
			conn, refused := dialPatiently(ctx, net.JoinHostPort(host, strconv.Itoa(port)))
			if refused {
				hasRefusal.Store(true)
			}
			if conn == nil {
				return
			}
			hasConn.Store(true)
			defer conn.Close()
			// 已有结论、超时或任务停止时关闭连接，使探测的读写返回。
			defer context.AfterFunc(ctx, func() { conn.Close() })()
			probe(&firstByteConn{Conn: conn, received: func() { hasAnswer.Store(true); cancel() }})
		}
	}
	stagger(ctx, answerStagger, steps)
	return hasAnswer.Load(), hasConn.Load() && !hasRefusal.Load()
}

// dialPatiently 经出口建立连接，失败时重试。ctx 结束仍未连上时返回 nil，以及其间是否被拒绝过。
func dialPatiently(ctx context.Context, address string) (net.Conn, bool) {
	refused := false
	for {
		conn, err := egress.DialTimeout(ctx, "tcp", address, answerTimeout)
		if err == nil {
			return conn, false
		}
		var slow net.Error
		refused = refused || !errors.As(err, &slow) || !slow.Timeout()
		if !waitRetry(ctx) {
			return nil, refused
		}
	}
}

// waitRetry 重试前稍等，代理可能只是一时繁忙；ctx 结束时返回假。
func waitRetry(ctx context.Context) bool {
	select {
	case <-time.After(answerStagger):
		return true
	case <-ctx.Done():
		return false
	}
}

// proxyAnswers 报告代理是否仍能完成握手，失败时在 egress.Timeout 内重试。
func proxyAnswers(ctx context.Context, route *egress.Route) bool {
	ctx, cancel := context.WithTimeout(ctx, egress.Timeout)
	defer cancel()
	for route.Check(ctx) != nil {
		if !waitRetry(ctx) {
			return false
		}
	}
	return true
}

// stagger 依次执行 steps：前一个结束或超过 gap 仍未结束时才开始下一个，ctx 结束后不再开始新的。返回时已开始的全部结束。
func stagger(ctx context.Context, gap time.Duration, steps []func()) {
	var group sync.WaitGroup
	defer group.Wait()
	for _, step := range steps {
		if ctx.Err() != nil {
			return
		}
		finished := make(chan struct{})
		group.Go(func() {
			defer close(finished)
			step()
		})
		select {
		case <-finished:
		case <-time.After(gap):
		case <-ctx.Done():
		}
	}
}

// answerProbes 按尝试顺序列出能让目标应答的探测。先发送标识的服务（SSH、SMTP 等）对任何一个都会应答。
func answerProbes(ctx context.Context, target plugins.Target) []func(net.Conn) {
	var probes []func(net.Conn)
	triedHTTP := false
	for _, plugin := range tcpPlugins {
		if plugin.PortPriority(target.Address.Port()) {
			triedHTTP = triedHTTP || plugin.Name() == plugins.ProtoHTTP
			probes = append(probes, func(conn net.Conn) {
				// 插件用对端地址构造协议字段，不能让它看到出口代理的地址。
				conn = &remoteAddrConn{Conn: conn, addr: net.TCPAddrFromAddrPort(target.Address)}
				_, _ = runPlugin(ctx, conn, plugin, target, answerTimeout)
			})
		}
	}
	if !triedHTTP {
		probes = append(probes, func(conn net.Conn) { _, _ = probeHTTP(conn, target) })
	}
	return append(probes, func(conn net.Conn) { _ = tls.Client(conn, probeTLSConfig(target.Host)).HandshakeContext(ctx) })
}

// answerTarget 构造探测目标。域名由代理解析，不另发查询，此时的地址只用于填充协议字段。
func answerTarget(host string, port int) plugins.Target {
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return plugins.Target{Host: host, Address: netip.AddrPortFrom(netip.IPv4Unspecified(), uint16(port))}
	}
	return plugins.Target{Address: netip.AddrPortFrom(addr, uint16(port))}
}

// commonPortsFirst 把常见端口排在前面，核实不完全部端口时先得到它们的结论。
func commonPortsFirst(ports []int) []int {
	rank := map[int]int{}
	for i, port := range GetTop1000Ports() {
		rank[port] = i
	}
	order := func(port int) int {
		if position, ok := rank[port]; ok {
			return position
		}
		return math.MaxInt
	}
	sorted := slices.Clone(ports)
	slices.SortStableFunc(sorted, func(a, b int) int { return cmp.Compare(order(a), order(b)) })
	return sorted
}

// unansweredNotice 说明代理的应答不能证明连通时端口如何判定。
func unansweredNotice(open, silent int) string {
	notice := fmt.Sprintf("无法凭代理的应答确认端口开放（多数本地代理不等连通目标就应答成功），已改按目标是否返回数据判定：%d 个端口有应答，%d 个没有应答，未计为开放", open, silent)
	if open == 0 {
		notice += "；目标没有返回任何数据，请确认代理能访问该目标（内网地址通常只能直连）"
	}
	return notice
}
