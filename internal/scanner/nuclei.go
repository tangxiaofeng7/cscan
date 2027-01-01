package scanner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"cscan/pkg/mapping"
	"cscan/pkg/utils"

	"github.com/zeromicro/go-zero/core/logx"
	"gopkg.in/yaml.v3"
)

// VulEvidence 漏洞证据结构体
type VulEvidence struct {
	MatcherName       string   `json:"matcherName"`
	ExtractedResults  []string `json:"extractedResults"`
	CurlCommand       string   `json:"curlCommand"`
	Request           string   `json:"request"`
	Response          string   `json:"response"`
	ResponseTruncated bool     `json:"responseTruncated"`
}

func CollectEvidence(request, response, matcherName string, extractedResults, curlCommand []string) *VulEvidence {
	truncated := false
	resp := response
	if len(resp) > MaxResponseSize {
		resp = resp[:MaxResponseSize]
		truncated = true
	}
	return &VulEvidence{
		MatcherName:       matcherName,
		ExtractedResults:  extractedResults,
		CurlCommand:       strings.Join(curlCommand, "\n"),
		Request:           request,
		Response:          resp,
		ResponseTruncated: truncated,
	}
}

// MaxResponseSize 响应内容最大存储大小 (10KB)
const MaxResponseSize = 10 * 1024

const (
	// DefaultNucleiRequestTimeoutSeconds 是 nuclei 单次网络请求的默认等待时间。
	DefaultNucleiRequestTimeoutSeconds = 10
	// DefaultNucleiTargetTimeoutSeconds 是单个目标完整漏洞扫描的默认硬上限。
	DefaultNucleiTargetTimeoutSeconds = 600
)

// NucleiResultEvent 对应 nuclei CLI -jsonl 输出的 JSON 行结构
type NucleiResultEvent struct {
	TemplateID       string             `json:"template-id"`
	TemplateURL      string             `json:"template-url"`
	TemplatePath     string             `json:"template-path"`
	Type             string             `json:"type"`
	Host             string             `json:"host"`
	Port             string             `json:"port"`
	Scheme           string             `json:"scheme"`
	URL              string             `json:"url"`
	MatchedAt        string             `json:"matched-at"`
	MatcherStatus    bool               `json:"matcher-status"`
	MatcherName      string             `json:"matcher-name"`
	Timestamp        string             `json:"timestamp"`
	IP               string             `json:"ip"`
	CurlCommand      string             `json:"curl-command"`
	Request          string             `json:"request"`
	Response         string             `json:"response"`
	ExtractedResults []string           `json:"extracted-results"`
	Info             NucleiTemplateInfo `json:"info"`
	Template         struct {
		ID   string             `json:"id"`
		Info NucleiTemplateInfo `json:"info"`
	} `json:"template,omitempty"`
}

type NucleiTemplateInfo struct {
	Name           string   `json:"name"`
	Author         []string `json:"author"`
	Tags           []string `json:"tags"`
	Severity       string   `json:"severity"`
	Description    string   `json:"description"`
	Reference      []string `json:"reference"`
	Remediation    string   `json:"remediation"`
	Classification *struct {
		CveID     []string `json:"cve-id"`
		CweID     []string `json:"cwe-id"`
		CvssScore float64  `json:"cvss-score"`
	} `json:"classification,omitempty"`
	SeverityHolder struct {
		Severity string `json:"severity"`
	} `json:"severity_holder,omitempty"`
}

// NucleiScanner Nuclei扫描器 (CLI 模式)
type NucleiScanner struct {
	BaseScanner
	executor *CmdExecutor
}

// NewNucleiScanner 创建 Nuclei 扫描器
func NewNucleiScanner() *NucleiScanner {
	return &NucleiScanner{
		BaseScanner: BaseScanner{name: "nuclei"},
		executor:    NewExecutorForTool("nuclei"),
	}
}

