package scanner

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cscan/internal/egress/egresstest"

	"github.com/praetorian-inc/fingerprintx/pkg/plugins"
	"github.com/stretchr/testify/require"
)

const (
	tunnelOpened = "HTTP/1.1 200 Connection established\r\n\r\n"
	badGateway   = "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n"
	busyProxy    = "HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\n\r\n"
)

// replyWith 返回以 raw 应答连接请求后断开的接管函数，raw 为空时不应答。
func replyWith(raw string) func(net.Conn) {
	return func(conn net.Conn) { _, _ = io.WriteString(conn, raw) }
}

// shortAnswerTimeout 缩短等待应答的时间，不应答的端口不会拖慢测试。
func shortAnswerTimeout(t *testing.T) {
	t.Helper()
	previous := answerTimeout
	t.Cleanup(func() { answerTimeout = previous })
	answerTimeout = time.Second
}

func portOf(target string) int {
	_, port := splitTarget(target)
	return port
}

func handler(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }

// greet 先发送标识再等待对方，与 SSH、SMTP 等服务相同。
func greet(conn net.Conn) {
	_, _ = io.WriteString(conn, "SSH-2.0-fixture\r\n")
	_, _ = io.Copy(io.Discard, conn)
}

// answeringPorts 启动三类会应答的服务：先发送标识、HTTP 与 TLS。
func answeringPorts(t *testing.T) []int {
	t.Helper()
	banner, _ := serveEach(t, greet)
	web := httptest.NewServer(http.HandlerFunc(handler))
	t.Cleanup(web.Close)
	secure := httptest.NewTLSServer(http.HandlerFunc(handler))
	t.Cleanup(secure.Close)
	ports := []int{portOf(banner), portOf(web.Listener.Addr().String()), portOf(secure.Listener.Addr().String())}
	sort.Ints(ports)
	return ports
}

// mutePort 启动只接受连接、从不应答的服务。
func mutePort(t *testing.T) int {
	t.Helper()
	target, _ := serveEach(t, func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) })
	return portOf(target)
}

func assetPorts(assets []*Asset) []int {
	ports := make([]int, 0, len(assets))
	for _, asset := range assets {
		ports = append(ports, asset.Port)
	}
	sort.Ints(ports)
	return ports
}

func eagerExit(t *testing.T, scheme string) context.Context {
	t.Helper()
	start := egresstest.NewHTTP
	if scheme == "socks5" {
		start = egresstest.NewSocks
	}
	proxy := start(t, "", "")
	proxy.AckBeforeDial()
	return routeTo(proxy.Address(), scheme, "", "")
}

// TestNaabuHelper 充当经代理运行的 naabu：代理对每个端口都应答成功，于是全部报告为开放；达到端口阈值后停止，已发出的连接仍会报告。
func TestNaabuHelper(t *testing.T) {
	if os.Getenv("CSCAN_NAABU_HELPER") != "1" {
		return
	}
	values := map[string]string{}
	for i := 1; i < len(os.Args)-1; i++ {
		values[os.Args[i]] = os.Args[i+1]
	}
	threshold, _ := strconv.Atoi(values["-port-threshold"])
	for i, port := range parsePorts(values["-p"]) {
		if threshold > 0 && i > threshold {
			break
		}
		fmt.Printf("{\"ip\":\"127.0.0.1\",\"port\":%d}\n", port)
	}
	os.Exit(0)
}

func helperNaabu(t *testing.T) *NaabuScanner {
	t.Helper()
	t.Setenv("CSCAN_NAABU_HELPER", "1")
	executor := helperExecutor("naabu")
	executor.presetArgs = []string{"-test.run=^TestNaabuHelper$", "--"}
	return &NaabuScanner{BaseScanner: BaseScanner{name: "naabu"}, executor: executor}
}

