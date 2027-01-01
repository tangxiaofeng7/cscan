package scanner

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"cscan/internal/egress"
	"cscan/pkg/geolocation"
	"cscan/pkg/utils"

	"github.com/zeromicro/go-zero/core/logx"
)

// PortScanner 端口扫描器
type PortScanner struct {
	BaseScanner
}

// NewPortScanner 创建端口扫描器
func NewPortScanner() *PortScanner {
	return &PortScanner{
		BaseScanner: BaseScanner{name: "portscan"},
	}
}

// PortScanOptions 端口扫描选项
type PortScanOptions struct {
	Tool              string `json:"tool"` // tcp, masscan, nmap, naabu
	Ports             string `json:"ports"`
	Rate              int    `json:"rate"`              // 每秒发送包数
	Timeout           int    `json:"timeout"`           // TCP/Masscan 工具自身超时（秒）；Naabu 不使用该字段
	TargetTimeout     int    `json:"targetTimeout"`     // 单个目标完整扫描上限（秒）
	ProbeTimeoutMs    int    `json:"probeTimeoutMs"`    // Naabu 单次端口探测等待时间（毫秒）
	Concurrent        int    `json:"concurrent"`        // 并发数
	PortThreshold     int    `json:"portThreshold"`     // 开放端口数量阈值
	ScanType          string `json:"scanType"`          // s=SYN, c=CONNECT
	SkipHostDiscovery bool   `json:"skipHostDiscovery"` // 跳过主机发现 (-Pn)
	ExcludeCDN        bool   `json:"excludeCDN"`        // 排除 CDN/WAF (-ec)
	ExcludeHosts      string `json:"excludeHosts"`      // 排除的目标
	Retries           int    `json:"retries"`           // 重试次数
	WarmUpTime        int    `json:"warmUpTime"`        // 扫描阶段间等待时间(秒)
	Workers           int    `json:"workers"`           // Naabu 内部工作线程
	Verify            bool   `json:"verify"`            // TCP 验证
}

// Validate 验证 PortScanOptions 配置是否有效
// 实现 ScannerOptions 接口
func (o *PortScanOptions) Validate() error {
	if o.Tool != "" && o.Tool != "tcp" && o.Tool != "masscan" && o.Tool != "nmap" && o.Tool != "naabu" {
		return fmt.Errorf("tool must be one of: tcp, masscan, nmap, naabu, got %s", o.Tool)
	}
	if o.Rate < 0 {
		return fmt.Errorf("rate must be non-negative, got %d", o.Rate)
	}
	if o.Timeout < 0 {
		return fmt.Errorf("timeout must be non-negative, got %d", o.Timeout)
	}
	if o.TargetTimeout < 0 {
		return fmt.Errorf("targetTimeout must be non-negative, got %d", o.TargetTimeout)
	}
	if o.ProbeTimeoutMs < 0 {
		return fmt.Errorf("probeTimeoutMs must be non-negative, got %d", o.ProbeTimeoutMs)
	}
	if o.Concurrent < 0 {
		return fmt.Errorf("concurrent must be non-negative, got %d", o.Concurrent)
	}
	if o.PortThreshold < 0 {
		return fmt.Errorf("portThreshold must be non-negative, got %d", o.PortThreshold)
	}
	if o.Retries < 0 {
		return fmt.Errorf("retries must be non-negative, got %d", o.Retries)
	}
	if o.WarmUpTime < 0 {
		return fmt.Errorf("warmUpTime must be non-negative, got %d", o.WarmUpTime)
	}
	if o.Workers < 0 {
		return fmt.Errorf("workers must be non-negative, got %d", o.Workers)
	}
	if o.ScanType != "" && o.ScanType != "s" && o.ScanType != "c" {
		return fmt.Errorf("scanType must be 's' or 'c', got %s", o.ScanType)
	}
	return nil
}

// defaultPortProbeTimeoutSeconds 单次端口探测的默认超时；零超时等于无限等待
const defaultPortProbeTimeoutSeconds = 5

