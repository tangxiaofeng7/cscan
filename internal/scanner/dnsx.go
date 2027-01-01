package scanner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"cscan/internal/egress"
	"cscan/pkg/geolocation"
	"cscan/pkg/utils"

	"github.com/zeromicro/go-zero/core/logx"
)

// DnsxScanner DNS 查询扫描器 (CLI 模式)
type DnsxScanner struct {
	BaseScanner
	executor *CmdExecutor
}

// NewDnsxScanner 创建 Dnsx 扫描器
func NewDnsxScanner() *DnsxScanner {
	return &DnsxScanner{
		BaseScanner: BaseScanner{name: "dnsx"},
		executor:    NewExecutorForTool("dnsx"),
	}
}

// DnsxOptions DNS 扫描选项
type DnsxOptions struct {
	Timeout        int             `json:"timeout"`
	Retries        int             `json:"retries"`
	Resolvers      []string        `json:"resolvers"`
	WildcardIPs    map[string]bool `json:"wildcardIPs"`
	WildcardFilter bool            `json:"wildcardFilter"`
}

// Validate 验证配置
func (o *DnsxOptions) Validate() error {
	if o.Timeout < 0 {
		return fmt.Errorf("timeout must be non-negative, got %d", o.Timeout)
	}
	if o.Retries < 0 {
		return fmt.Errorf("retries must be non-negative, got %d", o.Retries)
	}
	return nil
}

// DnsxResult dnsx CLI JSON 输出（dnsx v1.3.1 序列化 retryabledns.DNSData：resolver 是数组）
type DnsxResult struct {
	Host     string   `json:"host"`
	A        []string `json:"a,omitempty"`
	AAAA     []string `json:"aaaa,omitempty"`
	CNAME    []string `json:"cname,omitempty"`
	Resolver []string `json:"resolver,omitempty"`
}

