package scanner

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"cscan/internal/egress"
	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

func splitTarget(target string) (host string, port int) {
	host, service, _ := net.SplitHostPort(target)
	port, _ = strconv.Atoi(service)
	return
}

// requireOnlyConnect 断言代理收到的全部请求都是到 target 的 CONNECT，即没有绕过代理的直连。
func requireOnlyConnect(t *testing.T, proxy *egresstest.Proxy, target string) {
	t.Helper()
	require.NotEmpty(t, proxy.Requests())
	for _, request := range proxy.Requests() {
		require.Equal(t, egresstest.Seen("CONNECT", target, ""), request)
	}
}

// requireTunnels 断言代理收到的全部请求都是到目标主机的 CONNECT，且包含各个 targets；其余是判断代理应答是否可信的对照连接。
func requireTunnels(t *testing.T, proxy *egresstest.Proxy, targets ...string) {
	t.Helper()
	host, _ := splitTarget(targets[0])
	for _, request := range proxy.Requests() {
		got, _ := splitTarget(request.Target)
		require.Equal(t, egresstest.Seen("CONNECT", host, ""), egresstest.Seen(request.Method, got, request.Auth))
	}
	for _, target := range targets {
		require.True(t, requested(proxy, "CONNECT", target), target)
	}
}

// collectLogs 返回线程安全的任务日志收集器及其内容。
func collectLogs() (func(level, format string, args ...interface{}), func() string) {
	var mu sync.Mutex
	var lines []string
	return func(level, format string, args ...interface{}) {
			mu.Lock()
			defer mu.Unlock()
			lines = append(lines, fmt.Sprintf(format, args...))
		}, func() string {
			mu.Lock()
			defer mu.Unlock()
			return strings.Join(lines, "\n")
		}
}

func TestIdentifyThroughEgress(t *testing.T) {
	open := egresstest.NewEcho(t)
	closed := egresstest.ClosedAddr(t)
	_, openPort := splitTarget(open)
	_, closedPort := splitTarget(closed)

	proxy := egresstest.NewHTTP(t, "", "")
	results := identifyThroughEgress(routeTo(proxy.Address(), "http", "", ""), []string{"127.0.0.1"}, []int{openPort, closedPort}, &NmapOptions{Concurrent: 2})
	require.Equal(t, []PortIdentifyResult{
		{Host: "127.0.0.1", Port: openPort, Outcome: PortOpen},
		{Host: "127.0.0.1", Port: closedPort, Outcome: PortClosed},
	}, results)
	requireTunnels(t, proxy, open, closed)

	t.Run("lost exit is an execution failure", func(t *testing.T) {
		results := identifyThroughEgress(routeTo(egresstest.ClosedAddr(t), "http", "", ""), []string{"127.0.0.1"}, []int{openPort}, &NmapOptions{})
		require.Equal(t, []PortIdentifyResult{{Host: "127.0.0.1", Port: openPort, Outcome: PortExecError, ErrorCode: NmapReasonEgressFailure}}, results)
	})
	t.Run("canceled context stays canceled", func(t *testing.T) {
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		results := identifyThroughEgress(canceled, []string{"127.0.0.1"}, []int{openPort, closedPort}, &NmapOptions{})
		require.Len(t, results, 2)
		for _, result := range results {
			require.Equal(t, PortCanceled, result.Outcome)
			require.Equal(t, NmapReasonCanceled, result.ErrorCode)
		}
	})
}

func TestMasscanFallsBackThroughEgress(t *testing.T) {
	open := egresstest.NewEcho(t)
	_, port := splitTarget(open)
	proxy := egresstest.NewHTTP(t, "", "")
	logger, logs := collectLogs()

	result, err := NewMasscanScanner().Scan(routeTo(proxy.Address(), "http", "", ""), &ScanConfig{
		Target:     open,
		Options:    &MasscanOptions{Ports: strconv.Itoa(port), Rate: 1000, Timeout: 3},
		TaskLogger: logger,
	})
	require.NoError(t, err)
	require.Len(t, result.Assets, 1)
	require.Equal(t, port, result.Assets[0].Port)
	require.Contains(t, logs(), "masscan 无法经代理工作")
	requireTunnels(t, proxy, open)
}

