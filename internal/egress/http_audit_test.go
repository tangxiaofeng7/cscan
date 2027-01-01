package egress

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

// auditLog 收集审计事件，以“方法 状态码”表示。
type auditLog struct {
	mu   sync.Mutex
	rows []string
}

func (l *auditLog) record(event HTTPAuditEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rows = append(l.rows, fmt.Sprintf("%s %d", event.Method, event.Status))
}

func (l *auditLog) seen() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.rows...)
}

// audited 开启出口的审计并返回收集到的事件。
func audited(route *Route) *auditLog {
	log := &auditLog{}
	route.AuditHTTP = log.record
	return log
}

// serveTCP 启动一个对每条连接执行 handle 的本地服务，返回其地址。
func serveTCP(t *testing.T, handle func(net.Conn)) string {
	t.Helper()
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
				handle(conn)
			}()
		}
	}()
	return ln.Addr().String()
}

func TestHTTPAuditObservesRoundTripsOnly(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != "fixture-private" || r.Header.Get("Authorization") != "Bearer fixture-private" {
				t.Error("request headers or body changed")
			}
			http.Redirect(w, r, "/finish?token=fixture-private", http.StatusSeeOther)
			return
		}
		w.Header().Set("X-Test", "fixture-private")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "fixture-private")
	}))
	t.Cleanup(server.Close)
	route := testRoute("http", server.Listener.Addr().String(), "", "")
	t.Cleanup(route.Close)
	var events []HTTPAuditEvent
	route.AuditHTTP = func(event HTTPAuditEvent) { events = append(events, event) }
	base := &http.Client{Timeout: 5 * time.Second}
	client := route.Client(base)
	require.Nil(t, base.Transport)
	require.Same(t, client, route.Client(base))
	var writes atomic.Int64
	ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
		WroteRequest: func(httptrace.WroteRequestInfo) { writes.Add(1) },
	})
	req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/start", strings.NewReader("fixture-private"))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer fixture-private")
	before := time.Now()
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "fixture-private", string(body))
	require.Equal(t, "fixture-private", resp.Header.Get("X-Test"))
	require.Equal(t, int64(2), writes.Load())
	require.Len(t, events, 2)
	for i, event := range events {
		require.False(t, event.At.Before(before))
		require.GreaterOrEqual(t, event.DurationMS, int64(0))
		require.Equal(t, []string{"POST", "GET"}[i], event.Method)
		require.Equal(t, []int{303, 403}[i], event.Status)
	}
	require.Equal(t, "OTHER", auditMethod("fixture-private"))
	require.Equal(t, "GET", auditMethod(""))
}

func TestHTTPAuditDistinguishesUnsentAndUnanswered(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// 已收到请求，但在写响应头前断开。
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(server.Close)
	route := testRoute("http", server.Listener.Addr().String(), "", "")
	t.Cleanup(route.Close)
	var events []HTTPAuditEvent
	route.AuditHTTP = func(event HTTPAuditEvent) { events = append(events, event) }
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	require.NoError(t, err)
	client := route.Client(server.Client())
	_, err = client.Do(req)
	require.ErrorIs(t, err, context.Canceled)
	fail := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("fixture-private")
	}}
	_, err = route.Client(&http.Client{Transport: fail}).Get(server.URL)
	require.Error(t, err)
	require.Empty(t, events)
	_, err = client.Post(server.URL, "text/plain", nil)
	require.Error(t, err)
	require.Len(t, events, 1)
	require.Zero(t, events[0].Status)
	require.Equal(t, "POST", events[0].Method)
}

// 目标可以返回任意三位数字；页面只接受合法的状态码，一条越界的记录会让整页日志无法显示。
func TestHTTPAuditNormalizesMalformedStatus(t *testing.T) {
	origin := serveTCP(t, func(conn net.Conn) {
		_, _ = http.ReadRequest(bufio.NewReader(conn))
		_, _ = io.WriteString(conn, "HTTP/1.1 042 Broken\r\nContent-Length: 0\r\n\r\n")
	})
	route := testRoute("http", origin, "", "")
	t.Cleanup(route.Close)
	log := audited(route)
	resp, err := route.Client(&http.Client{Timeout: 5 * time.Second}).Get("http://target.example/")
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, 42, resp.StatusCode)
	require.Equal(t, []string{"GET 0"}, log.seen())
	require.Zero(t, auditEvent(http.MethodGet, time.Now(), 1000).Status)
	require.Equal(t, 999, auditEvent(http.MethodGet, time.Now(), 999).Status)
}

func TestHTTPAuditSkipsUnauditedRequests(t *testing.T) {
	route := testRoute("http", egresstest.NewHTTP(t, "", "").Address(), "", "")
	t.Cleanup(route.Close)
	log := audited(route)
	origin := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(origin.Close)
	client := route.Client(&http.Client{Timeout: 5 * time.Second})
	for _, ctx := range []context.Context{Unaudited(t.Context()), t.Context()} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin.URL, nil)
		require.NoError(t, err)
		resp, err := client.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
	}
	require.Equal(t, []string{"GET 404"}, log.seen())
}

func TestHTTPAuditHTTPSDoesNotCountTunnelSetup(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	proxy := egresstest.NewHTTP(t, "", "")
	route := testRoute("http", proxy.Address(), "", "")
	t.Cleanup(route.Close)
	var events []HTTPAuditEvent
	route.AuditHTTP = func(event HTTPAuditEvent) { events = append(events, event) }
	client := route.Client(server.Client())
	resp, err := client.Get(server.URL)
	require.NoError(t, err)
	resp.Body.Close()
	client.CloseIdleConnections()
	proxy.DenyConnect()
	_, err = client.Get(server.URL)
	require.Error(t, err)
	require.Len(t, events, 1)
	require.Equal(t, http.StatusNoContent, events[0].Status)
	require.Equal(t, "GET", events[0].Method)
}
