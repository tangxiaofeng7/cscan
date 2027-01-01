package notify

import (
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/pkg/response"
)

// ProxyConfigHistoryHandler 返回代理配置的变更与审计记录，权限与其他代理接口相同。
func ProxyConfigHistoryHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := readProxyBody[logic.ProxyHistoryRequest](w, r, false)
		if req == nil {
			return
		}
		if !req.Valid() {
			response.StatusError(w, http.StatusBadRequest, "代理历史参数无效")
			return
		}
		page, err := logic.GetProxyHistory(r.Context(), svcCtx.MongoDB, *req)
		if err != nil {
			response.StatusError(w, http.StatusServiceUnavailable, "代理历史暂时不可用")
			return
		}
		response.Success(w, page)
	}
}
