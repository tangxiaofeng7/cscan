package user

import (
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// UserOnboardingStatusHandler 查询当前用户首次引导是否已完成（T4.2）
func UserOnboardingStatusHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return OnboardingStatusHandler(svcCtx, true)
}

// OnboardingStatusHandler separates feature availability from the user's saved preference.
func OnboardingStatusHandler(svcCtx *svc.ServiceContext, guideAvailable bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !emptyPersonalRequest(w, r) {
			response.ParamError(w, "引导状态查询参数格式错误")
			return
		}
		l := logic.NewUserOnboardingLogic(r.Context(), svcCtx)
		resp, err := l.UserOnboardingStatus()
		if err != nil {
			http.Error(w, "查询失败", http.StatusBadRequest)
			return
		}
		httpx.OkJson(w, struct {
			*types.UserOnboardingStatusResp
			GuideAvailable bool `json:"guideAvailable"`
		}{resp, guideAvailable})
	}
}
