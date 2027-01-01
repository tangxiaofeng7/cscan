package scanner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"cscan/internal/egress"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/zeromicro/go-zero/core/logx"
)

// chromedpSemaphore 限制并发 Tab 数，避免内存耗尽
var chromedpSemaphore = make(chan struct{}, 3)

// maxIdleBrowsers 空闲出口浏览器的保留上限；正在使用的浏览器不计入，也不会被回收。
const maxIdleBrowsers = 4

// maxScreenshotHeight caps the emulated viewport height for full-page screenshots.
const maxScreenshotHeight = 4000

// A page can report any size, and Chromium allocates the whole bitmap before it encodes
// the JPEG: 16384x16384 alone needs more than 3 GB. Both limits bound the captured image.
const (
	maxCaptureSide   = 16384
	maxCapturePixels = 1920 * maxCaptureSide
)

// proxyAuth 标签页应答代理认证质询时使用的凭据，只交给代理，绝不交给目标站点。
type proxyAuth struct {
	username, password string
}

// chromeBrowser 一个出口对应的浏览器进程；ctx 用于派生标签页。
type chromeBrowser struct {
	ctx         context.Context
	cancel      context.CancelFunc
	allocCancel context.CancelFunc
	ready       chan struct{} // 关闭后其余字段才可读
	err         error
	// users 的增加与回收判定都在 screenshotBrowsers 的锁内进行，空闲实例因此不会被正在取用它的任务回收。
	users atomic.Int32
	idle  atomic.Int64
}

// browserOptions builds the Chromium launch options for rendering untrusted pages.
// The renderer sandbox is on unless the worker runs as root, when chromedp adds
// --no-sandbox by itself. The official image is such a case: Docker's default seccomp
// profile blocks the namespaces the sandbox needs, so the image isolates the browser by
// dropping it to an unprivileged user without capabilities (see docker/Dockerfile.worker).
// CSCAN_CHROME_NO_SANDBOX=1 turns the sandbox off elsewhere.
func browserOptions(proxy string) []chromedp.ExecAllocatorOption {
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", true),
		chromedp.Flag("disable-gpu", false),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("ignore-certificate-errors", true),
		chromedp.Flag("disable-features", "VizDisplayCompositor"),
		chromedp.Flag("disable-background-timer-throttling", true),
		chromedp.Flag("disable-backgrounding-occluded-windows", true),
		chromedp.Flag("disable-renderer-backgrounding", true),
		chromedp.Flag("force-color-profile", "srgb"),
		chromedp.WindowSize(1920, 1080),
		chromedp.UserAgent("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"),
	)
	if os.Getenv("CSCAN_CHROME_NO_SANDBOX") == "1" {
		logx.Errorf("[Chromedp] Chromium sandbox disabled by CSCAN_CHROME_NO_SANDBOX=1: untrusted pages render without the renderer sandbox")
		opts = append(opts, chromedp.Flag("no-sandbox", true))
	}
	if chromePath := os.Getenv("CHROME_BIN"); chromePath != "" {
		opts = append(opts, chromedp.ExecPath(chromePath))
	}
	if proxy != "" {
		// Chromium 默认让 localhost、链路本地等地址绕过代理直连；出口生效时截图不得直连，故关闭该隐式规则。
		opts = append(opts, chromedp.ProxyServer(proxy), chromedp.Flag("proxy-bypass-list", "<-loopback>"))
	}
	return opts
}

// startBrowser 异步启动浏览器：启动耗时数秒，不能放在锁内，否则会阻塞其他任务的截图。
func startBrowser(proxy string) *chromeBrowser {
	b := &chromeBrowser{ready: make(chan struct{})}
	go func() {
		defer close(b.ready)
		allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), browserOptions(proxy)...)
		ctx, cancel := chromedp.NewContext(allocCtx)
		// 执行空操作以触发浏览器实际启动（chromedp 是惰性初始化）
		if err := chromedp.Do(ctx); err != nil {
			cancel()
			allocCancel()
			b.err = fmt.Errorf("chromedp browser init failed: %w", err)
			return
		}
		b.ctx, b.cancel, b.allocCancel = ctx, cancel, allocCancel
	}()
	return b
}

func (b *chromeBrowser) stop() {
	<-b.ready
	if b.cancel != nil {
		b.cancel()
		b.allocCancel()
	}
}

// screenshotBrowsers 按出口保存截图用的浏览器，键为代理地址，空串表示直连。
// 任务轮询会选到不同节点，并发任务不能互相挤掉对方的浏览器。
// 浏览器上下文基于 context.Background()：取消浏览器上下文会触发 chromedp 关闭已关闭通道的 panic，
// 任务只取消自己的标签页。
var screenshotBrowsers = struct {
	sync.Mutex
	pool map[string]*chromeBrowser
}{}

// proxyLaunch 返回启动浏览器所需的代理地址，以及标签页是否需要应答代理认证。
// Chromium 不支持带认证的 SOCKS 代理，这类出口无法截图。
func proxyLaunch(route *egress.Route) (server string, auth *proxyAuth, err error) {
	if route == nil {
		return "", nil, nil
	}
	// Chromium 的 socks5 同样由代理解析域名，与 socks5h 行为一致。
	scheme := route.URL.Scheme
	if scheme == "socks5h" {
		scheme = "socks5"
	}
	if user := route.URL.User; user != nil {
		if scheme == "socks5" {
			return "", nil, errors.New("Chromium 不支持带认证的 SOCKS 代理")
		}
		password, _ := user.Password()
		auth = &proxyAuth{username: user.Username(), password: password}
	}
	return scheme + "://" + route.URL.Host, auth, nil
}

