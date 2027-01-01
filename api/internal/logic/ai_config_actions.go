package logic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"cscan/api/internal/types"
	"cscan/internal/jsonform"
	"cscan/internal/model"
)

func (l *AIConfigLogic) FetchModels(req *types.AIConfigActionReq) (*types.AIConfigActionResp, error) {
	return l.savedAIAction(req, true), nil
}

func (l *AIConfigLogic) TestConnection(req *types.AIConfigActionReq) (*types.AIConfigActionResp, error) {
	return l.savedAIAction(req, false), nil
}

func aiActionError(code int, reason string) *types.AIConfigActionResp {
	return &types.AIConfigActionResp{Code: code, Msg: "AI 服务请求失败", Reason: reason}
}

func (l *AIConfigLogic) savedAIAction(req *types.AIConfigActionReq, list bool) *types.AIConfigActionResp {
	if req.Id == "" || req.Revision == "" {
		return aiActionError(http.StatusConflict, "CHANGED")
	}
	doc, err := model.NewAPIConfigModel(l.svcCtx.MongoDB).FindAIConfigForEdit(l.ctx)
	if errors.Is(err, model.ErrAPIConfigConflict) {
		return aiActionError(http.StatusConflict, "CHANGED")
	}
	if err != nil {
		return &types.AIConfigActionResp{Code: 500, Msg: "读取 AI 配置失败"}
	}
	if doc == nil || doc.Status != model.StatusEnable || req.Id != doc.Id.Hex() ||
		req.Revision != doc.Revision || strings.Count(doc.Key, "|") != 2 {
		return aiActionError(http.StatusConflict, "CHANGED")
	}
	// 表单地址仅用于核对。密钥、协议和实际请求地址必须来自同一条已保存的配置。
	cfg := NewAIClientFromConfig(doc)
	if cfg.protocol != req.Protocol || cfg.baseUrl != req.BaseUrl {
		return aiActionError(409, "CHANGED")
	}
	if !validServiceAddress(cfg.baseUrl) || (cfg.protocol != "openai" && cfg.protocol != "anthropic") {
		return aiActionError(400, "INVALID_URL")
	}
	if !list {
		cfg.model = strings.TrimSpace(req.Model)
		if cfg.model == "" || strings.Contains(cfg.model, "|") || len(cfg.model) > 512 {
			return aiActionError(400, "NO_MODEL")
		}
	}
	// 先核对身份、版本和目标，再打开本次读取到的密钥。旧页面不能使用轮换后的新密钥。
	secret, err := openAIConfigSecret(l.svcCtx.Config.AIConfigKey, doc)
	if err != nil {
		return &types.AIConfigActionResp{Code: 500, Msg: "读取 AI 密钥失败"}
	}
	cfg.apiKey = strings.TrimSpace(secret)
	if cfg.apiKey == "" {
		return aiActionError(http.StatusConflict, "CHANGED")
	}
	if privateAIField(cfg.baseUrl, cfg.apiKey) {
		return aiActionError(http.StatusBadRequest, "INVALID_URL")
	}
	if privateAIField(req.Model, cfg.apiKey) {
		return aiActionError(http.StatusBadRequest, "NO_MODEL")
	}
	request, err := cfg.configRequest(l.ctx, list)
	if err != nil {
		return aiActionError(400, "INVALID_URL")
	}
	client := aiConfigHTTPClient(request.URL.Hostname())
	resp, err := client.Do(request)
	if err != nil {
		return aiTransportError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// 上游拒绝密钥不代表控制台登录失效，不透传原文或顶层 401。
		failure := aiActionError(502, "HTTP")
		failure.Status = resp.StatusCode
		return failure
	}
	const limit = 2 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return aiTransportError(err)
	}
	if len(body) > limit {
		return aiActionError(502, "INVALID_RESPONSE")
	}
	return cfg.configResponse(body, list)
}