// 代理不等连通就应答成功时，端口扫描只能把目标返回过数据的端口计为开放。
func TestEagerExitCountsOnlyAnsweringPorts(t *testing.T) {
	shortAnswerTimeout(t)
	answering := answeringPorts(t)
	ports := portsToString(append([]int{portOf(egresstest.ClosedAddr(t)), mutePort(t)}, answering...))
	for _, scheme := range []string{"http", "socks5"} {
		for name, tc := range map[string]struct {
			scanner Scanner
			options interface{}
		}{
			"naabu":   {helperNaabu(t), &NaabuOptions{Ports: ports, ProbeTimeoutMs: 1000, TargetTimeout: 30, Workers: 2, PortThreshold: len(answering)}},
			"masscan": {NewMasscanScanner(), &MasscanOptions{Ports: ports, Rate: 1000, Timeout: 3}},
			"tcp":     {NewPortScanner(), &PortScanOptions{Ports: ports, Timeout: 3, Concurrent: 2}},
		} {
			t.Run(name+" through "+scheme, func(t *testing.T) {
				logger, logs := collectLogs()
				result, err := tc.scanner.Scan(eagerExit(t, scheme), &ScanConfig{Target: "127.0.0.1", Options: tc.options, TaskLogger: logger})
				require.NoError(t, err)
				require.Equal(t, answering, assetPorts(result.Assets))
				require.Contains(t, logs(), "3 个端口有应答，2 个没有应答")
			})
		}
	}
}

// 目标一个端口都没有应答时要说明原因，而不是只留下空结果。
func TestEagerExitExplainsSilentTarget(t *testing.T) {
	shortAnswerTimeout(t)
	logger, logs := collectLogs()
	result, err := NewPortScanner().Scan(eagerExit(t, "socks5"), &ScanConfig{
		Target:     "127.0.0.1",
		Options:    &PortScanOptions{Ports: strconv.Itoa(portOf(egresstest.ClosedAddr(t))), Timeout: 3},
		TaskLogger: logger,
	})
	require.NoError(t, err)
	require.Empty(t, result.Assets)
	require.Contains(t, logs(), "请确认代理能访问该目标")
}

func TestEagerExitIdentifiesOnlyAnsweringPorts(t *testing.T) {
	shortAnswerTimeout(t)
	open, mute, closed := answeringPorts(t)[0], mutePort(t), portOf(egresstest.ClosedAddr(t))
	results := identifyThroughEgress(eagerExit(t, "socks5"), []string{"127.0.0.1"}, []int{open, mute, closed}, &NmapOptions{Concurrent: 3})
	require.Equal(t, []PortIdentifyResult{
		{Host: "127.0.0.1", Port: open, Outcome: PortOpen},
		{Host: "127.0.0.1", Port: mute, Outcome: PortTimeout, ErrorCode: NmapReasonNoAnswer},
		{Host: "127.0.0.1", Port: closed, Outcome: PortTimeout, ErrorCode: NmapReasonNoAnswer},
	}, results)
}

// 代理劫持 DNS 时，53 端口的应答出自代理自身，不能算作目标开放。
func TestEagerExitIgnoresHijackedDNS(t *testing.T) {
	shortAnswerTimeout(t)
	for name, tc := range map[string]struct {
		unusedHostReply string
		want            PortIdentifyResult
	}{
		"proxy answers for every host": {"dns", PortIdentifyResult{Host: "127.0.0.1", Port: 53, Outcome: PortTimeout, ErrorCode: NmapReasonNoAnswer}},
		"only the target answers":      {"", PortIdentifyResult{Host: "127.0.0.1", Port: 53, Outcome: PortOpen}},
	} {
		t.Run(name, func(t *testing.T) {
			reply := func(text string) func(net.Conn) {
				return func(conn net.Conn) {
					_, _ = conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
					_, _ = conn.Read(make([]byte, 512))
					_, _ = io.WriteString(conn, text)
				}
			}
			proxy := egresstest.NewSocks(t, "", "")
			proxy.AckBeforeDial()
			proxy.Intercept(func(target string) func(net.Conn) {
				switch target {
				case unusedHost + ":53":
					return reply(tc.unusedHostReply)
				case "127.0.0.1:53":
					return reply("dns")
				}
				return nil
			})
			require.Equal(t, tc.want, probeThroughEgress(routeTo(proxy.Address(), "socks5", "", ""), "127.0.0.1", 53, 3))
		})
	}
}

