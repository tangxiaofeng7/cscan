// Package egresstest 提供进程内的测试代理，用来验证流量确实经过出口。
package egresstest

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// upstreamDialTimeout 限制代理连接目标的耗时，目标不可达时测试不会因此挂起。
const upstreamDialTimeout = 3 * time.Second

// Request 代理收到的一次请求；SOCKS 的 Method 为 "SOCKS"，Auth 为 "user:pass"。
type Request struct {
	Method, Target, Auth string
}

// Proxy 记录收到的请求。传入凭据时要求认证，不匹配则拒绝。
type Proxy struct {
	URL         string
	addr        string
	cert        *x509.Certificate
	connections atomic.Int32

	mu        sync.Mutex
	auth      string
	deny      bool
	eager     bool
	intercept func(target string) func(conn net.Conn)
	reply     byte
	seen      []Request
}

// Requests 返回到目前为止收到的请求副本。
func (p *Proxy) Requests() []Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Request(nil), p.seen...)
}

// Seen 构造一条请求记录，便于在断言中写期望值。
func Seen(method, target, auth string) Request {
	return Request{Method: method, Target: target, Auth: auth}
}

func (p *Proxy) record(method, target, auth string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seen = append(p.seen, Seen(method, target, auth))
}

func (p *Proxy) state() (string, bool, byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.auth, p.deny, p.reply
}

// DenyConnect 让代理拒绝后续的 CONNECT 请求。
func (p *Proxy) DenyConnect() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.deny = true
}

// ReplyWith 让 SOCKS 代理以指定应答码拒绝转发，不再连接目标。
func (p *Proxy) ReplyWith(code byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reply = code
}

// AckBeforeDial 让代理不等连通目标就应答成功，连不上时只关闭连接；sing-box、Clash 等本地客户端即如此。
func (p *Proxy) AckBeforeDial() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.eager = true
}

func (p *Proxy) acksBeforeDial() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.eager
}

// Intercept 让代理不再应答或连接 pick 选中的目标，改由 pick 返回的函数接管连接：此时刚收到连接请求，尚未应答，返回后关闭。
func (p *Proxy) Intercept(pick func(target string) func(conn net.Conn)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.intercept = pick
}

func (p *Proxy) intercepted(target string) func(conn net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.intercept == nil {
		return nil
	}
	return p.intercept(target)
}

// Address 返回代理的 host:port。
func (p *Proxy) Address() string {
	return p.addr
}

// Basic 返回 HTTP 代理的 Proxy-Authorization 取值。
func Basic(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

// Connections 返回代理累计接受的 TCP 连接数。
func (p *Proxy) Connections() int32 {
	return p.connections.Load()
}

// NewHTTP 启动支持 CONNECT 与认证的本地 HTTP 代理，并统计接受的连接数。
func NewHTTP(t testing.TB, user, pass string) *Proxy {
	t.Helper()
	p := &Proxy{}
	if user != "" {
		p.auth = Basic(user, pass)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(p.serveHTTP))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			p.connections.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)
	p.URL = "http://" + srv.Listener.Addr().String()
	p.addr = srv.Listener.Addr().String()
	return p
}

// NewHTTPS 与 NewHTTP 相同，但代理自身经由 TLS 提供服务。
func NewHTTPS(t testing.TB, user, pass string) *Proxy {
	t.Helper()
	p := &Proxy{}
	if user != "" {
		p.auth = Basic(user, pass)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(p.serveHTTP))
	t.Cleanup(srv.Close)
	p.URL = "https://" + srv.Listener.Addr().String()
	p.addr = srv.Listener.Addr().String()
	p.cert = srv.Certificate()
	return p
}

// Certificate 返回 HTTPS 代理的自签名证书，供测试把它加入信任链；非 TLS 代理返回 nil。
func (p *Proxy) Certificate() *x509.Certificate {
	return p.cert
}

