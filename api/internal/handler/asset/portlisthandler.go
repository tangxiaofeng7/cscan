package asset

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
)

func PortListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PortListReq
		if err := httpx.Parse(r, &req); err != nil {
			// 统一使用业务信封返回错误，与项目其它 handler 保持一致
			httpx.OkJson(w, &types.PortListResp{Code: 400, Msg: "请求参数格式错误"})
			return
		}

		l := logic.NewPortListLogic(r.Context(), svcCtx)
		resp, err := l.PortList(&req)
		if err != nil {
			http.Error(w, "查询失败", http.StatusBadRequest)
		} else {
			httpx.OkJson(w, resp)
		}
	}
}
