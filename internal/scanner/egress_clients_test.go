package scanner

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cscan/internal/egress/egresstest"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type egressOrigin struct {
	*httptest.Server
	host    string
	service string
	port    int
}

func newEgressOrigin(t *testing.T) *egressOrigin {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html><head><title>cscan</title></head><body>marker</body></html>"))
	}))
	t.Cleanup(srv.Close)
	host, service, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(service)
	return &egressOrigin{Server: srv, host: host, service: service, port: port}
}

// requested 报告代理是否收到过发往指定目标的请求。
func requested(proxy *egresstest.Proxy, method, target string) bool {
	for _, request := range proxy.Requests() {
		if request.Method == method && strings.HasPrefix(request.Target, target) {
			return true
		}
	}
	return false
}

func TestFingerprintRequestsFollowEgress(t *testing.T) {
	origin := newEgressOrigin(t)
	proxy := egresstest.NewHTTP(t, "", "")
	ctx := routeTo(proxy.Address(), "http", "", "")
	target := net.JoinHostPort(origin.host, origin.service)
	s := NewFingerprintScanner()

	// 未设置出口时沿用扫描器自己的客户端。
	require.Same(t, s.client, s.clientFor(context.Background()))
	s.getIconHashWithData(ctx, origin.URL, "")
	require.True(t, requested(proxy, "GET", target+"/favicon.ico"))

	fp := &model.Fingerprint{Name: "Test", Rule: `body="marker"`, ActivePaths: []string{"/"}, Enabled: true}
	fp.Id = primitive.NewObjectID()
	s.SetCustomFingerprintEngine(NewCustomFingerprintEngineWithActive(nil, []*model.Fingerprint{fp}))
	s.RunActiveFingerprint(ctx, []*Asset{{Host: origin.host, Port: origin.port, Service: "http", HttpStatus: "200"}},
		&FingerprintOptions{Concurrency: 1}, nil, nil)
	require.True(t, requested(proxy, "GET", target+"/"))
}

func TestJSFinderRequestsFollowEgress(t *testing.T) {
	origin := newEgressOrigin(t)
	proxy := egresstest.NewHTTP(t, "", "")
	config := &ScanConfig{Assets: []*Asset{{Host: origin.host, Port: origin.port, Service: "http", IsHTTP: true}}}
	_, err := NewJSFinderScanner().Scan(routeTo(proxy.Address(), "http", "", ""), config)
	require.NoError(t, err)
	require.True(t, requested(proxy, "GET", net.JoinHostPort(origin.host, origin.service)))
}

func TestDirScanEnrichmentFollowsEgress(t *testing.T) {
	origin := newEgressOrigin(t)
	proxy := egresstest.NewHTTP(t, "", "")
	target := net.JoinHostPort(origin.host, origin.service)
	ctx := routeTo(proxy.Address(), "http", "", "")
	reqRaw, respRaw := fetchHTTPRequestResponse(ctx, origin.URL+"/admin", 2*time.Second)
	require.True(t, requested(proxy, "GET", target+"/admin"))
	require.Contains(t, reqRaw, "GET /admin HTTP/1.1")
	require.Contains(t, respRaw, "200 OK")

	// 同一任务的补全请求复用一个代理客户端：两次请求只占一条连接。
	_, respRaw = fetchHTTPRequestResponse(ctx, origin.URL+"/other", 2*time.Second)
	require.Contains(t, respRaw, "200 OK")
	require.EqualValues(t, 1, proxy.Connections())

	// 未设置出口时保持直连，代理看不到任何流量。
	_, respRaw = fetchHTTPRequestResponse(context.Background(), origin.URL+"/admin", 2*time.Second)
	require.Len(t, proxy.Requests(), 2)
	require.Contains(t, respRaw, "200 OK")
}

func TestSubdomainCrawlFollowsEgress(t *testing.T) {
	origin := newEgressOrigin(t)
	proxy := egresstest.NewHTTP(t, "", "")
	s := &SubdomainBruteforceScanner{}
	found := s.crawlSubdomains(routeTo(proxy.Address(), "http", "", ""), []string{net.JoinHostPort(origin.host, origin.service)}, nil,
		&SubdomainBruteforceOptions{Timeout: 2, Concurrent: 1}, func(string, string, ...interface{}) {})
	require.True(t, requested(proxy, "GET", net.JoinHostPort(origin.host, origin.service)))
	require.Empty(t, found)
}

func TestPortProbeFollowsEgress(t *testing.T) {
	echo := egresstest.NewEcho(t)
	host, service, _ := net.SplitHostPort(echo)
	port, _ := strconv.Atoi(service)
	proxy := egresstest.NewHTTP(t, "", "")
	ctx := routeTo(proxy.Address(), "http", "", "")
	require.Equal(t, PortOpen, probeThroughEgress(ctx, host, port, 2).Outcome)
	require.True(t, requested(proxy, "CONNECT", echo))
	proxy.DenyConnect()
	// 代理拒绝转发时不能把端口判成开放。
	require.Equal(t, PortClosed, probeThroughEgress(ctx, host, port, 2).Outcome)
	require.Equal(t, PortOpen, probeThroughEgress(context.Background(), host, port, 2).Outcome, "no route keeps the direct probe")
}

func TestCertFetchFollowsEgress(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	host, service, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(service)
	proxy := egresstest.NewHTTP(t, "", "")
	cr := FetchCert(routeTo(proxy.Address(), "http", "", ""), host, port, 3*time.Second)
	require.NotNil(t, cr)
	require.True(t, requested(proxy, "CONNECT", net.JoinHostPort(host, service)))
}

// 任务取消时握手不会中止；稍后建立的连接无人接收，必须被关闭而不是泄漏。
func TestCertFetchClosesConnectionAfterCancellation(t *testing.T) {
	var opened, closed atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			opened.Add(1)
		case http.StateClosed, http.StateHijacked:
			closed.Add(1)
		}
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	host, service, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(service)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.Nil(t, FetchCert(ctx, host, port, 3*time.Second))
	require.Eventually(t, func() bool { return opened.Load() > 0 && closed.Load() == opened.Load() },
		3*time.Second, 20*time.Millisecond, "the connection opened after cancellation must be closed")
}