// 代理连通目标后才应答时，连接成功就是开放的证据，不应答的服务也要保留。
func TestHonestExitKeepsMutePorts(t *testing.T) {
	mute := mutePort(t)
	for _, scheme := range []string{"http", "socks5"} {
		t.Run(scheme, func(t *testing.T) {
			start := egresstest.NewHTTP
			if scheme == "socks5" {
				start = egresstest.NewSocks
			}
			result, err := helperNaabu(t).Scan(routeTo(start(t, "", "").Address(), scheme, "", ""), &ScanConfig{
				Target:  "127.0.0.1",
				Options: &NaabuOptions{Ports: strconv.Itoa(mute), ProbeTimeoutMs: 1000, TargetTimeout: 30, Workers: 2},
			})
			require.NoError(t, err)
			require.Equal(t, []int{mute}, assetPorts(result.Assets))
			require.Equal(t, PhaseComplete, result.Diagnostic.Status)
		})
	}
}

// naabu 扫完后代理可能一时繁忙，核对时一次连接失败不能推翻已连通的端口。
func TestHonestExitRetriesPortsFoundByNaabu(t *testing.T) {
	mute := mutePort(t)
	proxy := egresstest.NewSocks(t, "", "")
	var seen atomic.Int32
	proxy.Intercept(func(string) func(net.Conn) {
		if seen.Add(1) == 1 {
			return replyWith("")
		}
		return nil
	})
	result, err := helperNaabu(t).Scan(routeTo(proxy.Address(), "socks5", "", ""), &ScanConfig{
		Target:  "127.0.0.1",
		Options: &NaabuOptions{Ports: strconv.Itoa(mute), ProbeTimeoutMs: 1000, TargetTimeout: 30, Workers: 2},
	})
	require.NoError(t, err)
	require.Equal(t, []int{mute}, assetPorts(result.Assets))
}

// naabu 经代理时最多等待 2 倍 -timeout，其中包含代理握手：直连用的短时限会漏掉慢速出口后的开放端口。
func TestSlowExitGetsLongerProbeTimeout(t *testing.T) {
	mute := mutePort(t)
	for configured, want := range map[int]string{500: "-timeout 2500 ", 4000: "-timeout 4000 "} {
		logger, logs := collectLogs()
		_, err := helperNaabu(t).Scan(routeTo(egresstest.NewSocks(t, "", "").Address(), "socks5", "", ""), &ScanConfig{
			Target:     "127.0.0.1",
			Options:    &NaabuOptions{Ports: strconv.Itoa(mute), ProbeTimeoutMs: configured, TargetTimeout: 30, Workers: 2},
			TaskLogger: logger,
		})
		require.NoError(t, err)
		require.Contains(t, logs(), want)
	}
}

// 已保存的任务可能只探测一轮：直连 CONNECT 扫描至少探测两轮，SYN 扫描按设置执行。
func TestDirectConnectScanProbesTwice(t *testing.T) {
	for _, tc := range []struct {
		scanType string
		retries  int
		want     string
	}{
		{"c", 1, "-retries 2 "},
		{"c", 3, "-retries 3 "},
		{"s", 1, "-retries 1 "},
	} {
		logger, logs := collectLogs()
		_, err := helperNaabu(t).Scan(t.Context(), &ScanConfig{
			Target:     "127.0.0.1",
			Options:    &NaabuOptions{Ports: "80", ScanType: tc.scanType, Retries: tc.retries, TargetTimeout: 30, Workers: 2},
			TaskLogger: logger,
		})
		require.NoError(t, err)
		require.Contains(t, logs(), tc.want)
	}
}

// 代理已证实如实应答时，应答所有端口的是主机自身：与直连一样由 naabu 按阈值停下并过滤，不逐个核实。
func TestTrustedExitFiltersHostsAcceptingEverything(t *testing.T) {
	proxy := egresstest.NewSocks(t, "", "")
	proxy.Intercept(func(target string) func(net.Conn) {
		if host, port := splitTarget(target); host == "127.0.0.1" || port == 443 {
			return replyWith("\x05\x00\x00\x01\x00\x00\x00\x00\x00\x00")
		}
		return replyWith("\x05\x05\x00\x01\x00\x00\x00\x00\x00\x00")
	})
	ctx := routeTo(proxy.Address(), "socks5", "", "")
	for n := range 3 {
		require.Equal(t, PortOpen, probeThroughEgress(ctx, fmt.Sprintf("192.0.2.%d", n), 443, 1).Outcome)
	}
	before := len(proxy.Requests())
	logger, logs := collectLogs()
	result, err := helperNaabu(t).Scan(ctx, &ScanConfig{
		Target:     "127.0.0.1",
		Options:    &NaabuOptions{Ports: "40001-40020", PortThreshold: 5, ProbeTimeoutMs: 1000, TargetTimeout: 30, Workers: 2},
		TaskLogger: logger,
	})
	require.ErrorIs(t, err, ErrPortThresholdExceeded)
	require.Empty(t, result.Assets)
	require.Contains(t, logs(), "-port-threshold 5")
	require.Len(t, proxy.Requests(), before)
}

