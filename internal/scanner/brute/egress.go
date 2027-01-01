package brute

import (
	"context"
	"net"
	"time"

	"cscan/internal/egress"
)

// egressDialer 经任务出口路由建立连接；未设置出口时直连。
// 单一实现同时满足 go-redis、mysql、mongo-driver、go-mssqldb、go-ora 与 lib/pq 的拨号接口。
// 这些驱动建连时并不保证透传调用方的 ctx（连接池、监控协程、database/sql 打开器都会换成无值的 ctx），
// 路由必须在客户端构造处捕获，不能依赖调用时 ctx 里的值。
type egressDialer struct {
	timeout time.Duration
	route   *egress.Route
}

func (d egressDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if d.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.timeout)
		defer cancel()
	}
	route := d.route
	if route == nil {
		route = egress.FromContext(ctx)
	}
	return route.DialContext(ctx, network, addr)
}

// Dial 与 DialTimeout 满足 lib/pq.Dialer；pq 检测到 DialerContext 后优先使用 DialContext。
func (d egressDialer) Dial(network, address string) (net.Conn, error) {
	ctx := context.Background()
	var cancel context.CancelFunc
	if d.timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, d.timeout)
		defer cancel()
	}
	return d.DialContext(ctx, network, address)
}

func (d egressDialer) DialTimeout(network, address string, timeout time.Duration) (net.Conn, error) {
	captured := d
	captured.timeout = timeout
	return captured.Dial(network, address)
}
