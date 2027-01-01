package scanner

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"cscan/internal/egress"
	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

// substitutes 列出 HTTP 出口下在进程内完成的端口扫描。
func substitutes(ports, excludeHosts string) map[string]struct {
	scanner Scanner
	options interface{}
} {
	return map[string]struct {
		scanner Scanner
		options interface{}
	}{
		"naabu":   {NewNaabuScanner(), &NaabuOptions{Ports: ports, ExcludeHosts: excludeHosts, ProbeTimeoutMs: 1000, TargetTimeout: 30, Workers: 2}},
		"masscan": {NewMasscanScanner(), &MasscanOptions{Ports: ports, ExcludeHosts: excludeHosts, Rate: 1000, Timeout: 3}},
	}
}

// 替代 naabu 的进程内扫描要与 naabu 一样逐目标回调入库、应用端口阈值并遵守单目标时限。
func TestNaabuSubstituteKeepsTargetSemantics(t *testing.T) {
	answering := answeringPorts(t)
	scan := func(ctx context.Context, opts NaabuOptions) (*ScanResult, map[string][]int, error) {
		saved := map[string][]int{}
		opts.ProbeTimeoutMs, opts.Workers = 1000, 2
		result, err := NewNaabuScanner().Scan(ctx, &ScanConfig{
			Target: "127.0.0.1", Options: &opts,
			OnTargetDone: func(target string, assets []*Asset) { saved[target] = assetPorts(assets) },
		})
		return result, saved, err
	}
	honest := routeTo(egresstest.NewHTTP(t, "", "").Address(), "http", "", "")

	_, saved, err := scan(honest, NaabuOptions{Ports: portsToString(answering), TargetTimeout: 30})
	require.NoError(t, err)
	require.Equal(t, map[string][]int{"127.0.0.1": answering}, saved)

	result, saved, err := scan(honest, NaabuOptions{Ports: portsToString(answering), TargetTimeout: 30, PortThreshold: 2})
	require.ErrorIs(t, err, ErrPortThresholdExceeded)
	require.Empty(t, result.Assets)
	require.Empty(t, saved["127.0.0.1"])

	began := time.Now()
	result, _, err = scan(eagerExit(t, "http"), NaabuOptions{Ports: strconv.Itoa(mutePort(t)), TargetTimeout: 1})
	require.NoError(t, err)
	require.Less(t, time.Since(began), 4*time.Second)
	require.Equal(t, 1, result.Diagnostic.Coverage.TimedOut)
	require.Equal(t, PhaseFailed, result.Diagnostic.Status)
}

// 阶段超时后只扫了一部分，masscan 的替代不能报告为完成。
func TestMasscanSubstituteReportsTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(eagerExit(t, "socks5"), time.Second)
	defer cancel()
	tc := substitutes(strconv.Itoa(mutePort(t)), "")["masscan"]
	result, err := tc.scanner.Scan(ctx, &ScanConfig{Target: "127.0.0.1", Options: tc.options})
	require.NoError(t, err)
	require.NotNil(t, result.Diagnostic)
	require.Equal(t, PhaseFailed, result.Diagnostic.Status)
}

// 如实应答的代理用什么方式表示目标端口关闭，都不能影响其余端口的结论：不应答的服务要保留，关闭的端口不算没有结论。
func TestHonestExitRefusalStyles(t *testing.T) {
	mute := mutePort(t)
	for style, reply := range map[string]string{"502": badGateway, "503": busyProxy, "hangs up": ""} {
		for name, tc := range substitutes("40001-40030,"+strconv.Itoa(mute), "") {
			t.Run(name+" "+style, func(t *testing.T) {
				proxy := egresstest.NewHTTP(t, "", "")
				proxy.Intercept(func(target string) func(net.Conn) {
					if portOf(target) == mute {
						return nil
					}
					return replyWith(reply)
				})
				result, err := tc.scanner.Scan(routeTo(proxy.Address(), "http", "", ""), &ScanConfig{Target: "127.0.0.1", Options: tc.options})
				require.NoError(t, err)
				require.Equal(t, []int{mute}, assetPorts(result.Assets))
				require.Equal(t, PhaseComplete, result.Diagnostic.Status)
			})
		}
	}
}

// 代理不可用时端口没有结论，不能当作全部关闭并报告为完成。
func TestSubstitutesReportLostProxy(t *testing.T) {
	// 端口仍在监听而后面的代理已停止，例如容器端口映射。
	dropping, _ := serveEach(t, func(net.Conn) {})
	for state, address := range map[string]string{"refuses": egresstest.ClosedAddr(t), "accepts and closes": dropping} {
		for name, tc := range substitutes(strconv.Itoa(answeringPorts(t)[0]), "") {
			t.Run(name+" "+state, func(t *testing.T) {
				logger, logs := collectLogs()
				result, err := tc.scanner.Scan(routeTo(address, "http", "", ""), &ScanConfig{Target: "127.0.0.1", Options: tc.options, TaskLogger: logger})
				require.NoError(t, err)
				require.Empty(t, result.Assets)
				require.Equal(t, PhaseFailed, result.Diagnostic.Status)
				require.Contains(t, logs(), "1 个端口没有结论")
			})
		}
	}
}