// 许多代理限制并发连接：多个目标同时扫描时，连接数也不能超过直连扫描，否则真实开放的端口会被当作关闭。
func TestHonestExitKeepsConnectionsLow(t *testing.T) {
	open := answeringPorts(t)
	var active, peak atomic.Int32
	proxy := egresstest.NewHTTP(t, "", "")
	proxy.Intercept(func(target string) func(net.Conn) {
		if host, port := splitTarget(target); host == "127.0.0.1" && slices.Contains(open, port) {
			return nil
		}
		return func(conn net.Conn) {
			now := active.Add(1)
			for seen := peak.Load(); now > seen && !peak.CompareAndSwap(seen, now); seen = peak.Load() {
			}
			_ = conn.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
			_, _ = conn.Read(make([]byte, 1)) // 对方放弃等待时提前返回
			active.Add(-1)                    // 先于应答：对方收到应答后才会发起下一个连接
			replyWith(badGateway)(conn)
		}
	})
	result, err := NewNaabuScanner().Scan(routeTo(proxy.Address(), "http", "", ""), &ScanConfig{
		Target:  "127.0.0.1\n192.0.2.1\n192.0.2.2\n192.0.2.3\n192.0.2.4",
		Options: &NaabuOptions{Ports: "1-30," + portsToString(open), ProbeTimeoutMs: 1000, TargetTimeout: 30, Workers: 50},
	})
	require.NoError(t, err)
	require.LessOrEqual(t, peak.Load(), int32(5))
	require.Equal(t, open, assetPorts(result.Assets))
	require.Equal(t, PhaseComplete, result.Diagnostic.Status)
}

// 目标丢弃数据包时对照连接要等到超时，主机一多也不能把阶段时限耗在对照上。
func TestHonestExitScansFirewalledHostsQuickly(t *testing.T) {
	proxy := egresstest.NewHTTP(t, "", "")
	proxy.Intercept(func(target string) func(net.Conn) {
		if portOf(target) == 443 {
			return replyWith(tunnelOpened)
		}
		return func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) }
	})
	began := time.Now()
	result, err := NewPortScanner().Scan(routeTo(proxy.Address(), "http", "", ""), &ScanConfig{Target: "192.0.2.0/26", Options: &PortScanOptions{Ports: "443", Timeout: 3, Concurrent: 50}})
	require.NoError(t, err)
	require.Len(t, result.Assets, 62)
	require.Less(t, time.Since(began), 12*time.Second)
}

// 核实不完全部端口时，先得到常见端口的结论。
func TestCommonPortsAreCheckedFirst(t *testing.T) {
	require.Equal(t, []int{80, 443, 7, 50001, 40000}, commonPortsFirst([]int{50001, 40000, 443, 7, 80}))

	proxy := egresstest.NewHTTP(t, "", "")
	proxy.Intercept(func(string) func(net.Conn) { return replyWith(badGateway) })
	_, err := NewPortScanner().Scan(routeTo(proxy.Address(), "http", "", ""), &ScanConfig{Target: "127.0.0.1", Options: &PortScanOptions{Ports: "40001-40100,80", Timeout: 3}})
	require.NoError(t, err)
	require.Contains(t, proxy.Requests()[:minConfirmConcurrency], egresstest.Seen("CONNECT", "127.0.0.1:80", ""))
}

// dropbear 等服务限制未认证的并发连接：首个连接已有应答时不能再补发其余探测。
func TestAnswersThroughEgressStopsAtFirstAnswer(t *testing.T) {
	target, accepted := serveEach(t, greet)
	answered, _ := answersThroughEgress(eagerExit(t, "socks5"), "127.0.0.1", portOf(target))
	require.True(t, answered)
	require.EqualValues(t, 1, accepted.Load())
}

