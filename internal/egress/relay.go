package egress

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

// acceptRetry 接受连接失败（如文件描述符暂时耗尽）后的重试间隔。
const acceptRetry = 50 * time.Millisecond

// relay 外部工具与代理之间的本机转发端口。工具的连接不经过 Worker 的客户端，只能在这里观察：
// 字节原样转交，旁路识别首行用于审计。认证仍由工具与代理完成，端口本身不提供任何访问能力。
type relay struct {
	route       *Route
	listener    *net.TCPListener
	ctx         context.Context
	cancel      context.CancelFunc
	group       sync.WaitGroup
	unreachable sync.Once
}

// Relay 返回外部工具应使用的出口，以及工具退出后必须调用的清理函数。需要审计时出口指向本机转发端口，否则就是 r 本身。
func (r *Route) Relay(ctx context.Context, binary string) (*Route, func()) {
	// dnsx 只发解析请求，不审计的理由同 dohTransport。
	if r.AuditHTTP == nil || !auditable(ctx) || binary == "dnsx" {
		return r, func() {}
	}
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		// 审计是附加能力，不能因此中断扫描；工具仍经代理工作。
		logx.Errorf("[Egress] %s traffic will not be recorded, relay unavailable: %v", binary, err)
		return r, func() {}
	}
	u := *r.URL
	u.Host = listener.Addr().String()
	if u.Scheme == "https" {
		u.Scheme = "http" // 与代理之间的 TLS 由转发端建立并校验证书
	}
	l := &relay{route: r, listener: listener}
	l.ctx, l.cancel = context.WithCancel(ctx)
	l.group.Go(l.serve)
	return &Route{URL: &u}, l.stop
}

func (l *relay) serve() {
	for {
		tool, err := l.listener.AcceptTCP()
		switch {
		case err == nil:
			l.group.Go(func() { l.forward(tool) })
		case l.ctx.Err() != nil:
			return
		default:
			time.Sleep(acceptRetry)
		}
	}
}

// stop 关闭端口与所有仍打开的连接，返回时审计事件已全部产生。
func (l *relay) stop() {
	l.cancel()
	l.listener.Close()
	l.group.Wait()
}

func (l *relay) forward(tool *net.TCPConn) {
	defer tool.Close()
	dial, cancel := context.WithTimeout(l.ctx, Timeout)
	defer cancel()
	proxy, err := l.route.dialProxy(dial)
	if err != nil {
		// 工具只会看到连接被关闭，有的仍会正常退出，因此原因要留在日志里；错误可能带有代理证书中的文字，须转义。
		if l.ctx.Err() == nil {
			l.unreachable.Do(func() { logx.Errorf("[Egress] relay cannot reach the proxy: %q", err) })
		}
		return
	}
	proxy.SetDeadline(time.Time{})
	// 直接关闭 TLS 之下的连接：TLS 层的关闭要等写锁，代理停止读取时会一直等下去。
	raw := proxy
	if secure, ok := proxy.(*tls.Conn); ok {
		raw = secure.NetConn()
	}
	defer raw.Close()
	defer context.AfterFunc(l.ctx, func() {
		tool.Close()
		raw.Close()
	})()

	x := &exchange{record: l.route.AuditHTTP}
	defer x.close()
	requests, replies := bufio.NewReader(tool), bufio.NewReader(proxy)
	socks := isSocks(l.route.URL.Scheme)
	var answering sync.WaitGroup
	answering.Go(func() {
		if socks {
			x.socksReplies(tool, replies)
		}
		endReplies(tool, pump(tool, replies, x.received))
	})
	if socks {
		x.socksRequests(proxy, requests)
	}
	// 写代理失败时不急于断开：代理可能已经给出应答，由另一方向读完。
	if pump(proxy, requests, x.sent) != nil {
		raw.Close()
	}
	answering.Wait()
}

// endReplies 把代理侧的结束方式传给工具：异常断开时工具也看到复位，以免残缺的应答被当成完整的。
func endReplies(tool *net.TCPConn, err error) {
	if err == nil || errors.Is(err, io.EOF) {
		tool.CloseWrite()
		return
	}
	tool.SetLinger(0)
	tool.Close()
}

// pass 把 source 中接下来的 n 个字节作为一条消息原样转交。
func pass(destination io.Writer, source *bufio.Reader, n int) error {
	message, err := source.Peek(n)
	if err != nil {
		return err
	}
	if _, err = destination.Write(message); err != nil {
		return err
	}
	_, err = source.Discard(n)
	return err
}

// pump 原样转发直到一端关闭，每段数据在转交前先交给 observe。因 source 结束时返回其错误，因写不进 destination 时返回 nil。
func pump(destination io.Writer, source *bufio.Reader, observe func([]byte)) error {
	for {
		if _, err := source.Peek(1); err != nil {
			return err
		}
		chunk, _ := source.Peek(source.Buffered())
		observe(chunk)
		if pass(destination, source, len(chunk)) != nil {
			return nil
		}
	}
}