// 代理挂起后仍受理连接但不再答复，端口等到超时也不能当作目标丢弃了数据包。
func TestSubstituteReportsHungProxy(t *testing.T) {
	hung, _ := serveEach(t, func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) })
	result, err := NewPortScanner().Scan(routeTo(hung, "http", "", ""), &ScanConfig{Target: "127.0.0.1", Options: &PortScanOptions{Ports: "80,443", Timeout: 1}})
	require.NoError(t, err)
	require.Equal(t, PhaseFailed, result.Diagnostic.Status)
}

// 端口超时后核对代理是否仍在工作，一次握手失败可能只是它一时繁忙，不能让所有超时的端口都失去结论。
func TestSubstituteRepeatsClosingHandshake(t *testing.T) {
	var handshakes atomic.Int32
	address, _ := serveEach(t, func(conn net.Conn) {
		request, err := http.ReadRequest(bufio.NewReader(conn))
		switch {
		case err != nil:
		case request.Method == http.MethodConnect:
			_, _ = io.Copy(io.Discard, conn)
		case handshakes.Add(1) > 1:
			_, _ = io.WriteString(conn, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n")
		}
	})
	result, err := NewPortScanner().Scan(routeTo(address, "http", "", ""), &ScanConfig{Target: "127.0.0.1", Options: &PortScanOptions{Ports: "80,443", Timeout: 1}})
	require.NoError(t, err)
	require.Equal(t, PhaseComplete, result.Diagnostic.Status)
}

// 代理在核实途中不再受理连接，不等于目标没有应答。
func TestEagerExitReportsProxyLostWhileConfirming(t *testing.T) {
	shortAnswerTimeout(t)
	open := answeringPorts(t)[0]
	lost := func() context.Context {
		proxy := egresstest.NewSocks(t, "", "")
		proxy.AckBeforeDial()
		var seen atomic.Int32
		proxy.Intercept(func(string) func(net.Conn) {
			if seen.Add(1) > 2 { // 端口与首个对照之后的都是核实
				return replyWith("")
			}
			return nil
		})
		return routeTo(proxy.Address(), "socks5", "", "")
	}
	result, err := NewPortScanner().Scan(lost(), &ScanConfig{Target: "127.0.0.1", Options: &PortScanOptions{Ports: strconv.Itoa(open), Timeout: 3}})
	require.NoError(t, err)
	require.Empty(t, result.Assets)
	require.Equal(t, PhaseFailed, result.Diagnostic.Status)
	require.Equal(t, PortIdentifyResult{Host: "127.0.0.1", Port: open, Outcome: PortExecError, ErrorCode: NmapReasonEgressFailure},
		probeThroughEgress(lost(), "127.0.0.1", open, 3))
}

// 目标数超限被截断时，仍要报告没有扫完的部分。
func TestTruncatedScanStillReportsTimeout(t *testing.T) {
	proxy := egresstest.NewHTTP(t, "", "")
	proxy.Intercept(func(string) func(net.Conn) { return func(net.Conn) { time.Sleep(50 * time.Millisecond) } })
	ctx, cancel := context.WithTimeout(routeTo(proxy.Address(), "http", "", ""), 500*time.Millisecond)
	defer cancel()
	result, err := NewPortScanner().Scan(ctx, &ScanConfig{Target: "10.0.0.0/8", Options: &PortScanOptions{Ports: "80", Timeout: 3}})
	require.NoError(t, err)
	require.Equal(t, PhaseFailed, result.Diagnostic.Status)
	require.Subset(t, result.Diagnostic.WarningCodes, []string{ReasonTimeout, ReasonTargetTruncated})
}

// 排除目标由 naabu 与 masscan 自行跳过，替代它们的进程内扫描也不能连接这些主机。
func TestSubstitutesSkipExcludedHosts(t *testing.T) {
	doh := egresstest.NewDoH(t)
	previous := egress.DohURL
	egress.DohURL = "http://" + doh + "/dns-query"
	t.Cleanup(func() { egress.DohURL = previous })
	for target, excluded := range map[string]string{"127.0.0.1": "127.0.0.0/8", "target.example": "203.0.113.7"} {
		for name, tc := range substitutes(strconv.Itoa(answeringPorts(t)[0]), excluded) {
			t.Run(name+" "+target, func(t *testing.T) {
				proxy := egresstest.NewHTTP(t, "", "")
				result, err := tc.scanner.Scan(routeTo(proxy.Address(), "http", "", ""), &ScanConfig{Target: target, Options: tc.options})
				require.NoError(t, err)
				require.Empty(t, result.Assets)
				for _, request := range proxy.Requests() {
					require.Equal(t, doh, request.Target, "只允许解析域名")
				}
			})
		}
	}

	// 解析失败时无法确认域名是否属于排除目标；代理会自行解析，所以不能照常连接。
	unavailable := egresstest.ClosedAddr(t)
	egress.DohURL = "http://" + unavailable + "/dns-query"
	for name, tc := range substitutes("8080", "203.0.113.7") {
		t.Run(name+" unresolved", func(t *testing.T) {
			proxy := egresstest.NewHTTP(t, "", "")
			logger, logs := collectLogs()
			result, err := tc.scanner.Scan(routeTo(proxy.Address(), "http", "", ""), &ScanConfig{Target: "target.example", Options: tc.options, TaskLogger: logger})
			require.NoError(t, err)
			require.Equal(t, PhaseFailed, result.Diagnostic.Status)
			require.Contains(t, logs(), "不能确认是否属于排除目标")
			for _, request := range proxy.Requests() {
				require.Equal(t, unavailable, request.Target, "只允许解析域名")
			}
		})
	}
}