// 服务对 HTTP 请求既不应答也不断开时，TLS 探测不能一直等到它结束。
func TestAnswersThroughEgressMovesPastStuckProbe(t *testing.T) {
	target, _ := serveEach(t, func(conn net.Conn) {
		first := make([]byte, 1)
		if _, err := io.ReadFull(conn, first); err == nil && first[0] == 0x16 {
			_, _ = conn.Write([]byte{0x15, 3, 3, 0, 2, 2, 40})
			return
		}
		_, _ = io.Copy(io.Discard, conn)
	})
	began := time.Now()
	answered, _ := answersThroughEgress(eagerExit(t, "socks5"), "127.0.0.1", portOf(target))
	require.True(t, answered)
	require.Less(t, time.Since(began), 3*time.Second)
}

// magicPlugin 模拟只对自有协议应答的服务对应的插件。
type magicPlugin struct{ port uint16 }

func (p magicPlugin) Run(conn net.Conn, timeout time.Duration, _ plugins.Target) (*plugins.Service, error) {
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := io.WriteString(conn, "MAGIC"); err != nil {
		return nil, err
	}
	_, err := conn.Read(make([]byte, 5))
	return nil, err
}
func (p magicPlugin) PortPriority(port uint16) bool { return port == p.port }
func (p magicPlugin) Name() string                  { return "magic" }
func (p magicPlugin) Type() plugins.Protocol        { return plugins.TCP }
func (p magicPlugin) Priority() int                 { return 0 }

func TestAnswersThroughEgressUsesPortDefaultProtocol(t *testing.T) {
	shortAnswerTimeout(t)
	target, _ := serveEach(t, func(conn net.Conn) {
		request := make([]byte, 5)
		if _, err := io.ReadFull(conn, request); err == nil && string(request) == "MAGIC" {
			_, _ = io.WriteString(conn, "reply")
		}
	})
	ctx := eagerExit(t, "socks5")
	answered, asked := answersThroughEgress(ctx, "127.0.0.1", portOf(target))
	require.False(t, answered)
	require.True(t, asked)

	previous := tcpPlugins
	t.Cleanup(func() { tcpPlugins = previous })
	tcpPlugins = append([]plugins.Plugin{magicPlugin{uint16(portOf(target))}}, previous...)
	answered, _ = answersThroughEgress(ctx, "127.0.0.1", portOf(target))
	require.True(t, answered)
}

// 只应答 TLS 的服务在 TLS 探测被代理拒绝时也没有数据返回，不能据此认为它没有应答。
func TestAnswersThroughEgressCountsRefusedProbes(t *testing.T) {
	target, _ := serveEach(t, func(conn net.Conn) {
		first := make([]byte, 1)
		if _, err := io.ReadFull(conn, first); err == nil && first[0] == 0x16 {
			_, _ = conn.Write([]byte{0x15, 3, 3, 0, 2, 2, 40})
		}
	})
	for name, tc := range map[string]struct {
		refuses         func(n int32) bool
		answered, asked bool
	}{
		"busy for a moment": {func(n int32) bool { return n == 2 }, true, true},
		"busy all along":    {func(n int32) bool { return n > 1 }, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			proxy := egresstest.NewHTTP(t, "", "")
			proxy.AckBeforeDial()
			var seen atomic.Int32
			proxy.Intercept(func(string) func(net.Conn) {
				if tc.refuses(seen.Add(1)) {
					return replyWith(busyProxy)
				}
				return nil
			})
			answered, asked := answersThroughEgress(routeTo(proxy.Address(), "http", "", ""), "127.0.0.1", portOf(target))
			require.Equal(t, tc.answered, answered)
			if !answered {
				require.Equal(t, tc.asked, asked)
			}
		})
	}
}

func TestStaggerStartsNextStepEarly(t *testing.T) {
	var order []string
	var mu sync.Mutex
	note := func(name string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, name)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stagger(ctx, 50*time.Millisecond, []func(){
		func() { note("fast") },
		func() { time.Sleep(200 * time.Millisecond); note("slow") },
		func() { note("overtakes"); cancel() },
		func() { note("never") },
	})
	require.Equal(t, []string{"fast", "overtakes", "slow"}, order)
}
