package model

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestProxyImportLines(t *testing.T) {
	t.Setenv("CSCAN_PROXY_KEY", "")
	passwords := NewProxyPasswords("shared-redis-fixture")
	lines := "\ufeff  # comment\r\n\r\nhost.TEST:123\r\nHTTP://host.test:123\nuser:a@b@Example.COM:8080\nsocks5://[2001:0db8::1]:1080\n" +
		"socks5://[2001:db8::1]:1080\nsocks5h://edge.test:8000\nhttps://u:p%23q@example.test:443/\nsocks4://example.test:1000\n"
	nodes, result, err := passwords.ImportProxyLines(nil, lines)
	require.NoError(t, err)
	require.Len(t, nodes, 6)
	require.Equal(t, 6, result.Imported)
	require.Equal(t, 2, result.Existed)
	require.Zero(t, result.Invalid)
	require.Equal(t, "http", nodes[0].Protocol)
	require.Equal(t, "host.test", nodes[0].Host)
	require.Equal(t, "2001:db8::1", nodes[2].Host)
	require.True(t, (ProxyConfig{Nodes: nodes}).valid())
	require.False(t, nodes[5].Enabled)
	require.False(t, (ProxyConfig{Nodes: nodes, ScanRoute: &ProxyScanRoute{NodeIDs: []string{nodes[5].ID}}}).valid())
	for i, expected := range map[int]string{1: "a@b", 4: "p#q"} {
		secret, err := passwords.Password(nodes[i])
		require.NoError(t, err)
		require.Equal(t, expected, secret)
	}
}

func TestProxyImportInvalidRows(t *testing.T) {
	t.Setenv("CSCAN_PROXY_KEY", "")
	passwords := NewProxyPasswords("shared-redis-fixture")
	cases := []struct{ input, problem string }{
		{"file://example.test:80", "unsupportedScheme"}, {"vmess://fixture-private", "unsupportedScheme"},
		// 标准 Base64 的 / 会被 url 当作路径，控制字符会解析失败：都按协议不支持统计。
		{"vmess://fixture-private/with/slash", "unsupportedScheme"}, {"trojan://fixture-private\x01", "unsupportedScheme"},
		{"example.test", "invalidPort"}, {"abc.test:0", "invalidPort"}, {"example.test:65536", "invalidPort"},
		{"bad:port", "invalidAddress"}, {"2001:db8::1:80", "invalidAddress"}, {"[host]:80", "invalidAddress"},
		{"http://:80", "invalidAddress"}, {"http://999.1.1.1:80", "invalidAddress"},
		{"x.test:8080/path", "invalidAddress"}, {"host:80?token=value", "invalidAddress"},
		{"user:secret%2Cpw@host:82", "invalidCredentials"},
		{"user:%FF@host:83", "invalidCredentials"}, {":private@host:9000", "invalidCredentials"},
	}
	for _, c := range cases {
		t.Run(c.problem+c.input[:4], func(t *testing.T) {
			nodes, r, err := passwords.ImportProxyLines(nil, "# skip\n\n"+c.input+"\nok.example:8080")
			require.NoError(t, err)
			require.Len(t, nodes, 1)
			require.Equal(t, 1, r.Invalid)
			require.Equal(t, []ProxyLineIssue{{Line: 3, Reason: c.problem}}, r.InvalidLines)
			body, err := json.Marshal(r)
			require.NoError(t, err)
			require.NotContains(t, string(body), "private")
			require.NotContains(t, string(body), c.input)
		})
	}
	_, result, err := passwords.ImportProxyLines(nil, strings.Repeat("bad\n", 180))
	require.NoError(t, err)
	require.Equal(t, 180, result.Invalid)
	require.Len(t, result.InvalidLines, 100)
}

// 机场清单只有 VMess、Trojan 等协议，代理池无法直接使用：全部按协议不支持拒绝，不回显节点凭据。
func TestProxyImportUnsupportedSchemes(t *testing.T) {
	passwords := NewProxyPasswords("shared-redis-fixture")
	var manifest strings.Builder
	for i := range 30 {
		// 机场返回标准 Base64，部分负载含 / 和 +。
		manifest.WriteString("vmess://fixture-private-" + strings.Repeat("a", i) + "+/=" + primitive.NewObjectID().Hex() + "\n")
	}
	manifest.WriteString("trojan://fixture-private@example.test:443\nss://fixture-private@example.test:8388\n")
	content := manifest.String()
	nodes, result, err := passwords.ImportProxyLines(nil, content)
	require.NoError(t, err)
	require.Empty(t, nodes)
	require.Zero(t, result.Imported)
	require.Equal(t, 32, result.Invalid)
	require.Len(t, result.InvalidLines, 32)
	for _, issue := range result.InvalidLines {
		require.Equal(t, "unsupportedScheme", issue.Reason)
	}
	body, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(body), "fixture-private")
}