// NucleiOptions Nuclei扫描选项
type NucleiOptions struct {
	Templates        []string            `json:"templates"`
	Tags             []string            `json:"tags"`
	Severity         string              `json:"severity"`
	ExcludeTags      []string            `json:"excludeTags"`
	ExcludeTemplates []string            `json:"excludeTemplates"`
	RateLimit        int                 `json:"rateLimit"`
	Concurrency      int                 `json:"concurrency"`
	Timeout          int                 `json:"timeout"`       // nuclei 单次请求超时（秒），传给 CLI -timeout
	TargetTimeout    int                 `json:"targetTimeout"` // 单个目标完整扫描硬上限（秒）
	Retries          int                 `json:"retries"`
	AutoScan         bool                `json:"autoScan"`
	AutomaticScan    bool                `json:"automaticScan"`
	TagMappings      map[string][]string `json:"tagMappings"`
	CustomTemplates  []string            `json:"customTemplates"`
	// TemplateFileRefs 已落盘的模板文件路径（本地模板库内容寻址文件）。
	// 扫描时硬链接/复制进本次扫描目录，避免模板内容进内存后重复写盘
	TemplateFileRefs     []string                          `json:"templateFileRefs"`
	CustomPocOnly        bool                              `json:"customPocOnly"`
	NucleiTemplates      []string                          `json:"nucleiTemplates"`
	CustomHeaders        []string                          `json:"customHeaders"`
	ForceScan            bool                              `json:"forceScan"`
	OnVulnerabilityFound func(vul *Vulnerability)          `json:"-"`
	OnProgress           func(percent int, message string) `json:"-"`
}

// Validate 验证配置
func (o *NucleiOptions) Validate() error {
	if o.RateLimit < 0 {
		return fmt.Errorf("rateLimit must be non-negative, got %d", o.RateLimit)
	}
	if o.Concurrency < 0 {
		return fmt.Errorf("concurrency must be non-negative, got %d", o.Concurrency)
	}
	if o.Timeout < 0 {
		return fmt.Errorf("timeout must be non-negative, got %d", o.Timeout)
	}
	if o.TargetTimeout < 0 {
		return fmt.Errorf("targetTimeout must be non-negative, got %d", o.TargetTimeout)
	}
	if o.Retries < 0 {
		return fmt.Errorf("retries must be non-negative, got %d", o.Retries)
	}
	if o.Severity != "" {
		validSeverities := map[string]bool{
			"critical": true, "high": true, "medium": true,
			"low": true, "info": true, "unknown": true,
		}
		for _, s := range strings.Split(o.Severity, ",") {
			s = strings.TrimSpace(strings.ToLower(s))
			if !validSeverities[s] {
				return fmt.Errorf("invalid severity '%s'", s)
			}
		}
	}
	return nil
}

// Scan 执行 Nuclei 扫描
func (s *NucleiScanner) Scan(ctx context.Context, config *ScanConfig) (*ScanResult, error) {
	result := &ScanResult{
		MainTaskId:      config.MainTaskId,
		Vulnerabilities: make([]*Vulnerability, 0),
	}

	opts := &NucleiOptions{
		Severity:      "critical,high,medium",
		RateLimit:     150,
		Concurrency:   25,
		Timeout:       DefaultNucleiRequestTimeoutSeconds,
		TargetTimeout: DefaultNucleiTargetTimeoutSeconds,
		Retries:       1,
	}
	if config.Options != nil {
		if o, ok := config.Options.(*NucleiOptions); ok {
			opts = o
		}
	}

	if opts.Concurrency <= 0 {
		opts.Concurrency = 25
	}
	if opts.RateLimit <= 0 {
		opts.RateLimit = 150
	}
	if opts.TargetTimeout <= 0 {
		opts.TargetTimeout = DefaultNucleiTargetTimeoutSeconds
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultNucleiRequestTimeoutSeconds
	}
	if opts.Retries <= 0 {
		opts.Retries = 1
	}
	if opts.Concurrency > 50 {
		opts.Concurrency = 50
	}

	targets := prepareTargets(config.Assets, opts.ForceScan, config.TaskLogger)
	if len(targets) == 0 && len(config.Targets) > 0 {
		targets = config.Targets
	}

	logFn := func(level, format string, args ...interface{}) {
		if config.TaskLogger != nil {
			config.TaskLogger(level, format, args...)
			return
		}
		switch level {
		case "ERROR":
			logx.Errorf(format, args...)
		case "WARN":
			logx.Slowf(format, args...)
		case "DEBUG":
			logx.Debugf(format, args...)
		default:
			logx.Infof(format, args...)
		}
	}

	if len(targets) == 0 {
		input := len(config.Assets)
		if input == 0 {
			input = len(config.Targets)
		}
		result.Diagnostic = &ScanDiagnostic{
			Phase:        "poc",
			Status:       PhaseUncovered,
			Coverage:     Coverage{Input: input, Uncovered: input},
			WarningCodes: []string{ReasonZeroCoverage},
		}
		return result, nil
	}

	if opts.AutoScan && opts.TagMappings != nil {
		if autoTags := generateAutoTags(config.Assets, opts.TagMappings); len(autoTags) > 0 {
			opts.Tags = append(opts.Tags, autoTags...)
		}
	}
	if opts.AutomaticScan {
		if wappTags := generateWappalyzerAutoTags(config.Assets); len(wappTags) > 0 {
			opts.Tags = append(opts.Tags, wappTags...)
		}
	}
	opts.Tags = utils.UniqueStrings(opts.Tags)

	customTemplatePaths, err := s.prepareTemplates(opts, logFn)
	if err != nil {
		return nil, fmt.Errorf("prepare templates: %w", err)
	}
	defer cleanupTemplatePaths(customTemplatePaths)

	// 并发 Worker Pool：每个目标一个 nuclei 进程，完成一个补一个
	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = config.WorkerConcurrency
	}
	if concurrency <= 0 {
		concurrency = 1
	}
	concurrency = min(concurrency, toolSlots.capacity(ToolConfigs["nuclei"].MemoryLimitMB), len(targets))

	type targetResult struct {
		vuls      []*Vulnerability
		err       error
		attempted bool
	}
	targetChan := make(chan string, len(targets))
	resultChan := make(chan targetResult, len(targets))
	var scanWg sync.WaitGroup

	for i := 0; i < concurrency; i++ {
		scanWg.Add(1)
		go func() {
			defer scanWg.Done()
			for target := range targetChan {
				select {
				case <-ctx.Done():
					resultChan <- targetResult{err: ctx.Err()}
					return
				default:
				}
				vuls, err := s.scanSingleTargetCLI(ctx, target, opts, customTemplatePaths, config.TaskLogger)
				resultChan <- targetResult{vuls: vuls, err: err, attempted: true}
			}
		}()
	}

