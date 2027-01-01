package egress

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

// toolClient 模拟只认识代理地址的外部工具。
func toolClient(via *Route) *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		Proxy:                 http.ProxyURL(via.URL),
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true},
		ExpectContinueTimeout: 5 * time.Second,
	}}
}

// relayed 开启审计并启动转发端口，返回工具使用的出口，以及停止转发后取得全部事件的函数。
func relayed(t *testing.T, route *Route) (*Route, func() []string) {
	t.Helper()
	log := audited(route)
	via, stop := route.Relay(t.Context(), "nuclei")
	t.Cleanup(stop)
	require.Equal(t, "127.0.0.1", via.URL.Hostname())
	require.NotEqual(t, route.URL.Host, via.URL.Host)
	require.Equal(t, route.URL.User, via.URL.User, "the tool still authenticates to the proxy itself")
	return via, func() []string {
		stop()
		return log.seen()
	}
}

func trustProxy(t *testing.T, certificate *x509.Certificate) {
	t.Helper()
	roots := x509.NewCertPool()
	roots.AddCert(certificate)
	proxyRoots = func() *x509.CertPool { return roots }
	t.Cleanup(func() { proxyRoots = nil })
}

func TestRelayRecordsToolRequests(t *testing.T) {
	// 正文远大于转发缓冲区且每行都像请求行：内容必须原样到达，也只能算作一个请求。
	payload := strings.Repeat("GET / HTTP/1.1\r\n", 64<<10)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			t.Error("proxy credentials leaked to the target")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusForbidden)
		}
		_, _ = w.Write(body)
	})
	plain, secure := httptest.NewServer(handler), httptest.NewTLSServer(handler)
	t.Cleanup(plain.Close)
	t.Cleanup(secure.Close)
	for scheme, start := range map[string]func(testing.TB, string, string) *egresstest.Proxy{
		"http": egresstest.NewHTTP, "https": egresstest.NewHTTPS, "socks5": egresstest.NewSocks, "socks5h": egresstest.NewSocks,
	} {
		t.Run(scheme, func(t *testing.T) {
			proxy := start(t, "office", "private-fixture")
			if scheme == "https" {
				trustProxy(t, proxy.Certificate())
			}
			via, events := relayed(t, testRoute(scheme, proxy.Address(), "office", "private-fixture"))
			client := toolClient(via)
			for _, request := range []struct {
				method, url, body string
				status            int
			}{
				{http.MethodGet, plain.URL, "", http.StatusOK},
				{http.MethodPost, plain.URL, payload, http.StatusForbidden},
				{http.MethodGet, secure.URL, "", http.StatusOK},
			} {
				req, err := http.NewRequestWithContext(t.Context(), request.method, request.url, strings.NewReader(request.body))
				require.NoError(t, err)
				resp, err := client.Do(req)
				require.NoError(t, err)
				body, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				require.NoError(t, err)
				require.Equal(t, request.status, resp.StatusCode)
				require.True(t, string(body) == request.body, "the body must survive the relay")
			}
			// 明文请求按请求记录；TLS 内容不可见，只记录隧道。
			require.Equal(t, []string{"GET 200", "POST 403", "CONNECT 200"}, events())
			require.NotEmpty(t, proxy.Requests())
			for _, request := range proxy.Requests() {
				require.NotEmpty(t, request.Auth)
			}
		})
	}
}