func (p *Proxy) serveHTTP(w http.ResponseWriter, r *http.Request) {
	auth, deny, _ := p.state()
	p.record(r.Method, r.Host+r.URL.Path, r.Header.Get("Proxy-Authorization"))
	if auth != "" && r.Header.Get("Proxy-Authorization") != auth {
		w.Header().Set("Proxy-Authenticate", `Basic realm="egress"`)
		w.WriteHeader(http.StatusProxyAuthRequired)
		return
	}
	if r.Method != http.MethodConnect {
		if !r.URL.IsAbs() {
			// 发给代理自身的请求（如出口握手）直接应答，不转发。
			w.WriteHeader(http.StatusOK)
			return
		}
		forward(w, r)
		return
	}
	if deny {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if handle := p.intercepted(r.Host); handle != nil {
		if client, _, err := w.(http.Hijacker).Hijack(); err == nil {
			defer client.Close()
			handle(client)
		}
		return
	}
	if p.acksBeforeDial() {
		client, err := establish(w)
		if err != nil {
			return
		}
		defer client.Close()
		if upstream, err := net.DialTimeout("tcp", r.Host, upstreamDialTimeout); err == nil {
			relay(client, upstream)
		}
		return
	}
	upstream, err := net.DialTimeout("tcp", r.Host, upstreamDialTimeout)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	client, err := establish(w)
	if err != nil {
		upstream.Close()
		return
	}
	defer client.Close()
	relay(client, upstream)
}

// establish 接管连接并应答隧道已建立。
func establish(w http.ResponseWriter) (net.Conn, error) {
	client, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return nil, err
	}
	client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
	return client, nil
}

// relay 双向转发，任一方断开即关闭到目标的连接，不在目标上残留会话。
func relay(client, upstream net.Conn) {
	go func() {
		io.Copy(upstream, client)
		upstream.Close()
	}()
	io.Copy(client, upstream)
}

