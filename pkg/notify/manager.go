package notify

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/zeromicro/go-zero/core/logx"
)

// NotifyManager 通知管理器
type NotifyManager struct {
	notifier *Notifier
}

// NewNotifyManager 创建通知管理器
func NewNotifyManager() *NotifyManager {
	return &NotifyManager{
		notifier: NewNotifier(),
	}
}

// ConfigItem 配置项（从数据库读取）
type ConfigItem struct {
	Provider        string          `json:"provider"`
	Config          string          `json:"config"`
	Status          string          `json:"status"`
	MessageTemplate string          `json:"messageTemplate"`
	HighRiskFilter  *HighRiskFilter `json:"highRiskFilter,omitempty"`
	WebURL          string          `json:"webUrl"` // 前端URL，用于生成报告链接
}

// HighRiskFilter 高危过滤配置
type HighRiskFilter struct {
	Enabled               bool     `json:"enabled"`               // 是否启用高危过滤
	HighRiskFingerprints  []string `json:"highRiskFingerprints"`  // 高危指纹列表
	HighRiskPorts         []int    `json:"highRiskPorts"`         // 高危端口列表
	HighRiskPocSeverities []string `json:"highRiskPocSeverities"` // 高危POC严重级别
	NewAssetNotify        bool     `json:"newAssetNotify"`        // 新资产发现时通知
	// T1.4: 明细开关（指针类型，nil 视为默认开，兼容旧配置缺字段）
	NewRiskNotify *bool `json:"newRiskNotify,omitempty"` // 新风险明细是否通知（默认开）
	FixedNotify   *bool `json:"fixedNotify,omitempty"`   // 已修复漏洞是否通知（默认开）
}

func (f *HighRiskFilter) HasConditions() bool {
	return f.NewAssetNotify ||
		len(f.HighRiskFingerprints) > 0 ||
		len(f.HighRiskPorts) > 0 ||
		len(f.HighRiskPocSeverities) > 0
}

// NewRiskNotifyEnabled 新风险明细是否启用（nil 视为默认开，兼容旧配置缺字段）
func (f *HighRiskFilter) NewRiskNotifyEnabled() bool {
	return f == nil || f.NewRiskNotify == nil || *f.NewRiskNotify
}

// FixedNotifyEnabled 已修复漏洞通知是否启用（nil 视为默认开，兼容旧配置缺字段）
func (f *HighRiskFilter) FixedNotifyEnabled() bool {
	return f == nil || f.FixedNotify == nil || *f.FixedNotify
}

// LoadConfigs 从配置列表加载提供者
func (m *NotifyManager) LoadConfigs(configs []ConfigItem) error {
	m.notifier.ClearProviders()

	var errs []string
	for _, cfg := range configs {
		if cfg.Status != "enable" {
			continue
		}

		// 确保消息模板包含高危详情占位符
		messageTemplate := fixMessageTemplate(cfg.MessageTemplate)

		provider, err := CreateProvider(cfg.Provider, cfg.Config, messageTemplate)
		if err != nil {
			reason := diagnostic(err)
			logx.Errorf("Failed to create notify provider: %s", reason)
			errs = append(errs, reason)
			continue
		}

		provider = channelProvider{Provider: provider, filter: cfg.HighRiskFilter, webURL: cfg.WebURL}
		m.notifier.AddProvider(provider)
		logx.Infof("Loaded notify provider: %s", providerLabel(cfg.Provider))
	}

	if len(errs) > 0 && m.notifier.ProviderCount() == 0 {
		return notifyError("all providers failed to load: " + strings.Join(errs, "; "))
	}

	return nil
}

// 各渠道并发投递，不能改写共享结果，也不能把其他渠道筛选的标签发给本渠道。
type channelProvider struct {
	Provider
	filter *HighRiskFilter
	webURL string
}