// Scan 执行 DNS 查询
func (s *DnsxScanner) Scan(ctx context.Context, config *ScanConfig) (*ScanResult, error) {
	result := &ScanResult{
		MainTaskId: config.MainTaskId,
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

	opts := &DnsxOptions{
		Timeout: 5,
		Retries: 1,
	}
	if config.Options != nil {
		if o, ok := config.Options.(*DnsxOptions); ok {
			opts = o
		}
	}

	var domains []string
	if len(config.Targets) > 0 {
		domains = config.Targets
	} else if config.Target != "" {
		domains = strings.Split(config.Target, "\n")
	}
	filtered := domains[:0]
	for _, d := range domains {
		d = strings.TrimSpace(d)
		if d != "" {
			filtered = append(filtered, d)
		}
	}
	domains = filtered

	if len(domains) == 0 {
		return result, nil
	}

	// 并发 Worker Pool：每个域名一个 dnsx 进程，完成一个补一个
	concurrency := config.WorkerConcurrency
	if concurrency <= 0 {
		concurrency = 1
	}
	if concurrency > 5 {
		concurrency = 5
	}
	if concurrency > len(domains) {
		concurrency = len(domains)
	}
	logFn("INFO", "Dnsx(CLI): scanning %d domains with %d workers", len(domains), concurrency)

	type queryResult struct {
		assets []*Asset
		domain string
		err    error
	}
	targetChan := make(chan string, len(domains))
	resultChan := make(chan queryResult, len(domains))
	var scanWg sync.WaitGroup

	for i := 0; i < concurrency; i++ {
		scanWg.Add(1)
		go func() {
			defer scanWg.Done()
			for domain := range targetChan {
				select {
				case <-ctx.Done():
					resultChan <- queryResult{domain: domain, err: ctx.Err()}
					return
				default:
				}
				assets, err := s.querySingleDomain(ctx, domain, opts, logFn)
				resultChan <- queryResult{assets: assets, domain: domain, err: err}
			}
		}()
	}

dispatch:
	for _, domain := range domains {
		select {
		case <-ctx.Done():
			break dispatch
		case targetChan <- domain:
		}
	}
	close(targetChan)

	go func() {
		scanWg.Wait()
		close(resultChan)
	}()

	var allAssets []*Asset
	for res := range resultChan {
		if res.err != nil {
			logFn("ERROR", "Dnsx: query error for %s: %v", res.domain, res.err)
			continue
		}
		allAssets = append(allAssets, res.assets...)
	}

	result.Assets = allAssets
	return result, nil
}

// dnsxSingleDomainArgs builds the dnsx arguments for one domain supplied through listPath.
func dnsxSingleDomainArgs(listPath string, opts *DnsxOptions) []string {
	args := []string{
		"-json",
		"-silent",
		"-a", "-aaaa",
		"-cname",
		"-timeout", fmt.Sprintf("%d", opts.Timeout),
		"-retry", fmt.Sprintf("%d", opts.Retries),
		"-disable-update-check",
		"-l", listPath,
	}
	if len(opts.Resolvers) > 0 {
		args = append(args, "-r", strings.Join(opts.Resolvers, ","))
	}
	return args
}

func (s *DnsxScanner) querySingleDomain(ctx context.Context, domain string, opts *DnsxOptions, logFn func(level, format string, args ...interface{})) ([]*Asset, error) {
	// The domain goes through a list file: dnsx would parse a leading '-' in a
	// positional argument as one of its own options.
	tmpFile, err := os.CreateTemp("", "dnsx-*.txt")
	if err != nil {
		return nil, err
	}
	if _, err := tmpFile.WriteString(domain + "\n"); err != nil {
		logFn("ERROR", "[Dnsx] write tmpfile failed: %v", err)
		tmpFile.Close()
		return nil, err
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()
	defer os.Remove(tmpPath)

	args := dnsxSingleDomainArgs(tmpPath, opts)

	logFn("INFO", "[Dnsx] CLI: domain=%s resolvers=%d", domain, len(opts.Resolvers))

	res, err := s.executor.Execute(ctx, args, ExecuteOpts{
		Timeout: time.Duration(opts.Timeout+10) * time.Second,
		LogFn:   logFn,
	})
	if err != nil {
		logFn("DEBUG", "[Dnsx] execution error domain=%s err=%v", domain, err)
		s.executor.LogResult("Dnsx: "+domain, res, err)
		return nil, fmt.Errorf("dnsx execution for %s: %w", domain, err)
	}

	var assets []*Asset
	ipLocator := geolocation.NewIPLocator()

	scanner := newLineScanner(res.Stdout)
	lineCount := 0
	parseFailCount := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		lineCount++
		var dr DnsxResult
		if err := json.Unmarshal([]byte(line), &dr); err != nil {
			parseFailCount++
			logFn("DEBUG", "[Dnsx] JSON parse failed line=%d: %v, line=%s", lineCount, err, line)
			continue
		}
		if dr.Host == "" {
			continue
		}

		asset := &Asset{
			Authority: dr.Host,
			Host:      dr.Host,
			Category:  "domain",
		}

		for _, ipStr := range dr.A {
			appendIPInfo(asset, ipStr, ipLocator)
		}
		for _, ipStr := range dr.AAAA {
			appendIPInfo(asset, ipStr, ipLocator)
		}

		if len(dr.CNAME) > 0 {
			asset.CName = strings.TrimSuffix(dr.CNAME[0], ".")
		}

		assets = append(assets, asset)
	}

	logFn("DEBUG", "[Dnsx] domain=%s: lines=%d parseFail=%d assets=%d", domain, lineCount, parseFailCount, len(assets))
	return assets, nil
}

// runDnsxLookup 将域名写入临时文件后调用 dnsx CLI，解析每行 JSON 为 DnsxResult；
// 出口不支持 dnsx 时改为进程内经出口解析。
func (s *DnsxScanner) runDnsxLookup(ctx context.Context, domains []string, timeoutSec int) ([]DnsxResult, error) {
	if !egress.CanLaunch(ctx, "dnsx") {
		return resolveThroughEgress(ctx, domains)
	}
	tmpFile, err := os.CreateTemp("", "dnsx-*.txt")
	if err != nil {
		return nil, err
	}
	for _, d := range domains {
		if _, err := tmpFile.WriteString(d + "\n"); err != nil {
			logx.Errorf("[Dnsx] write tmpfile failed: %v", err)
			tmpFile.Close()
			return nil, err
		}
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()
	defer os.Remove(tmpPath)

	args := []string{
		"-l", tmpPath,
		"-json",
		"-silent",
		"-a",
		"-timeout", "5",
		"-retry", "1",
		"-disable-update-check",
	}

	res, err := s.executor.Execute(ctx, args, ExecuteOpts{Timeout: time.Duration(timeoutSec) * time.Second})
	if err != nil {
		return nil, err
	}

	var results []DnsxResult
	scanner := newLineScanner(res.Stdout)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var dr DnsxResult
		if err := json.Unmarshal([]byte(line), &dr); err != nil {
			continue
		}
		results = append(results, dr)
	}

	return results, nil
}

// resolveThroughEgress 在进程内并发解析域名，查询经任务出口发出；dnsx 只支持 SOCKS5 代理，HTTP 出口下用它代替 dnsx。
// 无法解析的域名不产生结果，与 dnsx 的输出语义一致。
func resolveThroughEgress(ctx context.Context, domains []string) ([]DnsxResult, error) {
	const concurrent = 50
	results := make([]DnsxResult, len(domains))
	var wg sync.WaitGroup
	sem := make(chan struct{}, concurrent)
	for i, domain := range domains {
		select {
		case <-ctx.Done():
			wg.Wait()
			return nil, ctx.Err()
		case sem <- struct{}{}:
		}
		wg.Add(1)
		go func(i int, domain string) {
			defer wg.Done()
			defer func() { <-sem }()
			ips, err := egress.LookupIP(ctx, domain)
			if err != nil || len(ips) == 0 {
				return
			}
			result := DnsxResult{Host: domain}
			for _, ip := range ips {
				if ip4 := ip.To4(); ip4 != nil {
					result.A = append(result.A, ip4.String())
				} else {
					result.AAAA = append(result.AAAA, ip.String())
				}
			}
			if cname, err := egress.LookupCNAME(ctx, domain); err == nil && cname != domain+"." {
				result.CNAME = []string{cname}
			}
			results[i] = result
		}(i, domain)
	}
	wg.Wait()
	resolved := results[:0]
	for _, result := range results {
		if result.Host != "" {
			resolved = append(resolved, result)
		}
	}
	return resolved, nil
}

// resolvedHost 一个主机的解析结果：全部地址与首个 CNAME 目标
type resolvedHost struct {
	IPs   []string
	CNAME string
}

// dnsxBatchResolve 批量解析域名并返回 host→IP：dnsx 可经出口工作时交给 dnsx，否则在进程内经出口解析。
// timeout 是整批的总时限。
func dnsxBatchResolve(ctx context.Context, hosts []string, resolvers string, timeoutPerHost, retries int, timeout time.Duration) (map[string][]string, error) {
	answers, err := dnsxBatchAnswers(ctx, hosts, resolvers, timeoutPerHost, retries, timeout, false)
	if err != nil {
		return nil, err
	}
	resolved := make(map[string][]string, len(answers))
	for host, answer := range answers {
		if len(answer.IPs) > 0 {
			resolved[host] = answer.IPs
		}
	}
	return resolved, nil
}

// parseDnsxLine 解析 dnsx -json 的一行输出（a/aaaa/cname 数组）。
func parseDnsxLine(line string) (string, resolvedHost, bool) {
	var dr DnsxResult
	if err := json.Unmarshal([]byte(line), &dr); err != nil || dr.Host == "" {
		return "", resolvedHost{}, false
	}
	answer := resolvedHost{IPs: append(append([]string(nil), dr.A...), dr.AAAA...)}
	if len(dr.CNAME) > 0 {
		answer.CNAME = strings.TrimSuffix(dr.CNAME[0], ".")
	}
	if len(answer.IPs) == 0 && answer.CNAME == "" {
		return dr.Host, answer, false
	}
	return dr.Host, answer, true
}

// dnsxBatchAnswers 批量解析域名并返回 host→{IP, CNAME}：dnsx 可经出口工作时交给 dnsx，否则在进程内经出口解析。
// queryCNAME 时追加 CNAME 查询，只有 CNAME（如悬空记录）的主机也会出现在结果中。timeout 是整批的总时限；
// 超时前已解析出的主机仍然返回，只有任务取消才丢弃整批结果。
func dnsxBatchAnswers(ctx context.Context, hosts []string, resolvers string, timeoutPerHost, retries int, timeout time.Duration, queryCNAME bool) (map[string]resolvedHost, error) {
	if !egress.CanLaunch(ctx, "dnsx") {
		logx.Slowf("[Dnsx] egress cannot carry dnsx, resolving %d hosts in-process", len(hosts))
		results, err := resolveThroughEgress(ctx, hosts)
		if err != nil {
			return nil, err
		}
		answers := make(map[string]resolvedHost, len(results))
		for _, result := range results {
			answer := resolvedHost{IPs: append(append([]string(nil), result.A...), result.AAAA...)}
			if len(result.CNAME) > 0 {
				answer.CNAME = strings.TrimSuffix(result.CNAME[0], ".")
			}
			answers[result.Host] = answer
		}
		return answers, nil
	}
	tmpFile, err := os.CreateTemp("", "dnsx-batch-*.txt")
	if err != nil {
		return nil, fmt.Errorf("create targets file: %w", err)
	}
	for _, host := range hosts {
		tmpFile.WriteString(host + "\n")
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()
	defer os.Remove(tmpPath)

	args := []string{
		"-l", tmpPath,
		"-json",
		"-silent",
		"-a", "-aaaa",
		"-timeout", strconv.Itoa(timeoutPerHost),
		"-retry", strconv.Itoa(retries),
		"-disable-update-check",
	}
	if queryCNAME {
		args = append(args, "-cname")
	}
	if resolvers != "" {
		args = append(args, "-r", resolvers)
	}
	executor := NewCmdExecutor(ToolConfigs["dnsx"].BinaryName, ToolConfigs["dnsx"].MemoryLimitMB, ToolConfigs["dnsx"].DefaultTimeout)
	res, err := executor.Execute(ctx, args, ExecuteOpts{Timeout: timeout})
	if err != nil {
		executor.LogResult("dnsx batch resolve", res, err)
		if ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("dnsx execution: %w", err)
		}
		logx.Slowf("[Dnsx] batch resolve timed out after %v, keeping the hosts resolved so far", timeout)
	}
	answers := make(map[string]resolvedHost)
	scanner := newLineScanner(res.Stdout)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if host, answer, ok := parseDnsxLine(line); ok {
			answers[host] = answer
		}
	}
	return answers, nil
}

