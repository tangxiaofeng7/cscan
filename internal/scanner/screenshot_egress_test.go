package scanner

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/jpeg"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"cscan/internal/egress"
	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

func proxyRoute(scheme, addr, user, pass string) *egress.Route {
	host, service, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(service)
	return egress.NewRoute(egress.Candidate{NodeID: "node", Name: "Office", Protocol: scheme, Host: host, Port: port, Username: user, Password: pass})
}

func TestProxyLaunch(t *testing.T) {
	server, auth, err := proxyLaunch(nil)
	require.NoError(t, err)
	require.Empty(t, server)
	require.Nil(t, auth)

	// socks5h 与 socks5 对 Chromium 行为相同，都由代理解析域名。
	for scheme, want := range map[string]string{"http": "http://", "https": "https://", "socks5": "socks5://", "socks5h": "socks5://"} {
		server, auth, err = proxyLaunch(proxyRoute(scheme, "proxy.example:8080", "", ""))
		require.NoError(t, err, scheme)
		require.Equal(t, want+"proxy.example:8080", server, scheme)
		require.Nil(t, auth)
	}

	server, auth, err = proxyLaunch(proxyRoute("http", "proxy.example:8080", "team", "private-fixture"))
	require.NoError(t, err)
	require.Equal(t, "http://proxy.example:8080", server, "credentials never reach the browser command line")
	require.Equal(t, &proxyAuth{username: "team", password: "private-fixture"}, auth)

	for _, scheme := range []string{"socks5", "socks5h"} {
		_, _, err = proxyLaunch(proxyRoute(scheme, "proxy.example:1080", "team", "private-fixture"))
		require.Error(t, err, scheme, "Chromium cannot authenticate to SOCKS proxies")
	}
}

// chromeInstalled 报告本机是否有可供 chromedp 启动的浏览器；没有时跳过真实截图用例。
func chromeInstalled() bool {
	var candidates []string
	switch runtime.GOOS {
	case "windows":
		candidates = []string{`C:\Program Files\Google\Chrome\Application\chrome.exe`, `C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`}
	case "darwin":
		candidates = []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium"}
	default:
		candidates = []string{"/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser"}
	}
	for _, path := range append([]string{os.Getenv("CHROME_BIN")}, candidates...) {
		if path != "" {
			if _, err := os.Stat(path); err == nil {
				return true
			}
		}
	}
	return false
}

// 页面可以声称任意尺寸，截图必须在编码前裁剪，否则一个页面就能耗尽节点内存。
func TestScreenshotSizeIsBounded(t *testing.T) {
	if !chromeInstalled() {
		t.Skip("no local browser for chromedp")
	}
	t.Cleanup(CleanupChromedp)
	styles := map[string]string{"/tall": "height:40000px", "/wide": "width:4096px;height:40000px"}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "<html><body style='margin:0'><div style='%s'></div></body></html>", styles[r.URL.Path])
	}))
	t.Cleanup(origin.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	log := func(level, format string, args ...interface{}) { t.Logf(level+" "+format, args...) }
	for path, want := range map[string]image.Point{
		"/tall": {X: 1920, Y: maxCaptureSide},
		"/wide": {X: 4096, Y: maxCapturePixels / 4096},
	} {
		data, err := base64.StdEncoding.DecodeString(NewFingerprintScanner().takeScreenshot(ctx, origin.URL+path, log))
		require.NoError(t, err)
		shot, err := jpeg.DecodeConfig(bytes.NewReader(data))
		require.NoError(t, err, path)
		require.Equal(t, want, image.Pt(shot.Width, shot.Height), path)
	}
}