func (p channelProvider) Send(ctx context.Context, result *NotifyResult) error {
	local := *result
	if base := strings.TrimRight(strings.TrimSpace(p.webURL), "/"); base != "" {
		local.ReportURL = base + "/report?taskId=" + url.QueryEscape(result.TaskId)
	}
	if p.filter != nil && p.filter.Enabled && result.HighRiskInfo != nil {
		info := *result.HighRiskInfo
		info.HighRiskFingerprints = p.filter.matchedLabels(&info)
		local.HighRiskInfo = &info
	}
	return p.Provider.Send(ctx, &local)
}

// fixMessageTemplate 确保消息模板包含高危详情占位符
// 防止数据库中存储的旧模板没有 {{highRiskDetails}} 导致高危信息丢失
func fixMessageTemplate(template string) string {
	if template == "" {
		return "" // 空模板使用默认模板
	}
	if !strings.Contains(template, "{{highRiskDetails}}") {
		return template + "{{highRiskDetails}}"
	}
	return template
}

// Send 发送通知
func (m *NotifyManager) Send(ctx context.Context, result *NotifyResult) error {
	return m.notifier.Send(ctx, result)
}

// ChannelNames 返回已加载的提供者名称列表（用于通知记录的渠道字段，T4.4）
func (m *NotifyManager) ChannelNames() []string {
	m.notifier.mu.RLock()
	defer m.notifier.mu.RUnlock()
	names := make([]string, 0, len(m.notifier.providers))
	for _, p := range m.notifier.providers {
		names = append(names, providerLabel(p.Name()))
	}
	return names
}

// providerFactory 通知提供者工厂函数类型
type providerFactory func(configJSON, messageTemplate string) (Provider, error)

// CreateProvider 根据类型创建提供者
func CreateProvider(providerType, configJSON, messageTemplate string) (Provider, error) {
	factory, ok := providerFactories[providerType]
	if !ok {
		return nil, notifyError("unknown provider type")
	}
	return factory(configJSON, messageTemplate)
}

// providerFactories 通知提供者工厂映射
var providerFactories = map[string]providerFactory{
	"smtp":     createSMTPProvider,
	"feishu":   createFeishuProvider,
	"dingtalk": createDingTalkProvider,
	"wecom":    createWeComProvider,
	"slack":    createSlackProvider,
	"discord":  createDiscordProvider,
	"telegram": createTelegramProvider,
	"teams":    createTeamsProvider,
	"gotify":   createGotifyProvider,
	"webhook":  createWebhookProvider,
}

// createSMTPProvider 创建SMTP提供者
func createSMTPProvider(configJSON, messageTemplate string) (Provider, error) {
	var cfg SMTPConfig
	if err := decodeChannelConfig(configJSON, &cfg); err != nil {
		return nil, notifyError("invalid smtp config")
	}
	if messageTemplate != "" {
		cfg.MessageTemplate = messageTemplate
	}
	return NewSMTPProvider(cfg), nil
}

// createFeishuProvider 创建飞书提供者
func createFeishuProvider(configJSON, messageTemplate string) (Provider, error) {
	var cfg FeishuConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return nil, notifyError("invalid feishu config")
	}
	if messageTemplate != "" {
		cfg.MessageTemplate = messageTemplate
	}
	return NewFeishuProvider(cfg), nil
}

// createDingTalkProvider 创建钉钉提供者
func createDingTalkProvider(configJSON, messageTemplate string) (Provider, error) {
	var cfg DingTalkConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return nil, notifyError("invalid dingtalk config")
	}
	if messageTemplate != "" {
		cfg.MessageTemplate = messageTemplate
	}
	return NewDingTalkProvider(cfg), nil
}

// createWeComProvider 创建企业微信提供者
func createWeComProvider(configJSON, messageTemplate string) (Provider, error) {
	var cfg WeComConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return nil, notifyError("invalid wecom config")
	}
	// 优先级：ConfigItem.MessageTemplate > configJSON中的messageTemplate
	if messageTemplate != "" {
		cfg.MessageTemplate = messageTemplate
	}
	return NewWeComProvider(cfg), nil
}

// createSlackProvider 创建Slack提供者
func createSlackProvider(configJSON, messageTemplate string) (Provider, error) {
	var cfg SlackConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return nil, notifyError("invalid slack config")
	}
	if messageTemplate != "" {
		cfg.MessageTemplate = messageTemplate
	}
	return NewSlackProvider(cfg), nil
}

