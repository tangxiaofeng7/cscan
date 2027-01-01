package logic

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type GeneratePocLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGeneratePocLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GeneratePocLogic {
	return &GeneratePocLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *GeneratePocLogic) GeneratePoc(req *types.GeneratePocReq) (resp *types.GeneratePocResp, err error) {
	// 验证输入
	if req.Description == "" && req.CveId == "" {
		return &types.GeneratePocResp{Code: 400, Msg: "请提供漏洞描述或CVE编号"}, nil
	}

	// 生成POC模板
	// 注意：这里提供一个基础模板，实际生产环境应该接入AI服务（如OpenAI、Claude等）
	content := l.generateBasicTemplate(req)

	return &types.GeneratePocResp{
		Code: 0,
		Msg:  "success",
		Data: &types.GeneratePocData{
			Content: content,
		},
	}, nil
}

// generateBasicTemplate 生成基础POC模板
// 实际生产环境应该调用AI服务生成更智能的POC
func (l *GeneratePocLogic) generateBasicTemplate(req *types.GeneratePocReq) string {
	// 生成模板ID
	templateId := "custom-poc"
	if req.CveId != "" {
		templateId = strings.ToLower(req.CveId)
	} else if req.VulnType != "" {
		templateId = fmt.Sprintf("custom-%s-poc", req.VulnType)
	}

	// 生成名称
	name := "Custom POC"
	if req.CveId != "" {
		name = req.CveId + " Detection"
	} else if req.Description != "" {
		// 取描述的前50个字符作为名称
		name = req.Description
		if len(name) > 50 {
			name = name[:50] + "..."
		}
	}

	// 根据漏洞类型生成不同的模板
	var requestPart string
	switch req.VulnType {
	case "sqli":
		requestPart = `http:
  - method: GET
    path:
      - "{{BaseURL}}/?id=1' AND '1'='1"
      - "{{BaseURL}}/?id=1' AND '1'='2"
    matchers-condition: and
    matchers:
      - type: dsl
        dsl:
          - "contains(body_1, 'expected_content') && !contains(body_2, 'expected_content')"
      - type: status
        status:
          - 200`
	case "xss":
		requestPart = `http:
  - method: GET
    path:
      - "{{BaseURL}}/?q=<script>alert(1)</script>"
    matchers:
      - type: word
        words:
          - "<script>alert(1)</script>"
        part: body`
	case "rce":
		requestPart = `http:
  - method: POST
    path:
      - "{{BaseURL}}/api/exec"
    headers:
      Content-Type: application/json
    body: '{"cmd":"id"}'
    matchers:
      - type: regex
        regex:
          - "uid=[0-9]+.*gid=[0-9]+"
        part: body`
	case "lfi":
		requestPart = `http:
  - method: GET
    path:
      - "{{BaseURL}}/?file=../../../etc/passwd"
      - "{{BaseURL}}/?file=....//....//....//etc/passwd"
    matchers:
      - type: regex
        regex:
          - "root:.*:0:0:"
        part: body`
	case "ssrf":
		requestPart = `http:
  - method: GET
    path:
      - "{{BaseURL}}/?url=http://{{interactsh-url}}"
    matchers:
      - type: word
        part: interactsh_protocol
        words:
          - "http"`
	case "unauth":
		requestPart = `http:
  - method: GET
    path:
      - "{{BaseURL}}/admin"
      - "{{BaseURL}}/admin/"
      - "{{BaseURL}}/manager"
    matchers-condition: and
    matchers:
      - type: status
        status:
          - 200
      - type: word
        words:
          - "admin"
          - "dashboard"
          - "管理"
        condition: or
        part: body`
	case "info-disclosure":
		requestPart = `http:
  - method: GET
    path:
      - "{{BaseURL}}/.git/config"
      - "{{BaseURL}}/.env"
      - "{{BaseURL}}/config.php.bak"
    matchers-condition: or
    matchers:
      - type: word
        words:
          - "[core]"
          - "DB_PASSWORD"
          - "<?php"
        part: body`
	default:
		requestPart = `http:
  - method: GET
    path:
      - "{{BaseURL}}/"
    matchers:
      - type: status
        status:
          - 200
      - type: word
        words:
          - "TODO: Add detection logic"
        part: body`
	}

	// 组装完整模板
	severity := "medium"
	switch req.VulnType {
	case "rce", "sqli":
		severity = "high"
	case "info-disclosure":
		severity = "low"
	}

	description := req.Description
	if description == "" {
		description = "Auto-generated POC template"
	}

	template := fmt.Sprintf(`id: %s

info:
  name: %s
  author: cscan
  severity: %s
  description: |
    %s
  tags: custom,%s

%s
`, templateId, name, severity, description, req.VulnType, requestPart)

	return template
}

