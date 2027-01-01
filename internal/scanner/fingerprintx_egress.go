package scanner

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"time"

	"cscan/internal/egress"

	"github.com/praetorian-inc/fingerprintx/pkg/plugins"
	fxhttp "github.com/praetorian-inc/fingerprintx/pkg/plugins/services/http"
	_ "github.com/praetorian-inc/fingerprintx/pkg/scan" // 注册全部插件
)

const (
	// fingerprintxProbeTimeout 单次插件探测的等待时间，取 fingerprintx CLI 的默认值。
	fingerprintxProbeTimeout = 2 * time.Second
	// maxProbeBytes 限制自有探测从目标读取的字节数。
	maxProbeBytes = 64 << 10
)

// errPluginPanic 表示插件解析目标响应时越界等异常。
var errPluginPanic = errors.New("插件无法解析响应")

// ownProbes 按插件名替换不能在进程内运行的插件：SSH 插件会绕过出口直连目标并尝试登录；
// HTTP(S) 插件不限量地读取、解压响应体并对全文做正则匹配，探测预算无法打断；
// JDWP 插件按目标声明的长度直接分配内存，最多 4GB。
var ownProbes = map[string]func(net.Conn, plugins.Target) (*plugins.Service, error){
	"ssh":  probeSSH,
	"jdwp": probeJDWP,
	"http": probeHTTP,
	"https": func(conn net.Conn, target plugins.Target) (*plugins.Service, error) {
		service, err := probeHTTP(conn, target)
		if err != nil {
			return nil, err
		}
		service.Protocol, service.TLS = plugins.ProtoHTTPS, true
		return service, nil
	},
}

// excludedPlugins 不参与进程内探测：旧版 Kafka 插件遇到特定应答会循环数十亿次，关闭连接也不能停止。
// 0.10 及以后的 Kafka 由新版插件识别。
var excludedPlugins = map[string]bool{"kafkaOld": true, "KafkaOldTLS": true}

// probeJDWP 只核对握手应答。
func probeJDWP(conn net.Conn, target plugins.Target) (*plugins.Service, error) {
	const handshake = "JDWP-Handshake"
	if _, err := io.WriteString(conn, handshake); err != nil {
		return nil, err
	}
	reply := make([]byte, len(handshake))
	if _, err := io.ReadFull(conn, reply); err != nil || string(reply) != handshake {
		return nil, err
	}
	return plugins.CreateServiceFrom(target, plugins.ServiceJDWP{}, false, "", plugins.TCP), nil
}

// probeSSH 只读取目标先发送的标识行。
func probeSSH(conn net.Conn, target plugins.Target) (*plugins.Service, error) {
	greeting := make([]byte, 4096)
	n, err := conn.Read(greeting)
	for _, line := range strings.Split(string(greeting[:n]), "\n") {
		if strings.HasPrefix(line, "SSH-") {
			return plugins.CreateServiceFrom(target, plugins.ServiceSSH{Banner: strings.TrimSpace(line)}, false, "", plugins.TCP), nil
		}
	}
	return nil, err
}

// probeHTTP 只读取状态行与响应头，页面内容由后续的指纹识别阶段获取。
func probeHTTP(conn net.Conn, target plugins.Target) (*plugins.Service, error) {
	request, err := http.NewRequest(http.MethodGet, "http://"+target.Address.String(), nil)
	if err != nil {
		return nil, err
	}
	if target.Host != "" {
		request.Host = target.Host
	}
	request.Header.Set("User-Agent", fxhttp.USERAGENT)
	if err := request.Write(conn); err != nil {
		return nil, err
	}
	response, err := http.ReadResponse(bufio.NewReader(io.LimitReader(conn, maxProbeBytes)), request)
	if err != nil {
		return nil, err
	}
	payload := plugins.ServiceHTTP{Status: response.Status, StatusCode: response.StatusCode, ResponseHeaders: response.Header}
	return plugins.CreateServiceFrom(target, payload, false, response.Header.Get("Server"), plugins.TCP), nil
}

// runPlugin 运行单个插件，wait 是每次读写的等待时间。插件解析的是目标可控的数据，异常只能影响当前探测，不能让 Worker 退出。
func runPlugin(ctx context.Context, conn net.Conn, plugin plugins.Plugin, target plugins.Target, wait time.Duration) (service *plugins.Service, err error) {
	defer func() {
		if r := recover(); r != nil {
			service, err = nil, fmt.Errorf("%s %w: %v", plugin.Name(), errPluginPanic, r)
		}
	}()
	// 插件不接收 ctx，预算耗尽或任务停止时关闭连接，使其读写失败后返回。
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	if probe, ok := ownProbes[plugin.Name()]; ok {
		if err := conn.SetDeadline(time.Now().Add(wait)); err != nil {
			return nil, err
		}
		return probe(conn, target)
	}
	return plugin.Run(conn, wait, target)
}

// tcpPlugins 与 tlsPlugins 按 Priority 排列，与 CLI 的探测顺序一致。
var (
	tcpPlugins = pluginsByPriority(plugins.Plugins[plugins.TCP])
	tlsPlugins = pluginsByPriority(plugins.Plugins[plugins.TCPTLS])
)

func pluginsByPriority(list []plugins.Plugin) []plugins.Plugin {
	sorted := make([]plugins.Plugin, 0, len(list))
	for _, plugin := range list {
		if !excludedPlugins[plugin.Name()] {
			sorted = append(sorted, plugin)
		}
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Priority() < sorted[j].Priority() })
	return sorted
}