// createDiscordProvider 创建Discord提供者
func createDiscordProvider(configJSON, messageTemplate string) (Provider, error) {
	var cfg DiscordConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return nil, notifyError("invalid discord config")
	}
	if messageTemplate != "" {
		cfg.MessageTemplate = messageTemplate
	}
	return NewDiscordProvider(cfg), nil
}

// createTelegramProvider 创建Telegram提供者
func createTelegramProvider(configJSON, messageTemplate string) (Provider, error) {
	var cfg TelegramConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return nil, notifyError("invalid telegram config")
	}
	if messageTemplate != "" {
		cfg.MessageTemplate = messageTemplate
	}
	return NewTelegramProvider(cfg), nil
}

// createTeamsProvider 创建Teams提供者
func createTeamsProvider(configJSON, messageTemplate string) (Provider, error) {
	var cfg TeamsConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return nil, notifyError("invalid teams config")
	}
	if messageTemplate != "" {
		cfg.MessageTemplate = messageTemplate
	}
	return NewTeamsProvider(cfg), nil
}

// createGotifyProvider 创建Gotify提供者
func createGotifyProvider(configJSON, messageTemplate string) (Provider, error) {
	var cfg GotifyConfig
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return nil, notifyError("invalid gotify config")
	}
	if messageTemplate != "" {
		cfg.MessageTemplate = messageTemplate
	}
	return NewGotifyProvider(cfg), nil
}

// createWebhookProvider 创建Webhook提供者
func createWebhookProvider(configJSON, messageTemplate string) (Provider, error) {
	var cfg WebhookConfig
	if err := decodeChannelConfig(configJSON, &cfg); err != nil {
		return nil, notifyError("invalid webhook config")
	}
	if messageTemplate != "" {
		cfg.MessageTemplate = messageTemplate
	}
	return NewWebhookProvider(cfg), nil
}

// TestProvider 测试通知提供者
func TestProvider(providerType, configJSON, messageTemplate string) error {
	return TestProviderContext(context.Background(), providerType, configJSON, messageTemplate)
}

func TestProviderContext(ctx context.Context, providerType, configJSON, messageTemplate string) error {
	// 确保测试模板也包含高危详情占位符
	messageTemplate = fixMessageTemplate(messageTemplate)

	provider, err := CreateProvider(providerType, configJSON, messageTemplate)
	if err != nil {
		return err
	}

	// 创建测试结果（包含测试高危信息）
	testResult := &NotifyResult{
		TaskId:     "test-task-id",
		TaskName:   "测试任务",
		Status:     "SUCCESS",
		AssetCount: 100,
		VulCount:   5,
		Duration:   "10m30s",
		ReportURL:  "https://example.com/report?taskId=test-task-id",
		// 测试用的高危信息
		HighRiskInfo: &HighRiskInfo{
			HighRiskFingerprints: []string{"测试指纹1", "测试指纹2"},
			HighRiskPorts:        []int{5601, 9200},
			HighRiskVulCount:     3,
			HighRiskVulSeverities: map[string]int{
				"critical": 1,
				"high":     2,
			},
			NewAssetCount: 5,
			NewAssetList: []AssetSummary{
				{Authority: "asset1.example.com", FirstSeenTime: "2026-07-28 10:00:00"},
				{Authority: "192.168.1.10:8080", FirstSeenTime: "2026-07-28 10:00:01"},
			},
			NewRisks: []RiskSummary{
				{Kind: "vuln", Severity: "high", Name: "测试高危漏洞A", Target: "192.168.1.10:80", FirstSeenTime: "2026-07-28 10:00:02"},
				{Kind: "vuln", Severity: "critical", Name: "测试严重漏洞B", Target: "192.168.1.10:443", FirstSeenTime: "2026-07-28 10:00:03"},
			},
			FixedVulCount: 3,
		},
	}

	return provider.Send(ctx, testResult)
}