dispatch:
	for _, target := range targets {
		select {
		case <-ctx.Done():
			break dispatch
		case targetChan <- target:
		}
	}
	close(targetChan)

	go func() {
		scanWg.Wait()
		close(resultChan)
	}()

	seen := make(map[string]bool)
	appendVulnerabilities := func(vuls []*Vulnerability) {
		for _, vul := range vuls {
			if vul == nil {
				continue
			}
			vulKey := fmt.Sprintf("%s:%s:%s", vul.Url, vul.PocFile, vul.MatcherName)
			if seen[vulKey] {
				continue
			}
			seen[vulKey] = true
			result.Vulnerabilities = append(result.Vulnerabilities, vul)
			if opts.OnVulnerabilityFound != nil {
				opts.OnVulnerabilityFound(vul)
			}
		}
	}
	inputCount := len(config.Assets)
	if inputCount == 0 {
		inputCount = len(targets)
	}
	coverage := Coverage{Input: inputCount}
	for res := range resultChan {
		if res.attempted {
			coverage.Attempted++
		}
		if res.err != nil {
			if errors.Is(res.err, context.DeadlineExceeded) {
				coverage.TimedOut++
			} else {
				coverage.Failed++
			}
			// Preserve findings produced before a process-level failure, but never
			// count that target as successfully covered.
			appendVulnerabilities(res.vuls)
			continue
		}
		coverage.Succeeded++
		appendVulnerabilities(res.vuls)
	}
	if remainder := coverage.Input - coverage.Succeeded - coverage.Failed - coverage.TimedOut; remainder > 0 {
		coverage.Uncovered = remainder
	}

	status := PhaseComplete
	warningCodes := make([]string, 0, 2)
	switch {
	case ctx.Err() != nil:
		status = PhaseCanceled
		warningCodes = append(warningCodes, ReasonCanceled)
	case coverage.Succeeded >= coverage.Input && coverage.Failed == 0 && coverage.TimedOut == 0:
		status = PhaseComplete
	case coverage.Succeeded > 0:
		status = PhasePartial
		warningCodes = append(warningCodes, ReasonPartialOutput)
	case coverage.Attempted == 0:
		status = PhaseUncovered
		warningCodes = append(warningCodes, ReasonZeroCoverage)
	default:
		status = PhaseFailed
		if coverage.TimedOut > 0 {
			warningCodes = append(warningCodes, ReasonTimeout)
		}
		if coverage.Failed > 0 {
			warningCodes = append(warningCodes, ReasonExecutionError)
		}
	}
	result.Diagnostic = &ScanDiagnostic{Phase: "poc", Status: status, Coverage: coverage, WarningCodes: warningCodes}

	return result, nil
}