var fingerprintxCiphers = func() []uint16 {
	ids := make([]uint16, 0, len(tls.CipherSuites())+len(tls.InsecureCipherSuites()))
	for _, suite := range append(tls.CipherSuites(), tls.InsecureCipherSuites()...) {
		ids = append(ids, suite.ID)
	}
	return ids
}()

func probeTLSConfig(serverName string) *tls.Config {
	return &tls.Config{ServerName: serverName, InsecureSkipVerify: true, MinVersion: tls.VersionTLS10, CipherSuites: fingerprintxCiphers}
}

// fingerprintThroughEgress 在进程内运行 fingerprintx 插件，连接经任务出口建立；
// 探测顺序与 CLI 的 SimpleScanTarget 一致：先按默认端口匹配，非快速模式再按是否支持 TLS 遍历全部插件。
// budget 是单个目标的探测总预算。未识别出服务且有插件异常时返回 errPluginPanic。
func fingerprintThroughEgress(ctx context.Context, host string, port int, budget time.Duration, fastMode bool) (*plugins.Service, error) {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	target, err := egressTarget(ctx, host, port)
	if err != nil {
		return nil, err
	}
	address := target.Address.String()
	targetAddr, _ := net.ResolveTCPAddr("tcp", address)
	dialTCP := func() (net.Conn, error) {
		conn, err := egress.DialTimeout(ctx, "tcp", address, fingerprintxProbeTimeout)
		if err != nil {
			return nil, err
		}
		// 插件用对端地址构造 Host 等协议字段，不能让它看到出口代理的地址。
		return &remoteAddrConn{Conn: conn, addr: targetAddr}, nil
	}
	dialTLS := func() (net.Conn, error) {
		conn, err := dialTCP()
		if err != nil {
			return nil, err
		}
		secure := tls.Client(conn, probeTLSConfig(target.Host))
		if err := secure.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, err
		}
		return secure, nil
	}
	var crashed error
	probe := func(dial func() (net.Conn, error), plugin plugins.Plugin) (*plugins.Service, bool) {
		conn, err := dial()
		if err != nil {
			return nil, false
		}
		defer conn.Close()
		result, err := runPlugin(ctx, conn, plugin, target, fingerprintxProbeTimeout)
		if errors.Is(err, errPluginPanic) {
			crashed = err
		}
		return result, result != nil && err == nil
	}

	// 先确认端口可达：出口或目标不可达时直接返回错误，而不是当作未识别。
	conn, err := dialTCP()
	if err != nil {
		return nil, err
	}
	conn.Close()

	priority := uint16(port)
	for _, plugin := range tcpPlugins {
		if plugin.PortPriority(priority) {
			if result, ok := probe(dialTCP, plugin); ok {
				return result, nil
			}
		}
	}
	secure, tlsErr := dialTLS()
	isTLS := tlsErr == nil
	if isTLS {
		secure.Close()
		for _, plugin := range tlsPlugins {
			if plugin.PortPriority(priority) {
				if result, ok := probe(dialTLS, plugin); ok {
					return result, nil
				}
			}
		}
	}
	if fastMode {
		return nil, crashed
	}
	if isTLS {
		for _, plugin := range tlsPlugins {
			if result, ok := probe(dialTLS, plugin); ok {
				return result, nil
			}
		}
		return nil, crashed
	}
	for _, plugin := range tcpPlugins {
		if result, ok := probe(dialTCP, plugin); ok {
			return result, nil
		}
	}
	return nil, crashed
}

// remoteAddrConn 把对端地址报告为目标而非出口代理。
type remoteAddrConn struct {
	net.Conn
	addr net.Addr
}

func (c *remoteAddrConn) RemoteAddr() net.Addr {
	if c.addr == nil {
		return c.Conn.RemoteAddr()
	}
	return c.addr
}

// egressTarget 解析目标的 IP（查询经任务出口），与 CLI 一致取首个地址并优先 IPv4 表示；域名保留在 Host 供 TLS SNI 使用。
func egressTarget(ctx context.Context, host string, port int) (plugins.Target, error) {
	ip := net.ParseIP(host)
	target := plugins.Target{}
	if ip == nil {
		ips, err := egress.LookupIP(ctx, host)
		if err != nil || len(ips) == 0 {
			return target, fmt.Errorf("域名 %s 无法解析", host)
		}
		ip = ips[0]
		target.Host = host
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return target, fmt.Errorf("无效地址 %s", host)
	}
	target.Address = netip.AddrPortFrom(addr, uint16(port))
	return target, nil
}

// applyService 把插件识别结果写回资产，字段语义与 CLI 的 JSON 输出一致。
func applyService(asset *Asset, service *plugins.Service) {
	if service.Protocol != "" {
		asset.Service = service.Protocol
	}
	if service.Version != "" {
		productInfo := service.Protocol + ":" + service.Version
		found := false
		for _, app := range asset.App {
			if app == productInfo {
				found = true
				break
			}
		}
		if !found {
			asset.App = append(asset.App, productInfo)
		}
	}
	metadata := string(service.Raw)
	if metadata != "" && metadata != "{}" && metadata != "null" {
		if asset.Banner != "" {
			asset.Banner += "\n" + metadata
		} else {
			asset.Banner = metadata
		}
	}
	asset.IsHTTP = IsHTTPService(asset.Service, asset.Port)
}
