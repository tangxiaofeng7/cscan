package egress

import (
	"context"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"

	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

// serve 启动以固定应答回复的本地服务，返回其 host:port。
func serve(t *testing.T, status int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return hostPort(srv.URL)
}

// probeServers 两条链路全部探测目标与回显服务的本地替身。
type probeServers struct{ baidu, miui, ipip, oray, trace, ipsb string }

func newProbeServers(t *testing.T) *probeServers {
	t.Helper()
	return &probeServers{
		baidu: serve(t, http.StatusOK, "<html>百度一下</html>"),
		miui:  serve(t, http.StatusNoContent, ""),
		ipip:  serve(t, http.StatusOK, "当前 IP：183.129.105.30  来自于：中国 浙江 杭州  电信\n"),
		oray:  serve(t, http.StatusOK, "Current IP Address: 183.129.105.30\n"),
		// Cloudflare 的 trace 以大写返回地区码。
		trace: serve(t, http.StatusOK, "fl=123\nip=203.0.113.7\nts=1.0\nloc=US\n"),
		ipsb:  serve(t, http.StatusOK, `{"country":"China","isp":"Fixture","ip":"198.51.100.9","country_code":"JP"}`),
	}
}

// targets 以本地替身构造两条链路的目标，结构与默认目标一致；closed 指向的目标改为必然拒绝连接的地址。
func (s *probeServers) targets(t *testing.T, closed ...*string) (Targets, Targets) {
	t.Helper()
	for _, slot := range closed {
		*slot = egresstest.ClosedAddr(t)
	}
	at := func(addr string) string { return "http://" + addr }
	domestic := Targets{
		Liveness: []Target{
			{URL: at(s.baidu) + "/", Status: http.StatusOK},
			{URL: at(s.miui) + "/generate_204", Status: http.StatusNoContent},
			{URL: at(s.ipip), Status: http.StatusOK, Echo: true},
		},
		Echo: []string{at(s.ipip), at(s.oray) + "/checkip"},
	}
	overseas := Targets{
		Liveness: []Target{
			{URL: at(s.trace) + "/cdn-cgi/trace", Status: http.StatusOK, Echo: true},
			{URL: at(s.ipsb) + "/geoip", Status: http.StatusOK, Echo: true},
		},
		Echo: []string{at(s.ipsb) + "/geoip"},
	}
	return domestic, overseas
}

// useTargets 替换两条链路的探测目标，测试结束后恢复。
func useTargets(t *testing.T, domestic, overseas Targets) {
	t.Helper()
	previousDomestic, previousOverseas := DomesticTargets, OverseasTargets
	DomesticTargets, OverseasTargets = domestic, overseas
	t.Cleanup(func() { DomesticTargets, OverseasTargets = previousDomestic, previousOverseas })
}

// probed 返回经代理发往探测目标的请求，不含与代理自身的握手。
func probed(proxy *egresstest.Proxy) []egresstest.Request {
	var requests []egresstest.Request
	for _, request := range proxy.Requests() {
		if request.Method != "GET" || request.Target != proxy.Address()+"/" {
			requests = append(requests, request)
		}
	}
	return requests
}

func TestRouteProbe(t *testing.T) {
	servers := newProbeServers(t)
	domestic, overseas := servers.targets(t)
	useTargets(t, domestic, overseas)
	// 成功路径每条链路只测活一次：baidu、ipip.net 与 Cloudflare trace 各一个请求，海外出口取自 trace 本身。
	// 所有请求都经 CONNECT 隧道发出，代理只看到目标的 host:port。
	probes := []string{servers.baidu, servers.ipip, servers.trace}

	t.Run("http proxy", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "office", "private-fixture")
		result, err := testRoute("http", hostPort(proxy.URL), "office", "private-fixture").Probe(context.Background())
		require.NoError(t, err)
		require.Equal(t, Link{OK: true, LatencyMS: result.Domestic.LatencyMS, ExitIP: "183.129.105.30", Region: "cn"}, result.Domestic)
		require.Equal(t, Link{OK: true, LatencyMS: result.Overseas.LatencyMS, ExitIP: "203.0.113.7", Region: "us"}, result.Overseas)
		require.GreaterOrEqual(t, result.Domestic.LatencyMS, int64(0))
		// 先与代理握手一次，其后每个请求都经代理并携带凭据。
		auth := egresstest.Basic("office", "private-fixture")
		require.Len(t, proxy.Requests(), len(probes)+1)
		var targets []string
		for _, request := range probed(proxy) {
			require.Equal(t, auth, request.Auth)
			targets = append(targets, request.Target)
		}
		require.ElementsMatch(t, probes, targets)
	})
	t.Run("socks5 proxy", func(t *testing.T) {
		proxy := egresstest.NewSocks(t, "office", "private-fixture")
		result, err := testRoute("socks5", hostPort(proxy.URL), "office", "private-fixture").Probe(context.Background())
		require.NoError(t, err)
		require.Equal(t, Link{OK: true, LatencyMS: result.Domestic.LatencyMS, ExitIP: "183.129.105.30", Region: "cn"}, result.Domestic)
		require.Equal(t, Link{OK: true, LatencyMS: result.Overseas.LatencyMS, ExitIP: "203.0.113.7", Region: "us"}, result.Overseas)
		require.ElementsMatch(t, []egresstest.Request{
			egresstest.Seen("SOCKS", servers.baidu, "office:private-fixture"),
			egresstest.Seen("SOCKS", servers.ipip, "office:private-fixture"),
			egresstest.Seen("SOCKS", servers.trace, "office:private-fixture"),
		}, probed(proxy))
	})
	t.Run("https proxy and target", func(t *testing.T) {
		secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("ip=203.0.113.8\nloc=jp\n"))
		}))
		t.Cleanup(secure.Close)
		proxy := egresstest.NewHTTPS(t, "office", "private-fixture")
		roots := x509.NewCertPool()
		roots.AddCert(secure.Certificate())
		roots.AddCert(proxy.Certificate())
		proxyRoots = func() *x509.CertPool { return roots }
		t.Cleanup(func() { proxyRoots = nil })
		useTargets(t, domestic, Targets{Liveness: []Target{{URL: secure.URL + "/cdn-cgi/trace", Status: http.StatusOK, Echo: true}}})

		result, err := testRoute("https", hostPort(proxy.URL), "office", "private-fixture").Probe(context.Background())
		require.NoError(t, err)
		require.Equal(t, Link{OK: true, LatencyMS: result.Overseas.LatencyMS, ExitIP: "203.0.113.8", Region: "jp"}, result.Overseas)
		// 经隧道访问目标：可达性与出口信息取自同一个请求。
		var tunnels int
		for _, request := range probed(proxy) {
			if request == egresstest.Seen("CONNECT", hostPort(secure.URL), egresstest.Basic("office", "private-fixture")) {
				tunnels++
			}
		}
		require.Equal(t, 1, tunnels)
	})
	t.Run("domestic exit only", func(t *testing.T) {
		servers := newProbeServers(t)
		domestic, overseas := servers.targets(t, &servers.trace, &servers.ipsb)
		useTargets(t, domestic, overseas)
		proxy := egresstest.NewHTTP(t, "", "")
		result, err := testRoute("http", hostPort(proxy.URL), "", "").Probe(context.Background())
		require.NoError(t, err)
		require.True(t, result.Domestic.OK)
		var failure *Error
		require.ErrorAs(t, result.Overseas.Err, &failure)
		require.Equal(t, Denied, failure.Kind)
	})
	t.Run("overseas exit only", func(t *testing.T) {
		servers := newProbeServers(t)
		domestic, overseas := servers.targets(t, &servers.baidu, &servers.miui, &servers.ipip, &servers.oray)
		useTargets(t, domestic, overseas)
		proxy := egresstest.NewHTTP(t, "", "")
		result, err := testRoute("http", hostPort(proxy.URL), "", "").Probe(context.Background())
		require.NoError(t, err)
		require.True(t, result.Overseas.OK)
		var failure *Error
		require.ErrorAs(t, result.Domestic.Err, &failure)
		require.Equal(t, Denied, failure.Kind)
	})
	t.Run("fallbacks only after failure", func(t *testing.T) {
		servers := newProbeServers(t)
		servers.baidu = serve(t, http.StatusInternalServerError, "")
		servers.ipip = serve(t, http.StatusForbidden, "")
		closed := egresstest.ClosedAddr(t)
		servers.trace = closed
		domestic, overseas := servers.targets(t)
		useTargets(t, domestic, overseas)
		proxy := egresstest.NewHTTP(t, "", "")
		result, err := testRoute("http", hostPort(proxy.URL), "", "").Probe(context.Background())
		require.NoError(t, err)
		// baidu 应答 500 后由 miui 判定可达，ipip.net 拒绝后出口改取 oray；
		// Cloudflare 不可达时由 api.ip.sb 判定可达并给出出口，都不再访问其他目标。
		require.Equal(t, Link{OK: true, LatencyMS: result.Domestic.LatencyMS, ExitIP: "183.129.105.30"}, result.Domestic)
		require.Equal(t, Link{OK: true, LatencyMS: result.Overseas.LatencyMS, ExitIP: "198.51.100.9", Region: "jp"}, result.Overseas)
		var targets []string
		for _, request := range probed(proxy) {
			targets = append(targets, request.Target)
		}
		require.ElementsMatch(t, []string{servers.baidu, servers.miui, servers.ipip, servers.oray, closed, servers.ipsb}, targets)
	})
	t.Run("targets unreachable", func(t *testing.T) {
		servers := newProbeServers(t)
		domestic, overseas := servers.targets(t, &servers.baidu, &servers.miui, &servers.ipip, &servers.oray, &servers.trace, &servers.ipsb)
		useTargets(t, domestic, overseas)
		proxy := egresstest.NewHTTP(t, "", "")
		result, err := testRoute("http", hostPort(proxy.URL), "", "").Probe(context.Background())
		// 代理本身可用时不出错，失败留在各链路。
		require.NoError(t, err)
		var failure *Error
		require.ErrorAs(t, result.Domestic.Err, &failure)
		require.ErrorAs(t, result.Overseas.Err, &failure)
		require.Equal(t, Link{Err: result.Domestic.Err}, result.Domestic)
		require.Equal(t, Link{Err: result.Overseas.Err}, result.Overseas)
	})
	t.Run("proxy failures", func(t *testing.T) {
		var failure *Error
		_, err := testRoute("http", egresstest.ClosedAddr(t), "", "").Probe(context.Background())
		require.ErrorAs(t, err, &failure)
		require.Equal(t, Unreachable, failure.Kind)

		rejected := egresstest.NewHTTP(t, "office", "private-fixture")
		_, err = testRoute("http", hostPort(rejected.URL), "office", "wrong-fixture").Probe(context.Background())
		require.ErrorAs(t, err, &failure)
		require.Equal(t, AuthRejected, failure.Kind)
		// 认证被拒后不再访问任何探测目标。
		require.Len(t, rejected.Requests(), 1)
	})
	t.Run("untrusted exit details", func(t *testing.T) {
		servers := newProbeServers(t)
		servers.trace = serve(t, http.StatusOK, "ip=<script>\nloc=USA!\nip=198.51.100.1\n")
		servers.ipip = serve(t, http.StatusOK, "当前 IP：<script>alert(1)</script>  来自于：中国 浙江\n")
		servers.oray = serve(t, http.StatusOK, "Current IP Address: 2001:db8::1\n")
		domestic, overseas := servers.targets(t)
		useTargets(t, domestic, overseas)
		proxy := egresstest.NewHTTP(t, "", "")
		result, err := testRoute("http", hostPort(proxy.URL), "", "").Probe(context.Background())
		require.NoError(t, err)
		// 出口信息来自代理对端，只接受合法的地址与地区码；非法应答视为没有出口信息并改试下一个回显。
		require.Equal(t, Link{OK: true, LatencyMS: result.Overseas.LatencyMS, ExitIP: "198.51.100.1"}, result.Overseas)
		require.Equal(t, Link{OK: true, LatencyMS: result.Domestic.LatencyMS, ExitIP: "2001:db8::1"}, result.Domestic)
	})
}

func TestParseEcho(t *testing.T) {
	testCases := []struct{ name, body, ip, region string }{
		{"api.ip.sb", `{"country":"China","isp":"Fixture","ip":"198.51.100.9","country_code":"JP"}`, "198.51.100.9", "jp"},
		{"api.ip.sb without code", `{"ip":"203.0.113.7"}`, "203.0.113.7", ""},
		{"cloudflare trace", "fl=1\nip=203.0.113.7\nloc=US\n", "203.0.113.7", "us"},
		{"myip.ipip.net", "当前 IP：183.129.105.30  来自于：中国 浙江 杭州  电信\n", "183.129.105.30", "cn"},
		{"myip.ipip.net abroad", "当前 IP：198.51.100.4  来自于：美国 加利福尼亚\n", "198.51.100.4", ""},
		{"oray", "Current IP Address: 2001:db8::1\n", "2001:db8::1", ""},
		{"script", "ip=<script>alert(1)</script>\n", "", ""},
		{"page", "<html>百度一下</html>", "", ""},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ip, region := parseEcho([]byte(tc.body))
			require.Equal(t, tc.ip, ip)
			require.Equal(t, tc.region, region)
		})
	}
}
