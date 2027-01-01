package dirscan

import (
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// DirScanDetailHandler 单条详情（含request/response大字段）
func DirScanDetailHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DirScanDetailReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}
		l := logic.NewDirScanLogic(r.Context(), svcCtx)
		resp, err := l.GetDirScanDetail(&req)
		if err != nil {
			response.Error(w, err)
		} else {
			httpx.OkJson(w, resp)
		}
	}
}

// DirScanListHandlerV2 目录列表，按需加载详情中的大字段。
func DirScanListHandlerV2(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DirScanResultListReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}
		l := logic.NewDirScanLogic(r.Context(), svcCtx)
		resp, err := l.GetDirScanList(&req)
		if err != nil {
			httpx.OkJson(w, &types.DirScanResultListResp{Code: 500, Msg: "查询失败"})
		} else {
			httpx.OkJson(w, resp)
		}
	}
}
