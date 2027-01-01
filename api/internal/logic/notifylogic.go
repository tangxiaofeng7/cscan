package logic

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/notify"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// NotifyConfigListLogic 通知配置列表
type NotifyConfigListLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewNotifyConfigListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *NotifyConfigListLogic {
	return &NotifyConfigListLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *NotifyConfigListLogic) NotifyConfigList() (resp *types.NotifyConfigListResp, err error) {
	configs, err := l.svcCtx.NotifyConfigModel.FindAll(l.ctx)
	if err != nil {
		return &types.NotifyConfigListResp{Code: 500, Msg: "查询失败"}, nil
	}

	list := make([]types.NotifyConfig, 0, len(configs))
	for _, c := range configs {
		public, configured := notifyConfigView(c.Config)
		item := types.NotifyConfig{
			Id:                c.Id.Hex(),
			Revision:          c.EditRevision(),
			Name:              visibleNotifyText(c.Name, publicNotifyText(c.Name)),
			Provider:          visibleNotifyText(c.Provider, publicNotifyText(c.Provider)),
			Config:            public,
			ConfiguredSecrets: configured,
			Status:            visibleNotifyText(c.Status, publicNotifyText(c.Status)),
			MessageTemplate:   visibleNotifyText(c.MessageTemplate, publicNotifyTemplate(c.MessageTemplate)),
			WebURL:            visibleNotifyText(c.WebURL, publicNotifyURL(c.WebURL)),
			CreateTime:        c.CreateTime.Local().Format("2006-01-02 15:04:05"),
			UpdateTime:        c.UpdateTime.Local().Format("2006-01-02 15:04:05"),

			CredentialsUnavailable: c.CredentialsUnavailable,
		}
		// 转换高危过滤配置
		if c.HighRiskFilter != nil {
			item.HighRiskFilter = &types.HighRiskFilter{
				Enabled:               c.HighRiskFilter.Enabled,
				HighRiskFingerprints:  visibleNotifyLabels(c.HighRiskFilter.HighRiskFingerprints),
				HighRiskPorts:         c.HighRiskFilter.HighRiskPorts,
				HighRiskPocSeverities: visibleNotifyLabels(c.HighRiskFilter.HighRiskPocSeverities),
				NewAssetNotify:        c.HighRiskFilter.NewAssetNotify,
				NewRiskNotify:         c.HighRiskFilter.NewRiskNotify,
				FixedNotify:           c.HighRiskFilter.FixedNotify,
			}
		}
		list = append(list, item)
	}

	return &types.NotifyConfigListResp{
		Code: 0,
		Msg:  "success",
		List: list,
	}, nil
}