// ScanBatch 对一批目标 URL 执行批量 POC 扫描（单进程 CLI 模式）
// 注入自定义 POC 模板，将全部目标写入临时列表文件后启动【单个】nuclei 进程（-list）批量扫描，
// 由 nuclei 进程内部按 -concurrency 并发消化目标；流式读取 -jsonl 输出，
// 通过 OnVulnerabilityFound 回调实时上报并入库。
func (s *NucleiScanner) ScanBatch(ctx context.Context, targets []string, opts *NucleiOptions, taskLogger func(level, format string, args ...interface{})) ([]*Vulnerability, error) {
	taskLog := func(level, format string, args ...interface{}) {
		if taskLogger != nil {
			taskLogger(level, format, args...)
			return
		}
		switch level {
		case "ERROR":
			logx.Errorf(format, args...)
		case "WARN":
			logx.Slowf(format, args...)
		case "DEBUG":
			logx.Debugf(format, args...)
		default:
			logx.Infof(format, args...)
		}
	}

	if len(targets) == 0 {
		return nil, nil
	}

	if opts.Concurrency <= 0 {
		opts.Concurrency = 25
	}
	if opts.RateLimit <= 0 {
		opts.RateLimit = 150
	}
	if opts.TargetTimeout <= 0 {
		opts.TargetTimeout = DefaultNucleiTargetTimeoutSeconds
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultNucleiRequestTimeoutSeconds
	}
	if opts.Retries <= 0 {
		opts.Retries = 1
	}
	if opts.Concurrency > 50 {
		opts.Concurrency = 50
	}

	customTemplatePaths, err := s.prepareTemplates(opts, taskLog)
	if err != nil {
		return nil, fmt.Errorf("prepare templates: %w", err)
	}
	defer cleanupTemplatePaths(customTemplatePaths)
	if len(customTemplatePaths) == 0 {
		taskLog("ERROR", "No usable POC templates loaded")
		return nil, fmt.Errorf("no usable POC templates")
	}
	templateDir := filepath.Dir(customTemplatePaths[0])

	// 将全部目标写入临时列表文件，交给单个 nuclei 进程 -list 批量消化，
	// 由 nuclei 进程内部按 -concurrency 并发，而非每目标一个进程。
	targetFile, err := os.CreateTemp("", "nuclei-targets-*.txt")
	if err != nil {
		return nil, fmt.Errorf("create target list file: %w", err)
	}
	targetFilePath := targetFile.Name()
	defer os.Remove(targetFilePath)
	if _, err := targetFile.WriteString(strings.Join(targets, "\n") + "\n"); err != nil {
		targetFile.Close()
		return nil, fmt.Errorf("write target list file: %w", err)
	}
	targetFile.Close()

	// 进程超时 = 目标数 × POC模板数 × 30s（每 POC×目标 30s 累加），下限 60s，上限 12h 封顶
	const perUnitSeconds = 30
	totalSeconds := len(targets) * len(customTemplatePaths) * perUnitSeconds
	if totalSeconds < 60 {
		totalSeconds = 60
	}
	if totalSeconds > 43200 { // 12h
		totalSeconds = 43200
	}
	// 无调用方 deadline 时使用保守估算兜底；调用方显式设置了总 timeout 时，
	// 必须以调用方预算为准，不能再被内部估算值提前截断。
	processTimeout := time.Duration(totalSeconds) * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		processTimeout = time.Until(deadline)
		if processTimeout <= 0 {
			return nil, ctx.Err()
		}
	}

	args := []string{
		"-list", targetFilePath,
		"-jsonl",
		"-silent",
		"-timeout", fmt.Sprintf("%d", opts.Timeout),
		"-retries", fmt.Sprintf("%d", opts.Retries),
		"-rate-limit", fmt.Sprintf("%d", opts.RateLimit),
		"-concurrency", fmt.Sprintf("%d", opts.Concurrency),
		"-bulk-size", "25",
		"-disable-update-check",
		"-response-size-save", strconv.Itoa(MaxResponseSize), // 只影响保存的响应，不影响匹配
		"-t", templateDir,
	}
	for _, header := range opts.CustomHeaders {
		args = append(args, "-header", header)
	}

	taskLog("INFO", "系统执行命令：%s", s.executor.CommandLine(args))

	var allVuls []*Vulnerability
	seen := make(map[string]bool)
	outputLines, invalidLines := 0, 0

	// 流式读取 nuclei -jsonl 输出，边扫边通过 OnVulnerabilityFound 实时入库
	streamErr := s.executor.StreamLines(ctx, args, func(line string) (bool, error) {
		line = strings.TrimSpace(line)
		if line == "" {
			return true, nil
		}
		outputLines++
		var event NucleiResultEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			invalidLines++
			return true, nil
		}
		if !event.MatcherStatus {
			return true, nil
		}
		vul := s.convertCLIResult(&event, event.URL)
		if vul == nil {
			return true, nil
		}
		vulKey := fmt.Sprintf("%s:%s:%s", vul.Url, vul.PocFile, vul.MatcherName)
		if seen[vulKey] {
			return true, nil
		}
		seen[vulKey] = true
		allVuls = append(allVuls, vul)
		if opts.OnVulnerabilityFound != nil {
			opts.OnVulnerabilityFound(vul)
		}
		return true, nil
	}, ExecuteOpts{Timeout: processTimeout, LogFn: taskLog})

	if streamErr != nil {
		if errors.Is(streamErr, context.DeadlineExceeded) {
			taskLog("WARN", "Nuclei 批量扫描超时")
		} else {
			taskLog("ERROR", "Nuclei 批量扫描启动或执行失败：%v", streamErr)
		}
	} else if outputLines > 0 && invalidLines == outputLines {
		streamErr = fmt.Errorf("nuclei output parse failed")
		taskLog("ERROR", "Nuclei 批量扫描输出解析失败：行数=%d", outputLines)
	}

	return allVuls, streamErr
}

