package egress

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Timeout 与代理握手的默认超时。
const Timeout = 5 * time.Second

// ErrorKind 代理层面的故障类别。
type ErrorKind uint8

const (
	Unreachable  ErrorKind = iota + 1 // 代理地址连不上，或应答不是代理协议
	AuthRejected                      // 代理拒绝凭据，或要求节点未配置的认证方式
	Denied                            // 代理拒绝向该目标转发
)

// Error 代理层面的故障；目标自身不可达不属于此类。
type Error struct {
	Kind ErrorKind
	Err  error
}

func (e *Error) Error() string {
	switch e.Kind {
	case AuthRejected:
		return "代理认证被拒：" + e.Err.Error()
	case Denied:
		return "代理拒绝转发：" + e.Err.Error()
	}
	return "代理不可达：" + e.Err.Error()
}

func (e *Error) Unwrap() error { return e.Err }

func isSocks(scheme string) bool {
	return scheme == "socks5" || scheme == "socks5h"
}

// Check 与代理完成握手，确认它可达且接受节点的凭据，不访问任何目标。
func (r *Route) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	conn, err := r.dialProxy(ctx)
	if err != nil {
		return &Error{Kind: Unreachable, Err: err}
	}
	defer conn.Close()
	if isSocks(r.URL.Scheme) {
		return unreachable(socks5Auth(conn, r.URL.User))
	}
	status, err := proxyStatus(conn, r.URL)
	if err != nil {
		return unreachable(err)
	}
	if status == http.StatusProxyAuthRequired || status == http.StatusUnauthorized {
		return &Error{Kind: AuthRejected, Err: fmt.Errorf("HTTP %d", status)}
	}
	return nil
}

// unreachable 把握手失败归为代理不可达；已分类的故障原样返回。
func unreachable(err error) error {
	if err == nil {
		return nil
	}
	var failure *Error
	if errors.As(err, &failure) {
		return err
	}
	return &Error{Kind: Unreachable, Err: err}
}

// DialContext 经出口建立到 addr 的连接，并把隧道是否建立记入审计；未设置出口时直连。
func (r *Route) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	conn, _, err := r.dial(ctx, network, addr)
	return conn, err
}

// dial 与 DialContext 相同，另外返回代理应答对应的状态码。
func (r *Route) dial(ctx context.Context, network, addr string) (net.Conn, int, error) {
	if r == nil {
		var dialer net.Dialer
		conn, err := dialer.DialContext(ctx, network, addr)
		return conn, unsent, err
	}
	started := time.Now()
	conn, status, err := r.dialTunnel(ctx, addr)
	if r.AuditHTTP != nil && auditable(ctx) && status != unsent {
		r.AuditHTTP(auditEvent(http.MethodConnect, started, status))
	}
	return conn, status, err
}

// dialTunnel 请求代理建立到 addr 的隧道，同时返回代理应答对应的状态码。
func (r *Route) dialTunnel(ctx context.Context, addr string) (net.Conn, int, error) {
	handshake, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	conn, err := r.dialProxy(handshake)
	if err != nil {
		return nil, unsent, &Error{Kind: Unreachable, Err: err}
	}
	// 任务停止时不等握手超时。
	stop := context.AfterFunc(handshake, func() { conn.SetDeadline(time.Now()) })
	var tunnel net.Conn = conn
	var status int
	if isSocks(r.URL.Scheme) {
		status, err = socks5Connect(conn, addr, r.URL.User)
	} else {
		tunnel, status, err = connectTunnel(conn, addr, r.URL)
	}
	if !stop() && err == nil {
		err = handshake.Err() // 应答与时限同时到达，连接上已设了过期的读写时限
	}
	if err != nil {
		conn.Close()
		return nil, status, r.blame(ctx, status, err)
	}
	tunnel.SetDeadline(time.Time{})
	return tunnel, status, nil
}

// blame 区分代理不作答复就断开的连接：可能是它表示目标不可达的方式，也可能它自身已不可用，为此再握手一次。
func (r *Route) blame(ctx context.Context, status int, err error) error {
	var failure *Error
	var slow net.Error
	if status > 0 || errors.As(err, &failure) || errors.As(err, &slow) && slow.Timeout() {
		return err
	}
	if r.Check(ctx) == nil || ctx.Err() != nil {
		return err
	}
	return &Error{Kind: Unreachable, Err: err}
}

// DialTimeout 等价于 net.DialTimeout，但经任务的出口代理发出；未设置出口时直连。
func DialTimeout(ctx context.Context, network, addr string, timeout time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return FromContext(ctx).DialContext(ctx, network, addr)
}

// proxyRoots 返回校验 https 代理证书所用的信任链，nil 表示系统信任链；仅测试替换。
var proxyRoots func() *x509.CertPool

func (r *Route) dialProxy(ctx context.Context) (net.Conn, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", r.URL.Host)
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	if r.URL.Scheme != "https" {
		return conn, nil
	}
	// 代理承载节点凭据与全部扫描流量，握手前必须确认对方身份：证书不在信任链内就不发凭据。
	config := &tls.Config{ServerName: r.URL.Hostname()}
	if proxyRoots != nil {
		config.RootCAs = proxyRoots()
	}
	secure := tls.Client(conn, config)
	if err := secure.HandshakeContext(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	return secure, nil
}

func proxyAuthorization(u *url.URL) string {
	if u.User == nil {
		return ""
	}
	password, _ := u.User.Password()
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(u.User.Username()+":"+password))
}

