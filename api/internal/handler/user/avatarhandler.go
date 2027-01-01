package user

import (
	"io"
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// UserAvatarUploadHandler 用户头像上传
// 管理员在用户管理中为任意用户上传头像；普通用户也可上传自己的头像。
func UserAvatarUploadHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if middleware.GetUserId(r.Context()) == "" {
			response.ErrorWithCode(w, xerr.Unauthorized, "未认证")
			return
		}
		// ParseMultipartForm 的参数只控制内存使用量，另行限制整个请求体。
		const maxRequest = 5 << 20
		r.Body = http.MaxBytesReader(w, r.Body, maxRequest)
		if r.ContentLength > maxRequest || r.ParseMultipartForm(maxRequest) != nil {
			response.ParamError(w, "头像文件过大或格式错误")
			return
		}

		defer r.MultipartForm.RemoveAll()
		files := r.MultipartForm.File["file"]
		if len(files) != 1 || len(r.MultipartForm.File) != 1 {
			response.ParamError(w, "请上传一个头像文件")
			return
		}
		// 表单解析在 MIME 结束边界停下。发布前用同一个 MaxBytesReader 读完请求体。
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			response.ParamError(w, "头像文件过大或格式错误")
			return
		}

		l := logic.NewUserAvatarUploadLogic(r.Context(), svcCtx)
		resp, err := l.Upload(files[0])
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// UserUpdateAvatarHandler 更新当前登录用户的头像（自助）
func UserUpdateAvatarHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userId := middleware.GetUserId(r.Context())
		if userId == "" {
			response.ErrorWithCode(w, xerr.Unauthorized, "未认证")
			return
		}
		var req types.UserUpdateAvatarReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			response.ParamError(w, "头像参数格式错误")
			return
		}

		l := logic.NewUserUpdateAvatarLogic(r.Context(), svcCtx)
		resp, err := l.Update(userId, &req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}
