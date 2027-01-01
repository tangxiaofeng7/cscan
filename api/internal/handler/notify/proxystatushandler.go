package notify

import (
	"errors"
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/core/logx"
)

// ProxyStatusGetHandler 返回各节点最近一次的检测结果。
func ProxyStatusGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if readProxyBody[struct{}](w, r, true) == nil {
			return
		}
		page, err := logic.GetProxyStatus(r.Context(), svcCtx.MongoDB, svcCtx.RedisClient)
		if err != nil {
			logx.Errorf("[ProxyStatus] read failed: %T", err)
			response.StatusError(w, http.StatusServiceUnavailable, "代理检测结果暂时不可用")
			return
		}
		response.Success(w, page)
	}
}

// ProxyStatusCheckHandler 检测所选节点并留存结果，未指定时检测全部节点。
func ProxyStatusCheckHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := readProxyBody[logic.ProxyStatusRequest](w, r, false)
		if req == nil {
			return
		}
		page, err := logic.CheckProxyNodes(r.Context(), svcCtx, *req)
		switch {
		case errors.Is(err, logic.ErrProxyInvalid):
			response.StatusError(w, http.StatusBadRequest, "代理检测参数无效")
		case err != nil:
			logx.Errorf("[ProxyStatus] check failed: %T", err)
			response.StatusError(w, http.StatusServiceUnavailable, "代理检测结果暂时不可用")
		default:
			response.Success(w, page)
		}
	}
}
