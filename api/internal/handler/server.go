package handler

import (
	"net/http"
	"time"

	"github.com/felixge/httpsnoop"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/router"
)

// NewHTTPServer 在路由匹配后、框架中间件之前限定访问日志可见的内容。
// go-zero 的默认日志会在 5xx 时转储请求，Verbose 还会记录响应正文。
func NewHTTPServer(conf rest.RestConf) (*rest.Server, error) {
	access := &accessRouter{Router: router.NewRouter(), enabled: conf.Middlewares.Log}
	conf.Middlewares.Log = false
	return rest.NewServer(conf,
		rest.WithRouter(access),
		rest.WithNotFoundHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"code":404,"msg":"接口不存在","data":null}`))
		})),
		// Clients supply Authorization explicitly. With no origin arguments
		// go-zero allows bearer requests without enabling ambient credentials.
		rest.WithCors(),
	)
}

type accessRouter struct {
	httpx.Router
	enabled bool
}

func (a *accessRouter) Handle(method, path string, next http.Handler) error {
	return a.Router.Handle(method, path, a.wrap(path, next))
}

func (a *accessRouter) SetNotFoundHandler(next http.Handler) {
	a.Router.SetNotFoundHandler(a.wrap("/[not-found]", next))
}

func (a *accessRouter) SetNotAllowedHandler(next http.Handler) {
	a.Router.SetNotAllowedHandler(a.wrap("/[method-not-allowed]", next))
}

func (a *accessRouter) wrap(pattern string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Apply the same defaults on authentication failures and successful
		// responses. Public assets can still opt into their own cache policy.
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		// 框架追踪、熔断和异常日志也读取 RequestURI。仅向其提供路由模板，
		// 业务仍通过 URL、路径变量、请求头及正文读取实际参数。
		req := r.WithContext(r.Context())
		req.RequestURI = pattern
		if !a.enabled {
			next.ServeHTTP(w, req)
			return
		}
		// 保留原 ResponseWriter 支持的 Flusher、Hijacker 等接口，不缓存请求或响应。
		metrics := httpsnoop.CaptureMetrics(next, w, req)
		logger := logx.WithContext(r.Context()).WithDuration(metrics.Duration)
		const format = "[HTTP] %d - %s %s - %s - %d bytes"
		switch {
		case metrics.Code >= http.StatusInternalServerError:
			logger.Errorf(format, metrics.Code, r.Method, pattern, r.RemoteAddr, metrics.Written)
		case metrics.Duration > 500*time.Millisecond && r.Header.Get("Accept") != "text/event-stream":
			logger.Slowf(format, metrics.Code, r.Method, pattern, r.RemoteAddr, metrics.Written)
		default:
			logger.Infof(format, metrics.Code, r.Method, pattern, r.RemoteAddr, metrics.Written)
		}
	})
}