// NotifyConfigSaveLogic 保存通知配置
type NotifyConfigSaveLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewNotifyConfigSaveLogic(ctx context.Context, svcCtx *svc.ServiceContext) *NotifyConfigSaveLogic {
	return &NotifyConfigSaveLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// severityChineseToEnglish 中文严重级别到英文的映射
var severityChineseToEnglish = map[string]string{
	"严重": "critical",
	"高危": "high",
	"中危": "medium",
	"低危": "low",
}

// convertPortsToIntSlice 转换端口数组为整数数组
func convertPortsToIntSlice(ports interface{}) []int {
	if ports == nil {
		return nil
	}

	result := make([]int, 0)

	switch v := ports.(type) {
	case []int:
		return v
	case []interface{}:
		for _, item := range v {
			switch i := item.(type) {
			case int:
				result = append(result, i)
			case float64:
				result = append(result, int(i))
			case string:
				if port, err := strconv.Atoi(i); err == nil {
					result = append(result, port)
				}
			}
		}
	case []string:
		for _, s := range v {
			if port, err := strconv.Atoi(s); err == nil {
				result = append(result, port)
			}
		}
	}

	return result
}

// convertSeveritiesToEnglish 将中文严重级别转换为英文
func convertSeveritiesToEnglish(severities []string) []string {
	if severities == nil {
		return nil
	}

	result := make([]string, 0, len(severities))
	seen := make(map[string]bool)

	for _, s := range severities {
		if english, ok := severityChineseToEnglish[s]; ok {
			if !seen[english] {
				result = append(result, english)
				seen[english] = true
			}
		} else {
			// 非中文级别直接添加（保留原始值）
			if !seen[s] {
				result = append(result, s)
				seen[s] = true
			}
		}
	}

	return result
}

func notifyStorageRefusal(message string) *types.NotifyActionResp {
	return &types.NotifyActionResp{
		Code: http.StatusServiceUnavailable, Msg: message, Reason: "CREDENTIAL_STORAGE_UNAVAILABLE",
	}
}

// Even without a decryption key an operator can turn off a channel. This
// action must not also replace its credentials, template or destination.
func onlyDisablingChannel(req *types.NotifyConfigSaveReq, existing *model.NotifyConfig) bool {
	return existing.Status == model.StatusEnable && req.Status == model.StatusDisable &&
		req.KeepConfig && req.Config == "{}" && len(req.ClearSecrets) == 0 &&
		req.Provider == visibleNotifyText(existing.Provider, publicNotifyText(existing.Provider)) &&
		req.Name == visibleNotifyText(existing.Name, publicNotifyText(existing.Name)) &&
		req.MessageTemplate == visibleNotifyText(existing.MessageTemplate, publicNotifyTemplate(existing.MessageTemplate)) &&
		req.WebURL == visibleNotifyText(existing.WebURL, publicNotifyURL(existing.WebURL)) && req.HighRiskFilter == nil
}

func (l *NotifyConfigSaveLogic) NotifyConfigSave(req *types.NotifyConfigSaveReq) (resp *types.NotifyActionResp, err error) {
	if req.Provider == "" {
		return &types.NotifyActionResp{Code: xerr.ParamError, Msg: "提供者类型不能为空"}, nil
	}

	var existing *model.NotifyConfig
	if req.Id != "" {
		if _, err := primitive.ObjectIDFromHex(req.Id); err != nil {
			return &types.NotifyActionResp{Code: xerr.ParamError, Msg: "通知渠道编号无效"}, nil
		}
		existing, err = l.svcCtx.NotifyConfigModel.FindById(l.ctx, req.Id)
		if err != nil {
			return &types.NotifyActionResp{Code: xerr.ServerError, Msg: "配置读取失败"}, nil
		}
		if existing == nil || req.Revision != existing.EditRevision() {
			return &types.NotifyActionResp{Code: http.StatusConflict, Msg: "通知渠道已变更，请重新打开"}, nil
		}
		if onlyDisablingChannel(req, existing) {
			err = l.svcCtx.NotifyConfigModel.UpdateChannel(l.ctx, existing, bson.M{"status": model.StatusDisable})
			return notifySaveResult(err), nil
		}
		if existing.Provider != req.Provider {
			return &types.NotifyActionResp{Code: http.StatusConflict, Msg: "通知渠道已变更，请重新打开"}, nil
		}
		if existing.CredentialsUnavailable {
			return notifySaveResult(model.ErrNotifyCredentialsUnavailable), nil
		}
	} else if req.Revision != "" {
		return &types.NotifyActionResp{Code: xerr.ParamError, Msg: "新建渠道不能引用已有版本"}, nil
	}
	if !publicNotifyText(req.Provider) || !publicNotifyText(req.Name) || !publicNotifyTemplate(req.MessageTemplate) ||
		!publicNotifyURL(req.WebURL) {
		return &types.NotifyActionResp{Code: xerr.ParamError, Msg: "请检查渠道公开信息，网址不能带凭据、查询参数或片段"}, nil
	}
	// A status toggle omits the filter. Validate the retained values too,
	// unless this is the exact emergency disable handled above.
	var fingerprints, severities []string
	if f := req.HighRiskFilter; f != nil {
		fingerprints, severities = f.HighRiskFingerprints, f.HighRiskPocSeverities
	} else if existing != nil && existing.HighRiskFilter != nil {
		fingerprints, severities = existing.HighRiskFilter.HighRiskFingerprints, existing.HighRiskFilter.HighRiskPocSeverities
	}
	if !publicNotifyLabels(fingerprints, severities) {
		return &types.NotifyActionResp{Code: xerr.ParamError, Msg: "请检查渠道过滤条件，不能包含凭据或脱敏占位符"}, nil
	}
	if req.KeepConfig && (existing == nil || len(req.ClearSecrets) > 0) {
		return &types.NotifyActionResp{Code: xerr.ParamError, Msg: "保留配置与清除操作冲突"}, nil
	}
	var config string
	if existing != nil {
		config = existing.Config
	}
	if !req.KeepConfig {
		config, err = mergeNotifyConfig(config, req.Config, req.ClearSecrets)
		if err != nil {
			return &types.NotifyActionResp{Code: xerr.ParamError, Msg: err.Error()}, nil
		}
	}
	status := req.Status
	if status == "" {
		status = model.StatusEnable
		if existing != nil {
			status = existing.Status
		}
	}
	if status != model.StatusEnable && status != model.StatusDisable {
		return &types.NotifyActionResp{Code: xerr.ParamError, Msg: "请选择通知渠道状态"}, nil
	}
	status, err = notifyChannelStatus(req.Provider, config, status, req.ClearSecrets)
	if err != nil {
		return &types.NotifyActionResp{Code: xerr.ParamError, Msg: err.Error()}, nil
	}
	// 原文用于编辑和回读。运行时与测试通知由 notify.fixMessageTemplate 统一补充高危详情。
	messageTemplate := req.MessageTemplate

	// 转换高危过滤配置
	var highRiskFilter *model.HighRiskFilter
	if req.HighRiskFilter != nil {
		highRiskFilter = &model.HighRiskFilter{
			Enabled:               req.HighRiskFilter.Enabled,
			HighRiskFingerprints:  req.HighRiskFilter.HighRiskFingerprints,
			HighRiskPorts:         convertPortsToIntSlice(req.HighRiskFilter.HighRiskPorts),
			HighRiskPocSeverities: convertSeveritiesToEnglish(req.HighRiskFilter.HighRiskPocSeverities),
			NewAssetNotify:        req.HighRiskFilter.NewAssetNotify,
			NewRiskNotify:         req.HighRiskFilter.NewRiskNotify,
			FixedNotify:           req.HighRiskFilter.FixedNotify,
		}
	}

	doc := &model.NotifyConfig{
		Name:            req.Name,
		Provider:        req.Provider,
		Config:          config,
		Status:          status,
		MessageTemplate: messageTemplate,
		WebURL:          req.WebURL,
		HighRiskFilter:  highRiskFilter,
	}

	if req.Id != "" {
		// 更新
		update := bson.M{
			"name":             req.Name,
			"status":           status,
			"message_template": messageTemplate,
			"web_url":          req.WebURL,
		}
		// 仅改名称、模板或状态时不把列表返回的脱敏值写回数据库。
		if !req.KeepConfig {
			update["config"] = config
		}
		if highRiskFilter != nil {
			update["high_risk_filter"] = highRiskFilter
		}
		err = l.svcCtx.NotifyConfigModel.UpdateChannel(l.ctx, existing, update)
	} else {
		err = l.svcCtx.NotifyConfigModel.CreateChannel(l.ctx, doc)
		if err == nil {
			return &types.NotifyActionResp{Code: xerr.OK, Msg: "保存成功", Id: doc.Id.Hex(), Revision: doc.EditRevision()}, nil
		}
	}
	return notifySaveResult(err), nil
}

func notifySaveResult(err error) *types.NotifyActionResp {
	if errors.Is(err, model.ErrNotifyCredentialsUnavailable) {
		return notifyStorageRefusal("通知凭据存储不可用，未保存")
	}
	if errors.Is(err, mongo.ErrNoDocuments) || mongo.IsDuplicateKeyError(err) {
		return &types.NotifyActionResp{Code: http.StatusConflict, Msg: "通知渠道已存在或已更新，请重新读取后编辑"}
	}
	if err != nil {
		return &types.NotifyActionResp{Code: xerr.ServerError, Msg: "配置保存失败"}
	}
	return &types.NotifyActionResp{Code: xerr.OK, Msg: "保存成功"}
}

// NotifyConfigDeleteLogic 删除通知配置
type NotifyConfigDeleteLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewNotifyConfigDeleteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *NotifyConfigDeleteLogic {
	return &NotifyConfigDeleteLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *NotifyConfigDeleteLogic) NotifyConfigDelete(req *types.NotifyConfigDeleteReq) (resp *types.BaseResp, err error) {
	if _, err := primitive.ObjectIDFromHex(req.Id); err != nil {
		return &types.BaseResp{Code: 400, Msg: "通知渠道编号无效"}, nil
	}
	current, err := l.svcCtx.NotifyConfigModel.FindById(l.ctx, req.Id)
	if err != nil {
		return &types.BaseResp{Code: 500, Msg: "配置读取失败"}, nil
	}
	if current == nil || req.Revision != current.EditRevision() {
		return &types.BaseResp{Code: 409, Msg: "通知渠道已变更，请重新读取"}, nil
	}
	err = l.svcCtx.NotifyConfigModel.Delete(l.ctx, current)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return &types.BaseResp{Code: 409, Msg: "通知渠道已变更，请重新读取"}, nil
	}
	if err != nil {
		return &types.BaseResp{Code: 500, Msg: "删除失败"}, nil
	}

	return &types.BaseResp{Code: 0, Msg: "删除成功"}, nil
}