func TestProxyImportFragmentNames(t *testing.T) {
	t.Setenv("CSCAN_PROXY_KEY", "")
	passwords := NewProxyPasswords("shared-redis-fixture")
	nodes, result, err := passwords.ImportProxyLines(nil,
		"socks5://edge.test:1080#HK-Node\nhttp://other.test:8080#"+strings.Repeat("x", 100))
	require.NoError(t, err)
	require.Equal(t, 2, result.Imported)
	require.Zero(t, result.Invalid)
	require.Equal(t, "HK-Node", nodes[0].Name)
	require.Equal(t, "other.test:8080", nodes[1].Name) // 超长片段无效，退回地址名
	require.True(t, (ProxyConfig{Nodes: nodes}).valid())
}

func TestProxyImportPreservesManualChanges(t *testing.T) {
	t.Setenv("CSCAN_PROXY_KEY", "")
	passwords := NewProxyPasswords("shared-redis-fixture")
	before, _, err := passwords.ImportProxyLines(nil, "user:old@node.test:8000")
	require.NoError(t, err)
	before[0].Enabled = false
	before[0].Name = "Office"
	before[0].Remark = "Keep this"
	nodes, r, err := passwords.ImportProxyLines(before, "user:new@node.test:8000\nuser:ignore@node.test:8000\nother@node.test:8000")
	require.NoError(t, err)
	require.Equal(t, 1, r.Imported)
	require.Equal(t, 2, r.Existed)
	require.Equal(t, 1, r.Updated)
	require.Equal(t, before[0].ID, nodes[0].ID)
	require.Equal(t, "Keep this", nodes[0].Remark)
	require.Equal(t, "Office", nodes[0].Name)
	require.False(t, nodes[0].Enabled)
	previous, _ := passwords.Password(before[0])
	require.Equal(t, "old", previous)
	password, err := passwords.Password(nodes[0])
	require.NoError(t, err)
	require.Equal(t, "new", password)
	for _, row := range []string{"user@node.test:8000", "user:new@node.test:8000"} {
		same, receipt, err := passwords.ImportProxyLines(nodes, row)
		require.NoError(t, err)
		require.Equal(t, nodes, same)
		require.Zero(t, receipt.Updated)
	}
	passwords = NewProxyPasswords("different-redis-fixture")
	unchanged, bad, err := passwords.ImportProxyLines(nodes, "user:newer@node.test:8000")
	require.NoError(t, err)
	require.Equal(t, nodes, unchanged)
	require.Equal(t, "keyMismatch", bad.InvalidLines[0].Reason)
}

func TestProxyImportNamesAndAmbiguity(t *testing.T) {
	passwords := NewProxyPasswords("shared-redis-fixture")
	var rows strings.Builder
	for i := range 110 {
		fmt.Fprintf(&rows, "user%d@host.example:8080\n", i)
	}
	rows.WriteString(strings.Repeat("host.", 18) + "example:8081")
	nodes, r, err := passwords.ImportProxyLines(nil, rows.String())
	require.NoError(t, err)
	require.Equal(t, 111, r.Imported)
	require.True(t, (ProxyConfig{Nodes: nodes}).valid())
	nodes[1].Username = nodes[0].Username
	next, result, err := passwords.ImportProxyLines(nodes, "user0:secret@host.example:8080")
	require.NoError(t, err)
	require.Equal(t, nodes, next)
	require.Equal(t, "ambiguous", result.InvalidLines[0].Reason)
}

func TestProxyMenuUpgrade(t *testing.T) {
	old := []string{"/settings-proxy", "/proxy-pool", "/settings-proxy"}
	for _, role := range []string{RoleAdmin, RoleSuperadmin, "manager"} {
		require.Equal(t, []string{"/proxy-pool"}, AssignableMenuPaths(role, true, old))
	}
	require.Empty(t, AssignableMenuPaths(RoleUser, true, old))
	require.Empty(t, AssignableMenuPaths("reader", false, old))
	require.Empty(t, AssignableMenuPaths(RoleAdmin, true, nil))
	require.NotContains(t, MenuPathList(), "/settings-proxy")
	require.Contains(t, MenuPathList(), "/proxy-pool")
}