func (s *NucleiScanner) scanSingleTargetCLI(ctx context.Context, target string, opts *NucleiOptions, templatePaths []string, taskLogger func(level, format string, args ...interface{})) ([]*Vulnerability, error) {
	if s == nil || s.executor == nil {
		return nil, fmt.Errorf("nuclei executor unavailable")
	}
	if opts == nil {
		return nil, fmt.Errorf("nuclei options unavailable")
	}
	if len(templatePaths) == 0 {
		return nil, fmt.Errorf("no templates available")
	}

	if taskLogger == nil {
		taskLogger = func(level, format string, args ...interface{}) {
			switch level {
			case "ERROR":
				logx.Errorf(format, args...)
			case "WARN":
				logx.Slowf(format, args...)
			case "DEBUG":
				logx.Debugf(format, args...)
			default:
				logx.Infof(format, args...)
			}
		}
	}
	logFn := taskLogger
	safeTarget := sanitizedTarget(target)

	templateDir := ""
	if len(templatePaths) > 0 {
		templateDir = filepath.Dir(templatePaths[0])
	}

	args := []string{
		"-target", target,
		"-jsonl",
		"-silent",
		"-timeout", fmt.Sprintf("%d", opts.Timeout),
		"-retries", fmt.Sprintf("%d", opts.Retries),
		"-rate-limit", fmt.Sprintf("%d", opts.RateLimit),
		"-concurrency", fmt.Sprintf("%d", opts.Concurrency),
		"-bulk-size", "25",
		"-disable-update-check",
		"-response-size-save", strconv.Itoa(MaxResponseSize),
	}
	if templateDir != "" {
		args = append(args, "-t", templateDir)
	}
	// 不传 -tags/-severity：-t 目录内已是本次扫描的精确模板集合（载入时已按条件过滤），
	// 运行时再按模板 YAML 元数据过滤会误删所选模板（如手动选择的低危模板、
	// 未在 YAML 中声明 tags 的自定义 POC）。
	for _, header := range opts.CustomHeaders {
		args = append(args, "-header", header)
	}

	// TargetTimeout 是单目标完整扫描的硬边界，由执行器从进程启动时开始计时，不含排队等待。
	// CLI -timeout 只控制单次请求。
	taskLogger("INFO", "系统执行命令：%s", s.executor.CommandLine(args))

	res, execErr := s.executor.Execute(ctx, args, ExecuteOpts{
		Timeout: time.Duration(opts.TargetTimeout) * time.Second,
		LogFn:   logFn,
	})

	// Execute implementations are allowed to return a result together with an
	// error, but a nil result must never be dereferenced or treated as success.
	if res == nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if execErr == nil {
			execErr = fmt.Errorf("nuclei executor returned nil result")
		}
		taskLogger("ERROR", "Nuclei CLI：目标=%s 未返回执行结果", safeTarget)
		return nil, execErr
	}

	executionErr := execErr
	if executionErr == nil && res.ExitCode != 0 {
		executionErr = fmt.Errorf("nuclei exited with code %d", res.ExitCode)
	}
	if executionErr != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(executionErr, context.DeadlineExceeded) || strings.Contains(strings.ToLower(executionErr.Error()), "timeout") {
			executionErr = context.DeadlineExceeded
			taskLogger("WARN", "Nuclei CLI：目标=%s 执行超时", safeTarget)
		} else {
			taskLogger("ERROR", "Nuclei CLI：目标=%s 启动或非零退出，exitCode=%d", safeTarget, res.ExitCode)
		}
	}

	var vuls []*Vulnerability
	outputLines := 0
	invalidLines := 0
	scanner := newLineScanner(res.Stdout)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		outputLines++
		var event NucleiResultEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			invalidLines++
			continue
		}
		if !event.MatcherStatus {
			continue
		}
		vul := s.convertCLIResult(&event, target)
		if vul != nil {
			vuls = append(vuls, vul)
		}
	}
	if scanner.Err() != nil && executionErr == nil {
		executionErr = fmt.Errorf("nuclei output read failed: %w", scanner.Err())
		taskLogger("ERROR", "Nuclei CLI：目标=%s 输出读取失败", safeTarget)
	}
	if executionErr == nil && outputLines > 0 && invalidLines == outputLines {
		executionErr = fmt.Errorf("nuclei output parse failed")
		taskLogger("ERROR", "Nuclei CLI：目标=%s 输出解析失败，行数=%d", safeTarget, outputLines)
	}

	return vuls, executionErr
}

