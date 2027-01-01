package user

import (
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// UserOnboardingCompleteHandler 标记当前用户首次引导已完成（T4.2）
func UserOnboardingCompleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !emptyPersonalRequest(w, r) {
			response.ParamError(w, "引导完成参数格式错误")
			return
		}
		l := logic.NewUserOnboardingLogic(r.Context(), svcCtx)
		resp, err := l.UserOnboardingComplete()
		if err != nil {
			httpx.OkJson(w, &types.BaseResp{Code: 500, Msg: "更新失败"})
			return
		}
		httpx.OkJson(w, resp)
	}
}