// 代理的答复原样交给工具，工具据此判断端口是否开放、凭据是否有效。
func TestRelayRecordsRefusedTunnels(t *testing.T) {
	echo := egresstest.NewEcho(t)
	var failure *Error
	t.Run("socks5", func(t *testing.T) {
		proxy := egresstest.NewSocks(t, "office", "private-fixture")
		via, events := relayed(t, testRoute("socks5", proxy.Address(), "office", "private-fixture"))
		for _, reply := range []struct {
			code   byte
			denied bool
		}{{2, true}, {5, false}, {6, false}} {
			proxy.ReplyWith(reply.code)
			require.Equal(t, reply.denied, errors.As(dialError(t, via, echo), &failure), reply.code)
		}
		proxy.ReplyWith(0)
		roundTrip(t, mustDial(t, via, echo))
		require.Equal(t, []string{"CONNECT 403", "CONNECT 502", "CONNECT 504", "CONNECT 200"}, events())
	})
	t.Run("http", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		via, events := relayed(t, testRoute("http", proxy.Address(), "", ""))
		proxy.DenyConnect()
		require.ErrorAs(t, dialError(t, via, echo), &failure)
		require.Equal(t, Denied, failure.Kind)
		require.Equal(t, []string{"CONNECT 403"}, events())
	})
	t.Run("rejected credentials", func(t *testing.T) {
		via, events := relayed(t, testRoute("http", egresstest.NewHTTP(t, "office", "private-fixture").Address(), "office", "wrong-fixture"))
		require.ErrorAs(t, dialError(t, via, echo), &failure)
		require.Equal(t, AuthRejected, failure.Kind)
		require.Equal(t, []string{"CONNECT 407"}, events())
		// SOCKS5 先认证后请求：认证失败时没有请求发出。
		via, events = relayed(t, testRoute("socks5", egresstest.NewSocks(t, "office", "private-fixture").Address(), "office", "wrong-fixture"))
		require.ErrorAs(t, dialError(t, via, echo), &failure)
		require.Equal(t, AuthRejected, failure.Kind)
		require.Empty(t, events())
	})
}

func TestRelayRecordsUnansweredRequests(t *testing.T) {
	ctx, giveUp := context.WithCancel(t.Context())
	release := make(chan struct{})
	origin := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		giveUp() // 请求已送达，工具在得到应答前放弃
		<-release
	}))
	t.Cleanup(origin.Close)
	t.Cleanup(func() { close(release) })
	via, events := relayed(t, testRoute("socks5", egresstest.NewSocks(t, "", "").Address(), "", ""))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin.URL, nil)
	require.NoError(t, err)
	_, err = toolClient(via).Do(req)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, []string{"GET 0"}, events())
}

func TestRelaySkipsInterimResponses(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // 读取正文时服务端先回 100 Continue
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(origin.Close)
	via, events := relayed(t, testRoute("socks5", egresstest.NewSocks(t, "", "").Address(), "", ""))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, origin.URL, strings.NewReader("fixture"))
	require.NoError(t, err)
	req.Header.Set("Expect", "100-continue")
	resp, err := toolClient(via).Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	require.Equal(t, []string{"POST 201"}, events())
}

func TestRelayKeepsOtherProtocols(t *testing.T) {
	t.Run("server speaks first", func(t *testing.T) {
		banner := serveTCP(t, func(conn net.Conn) {
			_, _ = io.WriteString(conn, "SSH-2.0-fixture\r\n")
			_, _ = io.Copy(io.Discard, conn)
		})
		for scheme, proxy := range map[string]*egresstest.Proxy{"http": egresstest.NewHTTP(t, "", ""), "socks5": egresstest.NewSocks(t, "", "")} {
			via, events := relayed(t, testRoute(scheme, proxy.Address(), "", ""))
			conn := mustDial(t, via, banner)
			line, err := bufio.NewReader(conn).ReadString('\n')
			require.NoError(t, err)
			require.Equal(t, "SSH-2.0-fixture\r\n", line)
			conn.Close()
			require.Equal(t, []string{"CONNECT 200"}, events(), scheme)
		}
	})
	t.Run("handshake arrives byte by byte", func(t *testing.T) {
		host, service, err := net.SplitHostPort(egresstest.NewEcho(t))
		require.NoError(t, err)
		port, err := strconv.ParseUint(service, 10, 16)
		require.NoError(t, err)
		via, events := relayed(t, testRoute("socks5", egresstest.NewSocks(t, "office", "private-fixture").Address(), "office", "private-fixture"))
		conn, err := net.Dial("tcp", via.URL.Host)
		require.NoError(t, err)
		t.Cleanup(func() { conn.Close() })
		exchange := func(message []byte, reply int) []byte {
			for i := range message {
				_, err := conn.Write(message[i : i+1])
				require.NoError(t, err)
			}
			buffer := make([]byte, reply)
			_, err := io.ReadFull(conn, buffer)
			require.NoError(t, err)
			return buffer
		}
		require.Equal(t, []byte{5, 2}, exchange([]byte{5, 2, 0, 2}, 2))
		require.Equal(t, []byte{1, 0}, exchange([]byte("\x01\x06office\x0fprivate-fixture"), 2))
		request := append([]byte{5, 1, 0, 3, byte(len(host))}, host...)
		require.Zero(t, exchange(binary.BigEndian.AppendUint16(request, uint16(port)), 10)[1])
		roundTrip(t, conn)
		require.Equal(t, []string{"CONNECT 200"}, events())
	})
	t.Run("upstream is not a proxy", func(t *testing.T) {
		web := serveTCP(t, func(conn net.Conn) {
			_, _ = conn.Read(make([]byte, 16))
			_, _ = io.WriteString(conn, "HTTP/1.1 400 Bad Request\r\n\r\n")
		})
		via, events := relayed(t, testRoute("socks5", web, "", ""))
		require.ErrorContains(t, dialError(t, via, "target.example:80"), "不是 SOCKS5")
		require.Empty(t, events())
	})
}

