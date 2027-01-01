package egress

import (
	"bufio"
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

func dial(route *Route, addr string) (net.Conn, error) {
	return route.DialContext(context.Background(), "tcp", addr)
}

func roundTrip(t *testing.T, conn net.Conn) {
	t.Helper()
	defer conn.Close()
	_, err := conn.Write([]byte("ping"))
	require.NoError(t, err)
	buffer := make([]byte, 4)
	_, err = io.ReadFull(conn, buffer)
	require.NoError(t, err)
	require.Equal(t, "ping", string(buffer))
}

func mustDial(t *testing.T, route *Route, addr string) net.Conn {
	t.Helper()
	conn, err := dial(route, addr)
	require.NoError(t, err)
	return conn
}

func dialError(t *testing.T, route *Route, addr string) error {
	t.Helper()
	conn, err := dial(route, addr)
	if conn != nil {
		conn.Close()
	}
	require.Error(t, err)
	return err
}

func TestRouteCheck(t *testing.T) {
	t.Run("http proxy", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "office", "private-fixture")
		addr := hostPort(proxy.URL)
		require.NoError(t, testRoute("http", addr, "office", "private-fixture").Check(context.Background()))
		for _, node := range [][2]string{{"office", "wrong-fixture"}, {"", ""}} {
			var failure *Error
			require.ErrorAs(t, testRoute("http", addr, node[0], node[1]).Check(context.Background()), &failure)
			require.Equal(t, AuthRejected, failure.Kind)
		}
		// 握手只向代理本身发请求，不访问任何目标。
		require.Equal(t, []egresstest.Request{
			egresstest.Seen("GET", addr+"/", egresstest.Basic("office", "private-fixture")),
			egresstest.Seen("GET", addr+"/", egresstest.Basic("office", "wrong-fixture")),
			egresstest.Seen("GET", addr+"/", ""),
		}, proxy.Requests())
	})
	t.Run("https proxy", func(t *testing.T) {
		proxy := egresstest.NewHTTPS(t, "office", "private-fixture")
		route := testRoute("https", hostPort(proxy.URL), "office", "private-fixture")
		// 证书不在信任链内时握手即失败，凭据不会发给身份不明的代理。
		var failure *Error
		require.ErrorAs(t, route.Check(context.Background()), &failure)
		require.Equal(t, Unreachable, failure.Kind)
		require.Empty(t, proxy.Requests())

		roots := x509.NewCertPool()
		roots.AddCert(proxy.Certificate())
		proxyRoots = func() *x509.CertPool { return roots }
		t.Cleanup(func() { proxyRoots = nil })
		require.NoError(t, route.Check(context.Background()))
		roundTrip(t, mustDial(t, route, egresstest.NewEcho(t)))
	})
	t.Run("socks5 proxy", func(t *testing.T) {
		proxy := egresstest.NewSocks(t, "office", "private-fixture")
		addr := hostPort(proxy.URL)
		require.NoError(t, testRoute("socks5", addr, "office", "private-fixture").Check(context.Background()))
		for _, node := range [][2]string{{"office", "wrong-fixture"}, {"", ""}} {
			var failure *Error
			require.ErrorAs(t, testRoute("socks5", addr, node[0], node[1]).Check(context.Background()), &failure)
			require.Equal(t, AuthRejected, failure.Kind)
		}
		require.Empty(t, proxy.Requests())
	})
	t.Run("unreachable", func(t *testing.T) {
		for _, addr := range []string{egresstest.ClosedAddr(t), egresstest.NonProxy(t)} {
			var failure *Error
			require.ErrorAs(t, testRoute("socks5", addr, "", "").Check(context.Background()), &failure)
			require.Equal(t, Unreachable, failure.Kind)
		}
	})
	t.Run("unresponsive proxy", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		t.Cleanup(func() { ln.Close() })
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		var failure *Error
		require.ErrorAs(t, testRoute("http", ln.Addr().String(), "", "").Check(ctx), &failure)
		require.Equal(t, Unreachable, failure.Kind)
	})
}

func TestRouteDialStaysDirectWithoutRoute(t *testing.T) {
	var route *Route
	roundTrip(t, mustDial(t, route, egresstest.NewEcho(t)))
	_, err := dial(route, "host-without-port")
	require.Error(t, err)
}

func TestDialTimeout(t *testing.T) {
	echo := egresstest.NewEcho(t)
	conn, err := DialTimeout(context.Background(), "tcp", echo, 2*time.Second)
	require.NoError(t, err)
	roundTrip(t, conn)

	proxy := egresstest.NewHTTP(t, "", "")
	ctx := WithRoute(context.Background(), testRoute("http", hostPort(proxy.URL), "", ""))
	conn, err = DialTimeout(ctx, "tcp", echo, 2*time.Second)
	require.NoError(t, err)
	roundTrip(t, conn)
	require.Equal(t, []egresstest.Request{egresstest.Seen("CONNECT", echo, "")}, proxy.Requests())
	_, err = DialTimeout(ctx, "tcp", egresstest.ClosedAddr(t), 2*time.Second)
	require.Error(t, err)
}

