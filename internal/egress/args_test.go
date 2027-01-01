package egress

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRouteArgs(t *testing.T) {
	node := Candidate{NodeID: "node", Name: "Office", Protocol: "http", Host: "proxy.example", Port: 8080}
	secret := node
	secret.Username, secret.Password = "office", "private-fixture"
	socks := node
	socks.Protocol = "socks5"
	socksSecret := socks
	socksSecret.Username, socksSecret.Password = "office", "private-fixture"
	remote := socks
	remote.Protocol = "socks5h"
	var direct *Route
	for _, tc := range []struct {
		name   string
		route  *Route
		binary string
		want   []string
	}{
		{"no route", direct, "nuclei", nil},
		{"unsupported tool", NewRoute(secret), "nmap", nil},
		{"nuclei", NewRoute(secret), "nuclei", []string{"-proxy", "http://office:private-fixture@proxy.example:8080"}},
		{"nuclei socks5h", NewRoute(remote), "nuclei", []string{"-proxy", "socks5://proxy.example:8080"}},
		{"httpx", NewRoute(remote), "httpx", []string{"-proxy", "socks5h://proxy.example:8080"}},
		{"subfinder", NewRoute(socks), "subfinder", []string{"-proxy", "socks5://proxy.example:8080"}},
		{"ffuf", NewRoute(remote), "ffuf", []string{"-x", "socks5://proxy.example:8080"}},
		{"feroxbuster", NewRoute(secret), "feroxbuster", []string{"-p", "http://office:private-fixture@proxy.example:8080"}},
		{"naabu socks5", NewRoute(socksSecret), "naabu", []string{"-proxy", "proxy.example:8080", "-proxy-auth", "office:private-fixture", "-dns-order", "p"}},
		{"naabu without password", NewRoute(remote), "naabu", []string{"-proxy", "proxy.example:8080", "-dns-order", "p"}},
		{"naabu http is not proxied", NewRoute(node), "naabu", nil},
		{"dnsx socks5", NewRoute(socksSecret), "dnsx", []string{"-proxy", "socks5://office:private-fixture@proxy.example:8080"}},
		{"dnsx http is not proxied", NewRoute(node), "dnsx", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, tc.route.Args(tc.binary))
		})
	}
}

func TestRouteArgsIPv6(t *testing.T) {
	node := Candidate{Protocol: "socks5h", Host: "2001:db8::1", Port: 1080, Username: "office", Password: "private-fixture"}
	require.Equal(t, []string{"-proxy", "socks5://office:private-fixture@[2001:db8::1]:1080"}, NewRoute(node).Args("nuclei"))
	require.Equal(t, []string{"-proxy", "[2001:db8::1]:1080", "-proxy-auth", "office:private-fixture", "-dns-order", "p"}, NewRoute(node).Args("naabu"))
	require.Equal(t, "socks5h://[2001:db8::1]:1080", NewRoute(node).SafeString())
}

func TestRouteProxies(t *testing.T) {
	httpNode := Candidate{Protocol: "http", Host: "proxy.example", Port: 8080}
	socksNode := Candidate{Protocol: "socks5", Host: "proxy.example", Port: 1080}
	var direct *Route
	require.False(t, direct.Proxies("nuclei"))
	for binary, want := range map[string]bool{
		"nuclei": true, "httpx": true, "subfinder": true, "ffuf": true, "feroxbuster": true,
		"naabu": false, "dnsx": false, "nmap": false, "masscan": false, "fingerprintx": false, "ksubdomain": false,
	} {
		require.Equal(t, want, NewRoute(httpNode).Proxies(binary), binary)
	}
	require.True(t, NewRoute(socksNode).Proxies("naabu"))
	require.True(t, NewRoute(socksNode).Proxies("dnsx"))
}

// 每个工具在出口下要么经代理、要么被进程内探测代替，两者只能命中一个；都未命中时执行器必须拒绝启动。
func TestRouteSubstitutes(t *testing.T) {
	httpNode := NewRoute(Candidate{Protocol: "http", Host: "proxy.example", Port: 8080})
	socksNode := NewRoute(Candidate{Protocol: "socks5", Host: "proxy.example", Port: 1080})
	var direct *Route
	require.False(t, direct.Substitutes("nmap"))
	for _, route := range []*Route{httpNode, socksNode} {
		for _, binary := range []string{"nuclei", "httpx", "subfinder", "ffuf", "feroxbuster", "masscan", "nmap", "fingerprintx", "naabu", "dnsx"} {
			require.NotEqual(t, route.Proxies(binary), route.Substitutes(binary), binary)
		}
	}
	for _, binary := range []string{"masscan", "nmap", "fingerprintx"} {
		require.True(t, httpNode.Substitutes(binary), binary)
		require.True(t, socksNode.Substitutes(binary), binary)
	}
	for _, binary := range []string{"naabu", "dnsx"} {
		require.True(t, httpNode.Substitutes(binary), binary)
		require.False(t, socksNode.Substitutes(binary), binary)
	}
}