// NotifyConfigTestLogic 测试通知配置
type NotifyConfigTestLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewNotifyConfigTestLogic(ctx context.Context, svcCtx *svc.ServiceContext) *NotifyConfigTestLogic {
	return &NotifyConfigTestLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *NotifyConfigTestLogic) NotifyConfigTest(req *types.NotifyConfigTestReq) (resp *types.NotifyActionResp, err error) {
	if req.Provider == "" || req.Config == "" {
		return &types.NotifyActionResp{Code: xerr.ParamError, Msg: "参数不完整"}, nil
	}
	if !publicNotifyText(req.Provider) || !publicNotifyTemplate(req.MessageTemplate) {
		return &types.NotifyActionResp{Code: xerr.ParamError, Msg: "请检查通知渠道和模板，不能包含凭据或脱敏占位符"}, nil
	}

	previous := ""
	if req.Id != "" {
		if _, err := primitive.ObjectIDFromHex(req.Id); err != nil {
			return &types.NotifyActionResp{Code: xerr.ParamError, Msg: "通知渠道编号无效"}, nil
		}
		existing, readErr := l.svcCtx.NotifyConfigModel.FindById(l.ctx, req.Id)
		if readErr != nil {
			return &types.NotifyActionResp{Code: xerr.ServerError, Msg: "配置读取失败"}, nil
		}
		if existing == nil || existing.Provider != req.Provider || req.Revision != existing.EditRevision() {
			return &types.NotifyActionResp{Code: http.StatusConflict, Msg: "无法核对通知渠道，请重新读取"}, nil
		}
		if existing.CredentialsUnavailable {
			return notifyStorageRefusal("通知凭据存储不可用，未发送测试通知"), nil
		}
		previous = existing.Config
	} else if req.Revision != "" {
		return &types.NotifyActionResp{Code: xerr.ParamError, Msg: "通知渠道编号缺失"}, nil
	}
	config, err := mergeNotifyConfig(previous, req.Config, req.ClearSecrets)
	if err != nil {
		return &types.NotifyActionResp{Code: xerr.ParamError, Msg: err.Error()}, nil
	}
	err = notify.TestProviderContext(l.ctx, req.Provider, config, req.MessageTemplate)
	if err != nil {
		l.Error("Notification test failed")
		return &types.NotifyActionResp{Code: xerr.ServerError, Msg: notify.TestFailureMessage(err)}, nil
	}
	return &types.NotifyActionResp{Code: xerr.OK, Msg: "测试成功，请检查是否收到通知"}, nil
}