// forward 按转发代理的语义把明文请求交给目标。代理凭据只用于代理自身，不带到目标。
func forward(w http.ResponseWriter, r *http.Request) {
	out := r.Clone(r.Context())
	out.RequestURI, out.Header = "", r.Header.Clone()
	out.Header.Del("Proxy-Authorization")
	resp, err := http.DefaultTransport.RoundTrip(out)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for name, values := range resp.Header {
		if name == "Content-Length" || isHopByHop[name] {
			continue
		}
		for _, value := range values {
			w.Header().Add(name, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

var isHopByHop = map[string]bool{
	"Connection": true, "Keep-Alive": true, "Proxy-Authenticate": true, "Proxy-Authorization": true,
	"Te": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true,
}

// NewSocks 启动本地 SOCKS5 代理，传入凭据时要求用户名密码认证。
func NewSocks(t testing.TB, user, pass string) *Proxy {
	t.Helper()
	p := &Proxy{}
	if user != "" {
		p.auth = user + ":" + pass
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go p.serveSocks(conn)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	p.URL = "socks5://" + ln.Addr().String()
	p.addr = ln.Addr().String()
	return p
}

func full(conn net.Conn, buffer []byte) bool {
	_, err := io.ReadFull(conn, buffer)
	return err == nil
}

func (p *Proxy) serveSocks(conn net.Conn) {
	defer conn.Close()
	auth, _, reply := p.state()
	var head [2]byte
	if !full(conn, head[:]) || head[0] != 5 {
		return
	}
	methods := make([]byte, int(head[1]))
	if !full(conn, methods) {
		return
	}
	var none, userPass bool
	for _, method := range methods {
		none = none || method == 0
		userPass = userPass || method == 2
	}
	switch {
	case auth != "" && !userPass, auth == "" && !none:
		conn.Write([]byte{5, 0xff})
		return
	case auth != "":
		if !p.authenticate(conn, auth) {
			return
		}
	default:
		conn.Write([]byte{5, 0})
	}
	var request [4]byte
	var port [2]byte
	if !full(conn, request[:]) || request[1] != 1 {
		return
	}
	var address []byte
	var size [1]byte
	switch request[3] {
	case 1:
		address = make([]byte, 4)
	case 4:
		address = make([]byte, 16)
	case 3:
		if !full(conn, size[:]) {
			return
		}
		address = make([]byte, int(size[0]))
	}
	if !full(conn, address) || !full(conn, port[:]) {
		return
	}
	host := string(address)
	if request[3] != 3 {
		host = net.IP(address).String()
	}
	target := net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(port[:]))))
	p.record("SOCKS", target, auth)
	if reply != 0 {
		conn.Write(append([]byte{5, reply, 0, 1}, make([]byte, 6)...))
		return
	}
	if handle := p.intercepted(target); handle != nil {
		handle(conn)
		return
	}
	eager, succeeded := p.acksBeforeDial(), []byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	if eager {
		conn.Write(succeeded)
	}
	upstream, err := net.DialTimeout("tcp", target, upstreamDialTimeout)
	if err != nil {
		if !eager {
			conn.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		}
		return
	}
	defer upstream.Close()
	if !eager {
		conn.Write(succeeded)
	}
	relay(conn, upstream)
}

func (p *Proxy) authenticate(conn net.Conn, auth string) bool {
	conn.Write([]byte{5, 2})
	var form [2]byte
	if !full(conn, form[:]) || form[0] != 1 {
		return false
	}
	name := make([]byte, int(form[1]))
	if !full(conn, name) {
		return false
	}
	var size [1]byte
	if !full(conn, size[:]) {
		return false
	}
	secret := make([]byte, int(size[0]))
	if !full(conn, secret) {
		return false
	}
	if string(name)+":"+string(secret) != auth {
		conn.Write([]byte{1, 1})
		return false
	}
	conn.Write([]byte{1, 0})
	return true
}

// NewEcho 启动一个把收到的数据原样发回的本地服务，返回其地址。
func NewEcho(t testing.TB) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go io.Copy(conn, conn)
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return ln.Addr().String()
}

// NewDoH 启动本地 DoH 服务并返回其地址：target.example 应答 CNAME canonical.example 与 A 203.0.113.7，其余名字返回 NXDOMAIN。
// 调用方把 egress.DohURL 指向 "http://" + 地址 + "/dns-query"。
func NewDoH(t testing.TB) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, err := io.ReadAll(r.Body)
		if err != nil || r.Header.Get("Content-Type") != "application/dns-message" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		reply, err := dohAnswer(query)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(reply)
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func dohAnswer(query []byte) ([]byte, error) {
	var parser dnsmessage.Parser
	header, err := parser.Start(query)
	if err != nil {
		return nil, err
	}
	question, err := parser.Question()
	if err != nil {
		return nil, err
	}
	response := dnsmessage.Header{ID: header.ID, Response: true, RecursionAvailable: true}
	if question.Name.String() != "target.example." {
		response.RCode = dnsmessage.RCodeNameError
	}
	builder := dnsmessage.NewBuilder(nil, response)
	if err := builder.StartQuestions(); err != nil {
		return nil, err
	}
	if err := builder.Question(question); err != nil {
		return nil, err
	}
	if response.RCode == dnsmessage.RCodeNameError {
		return builder.Finish()
	}
	if err := builder.StartAnswers(); err != nil {
		return nil, err
	}
	cname := dnsmessage.MustNewName("canonical.example.")
	record := func(name dnsmessage.Name) dnsmessage.ResourceHeader {
		return dnsmessage.ResourceHeader{Name: name, Class: dnsmessage.ClassINET, TTL: 60}
	}
	if err := builder.CNAMEResource(record(question.Name), dnsmessage.CNAMEResource{CNAME: cname}); err != nil {
		return nil, err
	}
	if question.Type == dnsmessage.TypeA {
		if err := builder.AResource(record(cname), dnsmessage.AResource{A: [4]byte{203, 0, 113, 7}}); err != nil {
			return nil, err
		}
	}
	return builder.Finish()
}

// ClosedAddr 返回一个刚被关闭、必然拒绝连接的本地地址。
func ClosedAddr(t testing.TB) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

// NonProxy 返回一个用普通 HTTP 应答、不会说代理协议的本地地址。
func NonProxy(t testing.TB) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Write([]byte("HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n"))
			conn.Close()
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return ln.Addr().String()
}