func TestRouteDialThroughHTTPProxy(t *testing.T) {
	echo := egresstest.NewEcho(t)
	proxy := egresstest.NewHTTP(t, "office", "private-fixture")
	addr := hostPort(proxy.URL)
	route := testRoute("http", addr, "office", "private-fixture")
	roundTrip(t, mustDial(t, route, echo))
	require.Equal(t, []egresstest.Request{egresstest.Seen("CONNECT", echo, egresstest.Basic("office", "private-fixture"))}, proxy.Requests())

	var failure *Error
	require.ErrorAs(t, dialError(t, testRoute("http", addr, "office", "wrong-fixture"), echo), &failure)
	require.Equal(t, AuthRejected, failure.Kind)
	proxy.DenyConnect()
	require.ErrorAs(t, dialError(t, route, echo), &failure)
	require.Equal(t, Denied, failure.Kind)
}

func TestRouteDialThroughSocksProxy(t *testing.T) {
	echo := egresstest.NewEcho(t)
	_, port, _ := net.SplitHostPort(echo)
	proxy := egresstest.NewSocks(t, "office", "private-fixture")
	route := testRoute("socks5h", hostPort(proxy.URL), "office", "private-fixture")
	roundTrip(t, mustDial(t, route, echo))
	// 域名交给代理解析，不在本地解析。
	roundTrip(t, mustDial(t, route, net.JoinHostPort("localhost", port)))
	require.Equal(t, []egresstest.Request{
		egresstest.Seen("SOCKS", echo, "office:private-fixture"),
		egresstest.Seen("SOCKS", net.JoinHostPort("localhost", port), "office:private-fixture"),
	}, proxy.Requests())

	// 目标拒绝连接时代理工作正常，不属于出口故障。
	var failure *Error
	require.False(t, errors.As(dialError(t, route, egresstest.ClosedAddr(t)), &failure))
}

func TestRouteDialContextCancellation(t *testing.T) {
	proxy := egresstest.NewHTTP(t, "", "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := testRoute("http", hostPort(proxy.URL), "", "").DialContext(ctx, "tcp", egresstest.NewEcho(t))
	var failure *Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, Unreachable, failure.Kind)
}

func TestRouteDialKeepsBytesBufferedDuringConnect(t *testing.T) {
	// 问候语可能随 CONNECT 应答一起到达并被预读，不能丢。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				conn.Write([]byte("hello\n"))
				io.Copy(conn, conn)
			}()
		}
	}()
	proxy := egresstest.NewHTTP(t, "", "")
	conn := mustDial(t, testRoute("http", hostPort(proxy.URL), "", ""), ln.Addr().String())
	defer conn.Close()
	line, err := bufio.NewReader(conn).ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "hello\n", line)
	roundTrip(t, conn)
}

func TestRouteDialClassifiesSocksReplies(t *testing.T) {
	echo := egresstest.NewEcho(t)
	proxy := egresstest.NewSocks(t, "", "")
	route := testRoute("socks5", hostPort(proxy.URL), "", "")
	// 代理层面的拒绝与目标层面的失败要区分开。
	for code, denied := range map[byte]bool{1: true, 2: true, 7: true, 8: true, 3: false, 4: false, 5: false, 6: false} {
		proxy.ReplyWith(code)
		err := dialError(t, route, echo)
		var failure *Error
		require.Equal(t, denied, errors.As(err, &failure), code)
		if denied {
			require.Equal(t, Denied, failure.Kind, code)
		}
	}
	_, err := dial(route, "host:not-a-port")
	require.Error(t, err)

	// 握手阶段就失败是代理的问题，不能当作目标端口关闭。
	var failure *Error
	require.ErrorAs(t, dialError(t, testRoute("socks5", egresstest.NonProxy(t), "", ""), echo), &failure)
	require.Equal(t, Unreachable, failure.Kind)
}

const established = "HTTP/1.1 200 Connection established\r\n\r\n"

// answer 返回以 raw 应答连接请求的接管函数，raw 为空时不应答直接断开。
func answer(raw string) func(net.Conn) {
	return func(conn net.Conn) { _, _ = io.WriteString(conn, raw) }
}

