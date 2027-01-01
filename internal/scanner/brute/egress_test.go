package brute

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"golang.org/x/crypto/ssh"

	"cscan/internal/egress"
	"cscan/internal/egress/egresstest"
)

// newTestRoute 构造指向测试代理的出口路由。
func newTestRoute(t *testing.T, proxyURL string) *egress.Route {
	t.Helper()
	u, err := url.Parse(proxyURL)
	if err != nil {
		t.Fatalf("解析代理地址 %q: %v", proxyURL, err)
	}
	return &egress.Route{URL: u}
}

// newCountingEcho 启动带连接计数的本地回显服务，返回地址与计数函数。
func newCountingEcho(t *testing.T) (string, func() int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			go func(c net.Conn) {
				io.Copy(c, c)
				c.Close()
			}(conn)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return ln.Addr().String(), conns.Load
}

// newFakeSSH 启动仅支持密码认证的本地 SSH 服务，返回地址与连接计数。
func newFakeSSH(t *testing.T, user, pass string) (string, func() int32) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{
		PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if meta.User() == user && string(password) == pass {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("auth rejected")
		},
	}
	config.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			go func(c net.Conn) {
				defer c.Close()
				_, channels, requests, err := ssh.NewServerConn(c, config)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(requests)
				for channel := range channels {
					channel.Reject(ssh.UnknownChannelType, "not needed")
				}
			}(conn)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return ln.Addr().String(), conns.Load
}

func targetAddr(host string, port int) string {
	return fmt.Sprintf("%s:%d", host, port)
}

func splitTarget(t *testing.T, addr string) (string, int) {
	t.Helper()
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	return host, port
}

func sawConnect(reqs []egresstest.Request, target string) bool {
	for _, req := range reqs {
		if req.Method == "CONNECT" && req.Target == target {
			return true
		}
	}
	return false
}

// waitFor 在超时前轮询等待计数型条件成立，消除连接计数与断言的竞态。
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("等待条件超时")
}

// assertNoConnections 断言在观察窗口内没有任何新连接到达目标。
func assertNoConnections(t *testing.T, conns func() int32) {
	t.Helper()
	time.Sleep(100 * time.Millisecond)
	if n := conns(); n != 0 {
		t.Fatalf("不应有任何连接到达目标，实际 %d", n)
	}
}

// TestPlainDialProbeRoutesThroughEgress 覆盖自行拨号的插件（mqtt/smb）的 Probe 路径。
func TestPlainDialProbeRoutesThroughEgress(t *testing.T) {
	plugins := map[string]BrutePlugin{
		"mqtt": &MQTTPlugin{},
		"smb":  &SMBPlugin{},
	}
	for name, plugin := range plugins {
		t.Run(name, func(t *testing.T) {
			t.Run("via-proxy", func(t *testing.T) {
				proxy := egresstest.NewHTTP(t, "", "")
				target, conns := newCountingEcho(t)
				host, port := splitTarget(t, target)
				ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

				if !plugin.Probe(ctx, host, port) {
					t.Fatal("设置出口后 Probe 应当经代理连上目标")
				}
				if reqs := proxy.Requests(); !sawConnect(reqs, target) {
					t.Fatalf("代理应记录 CONNECT %s，实际: %v", target, reqs)
				}
				waitFor(t, func() bool { return conns() >= 1 })
			})
			t.Run("direct", func(t *testing.T) {
				proxy := egresstest.NewHTTP(t, "", "")
				target, conns := newCountingEcho(t)
				host, port := splitTarget(t, target)

				if !plugin.Probe(context.Background(), host, port) {
					t.Fatal("未设置出口时 Probe 应直连成功")
				}
				if reqs := proxy.Requests(); len(reqs) != 0 {
					t.Fatalf("未设置出口时代理不应收到请求: %v", reqs)
				}
				waitFor(t, func() bool { return conns() >= 1 })
			})
			t.Run("proxy-denied", func(t *testing.T) {
				proxy := egresstest.NewHTTP(t, "", "")
				proxy.DenyConnect()
				target, conns := newCountingEcho(t)
				host, port := splitTarget(t, target)
				ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

				if plugin.Probe(ctx, host, port) {
					t.Fatal("代理拒绝转发时 Probe 不应成功")
				}
				if reqs := proxy.Requests(); !sawConnect(reqs, target) {
					t.Fatalf("代理应记录被拒绝的 CONNECT %s，实际: %v", target, reqs)
				}
				assertNoConnections(t, conns)
			})
		})
	}
}