func (s *NucleiScanner) convertCLIResult(event *NucleiResultEvent, target string) *Vulnerability {
	if event == nil {
		return nil
	}

	matchedAt := event.MatchedAt
	if matchedAt == "" {
		matchedAt = event.URL
	}
	host, port := parseHostPort(matchedAt)
	if host == "" {
		host, port = parseHostPort(target)
	}

	info := event.Info
	if info.Name == "" {
		info = NucleiTemplateInfo{
			Name:           event.Template.Info.Name,
			Tags:           event.Template.Info.Tags,
			Severity:       event.Template.Info.Severity,
			Description:    event.Template.Info.Description,
			Reference:      event.Template.Info.Reference,
			Remediation:    event.Template.Info.Remediation,
			Classification: event.Template.Info.Classification,
			SeverityHolder: event.Template.Info.SeverityHolder,
		}
	}

	resultDesc := info.Name
	if info.Description != "" {
		resultDesc += "\n" + info.Description
	}
	if len(event.ExtractedResults) > 0 {
		resultDesc += "\nExtracted: " + strings.Join(event.ExtractedResults, ", ")
	}

	response := event.Response
	if len(response) > MaxResponseSize {
		response = response[:MaxResponseSize]
	}

	vul := &Vulnerability{
		Authority:        utils.BuildTargetWithPort(host, port),
		Host:             host,
		Port:             port,
		Url:              matchedAt,
		PocFile:          event.TemplateID,
		Source:           "nuclei",
		Severity:         info.Severity,
		Result:           resultDesc,
		VulName:          info.Name,
		Tags:             info.Tags,
		MatcherName:      event.MatcherName,
		ExtractedResults: event.ExtractedResults,
		CurlCommand:      event.CurlCommand,
		Request:          event.Request,
		Response:         response,
	}

	if info.Classification != nil {
		vul.CvssScore = info.Classification.CvssScore
		if len(info.Classification.CveID) > 0 {
			vul.CveId = info.Classification.CveID[0]
		}
		if len(info.Classification.CweID) > 0 {
			vul.CweId = info.Classification.CweID[0]
		}
	}
	if len(info.Reference) > 0 {
		vul.References = info.Reference
	}
	vul.Remediation = info.Remediation

	return vul
}