// DetectWildcard 检测泛解析（使用 dnsx CLI）
func (s *DnsxScanner) DetectWildcard(ctx context.Context, domain string) map[string]bool {
	wildcardIPs := make(map[string]bool)

	testSubdomains := []string{
		fmt.Sprintf("wildcard-test-%d.%s", utils.RandomInt(100000, 999999), domain),
		fmt.Sprintf("random-%d.%s", utils.RandomInt(100000, 999999), domain),
		fmt.Sprintf("nonexistent-%d.%s", utils.RandomInt(100000, 999999), domain),
	}
	logx.Debugf("[Dnsx] DetectWildcard domain=%s tests=%v", domain, testSubdomains)

	results, err := s.runDnsxLookup(ctx, testSubdomains, 30)
	if err != nil {
		logx.Debugf("[Dnsx] DetectWildcard error domain=%s err=%v", domain, err)
		return wildcardIPs
	}
	for _, dr := range results {
		for _, ip := range dr.A {
			wildcardIPs[ip] = true
		}
	}
	logx.Debugf("[Dnsx] DetectWildcard domain=%s: wildcardIPs=%v", domain, wildcardIPs)

	return wildcardIPs
}

// Lookup DNS 查询单个域名
func (s *DnsxScanner) Lookup(ctx context.Context, domain string) ([]string, error) {
	results, err := s.runDnsxLookup(ctx, []string{domain}, 15)
	if err != nil {
		return nil, err
	}

	var ips []string
	for _, dr := range results {
		ips = append(ips, dr.A...)
	}

	return ips, nil
}
