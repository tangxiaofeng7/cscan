package egress

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

func hostPort(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

func testRoute(scheme, addr, user, pass string) *Route {
	host, port, _ := net.SplitHostPort(addr)
	number, _ := strconv.Atoi(port)
	return NewRoute(Candidate{NodeID: "node", Name: "Office", Protocol: scheme, Host: host, Port: number, Username: user, Password: pass})
}

func TestRouteContext(t *testing.T) {
	ctx := context.Background()
	require.Nil(t, FromContext(ctx))
	require.Nil(t, FromContext(WithRoute(ctx, nil)))
	route := testRoute("http", "127.0.0.1:8080", "office", "private-fixture")
	require.Same(t, route, FromContext(WithRoute(ctx, route)))
}

// Direct 以空出口覆盖外层出口：派生上下文沿用直连，重新设置出口后恢复经代理。
func TestDirectContext(t *testing.T) {
	ctx := context.Background()
	route := testRoute("http", "127.0.0.1:8080", "office", "private-fixture")
	task := WithRoute(ctx, route)

	require.Equal(t, ctx, Direct(ctx), "nothing to override without a route")
	direct := Direct(task)
	require.Nil(t, FromContext(direct))
	require.Same(t, direct, Direct(direct))
	derived, cancel := context.WithCancel(direct)
	cancel()
	require.Nil(t, FromContext(derived))
	require.Same(t, route, FromContext(WithRoute(direct, route)))
	require.Same(t, route, FromContext(task), "the task context keeps its route")
}

func TestRouteSafeString(t *testing.T) {
	for _, tc := range []struct{ scheme, addr, want string }{
		{"http", "127.0.0.1:8080", "http://127.0.0.1:8080"},
		{"socks5", "[::1]:1080", "socks5://[::1]:1080"},
		{"https", "proxy.example:8443", "https://proxy.example:8443"},
	} {
		route := testRoute(tc.scheme, tc.addr, "office", "private-fixture")
		require.Equal(t, tc.want, route.SafeString())
	}
	var missing *Route
	require.Empty(t, missing.SafeString())
}

func TestRouteClientStaysDirectWithoutRoute(t *testing.T) {
	var route *Route
	base := &http.Client{}
	require.Same(t, base, route.Client(base))
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(origin.Close)
	resp, err := route.Client(base).Get(origin.URL)
	require.NoError(t, err)
	resp.Body.Close()
}

func TestRouteClientForwardsThroughProxy(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	origin := httptest.NewServer(handler)
	t.Cleanup(origin.Close)
	secure := httptest.NewTLSServer(handler)
	t.Cleanup(secure.Close)
	proxy := egresstest.NewHTTP(t, "office", "private-fixture")
	route := testRoute("http", hostPort(proxy.URL), "office", "private-fixture")
	base := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}

	client := route.Client(base)
	require.NotSame(t, base, client)
	require.Same(t, client, route.Client(base))
	for _, target := range []string{origin.URL + "/plain", secure.URL + "/tls"} {
		resp, err := client.Get(target)
		require.NoError(t, err)
		resp.Body.Close()
	}
	// 明文请求被转发，TLS 请求经 CONNECT 隧道，两者都带上了代理凭据。
	require.Equal(t, []egresstest.Request{
		egresstest.Seen("GET", hostPort(origin.URL)+"/plain", egresstest.Basic("office", "private-fixture")),
		egresstest.Seen("CONNECT", hostPort(secure.URL), egresstest.Basic("office", "private-fixture")),
	}, proxy.Requests())
	require.NotContains(t, route.SafeString(), "private-fixture")

	route.Close()
	require.NotSame(t, client, route.Client(base))
}
