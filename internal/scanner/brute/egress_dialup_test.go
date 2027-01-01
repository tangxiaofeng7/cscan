package brute

import (
	"bufio"
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"cscan/internal/egress"
	"cscan/internal/egress/egresstest"
)

// newFakeFTP 启动仅支持 USER/PASS 登录的本地 FTP 服务；FTP 库读 banner 无超时，不能拿回显服务充当目标。
func newFakeFTP(t *testing.T, user, pass string) (string, func() int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns atomic.Int32
	serve := func(c net.Conn) {
		defer c.Close()
		reader := bufio.NewReader(c)
		var lastUser string
		c.Write([]byte("220 fake-ftp\r\n"))
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			switch {
			case strings.HasPrefix(line, "USER"):
				lastUser = strings.TrimSpace(strings.TrimPrefix(line, "USER"))
				c.Write([]byte("331 need pass\r\n"))
			case strings.HasPrefix(line, "PASS"):
				passAttempt := strings.TrimSpace(strings.TrimPrefix(line, "PASS"))
				if lastUser == user && passAttempt == pass {
					c.Write([]byte("230 logged in\r\n"))
				} else {
					c.Write([]byte("530 rejected\r\n"))
				}
			case strings.HasPrefix(line, "QUIT"):
				c.Write([]byte("221 bye\r\n"))
				return
			default:
				// FEAT 等未知命令必须应答，否则 ftp 库会无限等待。
				c.Write([]byte("200 ok\r\n"))
			}
		}
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			go serve(conn)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return ln.Addr().String(), conns.Load
}

// TestLibraryDialRoutesThroughEgress 覆盖其余库拨号插件的 Probe 与凭据尝试连接走向。
// 目标是无协议意义的本地服务，握手必然失败，只验证 TCP 连接是否经出口代理。
// oracle 的 Probe 用惰性 sql.Open 实现，从不产生连接（见 TestOracleProbeMakesNoConnection），故 probe 为 nil。
func TestLibraryDialRoutesThroughEgress(t *testing.T) {
	const timeout = 2
	plugins := []struct {
		name       string
		probe      func(context.Context, string, int) bool
		credential func(context.Context, string, int) bool
	}{
		{"mysql", (&MySQLPlugin{}).Probe, func(ctx context.Context, host string, port int) bool {
			return testMySQL(ctx, host, port, "root", "s3cret", timeout)
		}},
		{"postgresql", (&PostgreSQLPlugin{}).Probe, func(ctx context.Context, host string, port int) bool {
			return testPostgreSQL(ctx, host, port, "postgres", "s3cret", timeout)
		}},
		{"mongodb", (&MongoDBPlugin{}).Probe, func(ctx context.Context, host string, port int) bool {
			ok, _ := testMongoDBNoAuth(ctx, host, port, timeout)
			return ok
		}},
		{"mssql", (&MSSQLPlugin{}).Probe, func(ctx context.Context, host string, port int) bool {
			return testMSSQL(ctx, host, port, "sa", "s3cret", timeout)
		}},
		{"oracle", nil, func(ctx context.Context, host string, port int) bool {
			ok, _ := testOracle(ctx, host, port, "system", "s3cret", timeout)
			return ok
		}},
	}
	for _, p := range plugins {
		t.Run(p.name, func(t *testing.T) {
			if p.probe != nil {
				t.Run("probe-via-proxy", func(t *testing.T) {
					proxy := egresstest.NewHTTP(t, "", "")
					target := egresstest.NewEcho(t)
					host, port := splitTarget(t, target)
					ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

					p.probe(ctx, host, port)
					if reqs := proxy.Requests(); !sawConnect(reqs, target) {
						t.Fatalf("代理应记录 CONNECT %s，实际: %v", target, reqs)
					}
				})
				t.Run("probe-denied", func(t *testing.T) {
					proxy := egresstest.NewHTTP(t, "", "")
					proxy.DenyConnect()
					target, conns := newCountingEcho(t)
					host, port := splitTarget(t, target)
					ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

					p.probe(ctx, host, port)
					if reqs := proxy.Requests(); !sawConnect(reqs, target) {
						t.Fatalf("代理应记录被拒绝的 CONNECT %s，实际: %v", target, reqs)
					}
					assertNoConnections(t, conns)
				})
			}
			t.Run("credentials-via-proxy", func(t *testing.T) {
				proxy := egresstest.NewHTTP(t, "", "")
				target := egresstest.NewEcho(t)
				host, port := splitTarget(t, target)
				ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

				p.credential(ctx, host, port)
				if reqs := proxy.Requests(); !sawConnect(reqs, target) {
					t.Fatalf("代理应记录 CONNECT %s，实际: %v", target, reqs)
				}
			})
			t.Run("credentials-denied", func(t *testing.T) {
				proxy := egresstest.NewHTTP(t, "", "")
				proxy.DenyConnect()
				target, conns := newCountingEcho(t)
				host, port := splitTarget(t, target)
				ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

				p.credential(ctx, host, port)
				assertNoConnections(t, conns)
			})
		})
	}
}