// 代理不可达或证书不可信时，工具只会看到断开的连接：不直连目标，凭据也不会发出。
func TestRelayFailsClosed(t *testing.T) {
	var hits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(origin.Close)
	untrusted := egresstest.NewHTTPS(t, "office", "private-fixture")
	for name, route := range map[string]*Route{
		"unreachable": testRoute("http", egresstest.ClosedAddr(t), "", ""),
		"untrusted":   testRoute("https", untrusted.Address(), "office", "private-fixture"),
	} {
		via, events := relayed(t, route)
		resp, err := toolClient(via).Get(origin.URL)
		if resp != nil {
			resp.Body.Close()
		}
		require.Error(t, err, name)
		require.Empty(t, events(), name)
	}
	require.Empty(t, untrusted.Requests())
	require.Zero(t, hits.Load())
}

// 握手时限只约束建立连接；代理侧正常结束时，工具要能读到结尾。
func TestRelayOutlivesTheHandshakeLimit(t *testing.T) {
	t.Parallel()
	slow := serveTCP(t, func(conn net.Conn) {
		_, _ = io.WriteString(conn, "first,")
		time.Sleep(Timeout + 200*time.Millisecond)
		_, _ = io.WriteString(conn, "last")
	})
	via, _ := relayed(t, testRoute("http", egresstest.NewHTTP(t, "", "").Address(), "", ""))
	conn := mustDial(t, via, slow)
	defer conn.Close()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(3*Timeout)))
	received, err := io.ReadAll(conn)
	require.NoError(t, err)
	require.Equal(t, "first,last", string(received))
}

// 工具关闭连接时目标侧随即关闭，不会积压到工具退出。
func TestRelayClosesTheTargetWithTheTool(t *testing.T) {
	closed := make(chan struct{})
	target := serveTCP(t, func(conn net.Conn) {
		_, _ = io.Copy(io.Discard, conn)
		close(closed)
	})
	via, _ := relayed(t, testRoute("http", egresstest.NewHTTP(t, "", "").Address(), "", ""))
	mustDial(t, via, target).Close()
	select {
	case <-closed:
	case <-time.After(Timeout):
		t.Fatal("the target connection outlived the tool's connection")
	}
}

// 没有长度的应答以断开结尾：代理侧被复位时工具也必须看到错误，不能把残缺的正文当成完整的。
func TestRelayPropagatesResets(t *testing.T) {
	proxy := serveTCP(t, func(conn net.Conn) {
		_, _ = http.ReadRequest(bufio.NewReader(conn))
		_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\npartial")
		conn.(*net.TCPConn).SetLinger(0)
	})
	via, _ := relayed(t, testRoute("http", proxy, "", ""))
	resp, err := toolClient(via).Get("http://target.example/")
	if err == nil {
		_, err = io.ReadAll(resp.Body)
		resp.Body.Close()
	}
	require.Error(t, err)
}