// screenshotTarget 一次截图所用的浏览器，以及需要应答的代理认证；用完必须 release。
type screenshotTarget struct {
	key     string
	browser *chromeBrowser
	auth    *proxyAuth
}

// screenshotTargetFor 按任务的出口取用浏览器：未设置出口时用直连浏览器，否则用经该代理启动的浏览器。
func screenshotTargetFor(route *egress.Route) (*screenshotTarget, error) {
	key := ""
	var auth *proxyAuth
	if route != nil {
		server, a, err := proxyLaunch(route)
		if err != nil {
			return nil, err
		}
		key, auth = server, a
	}
	screenshotBrowsers.Lock()
	b := screenshotBrowsers.pool[key]
	if b == nil {
		b = startBrowser(key)
		if screenshotBrowsers.pool == nil {
			screenshotBrowsers.pool = map[string]*chromeBrowser{}
		}
		screenshotBrowsers.pool[key] = b
	}
	b.users.Add(1)
	screenshotBrowsers.Unlock()

	<-b.ready
	target := &screenshotTarget{key: key, browser: b, auth: auth}
	if b.err != nil {
		target.drop()
		b.users.Add(-1)
		return nil, b.err
	}
	return target, nil
}

// exited 报告浏览器进程是否已经退出（崩溃或被回收），退出的实例不能再派生标签页。
func (t *screenshotTarget) exited() bool {
	return t.browser.ctx.Err() != nil
}

// drop 把浏览器从出口上摘下，之后该出口的截图会重新启动浏览器；仍有标签页在用时留待 release 回收。
func (t *screenshotTarget) drop() {
	screenshotBrowsers.Lock()
	defer screenshotBrowsers.Unlock()
	if screenshotBrowsers.pool[t.key] == t.browser {
		delete(screenshotBrowsers.pool, t.key)
		if t.browser.users.Load() == 0 {
			t.browser.stop()
		}
	}
}

// release 归还浏览器；空闲的出口浏览器超过上限时，从最久未用的开始回收。
func (t *screenshotTarget) release() {
	b := t.browser
	if b.users.Add(-1) != 0 {
		return
	}
	b.idle.Store(time.Now().UnixNano())
	screenshotBrowsers.Lock()
	defer screenshotBrowsers.Unlock()
	if b.ctx.Err() != nil {
		b.stop()
		return
	}
	var idle []*chromeBrowser
	for key, b := range screenshotBrowsers.pool {
		if key != "" && b.users.Load() == 0 {
			idle = append(idle, b)
		}
	}
	if excess := len(idle) - maxIdleBrowsers; excess > 0 {
		sort.Slice(idle, func(i, j int) bool { return idle[i].idle.Load() < idle[j].idle.Load() })
		for _, b := range idle[:excess] {
			for key, other := range screenshotBrowsers.pool {
				if other == b {
					delete(screenshotBrowsers.pool, key)
					b.stop()
					break
				}
			}
		}
	}
}

// answerProxyAuth 让标签页应答代理的认证质询。目标站点的质询一律取消，代理凭据不会交给目标。
// 启用后所有请求都会被暂停，必须逐个放行；回调是同步调用的，命令必须交给独立协程。
func answerProxyAuth(auth *proxyAuth) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		if err := chromedp.Listen(ctx, func(ev any) {
			switch e := ev.(type) {
			case *fetch.EventRequestPaused:
				go func() {
					_, _ = cdp.Call(ctx, tab, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: e.RequestID})
				}()
			case *fetch.EventAuthRequired:
				response := &fetch.AuthChallengeResponse{Response: fetch.AuthChallengeResponseResponseCancelAuth}
				if e.AuthChallenge != nil && e.AuthChallenge.Source == fetch.AuthChallengeSourceProxy {
					response.Response = fetch.AuthChallengeResponseResponseProvideCredentials
					response.Username, response.Password = auth.username, auth.password
				}
				go func() {
					_, _ = cdp.Call(ctx, tab, fetch.ContinueWithAuth, fetch.ContinueWithAuthParams{RequestID: e.RequestID, AuthChallengeResponse: response})
				}()
			}
		}); err != nil {
			return err
		}
		_, err := cdp.Call(ctx, tab, fetch.Enable, fetch.EnableParams{HandleAuthRequests: new(true)})
		return err
	})
}

// captureFullPage takes a full-page JPEG, cut at maxCaptureSide and maxCapturePixels.
func captureFullPage(ctx context.Context, tab *chromedp.Target) ([]byte, error) {
	metrics, err := cdp.Call(ctx, tab, page.GetLayoutMetrics, cdp.Empty{})
	if err != nil {
		return nil, err
	}
	size := metrics.CSSContentSize
	if size == nil {
		return nil, errors.New("browser did not report the page size")
	}
	width := min(size.Width, maxCaptureSide)
	height := min(size.Height, maxCaptureSide, maxCapturePixels/width)
	image, err := cdp.Call(ctx, tab, page.CaptureScreenshot, page.CaptureScreenshotParams{
		Format:                page.CaptureScreenshotFormatJpeg,
		Quality:               new(int64(90)),
		FromSurface:           new(true),
		CaptureBeyondViewport: new(true),
		Clip:                  &page.Viewport{Width: width, Height: height, Scale: 1},
	})
	return image.Data, err
}

// CleanupChromedp 清理截图用的浏览器进程与分配器，在 Worker 停止时调用，确保 Chrome 进程不残留。
func CleanupChromedp() {
	screenshotBrowsers.Lock()
	defer screenshotBrowsers.Unlock()
	for key, b := range screenshotBrowsers.pool {
		delete(screenshotBrowsers.pool, key)
		b.stop()
	}
	logx.Info("[Chromedp] browsers and allocators cleaned up")
}