// TestFTPLoginRoutesThroughEgress 覆盖 ftp 插件：控制连接必须经出口代理。
func TestFTPLoginRoutesThroughEgress(t *testing.T) {
	t.Run("login-via-proxy", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		target, conns := newFakeFTP(t, "user", "s3cret")
		host, port := splitTarget(t, target)
		ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

		if !testFTP(ctx, host, port, "user", "s3cret", 2) {
			t.Fatal("应经代理完成 FTP 登录")
		}
		if reqs := proxy.Requests(); !sawConnect(reqs, target) {
			t.Fatalf("代理应记录 CONNECT %s，实际: %v", target, reqs)
		}
		waitFor(t, func() bool { return conns() >= 1 })
	})
	t.Run("probe-via-proxy", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		target := egresstest.NewEcho(t)
		host, port := splitTarget(t, target)
		ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

		if !(&FTPPlugin{}).Probe(ctx, host, port) {
			t.Fatal("设置出口后 Probe 应当经代理连上目标")
		}
		if reqs := proxy.Requests(); !sawConnect(reqs, target) {
			t.Fatalf("代理应记录 CONNECT %s，实际: %v", target, reqs)
		}
	})
	t.Run("probe-denied", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		proxy.DenyConnect()
		target, conns := newCountingEcho(t)
		host, port := splitTarget(t, target)
		ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

		if (&FTPPlugin{}).Probe(ctx, host, port) {
			t.Fatal("代理拒绝转发时 Probe 不应成功")
		}
		if reqs := proxy.Requests(); !sawConnect(reqs, target) {
			t.Fatalf("代理应记录被拒绝的 CONNECT %s，实际: %v", target, reqs)
		}
		assertNoConnections(t, conns)
	})
	t.Run("login-denied", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		proxy.DenyConnect()
		target, conns := newFakeFTP(t, "user", "s3cret")
		host, port := splitTarget(t, target)
		ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

		if testFTP(ctx, host, port, "user", "s3cret", 2) {
			t.Fatal("代理拒绝转发时不应报成功")
		}
		if reqs := proxy.Requests(); !sawConnect(reqs, target) {
			t.Fatalf("代理应记录被拒绝的 CONNECT %s，实际: %v", target, reqs)
		}
		assertNoConnections(t, conns)
	})
}

// TestMySQLRepeatedCredentialsRouteThroughEgress 验证 mysql 多次凭据尝试各自建连时均走出口；
// 插件每次尝试都新建 *sql.DB（无共享连接池），database/sql opener 通道仅在 maxOpen>0 时启用，插件从未设置。
func TestMySQLRepeatedCredentialsRouteThroughEgress(t *testing.T) {
	proxy := egresstest.NewHTTP(t, "", "")
	target := egresstest.NewEcho(t)
	host, port := splitTarget(t, target)
	ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

	for i := 0; i < 2; i++ {
		testMySQL(ctx, host, port, "root", "s3cret", 2)
	}
	connects := 0
	for _, req := range proxy.Requests() {
		if req.Method == "CONNECT" && req.Target == target {
			connects++
		}
	}
	if connects < 2 {
		t.Fatalf("两次凭据尝试应各产生一次经代理的连接，实际 %d 次: %v", connects, proxy.Requests())
	}
}

// TestOracleProbeMakesNoConnection 固定 oracle Probe 现状：惰性 sql.Open 不产生任何出站连接，因此无直连泄漏面。
func TestOracleProbeMakesNoConnection(t *testing.T) {
	proxy := egresstest.NewHTTP(t, "", "")
	target, conns := newCountingEcho(t)
	host, port := splitTarget(t, target)
	ctx := egress.WithRoute(context.Background(), newTestRoute(t, proxy.URL))

	if !(&OraclePlugin{}).Probe(ctx, host, port) {
		t.Fatal("oracle Probe 现状应恒为 true（惰性 sql.Open 不连接）")
	}
	if reqs := proxy.Requests(); len(reqs) != 0 {
		t.Fatalf("oracle Probe 不应产生任何连接，代理却收到: %v", reqs)
	}
	assertNoConnections(t, conns)
}