func (c *AIClient) configRequest(ctx context.Context, list bool) (*http.Request, error) {
	u, err := url.Parse(c.baseUrl)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(u.EscapedPath(), "/")
	anthropic := c.protocol == "anthropic"
	bigModel := u.Scheme == "https" && strings.EqualFold(u.Hostname(), "open.bigmodel.cn") &&
		(u.Port() == "" || u.Port() == "443")
	if list && base == "/anthropic" {
		base = ""
	}
	if list && bigModel && (base == "/api/anthropic" || base == "/api/anthropic/v1" || base == "/api/paas/v4") {
		base, anthropic = "/api/paas/v4", false
	} else if !strings.HasSuffix(strings.ToLower(base), "/v1") && !(bigModel && base == "/api/paas/v4") {
		base += "/v1"
	}
	method, path := http.MethodGet, "/models"
	var body io.Reader
	if !list {
		method, path = http.MethodPost, "/chat/completions"
		if anthropic {
			path = "/messages"
		}
		// 两种协议的最小探测消息格式相同，不接收调用者自定义的提示词。
		payload, err := json.Marshal(openAIRequest{
			Model: c.model, MaxTokens: 10, Messages: []chatMessage{{Role: "user", Content: "Hi"}},
		})
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, method, u.Scheme+"://"+u.Host+base+path, body)
	if err != nil {
		return nil, err
	}
	if !list {
		request.Header.Set("Content-Type", "application/json")
	}
	if anthropic {
		request.Header.Set("x-api-key", c.apiKey)
		request.Header.Set("anthropic-version", "2023-06-01")
	} else {
		request.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	return request, nil
}

func (c *AIClient) configResponse(body []byte, list bool) *types.AIConfigActionResp {
	// 上游回执中的同名字段不能靠出现顺序决定错误还是成功。
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if _, ok := jsonform.Object(decoder); !ok {
		return aiActionError(http.StatusBadGateway, "INVALID_RESPONSE")
	}
	result := &types.AIConfigActionResp{Msg: "success"}
	if list {
		var reply struct {
			Data  []struct{ ID string }
			Error *json.RawMessage
		}
		if json.Unmarshal(body, &reply) != nil || reply.Error != nil || reply.Data == nil {
			return aiActionError(502, "INVALID_RESPONSE")
		}
		for _, entry := range reply.Data {
			id := strings.TrimSpace(entry.ID)
			if id != "" && len(id) <= 512 && !privateAIField(entry.ID, c.apiKey) {
				result.Models = append(result.Models, id)
			}
		}
		if len(result.Models) == 0 {
			return aiActionError(502, "EMPTY")
		}
		sort.Strings(result.Models)
		result.Models = slices.Compact(result.Models)
	} else if c.protocol == "anthropic" {
		var reply anthropicResponse
		if json.Unmarshal(body, &reply) != nil || reply.Error != nil {
			return aiActionError(502, "INVALID_RESPONSE")
		}
		for _, part := range reply.Content {
			if (part.Type == "text" || part.Type == "") && strings.TrimSpace(part.Text) != "" {
				return result
			}
		}
		return aiActionError(502, "INVALID_RESPONSE")
	} else {
		var reply openAIResponse
		if json.Unmarshal(body, &reply) != nil || reply.Error != nil || len(reply.Choices) == 0 ||
			strings.TrimSpace(reply.Choices[0].Message.Content) == "" {
			return aiActionError(502, "INVALID_RESPONSE")
		}
	}
	return result
}

var (
	errAITargetBlocked = errors.New("AI service address not allowed")
	aiSharedNetwork    = netip.MustParsePrefix("100.64.0.0/10")
)

func aiTransportError(err error) *types.AIConfigActionResp {
	if errors.Is(err, errAITargetBlocked) {
		return aiActionError(400, "BLOCKED_TARGET")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return aiActionError(502, "TIMEOUT")
	}
	return aiActionError(502, "NETWORK")
}

// 只在本地开发时允许显式回环服务。按实际拨号 IP 检查，防止域名解析到内部服务。
func aiConfigHTTPClient(host string) *http.Client {
	ip, _ := netip.ParseAddr(host)
	local := os.Getenv("CSCAN_DEV") == "1" && (strings.EqualFold(host, "localhost") || ip.IsLoopback())
	dialer := &net.Dialer{ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error {
		target, err := netip.ParseAddrPort(address)
		addr := target.Addr().Unmap()
		public := addr.IsGlobalUnicast() && !addr.IsPrivate() && !aiSharedNetwork.Contains(addr)
		if err == nil && ((local && addr.IsLoopback()) || (!local && public)) {
			return nil
		}
		return errAITargetBlocked
	}}
	return &http.Client{
		Timeout:       20 * time.Second,
		Transport:     &http.Transport{DialContext: dialer.DialContext, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
