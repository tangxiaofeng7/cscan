package model

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestProxyNodeValidation(t *testing.T) {
	node := ProxyNode{ID: "0123456789abcdef01234567", Name: "Office", Enabled: true, Protocol: "https", Host: "proxy.example", Port: 443}
	for _, host := range []string{"office", "a-b.example", "192.0.2.3", "2001:db8::2"} {
		n := node
		n.Host = host
		require.True(t, n.valid(), host)
	}
	for _, host := range []string{"", "999.0.0.1", "proxy:80", "u:p@proxy", "foo..net", "-foo", "foo-", "a b", "a/b", "a?b", "a#b", "http://proxy", "::1%eth0", "x\ny", strings.Repeat("a", 64)} {
		n := node
		n.Host = host
		require.False(t, n.valid(), host)
	}
	for _, tc := range []struct {
		name string
		edit func(*ProxyNode)
	}{
		{"protocol", func(n *ProxyNode) { n.Protocol = "file" }},
		{"id", func(n *ProxyNode) { n.ID = "x" }},
		{"name", func(n *ProxyNode) { n.Name = " " }},
		{"port", func(n *ProxyNode) { n.Port = 0 }},
		{"overflow", func(n *ProxyNode) { n.Port = 65536 }},
		{"auth", func(n *ProxyNode) { n.Username = "user:pass" }},
		{"control", func(n *ProxyNode) { n.Username = "a\rb" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := node
			tc.edit(&n)
			require.False(t, n.valid())
		})
	}
}

func TestProxyScanRouteValidation(t *testing.T) {
	first := ProxyNode{ID: "0123456789abcdef01234567", Name: "Office", Enabled: true, Protocol: "http", Host: "proxy.example", Port: 8080}
	second := ProxyNode{ID: "89abcdef0123456701234567", Name: "Branch", Enabled: false, Protocol: "socks5", Host: "branch.example", Port: 1080}
	for _, tc := range []struct {
		name  string
		route *ProxyScanRoute
		valid bool
	}{
		{"legacy document", nil, true},
		{"disabled keeps disabled member", &ProxyScanRoute{NodeIDs: []string{second.ID}}, true},
		{"enabled", &ProxyScanRoute{Enabled: true, NodeIDs: []string{first.ID}}, true},
		{"enabled without nodes", &ProxyScanRoute{Enabled: true, NodeIDs: []string{}}, false},
		{"missing node ids", &ProxyScanRoute{}, false},
		{"unknown node", &ProxyScanRoute{NodeIDs: []string{"unknown"}}, false},
		{"duplicate node", &ProxyScanRoute{NodeIDs: []string{first.ID, first.ID}}, false},
		{"enabled with disabled member", &ProxyScanRoute{Enabled: true, NodeIDs: []string{first.ID, second.ID}}, false},
		{"selected phases", &ProxyScanRoute{Enabled: true, NodeIDs: []string{first.ID}, Phases: []string{"fingerprint", "poc"}}, true},
		{"unknown phase from a newer version", &ProxyScanRoute{Enabled: true, NodeIDs: []string{first.ID}, Phases: []string{"future"}}, true},
		{"enabled without phases", &ProxyScanRoute{Enabled: true, NodeIDs: []string{first.ID}, Phases: []string{}}, false},
		{"disabled without phases", &ProxyScanRoute{NodeIDs: []string{first.ID}, Phases: []string{}}, false},
		{"duplicate phase", &ProxyScanRoute{NodeIDs: []string{first.ID}, Phases: []string{"poc", "poc"}}, false},
		{"blank phase", &ProxyScanRoute{NodeIDs: []string{first.ID}, Phases: []string{""}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.valid, ProxyConfig{Nodes: []ProxyNode{first, second}, ScanRoute: tc.route}.valid())
		})
	}
}

