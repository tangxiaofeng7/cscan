package scanner

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cscan/internal/egress"
	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

func toolAvailable(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// newToolOrigin 启动一个记录访问次数的本地站点；代理凭据若被带到目标即判失败。
func newToolOrigin(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			t.Error("proxy credentials leaked to the target")
		}
		hits.Add(1)
		_, _ = w.Write([]byte("<html><head><title>cscan</title></head><body>egress-marker</body></html>"))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// auditTraffic 开启出口的流量审计；返回的函数取走到目前为止的事件，以“方法 状态码”表示。
func auditTraffic(ctx context.Context) func() []string {
	var mu sync.Mutex
	var rows []string
	egress.FromContext(ctx).AuditHTTP = func(event egress.HTTPAuditEvent) {
		mu.Lock()
		defer mu.Unlock()
		rows = append(rows, fmt.Sprintf("%s %d", event.Method, event.Status))
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		taken := rows
		rows = nil
		return taken
	}
}

// TestToolsFollowEgress 用真实工具验证集中注入的代理参数确实生效，且经代理的流量都有审计记录；本机没有该工具时跳过。
func TestToolsFollowEgress(t *testing.T) {
	origin, hits := newToolOrigin(t)
	target := origin.Listener.Addr().String()
	proxy := egresstest.NewHTTP(t, "team", "private-fixture")
	// 只有携带节点凭据的请求才会被代理转发，所以命中目标即证明工具按注入的参数走了代理。
	ctx, cancel := context.WithTimeout(routeTo(proxy.Address(), "http", "team", "private-fixture"), 2*time.Minute)
	t.Cleanup(cancel)
	traffic := auditTraffic(ctx)

	t.Run("httpx", func(t *testing.T) {
		if !toolAvailable("httpx") {
			t.Skip("httpx not installed")
		}
		result, err := NewExecutorForTool("httpx").Execute(ctx, []string{"-u", origin.URL, "-json", "-silent", "-status-code"}, ExecuteOpts{})
		require.NoError(t, err, result.Stderr)
		var probe HttpxCLIResult
		require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(result.Stdout)), &probe))
		require.Equal(t, 200, probe.StatusCode)
		require.EqualValues(t, 1, hits.Load())
		// 代理收到的每个请求都恰有一条记录，启动前与代理自身的握手除外。
		var relayed []string
		for _, request := range proxy.Requests() {
			if request.Target != proxy.Address()+"/" {
				relayed = append(relayed, request.Method+" 200")
			}
		}
		require.Contains(t, relayed, "GET 200")
		require.Equal(t, relayed, traffic())
	})

	t.Run("nuclei", func(t *testing.T) {
		if !toolAvailable("nuclei") {
			t.Skip("nuclei not installed")
		}
		dir := t.TempDir()
		template := "id: egress-fixture\ninfo:\n  name: Egress fixture\n  author: cscan\n  severity: info\nhttp:\n" +
			"  - method: GET\n    path:\n      - \"{{BaseURL}}/\"\n    matchers:\n      - type: word\n        words:\n          - \"egress-marker\"\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, "fixture.yaml"), []byte(template), 0o600))
		before := hits.Load()
		result, err := NewExecutorForTool("nuclei").Execute(ctx, []string{"-target", origin.URL, "-t", dir, "-jsonl", "-silent", "-ni"}, ExecuteOpts{})
		require.NoError(t, err, result.Stderr)
		require.Contains(t, result.Stdout, "egress-fixture")
		require.Greater(t, hits.Load(), before)
		require.Contains(t, traffic(), "GET 200")
	})

	t.Run("ffuf", func(t *testing.T) {
		if !toolAvailable("ffuf") {
			t.Skip("ffuf not installed")
		}
		wordlist := filepath.Join(t.TempDir(), "words.txt")
		require.NoError(t, os.WriteFile(wordlist, []byte("admin\n"), 0o600))
		before := hits.Load()
		result, err := NewExecutorForTool("ffuf").Execute(ctx, []string{"-u", origin.URL + "/FUZZ", "-w", wordlist, "-mc", "200"}, ExecuteOpts{})
		require.NoError(t, err, result.Stderr)
		require.Contains(t, result.Stdout, "admin")
		require.Contains(t, result.Stdout, "Status: 200")
		require.Greater(t, hits.Load(), before)
		require.Contains(t, traffic(), "GET 200")
	})

	t.Run("naabu", func(t *testing.T) {
		if !toolAvailable("naabu") {
			t.Skip("naabu not installed")
		}
		// naabu 只支持 SOCKS5 代理，以用户名密码认证。
		socks := egresstest.NewSocks(t, "team", "private-fixture")
		_, port, _ := net.SplitHostPort(target)
		socksCtx, cancel := context.WithTimeout(routeTo(socks.Address(), "socks5", "team", "private-fixture"), 2*time.Minute)
		defer cancel()
		traffic := auditTraffic(socksCtx)
		result, err := NewExecutorForTool("naabu").Execute(socksCtx, []string{"-host", "127.0.0.1", "-p", port, "-s", "c", "-Pn", "-json", "-silent"}, ExecuteOpts{})
		require.NoError(t, err, result.Stderr)
		require.Contains(t, result.Stdout, port)
		require.True(t, requested(socks, "SOCKS", target))
		// 端口探测不承载 HTTP，只能看到隧道是否建立。
		require.Contains(t, traffic(), "CONNECT 200")
	})

	t.Run("subfinder", func(t *testing.T) {
		if !toolAvailable("subfinder") {
			t.Skip("subfinder not installed")
		}
		// 被动枚举源的请求经 socks5h 出站发出； socks5h 原样交给 subfinder，由标准库识别。
		socks := egresstest.NewSocks(t, "team", "private-fixture")
		subCtx, cancel := context.WithTimeout(routeTo(socks.Address(), "socks5h", "team", "private-fixture"), time.Minute)
		defer cancel()
		traffic := auditTraffic(subCtx)
		result, err := NewExecutorForTool("subfinder").Execute(subCtx, []string{"-d", "example.com", "-sources", "crtsh", "-silent", "-max-time", "20"}, ExecuteOpts{})
		require.True(t, requested(socks, "SOCKS", "crt.sh:443"), "err=%v stderr=%q", err, result.Stderr)
		// 本机网络未必能到达 crt.sh，但无论隧道是否建立都要有记录。
		require.Contains(t, strings.Join(traffic(), "\n"), "CONNECT ")
	})
}