// Scan 执行端口扫描
func (s *PortScanner) Scan(ctx context.Context, config *ScanConfig) (*ScanResult, error) {
	opts, ok := config.Options.(*PortScanOptions)
	if !ok {
		opts = &PortScanOptions{
			Ports:      "21,22,23,25,80,443,3306,3389,6379,8080",
			Timeout:    defaultPortProbeTimeoutSeconds,
			Concurrent: 1,
		}
	}
	if err := opts.Validate(); err != nil {
		return nil, fmt.Errorf("invalid port scan options: %w", err)
	}
	// 零超时等于无限等待：配置未给出时回落到默认值，不修改调用方的选项对象
	if opts.Timeout <= 0 {
		normalized := *opts
		normalized.Timeout = defaultPortProbeTimeoutSeconds
		opts = &normalized
	}

	logFn := func(level, format string, args ...interface{}) {
		if config.TaskLogger != nil {
			config.TaskLogger(level, format, args...)
			return
		}
		switch level {
		case "ERROR", "WARN":
			logx.Errorf(format, args...)
		case "DEBUG":
			logx.Debugf(format, args...)
		default:
			logx.Infof(format, args...)
		}
	}

	logFn("INFO", "PortScanner(CLI): Scan start target=%s opts={tool:%s ports:%s timeout:%d concurrent:%d}",
		config.Target, opts.Tool, opts.Ports, opts.Timeout, opts.Concurrent)

	// 解析目标
	targetParseResult := ParsePortScanTargets(config.Target, config.Targets)
	dropped := LogTruncatedTargets(logFn, targetParseResult)

	logFn("INFO", "PortScanner(CLI): parsed targets: withoutPort=%d withPort=%d", len(targetParseResult.WithoutPort), len(targetParseResult.WithPort))

	var cleanTargets []string
	seenHost := make(map[string]bool)

	for _, host := range targetParseResult.WithoutPort {
		if !seenHost[host] {
			seenHost[host] = true
			cleanTargets = append(cleanTargets, host)
		}
	}

	// 解析配置自带的端口
	ports := parsePorts(opts.Ports)
	portSet := make(map[int]bool)
	for _, p := range ports {
		portSet[p] = true
	}

	// 合并附带口
	for _, taskWithPort := range targetParseResult.WithPort {
		if !seenHost[taskWithPort.Host] {
			seenHost[taskWithPort.Host] = true
			cleanTargets = append(cleanTargets, taskWithPort.Host)
		}
		if !portSet[taskWithPort.Port] {
			portSet[taskWithPort.Port] = true
			ports = append(ports, taskWithPort.Port)
		}
	}

	targets := cleanTargets
	opts.Ports = portsToString(ports)

	logFn("INFO", "PortScanner(CLI): final targets=%d ports=%d", len(targets), len(ports))

	// 执行扫描
	found, err := s.scanPorts(ctx, targets, ports, opts, connectProbe(opts.Timeout))
	if err != nil {
		return nil, err
	}
	found.report("端口扫描", logFn)

	logFn("INFO", "PortScanner(CLI): scan completed, found %d open ports", len(found.assets))

	diagnostic := TruncationDiagnostic("portscan", len(targets), dropped)
	if egress.FromContext(ctx) != nil {
		diagnostic = found.diagnostic(ctx, len(targets))
		ApplyTruncation(diagnostic, dropped)
	}
	return &ScanResult{
		MainTaskId: config.MainTaskId,
		Assets:     found.assets,
		Diagnostic: diagnostic,
	}, nil
}

const (
	minConfirmConcurrency = 5
	maxConfirmConcurrency = 50
)

// portProbe 判定单个端口。
type portProbe func(ctx context.Context, host string, port int) PortIdentifyResult

// connectProbe 先连接端口再按需核实，timeoutSec 是单次连接的等待秒数。
func connectProbe(timeoutSec int) portProbe {
	return func(ctx context.Context, host string, port int) PortIdentifyResult {
		return probeThroughEgress(ctx, host, port, timeoutSec)
	}
}

var errProxyLost = errors.New("代理未受理连接（不可用或超过其并发限制）")

// connectScan 进程内端口扫描的结果。
type connectScan struct {
	assets     []*Asset
	silent     int      // 代理应答成功但目标没有返回数据的端口数
	expired    int      // 连接超时的端口数
	lost       int      // 因代理未受理连接而没有结论的端口数
	unresolved []string // 无法解析、不能确认是否属于排除目标而跳过的域名
}

// report 说明没有按开放或关闭下结论的端口，subject 是日志中的目标或阶段名。
func (r connectScan) report(subject string, logFn func(level, format string, args ...interface{})) {
	if r.silent > 0 {
		logFn("WARN", "%s：%s", subject, unansweredNotice(len(r.assets), r.silent))
	}
	if r.lost > 0 {
		logFn("ERROR", "%s：%v，%d 个端口没有结论", subject, errProxyLost, r.lost)
	}
	if len(r.unresolved) > 0 {
		logFn("ERROR", "%s：无法解析 %s，不能确认是否属于排除目标，已跳过", subject, strings.Join(r.unresolved, "，"))
	}
}

// failure 返回使部分端口没有结论的原因，nil 表示全部已有结论。
func (r connectScan) failure() error {
	switch {
	case r.lost > 0:
		return errProxyLost
	case len(r.unresolved) > 0:
		return errors.New("目标无法解析")
	}
	return nil
}

// diagnostic 没有结论的端口须写进诊断，不设诊断会被上层当作扫描完成。
func (r connectScan) diagnostic(ctx context.Context, targets int) *ScanDiagnostic {
	diagnostic := masscanDiagnostic(ctx, targets, true, len(r.assets), r.failure())
	diagnostic.Phase = "portscan"
	return diagnostic
}