func TestScreenshotFollowsEgress(t *testing.T) {
	if !chromeInstalled() {
		t.Skip("no local browser for chromedp")
	}
	t.Cleanup(CleanupChromedp)
	var hits atomic.Int32
	// 目标使用 HTTPS：浏览器必须经 CONNECT 隧道访问，代理的认证因此真正参与请求。
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("<html><body><h1>cscan</h1></body></html>"))
	}))
	t.Cleanup(origin.Close)
	s := NewFingerprintScanner()
	log := func(string, string, ...interface{}) {}
	budget := func() context.Context {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		t.Cleanup(cancel)
		return ctx
	}

	t.Run("authenticated http proxy", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "team", "private-fixture")
		ctx := egress.WithRoute(budget(), proxyRoute("http", proxy.Address(), "team", "private-fixture"))
		before := hits.Load()
		require.NotEmpty(t, s.takeScreenshot(ctx, origin.URL, log))
		require.Greater(t, hits.Load(), before, "the page must be fetched through the proxy with the node credentials")
	})
	t.Run("socks proxy with credentials cannot screenshot", func(t *testing.T) {
		proxy := egresstest.NewSocks(t, "team", "private-fixture")
		ctx := egress.WithRoute(budget(), proxyRoute("socks5", proxy.Address(), "team", "private-fixture"))
		before := hits.Load()
		require.Empty(t, s.takeScreenshot(ctx, origin.URL, log))
		require.Equal(t, before, hits.Load(), "never falls back to a direct connection")
		require.Empty(t, proxy.Requests())
	})
	t.Run("a second proxy gets its own browser", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		ctx := egress.WithRoute(budget(), proxyRoute("http", proxy.Address(), "", ""))
		before := hits.Load()
		require.NotEmpty(t, s.takeScreenshot(ctx, origin.URL, log))
		require.True(t, requested(proxy, "CONNECT", origin.Listener.Addr().String()))
		require.Greater(t, hits.Load(), before)
	})
	t.Run("direct stays available", func(t *testing.T) {
		before := hits.Load()
		require.NotEmpty(t, s.takeScreenshot(budget(), origin.URL, log))
		require.Greater(t, hits.Load(), before)
	})
	t.Run("each exit keeps its own browser and idle exits are bounded", func(t *testing.T) {
		// 任务轮询会选到不同节点：正在使用的浏览器不能被其他出口挤掉。
		held, err := screenshotTargetFor(proxyRoute("http", "127.0.0.1:1", "", ""))
		require.NoError(t, err)
		for port := 2; port <= maxIdleBrowsers+3; port++ {
			target, err := screenshotTargetFor(proxyRoute("http", "127.0.0.1:"+strconv.Itoa(port), "", ""))
			require.NoError(t, err)
			target.release()
		}
		screenshotBrowsers.Lock()
		require.Same(t, held.browser, screenshotBrowsers.pool["http://127.0.0.1:1"], "a browser in use is never evicted")
		// 直连浏览器常驻，加上占用的那个，空闲出口至多保留 maxIdleBrowsers 个。
		require.Len(t, screenshotBrowsers.pool, maxIdleBrowsers+2)
		screenshotBrowsers.Unlock()

		held.release()
		screenshotBrowsers.Lock()
		require.Len(t, screenshotBrowsers.pool, maxIdleBrowsers+1, "the least recently used idle exit is evicted")
		require.Same(t, held.browser, screenshotBrowsers.pool["http://127.0.0.1:1"], "the exit released last is kept")
		screenshotBrowsers.Unlock()

		reused, err := screenshotTargetFor(proxyRoute("http", "127.0.0.1:1", "", ""))
		require.NoError(t, err)
		require.Same(t, held.browser, reused.browser, "an idle browser is reused")
		reused.release()
	})
	t.Run("a browser that exited is dropped so the next screenshot restarts it", func(t *testing.T) {
		target, err := screenshotTargetFor(proxyRoute("http", "127.0.0.1:1", "", ""))
		require.NoError(t, err)
		target.browser.cancel()
		target.release()
		target.drop()
		screenshotBrowsers.Lock()
		require.NotContains(t, screenshotBrowsers.pool, "http://127.0.0.1:1")
		screenshotBrowsers.Unlock()
	})
}
