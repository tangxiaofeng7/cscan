package notify

import (
	"context"
	"time"

	"cscan/pkg/utils"

	"github.com/zeromicro/go-zero/core/logx"
)

// NotifyService 通知服务（用于API层调用）
type NotifyService struct {
	manager *NotifyManager
}

// NewNotifyService 创建通知服务
func NewNotifyService() *NotifyService {
	return &NotifyService{
		manager: NewNotifyManager(),
	}
}

// LoadConfigsFromDB 从数据库配置加载提供者
// configs 是从数据库读取的配置列表
func (s *NotifyService) LoadConfigsFromDB(configs []ConfigItem) error {
	return s.manager.LoadConfigs(configs)
}

// SendTaskNotification 发送任务完成通知
func (s *NotifyService) SendTaskNotification(ctx context.Context, result *NotifyResult) error {
	return s.manager.Send(ctx, result)
}

// TaskCompleteInfo 任务完成信息（用于从Redis或数据库获取）
type TaskCompleteInfo struct {
	TaskId     string    `json:"taskId"`
	TaskName   string    `json:"taskName"`
	Status     string    `json:"status"`
	AssetCount int       `json:"assetCount"`
	VulCount   int       `json:"vulCount"`
	StartTime  time.Time `json:"startTime"`
	EndTime    time.Time `json:"endTime"`
}

// BuildNotifyResult 从任务完成信息构建通知结果
func BuildNotifyResult(info *TaskCompleteInfo) *NotifyResult {
	duration := ""
	if !info.StartTime.IsZero() && !info.EndTime.IsZero() {
		d := info.EndTime.Sub(info.StartTime)
		if d.Hours() >= 1 {
			duration = d.Round(time.Minute).String()
		} else if d.Minutes() >= 1 {
			duration = d.Round(time.Second).String()
		} else {
			duration = d.Round(time.Millisecond).String()
		}
	}

	return &NotifyResult{
		TaskId:     info.TaskId,
		TaskName:   info.TaskName,
		Status:     info.Status,
		AssetCount: info.AssetCount,
		VulCount:   info.VulCount,
		Duration:   duration,
		StartTime:  info.StartTime,
		EndTime:    info.EndTime,
	}
}

// SendNotificationAsync 异步发送通知（不阻塞主流程）
// 支持高危过滤：如果配置了高危过滤且未检测到高危项，则跳过该配置的通知
// 注意：ctx 仅用于传递 trace 等值，不继承其取消信号，确保通知不因请求结束而中断
func SendNotificationAsync(ctx context.Context, configs []ConfigItem, result *NotifyResult) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logx.Error("SendNotificationAsync panic")
			}
		}()

		// 调用方结束请求不会中断投递，整批通知共用独立的超时。
		notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()

		// 过滤需要发送通知的配置
		filteredConfigs := filterConfigsByHighRisk(configs, result)
		if len(filteredConfigs) == 0 {
			logx.Info("SendNotificationAsync: no configs to send after high-risk filtering")
			return
		}

		manager := NewNotifyManager()
		if err := manager.LoadConfigs(filteredConfigs); err != nil {
			logx.Errorf("Load notify configs failed: %s", diagnostic(err))
			return
		}

		sendErr := manager.Send(notifyCtx, result)
		if sendErr != nil {
			logx.Errorf("Send notification failed: %s", diagnostic(sendErr))
		} else {
			logx.Info("Task notification processing finished")
		}
	}()
}