// 未保存阶段的文档等同于全部阶段经代理；显式列表只让列出的阶段经代理。
func TestProxyScanRoutePhases(t *testing.T) {
	var missing *ProxyScanRoute
	require.Equal(t, ProxyScanPhases, missing.ProxiedPhases())
	require.False(t, missing.Proxies("poc"))
	legacy := &ProxyScanRoute{Enabled: true}
	require.Equal(t, ProxyScanPhases, legacy.ProxiedPhases())
	require.True(t, legacy.Proxies("poc", "portscan"))
	require.False(t, legacy.Proxies())
	selected := &ProxyScanRoute{Enabled: true, Phases: []string{"poc"}}
	require.Equal(t, []string{"poc"}, selected.ProxiedPhases())
	require.True(t, selected.Proxies("portscan", "poc"))
	require.False(t, selected.Proxies("portscan", "fingerprint"))

	raw, err := bson.Marshal(legacy)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "phases")
	var loaded ProxyScanRoute
	require.NoError(t, bson.Unmarshal(raw, &loaded))
	require.Nil(t, loaded.Phases, "a document written without phases keeps meaning every phase")
	raw, err = bson.Marshal(selected)
	require.NoError(t, err)
	require.NoError(t, bson.Unmarshal(raw, &loaded))
	require.Equal(t, []string{"poc"}, loaded.Phases)

	legacy.ProxiedPhases()[0] = "changed"
	require.Equal(t, "domainscan", ProxyScanPhases[0], "the catalogue is returned as a copy")
}

func TestProxyConfigAllowsLargePool(t *testing.T) {
	// 节点数量没有上限，只要求列表存在且每个节点有效、ID 与名称不重复。
	nodes := make([]ProxyNode, 0, 200)
	for i := range 200 {
		nodes = append(nodes, ProxyNode{ID: fmt.Sprintf("%024x", i), Name: fmt.Sprintf("Node %d", i), Enabled: true, Protocol: "http", Host: "proxy.example", Port: 8080})
	}
	require.True(t, ProxyConfig{Nodes: nodes}.valid())
	require.False(t, ProxyConfig{}.valid())
}

func TestProxyPasswordStorage(t *testing.T) {
	const secret = "fixture@private/#"
	node := ProxyNode{ID: "0123456789abcdef01234567", Protocol: "http", Host: "proxy.example", Port: 8080, Username: "user"}
	t.Setenv("CSCAN_PROXY_KEY", "")
	passwords := NewProxyPasswords("shared-redis-fixture")
	require.NoError(t, passwords.SetPassword(&node, secret))
	// 逗号在 URL 里不会被转义，而 nuclei 的 -proxy 按逗号分隔列表，含逗号的密码会被拆成两个代理。
	require.ErrorIs(t, passwords.SetPassword(&node, "with,comma"), ErrProxyInvalid)
	stored, err := bson.Marshal(node)
	require.NoError(t, err)
	require.NotContains(t, string(stored), secret)
	var got ProxyNode
	require.NoError(t, bson.Unmarshal(stored, &got))
	require.Equal(t, node, got)
	body, err := json.Marshal(got)
	require.NoError(t, err)
	require.NotContains(t, string(body), "assword")
	require.NotContains(t, string(body), secret)
	password, err := passwords.Password(got)
	require.NoError(t, err)
	require.Equal(t, secret, password)
	got.Host = "other.example"
	_, err = passwords.Password(got)
	require.Error(t, err)
	t.Setenv("CSCAN_PROXY_KEY", strings.Repeat("cd", 32))
	password, err = NewProxyPasswords("shared-redis-fixture").Password(node)
	require.NoError(t, err)
	require.Equal(t, secret, password)
	passwords = NewProxyPasswords("different-redis-fixture")
	_, err = passwords.Password(node)
	require.Error(t, err)
}