// AIConfigLogic AI配置逻辑
type AIConfigLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAIConfigLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AIConfigLogic {
	return &AIConfigLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// GetConfig 获取AI配置
func (l *AIConfigLogic) GetConfig() (*types.AIConfigGetResp, error) {
	configModel := model.NewAPIConfigModel(l.svcCtx.MongoDB)
	doc, err := configModel.FindAIConfigForEdit(l.ctx)
	if errors.Is(err, model.ErrAPIConfigConflict) {
		return &types.AIConfigGetResp{Code: 409, Msg: "配置不一致，请联系管理员核对"}, nil
	}
	if err != nil {
		return &types.AIConfigGetResp{Code: xerr.ServerError, Msg: "读取配置失败"}, nil
	}
	if doc == nil {
		return &types.AIConfigGetResp{
			Code: 0,
			Msg:  "success",
			Data: &types.AIConfig{
				Protocol: "openai",
				Status:   model.StatusEnable,
			},
		}, nil
	}
	if doc.Status == model.StatusDisable {
		return &types.AIConfigGetResp{Code: xerr.OK, Msg: "success", Data: &types.AIConfig{Status: model.StatusDisable}}, nil
	}

	// Key 字段存储格式: protocol|baseUrl|model
	parts := strings.Split(doc.Key, "|")
	protocol, baseUrl, modelName := "openai", "", ""
	// 存量公开字段可能误填了真实密钥。无法核对时保留身份、版本和已知协议，便于修复。
	if len(parts) == 3 && (parts[0] == "openai" || parts[0] == "anthropic") {
		protocol = parts[0]
		if secret, err := openAIConfigSecret(l.svcCtx.Config.AIConfigKey, doc); err == nil {
			if validServiceAddress(parts[1]) && !privateAIField(parts[1], secret) {
				baseUrl = parts[1]
			}
			if !privateAIField(parts[2], secret) {
				modelName = parts[2]
			}
		}
	}

	return &types.AIConfigGetResp{
		Code: 0,
		Msg:  "success",
		Data: &types.AIConfig{
			Id:         doc.Id.Hex(),
			Revision:   doc.Revision,
			Protocol:   protocol,
			BaseUrl:    baseUrl,
			HasApiKey:  doc.Secret != "" || len(doc.SealedSecret) > 0,
			Model:      modelName,
			Status:     doc.Status,
			CreateTime: doc.CreateTime.Format("2006-01-02 15:04:05"),
			UpdateTime: doc.UpdateTime.Format("2006-01-02 15:04:05"),
		},
	}, nil
}

// 地址是公开的配置项，不能把用户名、密码或带凭据的查询串放在这里。
func validServiceAddress(address string) bool {
	u, err := url.Parse(address)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" &&
		u.User == nil && !strings.ContainsAny(address, "|?#")
}

func aiConfigSecret(req *types.AIConfigSaveReq, existing *model.APIConfig) (string, error) {
	if !validServiceAddress(req.BaseUrl) || privateAIField(req.BaseUrl, req.ApiKey) || privateAIField(req.Model, req.ApiKey) ||
		(req.Protocol != "openai" && req.Protocol != "anthropic") {
		return "", errors.New("请检查协议、服务地址和模型名称，地址不能带凭据或查询参数")
	}
	if existing != nil && existing.Secret != "" &&
		(privateAIField(req.BaseUrl, existing.Secret) || privateAIField(req.Model, existing.Secret)) {
		return "", errors.New("服务地址和模型名称不能包含密钥")
	}
	if req.ClearApiKey {
		if req.ApiKey != "" {
			return "", errors.New("不能同时清除和替换密钥")
		}
		return "", nil
	}
	if invalidCredentialReplacement(req.ApiKey) || strings.IndexFunc(req.ApiKey, unicode.IsControl) >= 0 ||
		aiRedaction(req.ApiKey) {
		return "", errors.New("密钥不能仅含空白，也不能包含控制字符或使用脱敏占位符")
	}
	if req.ApiKey != "" {
		return req.ApiKey, nil
	}
	if existing == nil || existing.Secret == "" {
		return "", nil
	}
	parts := strings.Split(existing.Key, "|")
	if len(parts) != 3 || parts[0] != req.Protocol || parts[1] != req.BaseUrl {
		return "", errors.New("协议或服务地址已更改，请重新输入密钥或明确清除")
	}
	return existing.Secret, nil
}

// SaveConfig 保存AI配置
func (l *AIConfigLogic) SaveConfig(req *types.AIConfigSaveReq) (*types.APIConfigSaveResp, error) {
	configModel := model.NewAPIConfigModel(l.svcCtx.MongoDB)
	conflict := &types.APIConfigSaveResp{Code: 409, Msg: "配置已变化或不可编辑，请重新读取后核对"}
	existing, err := configModel.FindAIConfigForEdit(l.ctx)
	if errors.Is(err, model.ErrAPIConfigConflict) {
		return conflict, nil
	}
	if err != nil {
		return &types.APIConfigSaveResp{Code: xerr.ServerError, Msg: "原配置无法核实，未保存"}, nil
	}
	// Bind the edit to the form the administrator actually saw. A new read
	// here cannot supply a missing version on behalf of an older client.
	if existing == nil {
		if req.Id != "" || req.Revision != "" || req.ClearApiKey {
			return conflict, nil
		}
	} else if existing.Status != model.StatusEnable || req.Id != existing.Id.Hex() || req.Revision != existing.Revision {
		return conflict, nil
	}
	// 仅在编辑副本中打开密钥，保留原始存储状态供写入时核对。
	edit := existing
	if existing != nil {
		if secret, openErr := openAIConfigSecret(l.svcCtx.Config.AIConfigKey, existing); openErr == nil {
			current := *existing
			current.Secret = secret
			edit = &current
		} else if !req.ClearApiKey && req.ApiKey == "" {
			return &types.APIConfigSaveResp{Code: xerr.ServerError, Msg: "无法读取原密钥，未保存。请核对服务端配置或明确替换密钥"}, nil
		}
	}
	secret, err := aiConfigSecret(req, edit)
	if err != nil {
		return &types.APIConfigSaveResp{Code: xerr.ParamError, Msg: err.Error()}, nil
	}
	revision := primitive.NewObjectID().Hex()

	// Key 字段存储格式: protocol|baseUrl|model
	keyValue := fmt.Sprintf("%s|%s|%s", req.Protocol, req.BaseUrl, req.Model)
	sealed, err := sealAIConfigSecret(l.svcCtx.Config.AIConfigKey, keyValue, secret)
	if err != nil {
		return &types.APIConfigSaveResp{Code: xerr.ServerError, Msg: "未能加密密钥，未保存。请先配置持久化密钥"}, nil
	}

	if existing != nil {
		// 更新现有配置
		err = configModel.UpdateAIConfig(l.ctx, existing, keyValue, sealed, revision)
	} else {
		// 创建新配置
		doc := &model.APIConfig{
			Platform:     "ai",
			Key:          keyValue,
			SealedSecret: sealed,
			Revision:     revision,
			Status:       model.StatusEnable,
		}
		err = configModel.InsertPlatform(l.ctx, doc)
	}
	if errors.Is(err, model.ErrAPIConfigConflict) {
		return conflict, nil
	}
	if err != nil {
		return &types.APIConfigSaveResp{Code: xerr.ServerError, Msg: "保存配置失败"}, nil
	}

	return &types.APIConfigSaveResp{Code: xerr.OK, Msg: "保存成功", Revision: revision}, nil
}
