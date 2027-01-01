package dashboard

import (
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

func DashboardResourcesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := logic.DashboardResources(r.Context(), svcCtx)
		if err != nil {
			response.Error(w, err)
			return
		}
		response.Success(w, data)
	}
}

// DashboardChangesHandler 工作台变化数据（资产变化 / 风险变化）
func DashboardChangesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DashboardChangesReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewDashboardChangesLogic(r.Context(), svcCtx)
		resp, err := l.DashboardChanges(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}