// 代理可以让 TLS 层的关闭一直等待写锁，停止转发因此不能经过 TLS 层：代理在连接断开前不会收到关闭通知。
func TestRelayStopsBelowTLS(t *testing.T) {
	identity := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(identity.Close)
	trustProxy(t, identity.Certificate())
	connected, notice := make(chan struct{}), make(chan int, 1)
	proxy := serveTCP(t, func(conn net.Conn) {
		_, _ = tls.Server(conn, identity.TLS).Read(make([]byte, 16))
		close(connected)
		n, _ := conn.Read(make([]byte, 64))
		notice <- n
	})
	via, events := relayed(t, testRoute("https", proxy, "", ""))
	tool, err := net.Dial("tcp", via.URL.Host)
	require.NoError(t, err)
	defer tool.Close()
	_, err = io.WriteString(tool, "x")
	require.NoError(t, err)
	<-connected
	events()
	require.Zero(t, <-notice)
}

// 代理接受连接却不完成握手时，停止转发不必等到握手超时。
func TestRelayStopsWhileDialing(t *testing.T) {
	dialing := make(chan struct{})
	silent := serveTCP(t, func(conn net.Conn) {
		_, _ = conn.Read(make([]byte, 1))
		close(dialing)
		_, _ = io.Copy(io.Discard, conn)
	})
	via, events := relayed(t, testRoute("https", silent, "", ""))
	tool, err := net.Dial("tcp", via.URL.Host)
	require.NoError(t, err)
	defer tool.Close()
	<-dialing
	started := time.Now()
	require.Empty(t, events())
	require.Less(t, time.Since(started), Timeout/2)
}

func TestRelayStopsWithTheTool(t *testing.T) {
	route := testRoute("socks5", egresstest.NewSocks(t, "", "").Address(), "", "")
	log := audited(route)
	via, stop := route.Relay(t.Context(), "nuclei")
	conn := mustDial(t, via, egresstest.NewEcho(t))
	defer conn.Close()
	stop()
	stop()
	require.Equal(t, []string{"CONNECT 200"}, log.seen(), "an open tunnel is recorded when the relay stops")
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, err := conn.Read(make([]byte, 1))
	require.Error(t, err)
	require.NotErrorIs(t, err, os.ErrDeadlineExceeded)
	_, err = net.DialTimeout("tcp", via.URL.Host, time.Second)
	require.Error(t, err)
}

func TestRelayServesConcurrentConnections(t *testing.T) {
	const connections = 64
	echo := egresstest.NewEcho(t)
	via, events := relayed(t, testRoute("socks5", egresstest.NewSocks(t, "", "").Address(), "", ""))
	var group sync.WaitGroup
	failures := make(chan error, connections)
	for range connections {
		group.Go(func() {
			conn, err := via.DialContext(context.Background(), "tcp", echo)
			if err != nil {
				failures <- err
				return
			}
			defer conn.Close()
			message := bytes.Repeat([]byte("cscan"), 8<<10)
			go conn.Write(message)
			received := make([]byte, len(message))
			if _, err := io.ReadFull(conn, received); err != nil {
				failures <- err
			} else if !bytes.Equal(message, received) {
				failures <- errors.New("the relay changed the payload")
			}
		})
	}
	group.Wait()
	close(failures)
	for err := range failures {
		require.NoError(t, err)
	}
	require.Len(t, events(), connections)
}

func TestRelayOnlyWhenAudited(t *testing.T) {
	route := testRoute("socks5", "127.0.0.1:1080", "", "")
	via, stop := route.Relay(t.Context(), "nuclei")
	stop()
	require.Same(t, route, via)
	audited(route)
	via, stop = route.Relay(t.Context(), "dnsx")
	stop()
	require.Same(t, route, via, "DNS lookups stay out of the log")
	via, stop = route.Relay(Unaudited(t.Context()), "naabu")
	stop()
	require.Same(t, route, via, "port discovery stays out of the log")
}