// GetNotifyProviders 获取支持的通知提供者列表
type NotifyProviderListLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewNotifyProviderListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *NotifyProviderListLogic {
	return &NotifyProviderListLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *NotifyProviderListLogic) NotifyProviderList() (resp *types.NotifyProviderListResp, err error) {
	return &types.NotifyProviderListResp{
		Code: 0,
		Msg:  "success",
		List: notifyProviders(),
	}, nil
}

// NotifyProviderCount exposes the size of the same built-in catalog as the
// console without loading any account configuration.
func NotifyProviderCount() int { return len(notifyProviders()) }

func notifyProviders() []types.NotifyProvider {
	return []types.NotifyProvider{
		{
			Id:          "smtp",
			Name:        "邮件 (SMTP)",
			Description: "通过SMTP服务器发送邮件通知",
			ConfigFields: []types.NotifyConfigField{
				{Name: "server", Label: "SMTP服务器", Type: "text", Required: true, Placeholder: "smtp.example.com"},
				{Name: "port", Label: "端口", Type: "number", Required: true, Placeholder: "465"},
				{Name: "username", Label: "用户名", Type: "text", Required: true, Placeholder: "user@example.com"},
				{Name: "password", Label: "密码", Type: "password", Required: true},
				{Name: "fromAddress", Label: "发件人地址", Type: "text", Required: true, Placeholder: "notify@example.com"},
				{Name: "toAddresses", Label: "收件人地址", Type: "textarea", Required: true, Placeholder: "每行一个邮箱地址"},
				{Name: "subject", Label: "邮件主题", Type: "text", Required: false, Placeholder: "扫描任务完成通知"},
				{Name: "useTLS", Label: "使用TLS", Type: "switch", Required: false},
				{Name: "skipVerify", Label: "跳过证书验证", Type: "switch", Required: false},
			},
		},
		{
			Id:          "feishu",
			Name:        "飞书",
			Description: "通过飞书机器人Webhook发送通知",
			ConfigFields: []types.NotifyConfigField{
				{Name: "webhookUrl", Label: "Webhook URL", Type: "text", Required: true, Placeholder: "https://open.feishu.cn/open-apis/bot/v2/hook/xxx"},
				{Name: "secret", Label: "签名密钥", Type: "password", Required: false, Placeholder: "可选，用于签名验证"},
			},
		},
		{
			Id:          "dingtalk",
			Name:        "钉钉",
			Description: "通过钉钉机器人Webhook发送通知",
			ConfigFields: []types.NotifyConfigField{
				{Name: "webhookUrl", Label: "Webhook URL", Type: "text", Required: true, Placeholder: "https://oapi.dingtalk.com/robot/send?access_token=xxx"},
				{Name: "secret", Label: "签名密钥", Type: "password", Required: false, Placeholder: "可选，用于签名验证"},
			},
		},
		{
			Id:          "wecom",
			Name:        "企业微信",
			Description: "通过企业微信机器人Webhook发送通知",
			ConfigFields: []types.NotifyConfigField{
				{Name: "webhookUrl", Label: "Webhook URL", Type: "text", Required: true, Placeholder: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=xxx"},
			},
		},
		{
			Id:          "slack",
			Name:        "Slack",
			Description: "通过Slack Webhook发送通知",
			ConfigFields: []types.NotifyConfigField{
				{Name: "webhookUrl", Label: "Webhook URL", Type: "text", Required: true, Placeholder: "https://hooks.slack.com/services/xxx"},
				{Name: "channel", Label: "频道", Type: "text", Required: false, Placeholder: "#general"},
				{Name: "username", Label: "机器人名称", Type: "text", Required: false, Placeholder: "CSCAN Bot"},
			},
		},
		{
			Id:          "discord",
			Name:        "Discord",
			Description: "通过Discord Webhook发送通知",
			ConfigFields: []types.NotifyConfigField{
				{Name: "webhookUrl", Label: "Webhook URL", Type: "text", Required: true, Placeholder: "https://discord.com/api/webhooks/xxx"},
				{Name: "username", Label: "机器人名称", Type: "text", Required: false, Placeholder: "CSCAN Bot"},
			},
		},
		{
			Id:          "telegram",
			Name:        "Telegram",
			Description: "通过Telegram Bot发送通知",
			ConfigFields: []types.NotifyConfigField{
				{Name: "botToken", Label: "Bot Token", Type: "password", Required: true, Placeholder: "从 @BotFather 获取"},
				{Name: "chatId", Label: "Chat ID", Type: "text", Required: true, Placeholder: "用户或群组ID"},
				{Name: "parseMode", Label: "解析模式", Type: "select", Required: false, Options: []string{"", "Markdown", "MarkdownV2", "HTML"}},
			},
		},
		{
			Id:          "teams",
			Name:        "Microsoft Teams",
			Description: "通过Teams Webhook发送通知",
			ConfigFields: []types.NotifyConfigField{
				{Name: "webhookUrl", Label: "Webhook URL", Type: "text", Required: true, Placeholder: "https://xxx.webhook.office.com/webhookb2/xxx"},
			},
		},
		{
			Id:          "gotify",
			Name:        "Gotify",
			Description: "通过Gotify服务器发送通知",
			ConfigFields: []types.NotifyConfigField{
				{Name: "serverUrl", Label: "服务器地址", Type: "text", Required: true, Placeholder: "https://gotify.example.com"},
				{Name: "token", Label: "应用Token", Type: "password", Required: true},
				{Name: "priority", Label: "优先级", Type: "number", Required: false, Placeholder: "5"},
			},
		},
		{
			Id:          "webhook",
			Name:        "自定义Webhook",
			Description: "发送到自定义HTTP接口",
			ConfigFields: []types.NotifyConfigField{
				{Name: "url", Label: "Webhook URL", Type: "text", Required: true, Placeholder: "https://example.com/api/notify"},
				{Name: "method", Label: "请求方法", Type: "select", Required: false, Options: []string{"POST", "GET"}},
				{Name: "headers", Label: "自定义Headers", Type: "textarea", Required: false, Placeholder: "JSON格式，如: {\"X-Api-Key\": \"xxx\"}"},
				{Name: "bodyTemplate", Label: "请求体模板", Type: "textarea", Required: false, Placeholder: "自定义JSON模板"},
			},
		},
	}
}