var (
	requestLine = regexp.MustCompile(`^([A-Za-z]{1,20}) (?:https?://|/|\*|\S+:\d+ HTTP/)`)
	statusLine  = regexp.MustCompile(`^HTTP/\d(?:\.\d)? +(\d{3})`)
)

// exchange 把一条连接上转发的内容还原为审计事件。HTTP/1 一问一答，只需识别每段数据开头的请求行与状态行，
// 内容不解析也不保留；识别不了的内容照常转发。
type exchange struct {
	record func(HTTPAuditEvent)

	mu      sync.Mutex
	method  string // 已发出、等待应答的请求
	started time.Time
	head    []byte          // 应答的开头，状态行可能分几段到达
	tunnel  *HTTPAuditEvent // 已建立、尚不知道承载什么的隧道
}

func (x *exchange) request(method string) {
	x.method, x.started = method, time.Now()
}

// reply 记录当前请求的应答。成功的隧道先留存：其中若是明文 HTTP，改按其中的请求记录。
func (x *exchange) reply(status int) {
	if x.method == "" {
		return
	}
	event := auditEvent(x.method, x.started, status)
	x.method = ""
	if event.Method == http.MethodConnect && status == http.StatusOK {
		x.tunnel = &event
		return
	}
	x.record(event)
}

// settle 记录不承载明文 HTTP 的隧道。
func (x *exchange) settle() {
	if x.tunnel != nil {
		x.record(*x.tunnel)
		x.tunnel = nil
	}
}

func (x *exchange) sent(p []byte) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.method != "" {
		return // 当前请求的正文
	}
	match := requestLine.FindSubmatch(p)
	if match == nil {
		x.settle()
		return
	}
	x.tunnel = nil
	x.request(string(match[1]))
}

func (x *exchange) received(p []byte) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.settle()
	if x.method == "" {
		return // 已有应答的正文
	}
	p = append(x.head, p...)
	x.head = nil
	for {
		match := statusLine.FindSubmatch(p)
		if match == nil {
			if len(p) < len("HTTP/1.1 200") {
				x.head = p
			} else {
				x.reply(0) // 不是 HTTP 应答，就此结束，不影响同一连接上后续的请求
			}
			return
		}
		status, _ := strconv.Atoi(string(match[1]))
		if status/100 != 1 || status == http.StatusSwitchingProtocols {
			x.reply(status)
			return
		}
		_, p, _ = bytes.Cut(p, []byte("\r\n\r\n")) // 1xx 只是中间应答
	}
}

func (x *exchange) close() {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.settle()
	x.reply(0)
}

// socksRequests 转交工具的问候、认证与连接请求。消息不完整或不认识时提前返回，余下内容由调用方继续转发。
func (x *exchange) socksRequests(proxy io.Writer, tool *bufio.Reader) {
	head, err := tool.Peek(2) // 版本、认证方式的个数
	if err != nil || pass(proxy, tool, 2+int(head[1])) != nil {
		return
	}
	if head, err = tool.Peek(2); err != nil {
		return
	}
	if head[0] == 0x01 { // 用户名密码认证
		end := 2 + int(head[1])
		if head, err = tool.Peek(end + 1); err != nil || pass(proxy, tool, end+1+int(head[end])) != nil {
			return
		}
	}
	size, command, err := socksMessage(tool)
	if err != nil {
		return
	}
	if command == 0x01 {
		x.mu.Lock()
		x.request(http.MethodConnect)
		x.mu.Unlock()
	}
	_ = pass(proxy, tool, size)
}

// socksReplies 转交代理的认证应答与连接结果，提前返回的情形同 socksRequests。
func (x *exchange) socksReplies(tool io.Writer, proxy *bufio.Reader) {
	head, err := proxy.Peek(2) // 版本、选定的认证方式
	if err != nil {
		return
	}
	authenticated := head[1] == 0x02
	if pass(tool, proxy, 2) != nil || authenticated && pass(tool, proxy, 2) != nil {
		return
	}
	size, code, err := socksMessage(proxy)
	if err != nil {
		return
	}
	x.mu.Lock()
	x.reply(socks5Status(code))
	x.mu.Unlock()
	_ = pass(tool, proxy, size)
}

// socksMessage 返回下一条连接请求或应答的长度，以及其中的命令或应答码；两者格式相同。
func socksMessage(source *bufio.Reader) (size int, code byte, err error) {
	head, err := source.Peek(5)
	if err != nil {
		return 0, 0, err
	}
	switch head[3] {
	case 0x01:
		size = 10
	case 0x03:
		size = 7 + int(head[4])
	case 0x04:
		size = 22
	default:
		return 0, 0, errors.New("无法识别的 SOCKS5 消息")
	}
	return size, head[1], nil
}