func TestSocksMessageLength(t *testing.T) {
	for _, tc := range []struct {
		name string
		head []byte
		size int
	}{
		{"ipv4", []byte{5, 1, 0, 1, 192}, 10},
		{"domain", []byte{5, 1, 0, 3, 14}, 21},
		{"ipv6", []byte{5, 1, 0, 4, 32}, 22},
	} {
		size, command, err := socksMessage(bufio.NewReader(bytes.NewReader(tc.head)))
		require.NoError(t, err, tc.name)
		require.Equal(t, tc.size, size, tc.name)
		require.Equal(t, byte(1), command, tc.name)
	}
	_, _, err := socksMessage(bufio.NewReader(strings.NewReader("TP/1.1 400")))
	require.Error(t, err)
}

func TestExchangeReadsFirstLines(t *testing.T) {
	const connect, established = ">CONNECT target.example:80 HTTP/1.1\r\n\r\n", "<HTTP/1.1 200 Connection established\r\n\r\n"
	for _, tc := range []struct {
		name   string
		chunks []string // 以 > 开头为工具发出，以 < 开头为代理应答
		want   []string
	}{
		{"interim response in the same segment", []string{">POST /a HTTP/1.1\r\n\r\n", "<HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 201 Created\r\n\r\n"}, []string{"POST 201"}},
		{"upgrade", []string{">GET /ws HTTP/1.1\r\n\r\n", "<HTTP/1.1 101 Switching Protocols\r\n\r\n", ">\x81\x05", "<\x81\x05"}, []string{"GET 101"}},
		{"uncommon method", []string{">PROPFIND / HTTP/1.1\r\n\r\n", "<HTTP/1.1 207 Multi-Status\r\n\r\n"}, []string{"OTHER 207"}},
		{"request line longer than a segment", []string{">GET /" + strings.Repeat("A", 4<<10), ">AAAA HTTP/1.1\r\n\r\n", "<HTTP/1.1 414 URI Too Long\r\n\r\n"}, []string{"GET 414"}},
		{"status line in pieces", []string{">GET /a HTTP/1.1\r\n\r\n", "<HTTP", "</1.1 2", "<00 OK\r\n\r\n", ">GET /b HTTP/1.1\r\n\r\n", "<HTTP/1.1 100 Continue\r\n\r\nHT", "<TP/1.1 404 Not Found\r\n\r\n"}, []string{"GET 200", "GET 404"}},
		{"unreadable answer does not hide later requests", []string{">GET /a HTTP/1.1\r\n\r\n", "<SSH-2.0-fixture\r\n", ">GET /b HTTP/1.1\r\n\r\n", "<HTTP/1.1  200 OK\r\n\r\n"}, []string{"GET 0", "GET 200"}},
		{"answer is not HTTP", []string{">GET / HTTP/1.1\r\n\r\n", "<SSH-2.0-fixture\r\n"}, []string{"GET 0"}},
		{"status out of range", []string{">GET / HTTP/1.1\r\n\r\n", "<HTTP/1.1 042 Broken\r\n\r\n"}, []string{"GET 0"}},
		{"refused tunnel", []string{connect, "<HTTP/1.1 502 Bad Gateway\r\n\r\n"}, []string{"CONNECT 502"}},
		{"tunnel without an answer", []string{connect}, []string{"CONNECT 0"}},
		{"idle tunnel", []string{connect, established}, []string{"CONNECT 200"}},
		{"plain HTTP inside a tunnel", []string{connect, established, ">GET /a HTTP/1.1\r\n\r\n", "<HTTP/1.1 404 Not Found\r\n\r\n", ">HEAD /b HTTP/1.1\r\n\r\n", "<HTTP/1.1 200 OK\r\n\r\n"}, []string{"GET 404", "HEAD 200"}},
		{"TLS inside a tunnel", []string{connect, established, ">\x16\x03\x01", "<\x16\x03\x03"}, []string{"CONNECT 200"}},
		{"text protocol inside a tunnel", []string{connect, established, ">EHLO scanner.example\r\n", "<250 OK\r\n"}, []string{"CONNECT 200"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := &auditLog{}
			x := &exchange{record: log.record}
			for _, chunk := range tc.chunks {
				if data := []byte(chunk[1:]); chunk[0] == '>' {
					x.sent(data)
				} else {
					x.received(data)
				}
			}
			x.close()
			require.Equal(t, tc.want, log.seen())
		})
	}
}