// proxyStatus 向代理本身发一个请求，只关心它是否应答以及是否要求重新认证。
func proxyStatus(conn net.Conn, u *url.URL) (int, error) {
	request := "GET / HTTP/1.1\r\nHost: " + u.Host + "\r\nConnection: close\r\n"
	if auth := proxyAuthorization(u); auth != "" {
		request += "Proxy-Authorization: " + auth + "\r\n"
	}
	if _, err := io.WriteString(conn, request+"\r\n"); err != nil {
		return 0, err
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return 0, err
	}
	return resp.StatusCode, nil
}

// connectTunnel 经 HTTP 代理建立到 addr 的 CONNECT 隧道，同时返回代理应答的状态码。
func connectTunnel(conn net.Conn, addr string, u *url.URL) (net.Conn, int, error) {
	if strings.ContainsAny(addr, "\r\n") {
		return nil, unsent, fmt.Errorf("无效的隧道地址 %q", addr)
	}
	request := "CONNECT " + addr + " HTTP/1.1\r\nHost: " + addr + "\r\n"
	if auth := proxyAuthorization(u); auth != "" {
		request += "Proxy-Authorization: " + auth + "\r\n"
	}
	if _, err := io.WriteString(conn, request+"\r\n"); err != nil {
		return nil, unsent, err
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return nil, 0, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return &bufferedConn{Conn: conn, reader: reader}, resp.StatusCode, nil
	case http.StatusProxyAuthRequired:
		return nil, resp.StatusCode, &Error{Kind: AuthRejected, Err: errors.New(resp.Status)}
	default:
		return nil, resp.StatusCode, &Error{Kind: Denied, Err: errors.New(resp.Status)}
	}
}

// bufferedConn 先交还握手阶段随应答一起读到的数据。
type bufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}

func socks5Auth(conn net.Conn, user *url.Userinfo) error {
	methods := []byte{0x00}
	if user != nil {
		methods = append(methods, 0x02)
	}
	if _, err := conn.Write(append([]byte{0x05, byte(len(methods))}, methods...)); err != nil {
		return err
	}
	var reply [2]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return err
	}
	if reply[0] != 0x05 {
		return errors.New("应答不是 SOCKS5")
	}
	if reply[1] == 0x00 {
		return nil
	}
	if reply[1] == 0x02 && user != nil {
		password, _ := user.Password()
		request := append([]byte{0x01, byte(len(user.Username()))}, user.Username()...)
		request = append(request, byte(len(password)))
		request = append(request, password...)
		if _, err := conn.Write(request); err != nil {
			return err
		}
		var result [2]byte
		if _, err := io.ReadFull(conn, result[:]); err != nil {
			return err
		}
		if result[1] == 0x00 {
			return nil
		}
	}
	return &Error{Kind: AuthRejected, Err: errors.New("SOCKS5")}
}

var socks5Failure = [...]string{
	"", "general failure", "not allowed by ruleset", "network unreachable",
	"host unreachable", "connection refused", "TTL expired", "command not supported", "address type not supported",
}

// socks5Status 把 SOCKS5 应答码换算成含义相同的 HTTP 状态码，审计因此对两类代理使用同一种表示。
func socks5Status(code byte) int {
	switch code {
	case 0x00:
		return http.StatusOK
	case 0x02:
		return http.StatusForbidden
	case 0x06:
		return http.StatusGatewayTimeout
	}
	return http.StatusBadGateway
}

// socks5Connect 完成 SOCKS5 握手并请求到 addr 的通道，域名交给代理解析；同时返回应答对应的状态码。
func socks5Connect(conn net.Conn, addr string, user *url.Userinfo) (int, error) {
	if err := socks5Auth(conn, user); err != nil {
		return unsent, unreachable(err)
	}
	host, service, err := net.SplitHostPort(addr)
	if err != nil {
		return unsent, err
	}
	port, err := strconv.ParseUint(service, 10, 16)
	if err != nil || len(host) > 255 {
		return unsent, fmt.Errorf("无效的隧道地址 %q", addr)
	}
	request := []byte{0x05, 0x01, 0x00}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Is4() {
			request = append(request, 0x01)
		} else {
			request = append(request, 0x04)
		}
		request = append(request, ip.AsSlice()...)
	} else {
		request = append(request, 0x03, byte(len(host)))
		request = append(request, host...)
	}
	request = binary.BigEndian.AppendUint16(request, uint16(port))
	if _, err := conn.Write(request); err != nil {
		return unsent, err
	}
	var reply [4]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return 0, err
	}
	if reply[0] != 0x05 || reply[3] < 0x01 || reply[3] > 0x03 || reply[1] > 0x08 {
		return 0, errors.New("无效的 SOCKS5 应答")
	}
	var bound [258]byte
	size := map[byte]int{0x01: 4, 0x04: 16}[reply[3]]
	if reply[3] == 0x03 {
		if _, err := io.ReadFull(conn, bound[:1]); err != nil {
			return 0, err
		}
		size = 1 + int(bound[0])
	}
	if _, err := io.ReadFull(conn, bound[:size+2]); err != nil {
		return 0, err
	}
	status := socks5Status(reply[1])
	switch reply[1] {
	case 0x00:
		return status, nil
	case 0x01, 0x02, 0x07, 0x08:
		return status, &Error{Kind: Denied, Err: errors.New(socks5Failure[reply[1]])}
	}
	return status, fmt.Errorf("socks5: %s", socks5Failure[reply[1]])
}