func (s *NucleiScanner) prepareTemplates(opts *NucleiOptions, logFn func(level, format string, args ...interface{})) ([]string, error) {
	if logFn == nil {
		logFn = func(level, format string, args ...interface{}) {
			switch level {
			case "ERROR":
				logx.Errorf(format, args...)
			case "WARN":
				logx.Slowf(format, args...)
			case "DEBUG":
				logx.Debugf(format, args...)
			default:
				logx.Infof(format, args...)
			}
		}
	}

	allTemplateContents := make([]string, 0, len(opts.CustomTemplates)+len(opts.NucleiTemplates))
	allTemplateContents = append(allTemplateContents, opts.CustomTemplates...)
	allTemplateContents = append(allTemplateContents, opts.NucleiTemplates...)
	refs := opts.TemplateFileRefs

	if len(allTemplateContents) == 0 && len(refs) == 0 {
		return nil, nil
	}

	// 每次扫描写入独立临时目录，-t 目录即本次扫描的精确模板集合。
	// 不能复用共享缓存目录：其 LRU 容量上限会在模板数超限时删除已写入的文件，
	// 导致大量模板被静默丢弃（如手动全选数千模板），且并发任务的模板会互相混入。
	scanDir, err := os.MkdirTemp("", "nuclei-scan-templates-*")
	if err != nil {
		return nil, fmt.Errorf("create scan template dir: %w", err)
	}

	paths := make([]string, 0, len(allTemplateContents)+len(refs))
	for i, content := range allTemplateContents {
		templateID, err := preValidateTemplate(content)
		if err != nil {
			logFn("WARN", "Skip bad template index=%d: %v", i, err)
			continue
		}
		h := sha256.Sum256([]byte(content))
		path := filepath.Join(scanDir, fmt.Sprintf("%05d-%s.yaml", len(paths), hex.EncodeToString(h[:8])))
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			logFn("ERROR", "Failed to write template %d (%s): %v", i, templateID, err)
			continue
		}
		paths = append(paths, path)
	}
	// 本地模板库文件：硬链接进扫描目录（零数据拷贝），文件系统不支持时回退复制
	for _, ref := range refs {
		if _, err := os.Stat(ref); err != nil {
			logFn("WARN", "Template store file missing: %s", ref)
			continue
		}
		dst := filepath.Join(scanDir, fmt.Sprintf("%05d-%s.yaml", len(paths), filepath.Base(ref)))
		if err := os.Link(ref, dst); err != nil {
			if err := copyFile(ref, dst); err != nil {
				logFn("ERROR", "Failed to link/copy template %s: %v", ref, err)
				continue
			}
		}
		paths = append(paths, dst)
	}
	// 全部模板校验/写入失败时回收空目录，避免遗留孤儿目录
	if len(paths) == 0 {
		os.RemoveAll(scanDir)
	}
	return paths, nil
}

// copyFile 流式复制文件（硬链接不可用时的回退路径）
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}

// cleanupTemplatePaths 删除本次扫描的临时模板目录（整轮扫描结束后由调用方 defer 触发）
func cleanupTemplatePaths(paths []string) {
	if len(paths) == 0 {
		return
	}
	os.RemoveAll(filepath.Dir(paths[0]))
}

// validatePocTimeout 一次结构校验的总上限（含等待全局进程槽位的时间）
const validatePocTimeout = 30 * time.Second

// ValidatePocTemplate 验证POC模板（CLI 模式）
func ValidatePocTemplate(content string) error {
	ctx, cancel := context.WithTimeout(context.Background(), validatePocTimeout)
	defer cancel()
	return ValidatePocTemplateContext(ctx, content)
}

// ValidatePocTemplateContext 验证POC模板；等待进程槽位与子进程均受 ctx 约束，调用方取消即返回
func ValidatePocTemplateContext(ctx context.Context, content string) (err error) {
	if content == "" {
		return fmt.Errorf("POC内容不能为空")
	}

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("POC加载panic: %v", r)
			logx.Errorf("[Nuclei] ValidatePocTemplate panic recovered: %v, stack: %s", r, string(debug.Stack()))
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}

	tmpDir, err := os.MkdirTemp("", "nuclei-validate-*")
	if err != nil {
		return fmt.Errorf("创建临时目录失败: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	templatePath := filepath.Join(tmpDir, "template.yaml")
	if err := os.WriteFile(templatePath, []byte(content), 0644); err != nil {
		return fmt.Errorf("写入临时文件失败: %v", err)
	}

	executor := NewCmdExecutor("nuclei", 256, validatePocTimeout)
	// 使用 nuclei 的 -validate 做结构校验：它覆盖 http/headless/code/dast/workflow/file
	// 等全部协议类型，且不发起对外请求。扫描模式（-target）缺少 -headless/-code/-dast
	// 会把这些有效模板当作"无模板"而误判失败；-validate 没有该问题，结构非法
	// （path 为字符串、severity 非法、缺少请求体等）时进程以非零码退出。
	args := []string{
		"-validate",
		"-t", tmpDir,
		"-disable-update-check",
	}
	execCtx, cancel := context.WithTimeout(ctx, validatePocTimeout)
	defer cancel()
	_, execErr := executor.Execute(execCtx, args, ExecuteOpts{Timeout: validatePocTimeout})
	if execErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return fmt.Errorf("POC验证失败: %w", execErr)
	}
	return nil
}

// --- Helper types and functions ---

type templateMeta struct {
	index      int
	templateID string
	path       string
}

