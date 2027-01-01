package user

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func loginUnavailable(w http.ResponseWriter) {
	response.StatusError(w, http.StatusServiceUnavailable, "认证服务暂时不可用，请稍后重试")
}

// 登录和首次注册只能从同一个 JSON 对象读取账号和密码。
func readAccountEntry(w http.ResponseWriter, r *http.Request, username, password *string) bool {
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Content-Type") == "" {
		return false
	}
	return middleware.ReadSettingsObject(w, r, map[string]any{
		"username": username, "password": password,
	}, "username", "password")
}

// LoginHandler 用户登录
func LoginHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	limiter := newLoginBackoff(svcCtx.RedisClient, svcCtx.Config.Mongo.DbName)
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.LoginReq
		if !readAccountEntry(w, r, &req.Username, &req.Password) {
			response.ParamError(w, "登录参数格式错误")
			return
		}

		attempt, wait, err := limiter.begin(r.Context(), loginBucketKey(r.RemoteAddr, req.Username))
		if err != nil {
			logx.Errorf("login backoff unavailable: %T", err)
			loginUnavailable(w)
			return
		}
		if wait > 0 {
			retryLoginLater(w, wait)
			return
		}
		l := logic.NewLoginLogic(r.Context(), svcCtx)
		resp, err := l.Login(&req)
		if err != nil {
			limiter.finish(r.Context(), attempt, http.StatusServiceUnavailable)
			// 认证服务暂时不可用（如 MongoDB 故障）：返回真实 HTTP 503，
			// 让前端/监控能识别基础设施故障，避免误导用户为"密码错误"。
			if errors.Is(err, logic.ErrAuthServiceUnavailable) {
				loginUnavailable(w)
				return
			}
			response.Error(w, err)
			return
		}
		limiter.finish(r.Context(), attempt, resp.Code)
		httpx.OkJson(w, resp)
	}
}

// UserListHandler 用户列表（管理员权限）
func UserListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UserListReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "用户参数格式错误")
			return
		}

		l := logic.NewUserListLogic(r.Context(), svcCtx)
		resp, err := l.UserList(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// UserCreateHandler 创建用户（管理员权限）
func UserCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UserCreateReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			response.ParamError(w, "用户参数格式错误")
			return
		}

		l := logic.NewUserCreateLogic(r.Context(), svcCtx)
		resp, err := l.UserCreate(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// RegisterHandler 公开注册（无需登录，首位注册用户自动成为 superadmin）
func RegisterHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.RegisterReq
		if !readAccountEntry(w, r, &req.Username, &req.Password) {
			response.ParamError(w, "注册参数格式错误")
			return
		}

		l := logic.NewUserRegisterLogic(r.Context(), svcCtx)
		resp, err := l.Register(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// RegistrationConfigGetHandler 获取注册配置（管理员）
func RegistrationConfigGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewRegistrationConfigGetLogic(r.Context(), svcCtx)
		resp, err := l.Get()
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// RegistrationConfigSaveHandler 保存注册配置（管理员）
func RegistrationConfigSaveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.RegistrationConfigSaveReq
		if r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Content-Type") == "" || !middleware.ReadSettingsObject(w, r, map[string]any{
			"enabled": &req.Enabled, "requireApproval": &req.RequireApproval, "revision": &req.Revision,
		}, "enabled", "requireApproval") {
			response.ParamError(w, "注册配置参数格式错误")
			return
		}

		l := logic.NewRegistrationConfigSaveLogic(r.Context(), svcCtx)
		resp, err := l.Save(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// UserApproveHandler 用户审核（管理员：pending → enable/disable）
func UserApproveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UserApproveReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			response.ParamError(w, "用户参数格式错误")
			return
		}

		l := logic.NewUserApproveLogic(r.Context(), svcCtx)
		resp, err := l.Approve(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// SystemStatusHandler 系统状态检测（公开接口，无需认证）
// 用于前端检测是否为首次部署：返回 hasUsers=false 时，前端自动切换到注册模式
func SystemStatusHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return middleware.PublicConfigRead(func(ctx context.Context) (*logic.SystemStatusResp, error) {
		return logic.NewSystemStatusLogic(ctx, svcCtx).Check()
	})
}

// UserUpdateHandler 更新用户
func UserUpdateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UserUpdateReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			response.ParamError(w, "用户参数格式错误")
			return
		}

		l := logic.NewUserUpdateLogic(r.Context(), svcCtx)
		resp, err := l.UserUpdate(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// UserDeleteHandler 删除用户
func UserDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UserDeleteReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			response.ParamError(w, "用户参数格式错误")
			return
		}

		l := logic.NewUserDeleteLogic(r.Context(), svcCtx)
		resp, err := l.UserDelete(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// UserResetPasswordHandler 重置用户密码
func UserResetPasswordHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UserResetPasswordReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			response.ParamError(w, "重置密码参数格式错误")
			return
		}

		l := logic.NewUserResetPasswordLogic(r.Context(), svcCtx)
		resp, err := l.UserResetPassword(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

var preferenceRevision = regexp.MustCompile(`^(initial|[a-f0-9]{24})$`)

// Only omission opts in to the legacy protocol. Do not silently downgrade
// duplicate, empty, null or incorrectly typed revisions to an unguarded save.
func readPreferenceWrite(body io.Reader) (types.SaveScanConfigReq, bool) {
	var req types.SaveScanConfigReq
	dec := json.NewDecoder(body)
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return req, false
	}
	var config, revision *string
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return req, false
		}
		switch key {
		case "config":
			if config != nil || dec.Decode(&config) != nil || config == nil {
				return req, false
			}
			req.Config = *config
		case "revision":
			if revision != nil || dec.Decode(&revision) != nil || revision == nil || !preferenceRevision.MatchString(*revision) {
				return req, false
			}
			req.Revision = *revision
		default:
			return req, false
		}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') || config == nil {
		return req, false
	}
	_, err := dec.Token()
	return req, err == io.EOF
}

// SaveScanConfigHandler 保存用户扫描配置
func SaveScanConfigHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, ok := readPreferenceWrite(http.MaxBytesReader(w, r.Body, 8<<20))
		if !ok {
			response.ParamError(w, "个人配置参数格式错误")
			return
		}

		l := logic.NewScanConfigLogic(r.Context(), svcCtx)
		resp, err := l.SaveScanConfig(r, &req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// GetScanConfigHandler 获取用户扫描配置
func GetScanConfigHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewScanConfigLogic(r.Context(), svcCtx)
		resp, err := l.GetScanConfig(r)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}