func TestProxyLegacyNodePassword(t *testing.T) {
	key := strings.Repeat("ac", 32)
	decoded, err := hex.DecodeString(key)
	require.NoError(t, err)
	block, err := aes.NewCipher(decoded)
	require.NoError(t, err)
	legacy, err := cipher.NewGCMWithRandomNonce(block)
	require.NoError(t, err)
	node := ProxyNode{ID: "0123456789abcdef01234567", Name: "Office", Protocol: "http", Host: "proxy.example", Port: 8080, Username: "user"}
	// 升级前的文档只有 password，认证数据的顺序与旧版一致。
	aad := []byte("0123456789abcdef01234567\x00http\x00proxy.example\x008080\x00user")
	node.Ciphertext = legacy.Seal(nil, nil, []byte("old-fixture"), aad)
	t.Setenv("CSCAN_PROXY_KEY", key)
	passwords := NewProxyPasswords("shared-redis-fixture")
	original, err := passwords.Password(node)
	require.NoError(t, err)
	require.Equal(t, "old-fixture", original)
	for _, key := range []string{"", "invalid", strings.Repeat("ab", 32)} {
		t.Setenv("CSCAN_PROXY_KEY", key)
		reader := NewProxyPasswords("shared-redis-fixture")
		_, err := reader.Password(node)
		require.ErrorIs(t, err, errProxyPassword)
		kept, result, err := reader.ImportProxyLines([]ProxyNode{node}, "user:changed@proxy.example:8080")
		require.NoError(t, err)
		require.Equal(t, []ProxyLineIssue{{Line: 1, Reason: "keyMismatch"}}, result.InvalidLines)
		require.Equal(t, node, kept[0])
	}
	t.Setenv("CSCAN_PROXY_KEY", "")
	require.NoError(t, NewProxyPasswords("shared-redis-fixture").SetPassword(&node, "replacement"))
	require.Equal(t, proxyPasswordShared, node.PasswordVersion)
	got, err := NewProxyPasswords("shared-redis-fixture").Password(node)
	require.NoError(t, err)
	require.Equal(t, "replacement", got)
	node.PasswordVersion = 99
	_, err = passwords.Password(node)
	require.ErrorIs(t, err, errProxyPassword)
}

func TestProxyLocalPasswords(t *testing.T) {
	t.Setenv("CSCAN_PROXY_KEY", "invalid")
	dir := t.TempDir()
	for _, name := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(name, dir)
	}
	root, err := os.UserConfigDir()
	require.NoError(t, err)
	rel, err := filepath.Rel(dir, root)
	require.NoError(t, err)
	require.True(t, filepath.IsLocal(rel))
	path := filepath.Join(root, "cscan", "proxy-node.key")
	node := ProxyNode{ID: "0123456789abcdef01234567", Protocol: "http", Host: "proxy.example", Port: 8080, Username: "user"}
	require.NoError(t, NewProxyPasswords("").SetPassword(&node, "initial"))
	key, err := localProxyKey(false)
	require.NoError(t, err)
	require.Len(t, key, 32)
	require.NoError(t, os.Remove(path))
	_, err = NewProxyPasswords("").Password(node)
	require.ErrorIs(t, err, errProxyPassword)
	require.NoFileExists(t, path, "读取丢失的本地密钥不能生成替代密钥")

	const count = 12
	nodes := make([]ProxyNode, count)
	errs := make([]error, count)
	var group sync.WaitGroup
	for i := range nodes {
		group.Go(func() {
			nodes[i] = node
			errs[i] = NewProxyPasswords("").SetPassword(&nodes[i], "fixture-private")
		})
	}
	group.Wait()
	for i, n := range nodes {
		require.NoError(t, errs[i])
		require.Equal(t, proxyPasswordLocal, n.PasswordVersion)
		got, err := NewProxyPasswords("").Password(n)
		require.NoError(t, err)
		require.Equal(t, "fixture-private", got)
	}
	require.NotEqual(t, nodes[0].Ciphertext, nodes[1].Ciphertext)
	require.NoError(t, os.WriteFile(path, []byte("damaged"), 0600))
	failed, _, err := NewProxyPasswords("").ImportProxyLines(nil, "plain.example:80\nuser:fixture-private@node.test:8080")
	require.ErrorIs(t, err, errProxyPassword)
	require.Nil(t, failed)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "damaged", string(raw))
}