func preValidateTemplate(content string) (templateID string, err error) {
	trimmed := strings.TrimSpace(content)
	if len(trimmed) < 30 {
		return "", fmt.Errorf("content too short (%d bytes)", len(trimmed))
	}
	if !strings.Contains(content, "id:") {
		return "", fmt.Errorf("missing 'id:' field")
	}
	var wrapper struct {
		Id   string      `yaml:"id"`
		Info interface{} `yaml:"info"`
	}
	if err := yaml.Unmarshal([]byte(content), &wrapper); err != nil {
		return "", fmt.Errorf("YAML syntax: %w", err)
	}
	if wrapper.Id == "" {
		return "", fmt.Errorf("'id' field is empty")
	}
	if wrapper.Info == nil {
		return "", fmt.Errorf("'info' section missing")
	}
	return wrapper.Id, nil
}

// parseAppName 解析应用名称，去除来源标识与版本号。
// 注意：同名实现存在于 worker_auto_tag.go（worker 包），跨包重复，后续可抽到公共 pkg。
func parseAppName(app string) string {
	appName := app
	if idx := strings.Index(appName, "["); idx > 0 {
		appName = appName[:idx]
	}
	if idx := strings.Index(appName, ":"); idx > 0 {
		appName = appName[:idx]
	}
	return strings.TrimSpace(appName)
}

func prepareTargets(assets []*Asset, forceScan bool, taskLogger func(level, format string, args ...interface{})) []string {
	targets := make([]string, 0, len(assets))
	seen := make(map[string]bool)

	for _, asset := range assets {
		if asset == nil {
			continue
		}
		isHTTP := asset.IsHTTP || IsHTTPService(asset.Service, asset.Port)
		if !forceScan && !isHTTP {
			continue
		}

		// 已确认的响应 scheme 优先于 service/port；只有没有响应证据时，
		// resolveAssetScheme 才把端口作为 hint。
		target := buildAssetTargetURL(asset)
		if asset.Path != "" && asset.Path != "/" {
			path := asset.Path
			if !strings.HasPrefix(path, "/") {
				path = "/" + path
			}
			target += path
		}
		if target != "" && !seen[target] {
			seen[target] = true
			targets = append(targets, target)
		}
	}

	return targets
}

func generateAutoTags(assets []*Asset, tagMappings map[string][]string) []string {
	tagSet := make(map[string]bool)
	for _, asset := range assets {
		for _, app := range asset.App {
			appName := parseAppName(app)
			for mappedApp, tags := range tagMappings {
				if strings.ToLower(mappedApp) == strings.ToLower(appName) {
					for _, tag := range tags {
						tagSet[tag] = true
					}
					break
				}
			}
		}
	}
	tags := make([]string, 0, len(tagSet))
	for tag := range tagSet {
		tags = append(tags, tag)
	}
	return tags
}

func generateWappalyzerAutoTags(assets []*Asset) []string {
	tagSet := make(map[string]bool)
	for _, asset := range assets {
		for _, app := range asset.App {
			appName := parseAppName(app)
			if tags, ok := mapping.WappalyzerNucleiMapping[strings.ToLower(appName)]; ok {
				for _, tag := range tags {
					tagSet[tag] = true
				}
			}
		}
	}
	tags := make([]string, 0, len(tagSet))
	for tag := range tagSet {
		tags = append(tags, tag)
	}
	return tags
}

func parseHostPort(rawURL string) (string, int) {
	if !strings.Contains(rawURL, "://") {
		rawURL = "http://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return parseHostPortSimple(rawURL)
	}
	host := u.Hostname()
	port := 80
	if u.Port() != "" {
		if p, err := strconv.Atoi(u.Port()); err == nil {
			port = p
		}
	} else if u.Scheme == "https" {
		port = 443
	}
	return host, port
}

func parseHostPortSimple(hostPort string) (string, int) {
	hostPort = strings.TrimPrefix(hostPort, "http://")
	hostPort = strings.TrimPrefix(hostPort, "https://")
	if idx := strings.Index(hostPort, "/"); idx != -1 {
		hostPort = hostPort[:idx]
	}
	if idx := strings.LastIndex(hostPort, ":"); idx != -1 {
		host := hostPort[:idx]
		port := 80
		if p, err := strconv.Atoi(hostPort[idx+1:]); err == nil {
			port = p
		}
		return host, port
	}
	return hostPort, 80
}

func extractMatchedReason(event *NucleiResultEvent) string {
	if event == nil {
		return "无匹配信息"
	}
	var reason string
	if len(event.ExtractedResults) > 0 {
		reason = "提取到特征: " + strings.Join(event.ExtractedResults, ", ")
	} else if event.MatcherName != "" {
		reason = "规则命中: " + event.MatcherName
	} else {
		reason = "基于请求响应特征匹配模板"
	}
	if event.MatcherStatus {
		reason += fmt.Sprintf(" (触点: %s)", event.MatchedAt)
	}
	return reason
}
