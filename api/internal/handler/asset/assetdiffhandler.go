package asset

import (
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// AssetDiffListHandler 资产变化快照列表
func AssetDiffListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AssetDiffListReq
		if err := httpx.Parse(r, &req); err != nil {
			http.Error(w, "请求参数格式错误", http.StatusBadRequest)
			return
		}

		l := logic.NewAssetDiffListLogic(r.Context(), svcCtx)
		resp, err := l.AssetDiffList(&req)
		if err != nil {
			http.Error(w, "查询失败", http.StatusBadRequest)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}

// AssetDiffStatHandler 资产变化快照聚合统计
func AssetDiffStatHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AssetDiffStatReq
		if err := httpx.Parse(r, &req); err != nil {
			http.Error(w, "请求参数格式错误", http.StatusBadRequest)
			return
		}

		l := logic.NewAssetDiffStatLogic(r.Context(), svcCtx)
		resp, err := l.AssetDiffStat(&req)
		if err != nil {
			http.Error(w, "查询失败", http.StatusBadRequest)
			return
		}
		httpx.OkJsonCtx(r.Context(), w, resp)
	}
}