// filterConfigsByHighRisk 根据高危配置过滤通知配置
// 如果配置启用了高危过滤但未检测到高危项，则跳过该配置
func filterConfigsByHighRisk(configs []ConfigItem, result *NotifyResult) []ConfigItem {
	// 预分配切片，避免频繁append导致内存重新分配
	filtered := make([]ConfigItem, 0, len(configs))
	for _, cfg := range configs {
		// 空条件沿用页面承诺的默认行为，即使已勾选启用也不拦截通知。
		if f := cfg.HighRiskFilter; f == nil || !f.Enabled || !f.HasConditions() {
			filtered = append(filtered, cfg)
			continue
		}

		// 启用了高危过滤，检查是否有匹配的高危项
		if shouldNotifyByHighRisk(cfg.HighRiskFilter, result) {
			filtered = append(filtered, cfg)
		} else {
			logx.Infof("filterConfigsByHighRisk: skipping provider %s due to no high-risk match", providerLabel(cfg.Provider))
		}
	}
	return filtered
}

// severityLevelMapping 中文到英文的严重级别映射
var severityLevelMapping = map[string]string{
	"严重":   "critical",
	"高危":   "high",
	"中危":   "medium",
	"低危":   "low",
	"严重级别": "critical",
	"高危级别": "high",
	"中危级别": "medium",
	"低危级别": "low",
}

// translateSeverityToEnglish 将中文严重级别转换为英文
func translateSeverityToEnglish(level string) string {
	if mapped, ok := severityLevelMapping[level]; ok {
		return mapped
	}
	return level // 如果不是中文，直接返回原值
}

// shouldNotifyByHighRisk 检查是否应该根据高危配置发送通知
// 使用O(n)时间复杂度的map查找替代O(n*m)的嵌套循环
func shouldNotifyByHighRisk(filter *HighRiskFilter, result *NotifyResult) bool {
	if result.HighRiskInfo == nil {
		return false
	}

	info := result.HighRiskInfo

	// 检查新资产发现通知
	if filter.NewAssetNotify && info.NewAssetCount > 0 {
		return true
	}

	if len(filter.matchedLabels(info)) > 0 {
		return true
	}

	// 检查高危端口：使用map实现O(n)查找
	if len(filter.HighRiskPorts) > 0 && len(info.HighRiskPorts) > 0 {
		foundPorts := make(map[int]struct{}, len(info.HighRiskPorts))
		for _, port := range info.HighRiskPorts {
			foundPorts[port] = struct{}{}
		}
		for _, configPort := range filter.HighRiskPorts {
			if _, exists := foundPorts[configPort]; exists {
				return true
			}
		}
	}

	// 检查高危POC严重级别
	if len(filter.HighRiskPocSeverities) > 0 && len(info.HighRiskVulSeverities) > 0 {
		// 翻译并去重配置中的严重级别
		translatedSet := make(map[string]struct{})
		for _, severity := range filter.HighRiskPocSeverities {
			translated := translateSeverityToEnglish(severity)
			translatedSet[translated] = struct{}{}
		}
		// 检查是否有匹配的严重级别且count>0
		for severity := range translatedSet {
			if count, ok := info.HighRiskVulSeverities[severity]; ok && count > 0 {
				return true
			}
		}
	}

	return false
}

func (f *HighRiskFilter) matchedLabels(info *HighRiskInfo) []string {
	return NewLabelFilter(f.HighRiskFingerprints).AppendMatches(nil, info.HighRiskFingerprints)
}

// LabelFilter 记录本次收集还未命中的标签。每次收集、每个渠道分别创建。
type LabelFilter map[string]bool

func NewLabelFilter(labels []string) LabelFilter {
	keys := make(LabelFilter, len(labels))
	for _, label := range labels {
		if key := utils.NormalizeAppKey(label); key != "" {
			keys[key] = true
		}
	}
	return keys
}

// AppendMatches 逐批添加首次命中的展示名，避免为整个任务复制标签列表。
func (keys LabelFilter) AppendMatches(matches []string, groups ...[]string) []string {
	for _, labels := range groups {
		if len(keys) == 0 {
			break
		}
		for _, label := range labels {
			if key := utils.NormalizeAppKey(label); keys[key] {
				matches = append(matches, utils.AppDisplayName(label))
				delete(keys, key)
			}
		}
	}
	return matches
}
