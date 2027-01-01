package egress

import (
	"context"
	"net"
	"testing"

	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

// dohTarget 把 DoH 地址指向本地服务，返回其 host:port。
func dohTarget(t *testing.T) string {
	t.Helper()
	target := egresstest.NewDoH(t)
	previous := DohURL
	DohURL = "http://" + target + "/dns-query"
	t.Cleanup(func() { DohURL = previous })
	return target
}

func TestLookupThroughRoute(t *testing.T) {
	target := dohTarget(t)
	t.Run("http proxy", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "office", "private-fixture")
		route := testRoute("http", hostPort(proxy.URL), "office", "private-fixture")
		t.Cleanup(route.Close)
		ctx := WithRoute(context.Background(), route)
		ips, err := LookupIP(ctx, "target.example")
		require.NoError(t, err)
		require.Len(t, ips, 1)
		require.Equal(t, "203.0.113.7", ips[0].String())
		cname, err := LookupCNAME(ctx, "target.example")
		require.NoError(t, err)
		require.Equal(t, "canonical.example.", cname)
		_, err = LookupIP(ctx, "missing.example")
		require.Error(t, err)

		// A、AAAA 与 CNAME 查询全部经代理到达 DoH，没有绕过代理的直连。
		want := egresstest.Seen("CONNECT", target, egresstest.Basic("office", "private-fixture"))
		require.NotEmpty(t, proxy.Requests())
		for _, request := range proxy.Requests() {
			require.Equal(t, want, request)
		}
	})
	t.Run("socks5 proxy", func(t *testing.T) {
		proxy := egresstest.NewSocks(t, "", "")
		route := testRoute("socks5", hostPort(proxy.URL), "", "")
		t.Cleanup(route.Close)
		ips, err := LookupIP(WithRoute(context.Background(), route), "target.example")
		require.NoError(t, err)
		require.Equal(t, "203.0.113.7", ips[0].String())
		// DoH 请求共用 keep-alive 连接池：A 与 AAAA 并发时各开一条隧道，先后发出时复用同一条，因此不断言隧道数量。
		want := egresstest.Seen("SOCKS", target, "")
		require.NotEmpty(t, proxy.Requests())
		for _, request := range proxy.Requests() {
			require.Equal(t, want, request)
		}
	})
	t.Run("no route uses the system resolver", func(t *testing.T) {
		require.Same(t, net.DefaultResolver, Resolver(context.Background()))
	})
	t.Run("DoH failure never falls back to direct", func(t *testing.T) {
		// DoH 指向必然拒绝连接的地址：解析必须失败，代理记录的请求也只有这次 CONNECT。
		closed := egresstest.ClosedAddr(t)
		previous := DohURL
		DohURL = "http://" + closed + "/dns-query"
		t.Cleanup(func() { DohURL = previous })
		proxy := egresstest.NewHTTP(t, "", "")
		route := testRoute("http", hostPort(proxy.URL), "", "")
		t.Cleanup(route.Close)
		_, err := LookupIP(WithRoute(context.Background(), route), "target.example")
		require.Error(t, err)
		require.NotEmpty(t, proxy.Requests())
		for _, request := range proxy.Requests() {
			require.Equal(t, egresstest.Seen("CONNECT", closed, ""), request)
		}
	})
}