// scanPorts 在进程内用 probe 逐个判定目标的端口。外部工具自行跳过排除目标，经出口代替它们时须在连接之前剔除。
func (s *PortScanner) scanPorts(ctx context.Context, targets []string, ports []int, opts *PortScanOptions, probe portProbe) (connectScan, error) {
	var found connectScan
	var allowed []string
	var mu sync.Mutex
	var wg sync.WaitGroup

	route := egress.FromContext(ctx)
	var excluded *utils.BlacklistMatcher
	if route != nil {
		var err error
		if excluded, err = utils.NewExcludeHostsMatcher(opts.ExcludeHosts); err != nil {
			return found, fmt.Errorf("排除目标无效: %w", err)
		}
	}
	isExcluded := func(host string) bool { return excluded != nil && excluded.IsBlacklisted(host) }

	// 预先解析域名的 IP 和地理位置（避免每个端口重复解析）
	type targetInfo struct {
		target string
		ipv4   []IPInfo
		ipv6   []IPInfo
	}
	targetIPMap := make(map[string]*targetInfo)
	for _, target := range targets {
		if isExcluded(target) {
			continue
		}
		if utils.IsIPAddress(target) {
			allowed = append(allowed, target)
			// 目标本身就是 IP
			locStr, _ := ipLocator.Locate(target)
			location := geolocation.NormalizeLocation(locStr)
			if strings.Contains(target, ":") {
				targetIPMap[target] = &targetInfo{target: target, ipv6: []IPInfo{{IP: target, Location: location}}}
			} else {
				targetIPMap[target] = &targetInfo{target: target, ipv4: []IPInfo{{IP: target, Location: location}}}
			}
			continue
		}
		// 域名：DNS 解析
		ips, err := egress.LookupIP(ctx, target)
		if excluded != nil && len(ips) == 0 {
			found.unresolved = append(found.unresolved, target)
			continue
		}
		if slices.ContainsFunc(ips, func(ip net.IP) bool { return isExcluded(ip.String()) }) {
			continue
		}
		allowed = append(allowed, target)
		if err != nil || len(ips) == 0 {
			continue
		}
		info := &targetInfo{target: target}
		for _, ip := range ips {
			if ip4 := ip.To4(); ip4 != nil {
				locStr, _ := ipLocator.Locate(ip4.String())
				location := geolocation.NormalizeLocation(locStr)
				info.ipv4 = append(info.ipv4, IPInfo{IP: ip4.String(), Location: location})
			} else {
				locStr, _ := ipLocator.Locate(ip.String())
				location := geolocation.NormalizeLocation(locStr)
				info.ipv6 = append(info.ipv6, IPInfo{IP: ip.String(), Location: location})
			}
		}
		targetIPMap[target] = info
	}

	concurrent := min(max(opts.Concurrent, 1), 5)
	if route != nil {
		// 连接数由出口统一限制；需要核实的端口大多在等待目标应答，按配置的线程数同时进行。
		concurrent = min(max(opts.Concurrent, minConfirmConcurrency), maxConfirmConcurrency)
		ports = commonPortsFirst(ports)
	}

	// 创建任务通道
	taskChan := make(chan struct {
		target string
		port   int
	}, concurrent)

	// 启动工作协程
	for i := 0; i < concurrent; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for task := range taskChan {
				select {
				case <-ctx.Done():
					return
				default:
					result := probe(ctx, task.target, task.port)
					mu.Lock()
					switch {
					case result.Outcome == PortOpen:
						asset := &Asset{
							Authority: utils.BuildTargetWithPort(task.target, task.port),
							Host:      task.target,
							Port:      task.port,
							Category:  getCategory(task.target),
						}
						// 填充预解析的 IP 和地理位置
						if info, ok := targetIPMap[task.target]; ok {
							asset.IPV4 = info.ipv4
							asset.IPV6 = info.ipv6
						}
						found.assets = append(found.assets, asset)
					case result.ErrorCode == NmapReasonNoAnswer:
						found.silent++
					case result.ErrorCode == NmapReasonTimeout:
						found.expired++
					case result.ErrorCode == NmapReasonEgressFailure:
						found.lost++
					}
					mu.Unlock()
				}
			}
		}()
	}

	// 分发任务
	for _, target := range allowed {
		for _, port := range ports {
			select {
			case <-ctx.Done():
				close(taskChan)
				wg.Wait()
				return found, nil
			case taskChan <- struct {
				target string
				port   int
			}{target, port}:
			}
		}
	}

	close(taskChan)
	wg.Wait()

	// 代理受理连接后不再答复时，端口同样等到超时，看起来与目标丢弃数据包无异。
	if route != nil && found.expired > 0 && !proxyAnswers(ctx, route) && ctx.Err() == nil {
		found.lost += found.expired
	}
	return found, nil
}

// isPortOpen 检查端口是否开放
func isPortOpen(host string, port int, timeout int) bool {
	address := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	conn, err := net.DialTimeout("tcp", address, time.Duration(timeout)*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}
