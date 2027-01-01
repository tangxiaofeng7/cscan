package user

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/mcpbridge"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// 个人中心的无参数请求兼容空请求体和空 JSON 对象。分块传输时也要检查实际内容。
func emptyPersonalRequest(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	if err != nil {
		return false
	}
	if len(body) == 0 {
		return true
	}
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil || mediaType != "application/json" {
			return false
		}
	}
	var fields map[string]json.RawMessage
	return json.Unmarshal(body, &fields) == nil && fields != nil && len(fields) == 0
}

func UserProfileGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !emptyPersonalRequest(w, r) {
			response.ParamError(w, "个人资料查询参数格式错误")
			return
		}
		l := logic.NewUserProfileLogic(r.Context(), svcCtx)
		resp, err := l.UserProfileGet()
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

func UserProfileUpdateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UserProfileUpdateReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			response.ParamError(w, "个人资料参数格式错误")
			return
		}
		l := logic.NewUserProfileLogic(r.Context(), svcCtx)
		resp, err := l.UserProfileUpdate(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

func UserPasswordChangeHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UserPasswordChangeReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			response.ParamError(w, "修改密码参数格式错误")
			return
		}
		l := logic.NewUserProfileLogic(r.Context(), svcCtx)
		resp, err := l.UserPasswordChange(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

func UserTokenCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var req types.UserTokenCreateReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			response.ParamError(w, "令牌参数格式错误")
			return
		}
		l := logic.NewUserProfileLogic(r.Context(), svcCtx)
		resp, err := l.UserTokenCreate(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// The resource-aware wizard uses a dedicated route so an older server
// cannot silently ignore resourceMode and issue an account-wide token.
func UserTokenGrantHandler(svcCtx *svc.ServiceContext, preview bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var req types.UserTokenCreateReq
		if !middleware.ReadTokenGrant(w, r, &req) || req.ExpiresType == "" {
			response.ParamError(w, "请明确指定令牌范围和有效期")
			return
		}
		l := logic.NewUserProfileLogic(r.Context(), svcCtx)
		var result any
		var err error
		if req.Kind == "mcp" {
			result, err = l.MCPTokenGrant(&req, preview, mcpbridge.InventoryTransportAvailable())
		} else if req.Kind != "api" || req.PlatformSummary || req.MCPTools != nil || req.ReviewedRevision != nil ||
			(preview && req.ReviewedRoutes != nil) ||
			(!preview && req.ResourceMode == "organizations" && len(req.ReviewedRoutes) == 0) ||
			(req.ResourceMode != "organizations" && req.ResourceMode != "account") {
			response.ParamError(w, "请明确指定令牌范围和有效期")
			return
		} else if preview {
			result, err = l.PreviewToken(&req)
		} else {
			result, err = l.UserTokenCreate(&req)
		}
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, result)
	}
}

func UserTokenListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var req struct {
			Kind      string `json:"kind,optional"`
			AllOwners bool   `json:"allOwners,optional"`
			Page      int    `json:"page,optional"`
			PageSize  int    `json:"pageSize,optional"`
			Keyword   string `json:"keyword,optional"`
		}
		if r.ContentLength != 0 && (httpx.Parse(r, &req) != nil || (req.Kind != "" && req.Kind != "api" && req.Kind != "mcp")) {
			response.ParamError(w, "令牌类型无效")
			return
		}
		l := logic.NewUserProfileLogic(r.Context(), svcCtx)
		if req.Kind == "mcp" {
			resp, err := l.MCPTokenList(logic.MCPClientsRequest{
				Page: req.Page, PageSize: req.PageSize, Keyword: req.Keyword,
			}, req.AllOwners)
			if err != nil {
				response.Error(w, err)
				return
			}
			httpx.OkJson(w, resp)
			return
		}
		list := l.UserTokenList
		if req.Kind == "api" {
			list = l.PersonalAPITokens
		}
		resp, err := list()
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

func UserTokenSetStatusHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var req types.UserTokenSetStatusReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			response.ParamError(w, "令牌参数格式错误")
			return
		}
		l := logic.NewUserProfileLogic(r.Context(), svcCtx)
		resp, err := l.UserTokenSetStatus(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

func UserTokenScopeListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !emptyPersonalRequest(w, r) {
			response.ParamError(w, "令牌权限查询参数格式错误")
			return
		}
		l := logic.NewUserProfileLogic(r.Context(), svcCtx)
		resp, err := l.UserTokenScopeList()
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}