// TestRedisBruteRoutesThroughEgress 覆盖库拨号插件（redis）的 Brute 路径。
func TestRedisBruteRoutesThroughEgress(t *testing.T) {
	passwords := []string{"wrongpass", "s3cret"}
	newTarget := func(t *testing.T) (string, int) {
		t.Helper()
		m := miniredis.RunT(t)
		m.RequireAuth("s3cret")
		return splitTarget(t, m.Addr())
	}

	t.Run("via-proxy", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		host, port := newTarget(t)
		ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

		result := (&RedisPlugin{}).Brute(ctx, host, port, nil, passwords, 3)
		if !result.Success || result.Password != "s3cret" {
			t.Fatalf("应经代理爆破成功，实际: %+v", result)
		}
		if reqs := proxy.Requests(); !sawConnect(reqs, targetAddr(host, port)) {
			t.Fatalf("代理应记录 CONNECT %s，实际: %v", targetAddr(host, port), reqs)
		}
	})
	t.Run("direct", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		host, port := newTarget(t)

		result := (&RedisPlugin{}).Brute(context.Background(), host, port, nil, passwords, 3)
		if !result.Success || result.Password != "s3cret" {
			t.Fatalf("未设置出口时应直连爆破成功，实际: %+v", result)
		}
		if reqs := proxy.Requests(); len(reqs) != 0 {
			t.Fatalf("未设置出口时代理不应收到请求: %v", reqs)
		}
	})
	t.Run("proxy-denied", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		proxy.DenyConnect()
		host, port := newTarget(t)
		ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

		result := (&RedisPlugin{}).Brute(ctx, host, port, nil, passwords, 3)
		if result.Success {
			t.Fatalf("代理拒绝转发时不应报成功: %+v", result)
		}
		if reqs := proxy.Requests(); !sawConnect(reqs, targetAddr(host, port)) {
			t.Fatalf("代理应记录被拒绝的 CONNECT %s，实际: %v", targetAddr(host, port), reqs)
		}
	})
}

// TestSSHBruteRoutesThroughEgress 覆盖自行完成协议握手插件（ssh）的 Brute 路径。
func TestSSHBruteRoutesThroughEgress(t *testing.T) {
	const user, pass = "root", "s3cret"
	newTarget := func(t *testing.T) (string, int, func() int32) {
		t.Helper()
		addr, conns := newFakeSSH(t, user, pass)
		host, port := splitTarget(t, addr)
		return host, port, conns
	}

	t.Run("via-proxy", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		host, port, conns := newTarget(t)
		ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

		result := (&SSHPlugin{}).Brute(ctx, host, port, []string{user}, []string{pass}, 5)
		if !result.Success || result.Username != user || result.Password != pass {
			t.Fatalf("应经代理认证成功，实际: %+v", result)
		}
		if reqs := proxy.Requests(); !sawConnect(reqs, targetAddr(host, port)) {
			t.Fatalf("代理应记录 CONNECT %s，实际: %v", targetAddr(host, port), reqs)
		}
		waitFor(t, func() bool { return conns() >= 1 })
	})
	t.Run("direct", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		host, port, conns := newTarget(t)

		result := (&SSHPlugin{}).Brute(context.Background(), host, port, []string{user}, []string{pass}, 5)
		if !result.Success || result.Username != user || result.Password != pass {
			t.Fatalf("未设置出口时应直连认证成功，实际: %+v", result)
		}
		if reqs := proxy.Requests(); len(reqs) != 0 {
			t.Fatalf("未设置出口时代理不应收到请求: %v", reqs)
		}
		waitFor(t, func() bool { return conns() >= 1 })
	})
	t.Run("proxy-denied", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		proxy.DenyConnect()
		host, port, conns := newTarget(t)
		ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

		result := (&SSHPlugin{}).Brute(ctx, host, port, []string{user}, []string{pass}, 5)
		if result.Success {
			t.Fatalf("代理拒绝转发时不应报成功: %+v", result)
		}
		if reqs := proxy.Requests(); !sawConnect(reqs, targetAddr(host, port)) {
			t.Fatalf("代理应记录被拒绝的 CONNECT %s，实际: %v", targetAddr(host, port), reqs)
		}
		assertNoConnections(t, conns)
	})
}

// TestMQTTBruteRoutesThroughEgress 覆盖自行拨号插件（mqtt）的 Brute 路径；回显服务无法完成 MQTT 握手，只验证连接走向。
func TestMQTTBruteRoutesThroughEgress(t *testing.T) {
	t.Run("via-proxy", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		target, conns := newCountingEcho(t)
		host, port := splitTarget(t, target)
		ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

		result := (&MQTTPlugin{}).Brute(ctx, host, port, []string{"u"}, []string{"p"}, 2)
		if result.Success {
			t.Fatalf("回显服务不应被认作 MQTT 认证成功: %+v", result)
		}
		if reqs := proxy.Requests(); !sawConnect(reqs, target) {
			t.Fatalf("代理应记录 CONNECT %s，实际: %v", target, reqs)
		}
		waitFor(t, func() bool { return conns() >= 1 })
	})
	t.Run("direct", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		target, conns := newCountingEcho(t)
		host, port := splitTarget(t, target)

		(&MQTTPlugin{}).Brute(context.Background(), host, port, []string{"u"}, []string{"p"}, 2)
		if reqs := proxy.Requests(); len(reqs) != 0 {
			t.Fatalf("未设置出口时代理不应收到请求: %v", reqs)
		}
		waitFor(t, func() bool { return conns() >= 1 })
	})
	t.Run("proxy-denied", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		proxy.DenyConnect()
		target, conns := newCountingEcho(t)
		host, port := splitTarget(t, target)
		ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

		result := (&MQTTPlugin{}).Brute(ctx, host, port, []string{"u"}, []string{"p"}, 2)
		if result.Success {
			t.Fatalf("代理拒绝转发时不应报成功: %+v", result)
		}
		assertNoConnections(t, conns)
	})
}
