// Package egress 让扫描流量经任务选定的出口代理发出；未设置出口时与直连完全一致。
package egress

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"sync"
)

type routeKey struct{}

// Route 任务选定的出口代理。URL 含凭据，写日志只能用 SafeString。
type Route struct {
	NodeID string
	Name   string
	URL    *url.URL
	// AuditHTTP 接收经出口发出的请求与隧道，由任务在首次使用出口前设置；不含 URL、凭据或请求内容。
	AuditHTTP func(HTTPAuditEvent) `json:"-"`

	mu      sync.Mutex
	clients map[*http.Client]*http.Client
	dns     *net.Resolver
	doh     *http.Transport
	probes  chan struct{}        // 端口连接的名额
	acks    map[string]*ackCheck // 各主机的对照
	lean    int                  // 如实应答与抢先应答的主机数之差
}

// WithRoute 把出口放入任务上下文；route 为 nil 时原样返回。
func WithRoute(ctx context.Context, route *Route) context.Context {
	if route == nil {
		return ctx
	}
	return context.WithValue(ctx, routeKey{}, route)
}

// FromContext 返回任务选定的出口，nil 表示直连。
func FromContext(ctx context.Context) *Route {
	route, _ := ctx.Value(routeKey{}).(*Route)
	return route
}

// Direct 返回不经出口的上下文，供未选择经代理的扫描阶段使用：以空出口覆盖外层出口，未设置出口时原样返回。
func Direct(ctx context.Context) context.Context {
	if FromContext(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, routeKey{}, (*Route)(nil))
}

// SafeString 返回不含凭据的出口地址。
func (r *Route) SafeString() string {
	if r == nil {
		return ""
	}
	u := *r.URL
	u.User = nil
	return u.String()
}

// Client 返回经出口发请求的客户端，同一基础客户端只克隆一次；未设置出口时原样返回。
func (r *Route) Client(base *http.Client) *http.Client {
	if r == nil {
		return base
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if client, ok := r.clients[base]; ok {
		return client
	}
	transport, ok := base.Transport.(*http.Transport)
	if !ok {
		// nil 或自定义 RoundTripper：借用默认连接池，同样经出口而不直连。
		transport = http.DefaultTransport.(*http.Transport)
	}
	proxied := transport.Clone()
	proxied.Proxy = http.ProxyURL(r.URL)
	client := *base
	client.Transport = proxied
	if r.AuditHTTP != nil {
		client.Transport = &auditTransport{Transport: proxied, record: r.AuditHTTP}
	}
	if r.clients == nil {
		r.clients = map[*http.Client]*http.Client{}
	}
	r.clients[base] = &client
	return &client
}

// Close 释放经该出口建立的空闲连接，任务结束时调用。
func (r *Route) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for base, client := range r.clients {
		client.CloseIdleConnections()
		delete(r.clients, base)
	}
	if r.doh != nil {
		r.doh.CloseIdleConnections()
	}
}