func TestNaabuHTTPExitFallsBackThroughEgress(t *testing.T) {
	open := egresstest.NewEcho(t)
	_, port := splitTarget(open)
	proxy := egresstest.NewHTTP(t, "", "")

	result, err := NewNaabuScanner().Scan(routeTo(proxy.Address(), "http", "", ""), &ScanConfig{
		Target:  open,
		Options: &NaabuOptions{Ports: strconv.Itoa(port), ProbeTimeoutMs: 1000, TargetTimeout: 10, Workers: 2},
	})
	require.NoError(t, err)
	require.Len(t, result.Assets, 1)
	require.Equal(t, port, result.Assets[0].Port)
	require.Equal(t, PhaseComplete, result.Diagnostic.Status)
	requireTunnels(t, proxy, open)
}

func TestFingerprintxThroughEgress(t *testing.T) {
	var mu sync.Mutex
	var hosts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hosts = append(hosts, r.Host)
		mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	target := srv.Listener.Addr().String()
	_, port := splitTarget(target)
	proxy := egresstest.NewHTTP(t, "", "")
	ctx := routeTo(proxy.Address(), "http", "", "")

	service, err := fingerprintThroughEgress(ctx, "127.0.0.1", port, 10*time.Second, false)
	require.NoError(t, err)
	require.NotNil(t, service)
	require.Equal(t, "http", service.Protocol)
	// 探测经代理到达目标，且 Host 头是目标地址而不是出口代理。
	requireOnlyConnect(t, proxy, target)
	mu.Lock()
	defer mu.Unlock()
	require.Contains(t, hosts, target)
	require.NotContains(t, hosts, proxy.Address())

	t.Run("unreachable target is an error", func(t *testing.T) {
		_, closedPort := splitTarget(egresstest.ClosedAddr(t))
		_, err := fingerprintThroughEgress(ctx, "127.0.0.1", closedPort, time.Second, false)
		require.Error(t, err)
	})
	t.Run("domain target resolves through the exit", func(t *testing.T) {
		doh := egresstest.NewDoH(t)
		previous := egress.DohURL
		egress.DohURL = "http://" + doh + "/dns-query"
		t.Cleanup(func() { egress.DohURL = previous })
		dnsProxy := egresstest.NewHTTP(t, "", "")
		resolved, err := egressTarget(routeTo(dnsProxy.Address(), "http", "", ""), "target.example", 80)
		require.NoError(t, err)
		require.Equal(t, "target.example", resolved.Host)
		require.Equal(t, "203.0.113.7:80", resolved.Address.String())
		requireOnlyConnect(t, dnsProxy, doh)
	})
}

func TestDnsxResolvesThroughEgress(t *testing.T) {
	doh := egresstest.NewDoH(t)
	previous := egress.DohURL
	egress.DohURL = "http://" + doh + "/dns-query"
	t.Cleanup(func() { egress.DohURL = previous })
	proxy := egresstest.NewHTTP(t, "", "")
	ctx := routeTo(proxy.Address(), "http", "", "")

	resolved, err := dnsxBatchResolve(ctx, []string{"target.example", "missing.example"}, "", 5, 3, time.Minute)
	require.NoError(t, err)
	require.Equal(t, map[string][]string{"target.example": {"203.0.113.7"}}, resolved)
	require.Empty(t, NewDnsxScanner().DetectWildcard(ctx, "target.example"))
	requireOnlyConnect(t, proxy, doh)
}

func TestHttpxArgsDropIPUnderExit(t *testing.T) {
	scanner := &HttpxScanner{}
	opts := &HttpxOptions{OutputIP: true, Timeout: 5}
	require.Contains(t, scanner.httpxArgs(context.Background(), "https://target.example", opts), "-ip")

	proxy := egresstest.NewHTTP(t, "", "")
	args := scanner.httpxArgs(routeTo(proxy.Address(), "http", "", ""), "https://target.example", opts)
	require.NotContains(t, args, "-ip")
	require.Empty(t, proxy.Requests())
}
