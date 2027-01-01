package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/mcpbridge"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/jsonform"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// These handlers are wrapped by both AuthMiddleware and RequireAdmin. Resolve
// the live principal too: a stale role claim or a general PAT cannot administer MCP.
func mcpAdmin[Input, Output any](s *svc.ServiceContext, handle func(context.Context, *svc.ServiceContext, *model.User, Input) (Output, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		fail := func(code int, message string) {
			httpx.WriteJson(w, code, types.BaseResp{Code: code, Msg: message})
		}
		role := middleware.GetRole(ctx)
		if middleware.GetTokenId(ctx) != "" || r.URL.RawQuery != "" || len(r.Header.Values("Authorization")) != 1 ||
			(role != model.RoleSuperadmin && role != model.RoleAdmin) {
			fail(http.StatusForbidden, "请以内置管理员账号登录后操作")
			return
		}
		user, err := s.UserModel.FindById(ctx, middleware.GetUserId(ctx))
		if err != nil {
			fail(http.StatusServiceUnavailable, "无法核验管理员身份")
			return
		}
		if !logic.CanManageMCP(ctx, s, user) {
			fail(http.StatusForbidden, "管理员身份已失效或没有 MCP 管理菜单权限")
			return
		}
		var in Input
		if !readAdminForm(w, r, &in) {
			fail(http.StatusBadRequest, "请求参数无效")
			return
		}
		out, err := handle(ctx, s, user, in)
		if err != nil {
			fail(http.StatusServiceUnavailable, "MCP 管理服务暂时不可用")
			return
		}
		httpx.OkJson(w, out)
	}
}

func readAdminForm(w http.ResponseWriter, r *http.Request, in any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	dec.UseNumber()
	fields, ok := jsonform.Object(dec)
	if !ok || !jsonform.StringLists(fields) {
		return false
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return false
	}
	strict := json.NewDecoder(bytes.NewReader(body))
	strict.DisallowUnknownFields()
	return strict.Decode(in) == nil
}

type configChange struct {
	Enabled      *bool    `json:"enabled"`
	AllowedTools []string `json:"allowedTools"`
	Revision     *int64   `json:"revision"`
}

type configResponse struct {
	types.BaseResp
	Provider       bool                 `json:"provider"`
	PublicEndpoint string               `json:"publicEndpoint"`
	ToolGroups     []model.MCPToolGroup `json:"toolGroups"`
	GrantableTools []string             `json:"grantableTools"`
	OrgLimit       int                  `json:"orgLimit"`

	SupportsServices bool             `json:"supportsServices"`
	Config           *model.MCPConfig `json:"config,omitempty"`
	Tools            []string         `json:"tools,omitempty"`
	CanConfigure     bool             `json:"canConfigure"`
	DetailTransport  bool             `json:"detailTransport"`
}

func configView(cfg model.MCPConfig, user *model.User) configResponse {
	return configResponse{
		Config: &cfg, Tools: model.MCPTools(), CanConfigure: user.Role == model.RoleSuperadmin,
		Provider: true, ToolGroups: model.MCPToolGroups(), OrgLimit: model.MaxMCPOrgs,
		DetailTransport: mcpbridge.InventoryTransportAvailable(), SupportsServices: true,
	}
}

// Never derive a credential destination from Host or forwarded request headers.
func publicMCPEndpoint(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.EscapedPath() != model.MCPEndpoint("") || strings.ContainsAny(raw, "?#\\") {
		return ""
	}
	return u.String()
}

func providerView(ctx context.Context, s *svc.ServiceContext, cfg model.MCPConfig, user *model.User) (configResponse, error) {
	out := configView(cfg, user)
	out.PublicEndpoint = publicMCPEndpoint(s.Config.MCPPublicURL)
	role, err := s.ConsoleRole(ctx, user.Role)
	if err != nil {
		return configResponse{}, err
	}
	out.GrantableTools = []string{}
	if cfg.Enabled && role != nil && role.Name == user.Role {
		out.GrantableTools = middleware.MCPAllowedTools(role, cfg.AllowedTools, out.DetailTransport)
	}
	return out, nil
}

func getMCPConfig(ctx context.Context, s *svc.ServiceContext, user *model.User, _ struct{}) (configResponse, error) {
	cfg, err := model.LoadMCPConfig(ctx, s.MongoDB)
	if err != nil {
		return configResponse{}, err
	}
	return providerView(ctx, s, cfg, user)
}

func saveMCPConfig(ctx context.Context, s *svc.ServiceContext, user *model.User, in configChange) (configResponse, error) {
	event := model.MCPAudit{Action: "config", ActorId: user.Id.Hex(), IP: middleware.GetPeerIP(ctx), Outcome: "denied"}
	defer func() { model.RecordMCPAudit(ctx, s.MongoDB, event) }()
	invalid := func(code int, msg string) (configResponse, error) {
		return configResponse{BaseResp: types.BaseResp{Code: code, Msg: msg}}, nil
	}
	if user.Role != model.RoleSuperadmin {
		return invalid(403, "仅超级管理员可修改服务设置")
	}
	if in.Enabled == nil || in.Revision == nil || in.AllowedTools == nil {
		return invalid(400, "缺少服务开关、工具列表或配置版本")
	}
	cfg, err := model.SaveMCPConfig(ctx, s.MongoDB, model.MCPConfig{
		Enabled: *in.Enabled, AllowedTools: in.AllowedTools, Revision: *in.Revision,
	}, user.Id.Hex())
	switch {
	case errors.Is(err, model.ErrMCPConflict):
		return invalid(409, "配置已被修改，请刷新后重试")
	case errors.Is(err, model.ErrMCPInvalid):
		return invalid(400, "工具列表或配置版本无效")
	case err != nil:
		event.Outcome = "error"
		return configResponse{}, err
	}
	event.Outcome, event.Enabled, event.AllowedTools = "success", &cfg.Enabled, cfg.AllowedTools
	return providerView(ctx, s, cfg, user)
}