// 代理不作答复就断开时，要分清是它表示目标不可达，还是它自己已不可用。
func TestRouteDialBlamesDeadProxy(t *testing.T) {
	sloppy := egresstest.NewHTTP(t, "", "")
	sloppy.Intercept(func(string) func(net.Conn) { return answer("") })
	var failure *Error
	require.False(t, errors.As(dialError(t, testRoute("http", sloppy.Address(), "", ""), "127.0.0.1:1"), &failure))

	// 端口仍在监听而后面的代理已停止，例如容器端口映射或负载均衡。
	dead, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { dead.Close() })
	go func() {
		for {
			conn, err := dead.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	for _, scheme := range []string{"http", "socks5"} {
		require.ErrorAs(t, dialError(t, testRoute(scheme, dead.Addr().String(), "", ""), "127.0.0.1:1"), &failure, scheme)
		require.Equal(t, Unreachable, failure.Kind, scheme)
	}
}

func TestRouteDialStopsWithTask(t *testing.T) {
	proxy := egresstest.NewSocks(t, "", "")
	proxy.Intercept(func(string) func(net.Conn) { return func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) } })
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	began := time.Now()
	_, err := testRoute("socks5", proxy.Address(), "", "").DialContext(ctx, "tcp", "127.0.0.1:1")
	require.Error(t, err)
	require.Less(t, time.Since(began), time.Second)
}

// 代理的应答与握手时限同时到达时，连接上已设了过期的读写时限，不能当作可用的隧道交出去。
func TestRouteDialNeverReturnsExpiredTunnel(t *testing.T) {
	for range 200 {
		ctx, cancel := context.WithCancel(context.Background())
		proxy := egresstest.NewHTTP(t, "", "")
		proxy.Intercept(func(string) func(net.Conn) {
			return func(conn net.Conn) { cancel(); answer(established)(conn) }
		})
		conn, err := testRoute("http", proxy.Address(), "", "").DialContext(ctx, "tcp", "127.0.0.1:1")
		if err == nil {
			conn.Close()
		}
		require.Error(t, err)
	}
}

// 端口探测、弱口令等裸 TCP 流量以隧道形式记录：代理应答过的都有状态，代理不可达时没有请求发出。
func TestRouteDialRecordsTunnels(t *testing.T) {
	echo, closed := egresstest.NewEcho(t), egresstest.ClosedAddr(t)
	t.Run("http", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "office", "private-fixture")
		route := testRoute("http", proxy.Address(), "office", "private-fixture")
		log := audited(route)
		roundTrip(t, mustDial(t, route, echo))
		dialError(t, route, closed)
		proxy.DenyConnect()
		dialError(t, route, echo)
		require.Equal(t, []string{"CONNECT 200", "CONNECT 502", "CONNECT 403"}, log.seen())

		wrong := testRoute("http", proxy.Address(), "office", "wrong-fixture")
		log = audited(wrong)
		dialError(t, wrong, echo)
		require.Equal(t, []string{"CONNECT 407"}, log.seen())
	})
	t.Run("socks5", func(t *testing.T) {
		proxy := egresstest.NewSocks(t, "", "")
		route := testRoute("socks5", proxy.Address(), "", "")
		log := audited(route)
		roundTrip(t, mustDial(t, route, echo))
		// SOCKS5 没有 HTTP 状态码，按含义换算：规则拒绝 403，超时 504，其余为无法连到目标 502。
		for _, code := range []byte{2, 5, 6} {
			proxy.ReplyWith(code)
			dialError(t, route, echo)
		}
		require.Equal(t, []string{"CONNECT 200", "CONNECT 403", "CONNECT 502", "CONNECT 504"}, log.seen())
	})
	t.Run("nothing was requested", func(t *testing.T) {
		unreachable := testRoute("http", closed, "", "")
		log := audited(unreachable)
		dialError(t, unreachable, echo)
		rejected := testRoute("socks5", egresstest.NewSocks(t, "office", "private-fixture").Address(), "", "")
		rejected.AuditHTTP = log.record
		dialError(t, rejected, echo)
		require.Empty(t, log.seen())
	})
	t.Run("bulk traffic stays out of the log", func(t *testing.T) {
		dohTarget(t)
		route := testRoute("http", egresstest.NewHTTP(t, "", "").Address(), "", "")
		t.Cleanup(route.Close)
		log := audited(route)
		ctx := WithRoute(context.Background(), route)
		_, err := LookupIP(ctx, "target.example")
		require.NoError(t, err)
		conn, err := DialTimeout(Unaudited(ctx), "tcp", echo, 2*time.Second)
		require.NoError(t, err)
		roundTrip(t, conn)
		require.Empty(t, log.seen())
	})
}

func TestProxyErrorMessages(t *testing.T) {
	cause := errors.New("connection refused")
	err := error(&Error{Kind: Denied, Err: cause})
	require.Equal(t, "代理拒绝转发：connection refused", err.Error())
	require.ErrorIs(t, err, cause)
	require.Equal(t, "代理认证被拒：HTTP 407", (&Error{Kind: AuthRejected, Err: errors.New("HTTP 407")}).Error())
	require.Equal(t, "代理不可达：timeout", (&Error{Kind: Unreachable, Err: errors.New("timeout")}).Error())
}
