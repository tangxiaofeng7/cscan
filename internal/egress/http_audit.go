package egress

import (
	"context"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"time"
)

// HTTPAuditEvent 一次经代理发出的 HTTP 往返，或一条内容不可见的代理隧道（方法为 CONNECT，状态码只说明隧道是否建立）。
// 只保留元数据。状态码为 0 表示已写出但未收到响应头。
type HTTPAuditEvent struct {
	At         time.Time
	Method     string
	Status     int
	DurationMS int64
}

// unsent 表示请求没有发出，不产生审计事件。
const unsent = -1

type unauditedKey struct{}

// Unaudited 返回流量不记入审计的上下文，供量大而单条价值低的流量使用，以免挤占审计窗口。
func Unaudited(ctx context.Context) context.Context {
	return context.WithValue(ctx, unauditedKey{}, true)
}

func auditable(ctx context.Context) bool {
	return ctx.Value(unauditedKey{}) == nil
}

func auditEvent(method string, started time.Time, status int) HTTPAuditEvent {
	if status < http.StatusContinue || status > 999 {
		status = 0 // 目标可能返回不合法的状态码，等同没有收到应答
	}
	return HTTPAuditEvent{At: started.UTC(), Method: auditMethod(method), Status: status, DurationMS: time.Since(started).Milliseconds()}
}

// 嵌入原有的传输层以保留 CloseIdleConnections，不读取或替换请求体和响应体。
type auditTransport struct {
	*http.Transport
	record func(HTTPAuditEvent)
}

func (t *auditTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	started := time.Now()
	var sent atomic.Bool
	trace := &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
		if info.Err == nil {
			sent.Store(true)
		}
	}}
	resp, err := t.Transport.RoundTrip(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	// 连接失败、发送前取消等不产生请求记录。底层传输的内部重试按一次往返计。
	if auditable(req.Context()) && (resp != nil || sent.Load()) {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.record(auditEvent(req.Method, started, status))
	}
	return resp, err
}

func auditMethod(method string) string {
	switch method {
	case "":
		return http.MethodGet
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions, http.MethodTrace, http.MethodConnect:
		return method
	default:
		return "OTHER"
	}
}
