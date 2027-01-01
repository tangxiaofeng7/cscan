package organization

import (
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// OrganizationListHandler 组织列表
func OrganizationListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PageReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.OkJson(w, &types.BaseResp{Code: 400, Msg: "组织请求参数无效，请检查输入"})
			return
		}

		l := logic.NewOrganizationListLogic(r.Context(), svcCtx)
		resp, _ := l.OrganizationList(&req)
		httpx.OkJson(w, resp)
	}
}

func OrganizationOwnershipHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OrganizationOwnershipReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			httpx.OkJson(w, &types.BaseResp{Code: 400, Msg: "组织 ID 无效"})
			return
		}
		l := logic.NewOrganizationListLogic(r.Context(), svcCtx)
		httpx.OkJson(w, l.Ownership(&req))
	}
}

// OrganizationSaveHandler 保存组织
func OrganizationSaveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OrganizationSaveReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			httpx.OkJson(w, &types.BaseResp{Code: 400, Msg: "组织请求参数无效，请检查输入"})
			return
		}

		l := logic.NewOrganizationSaveLogic(r.Context(), svcCtx)
		resp, _ := l.OrganizationSave(&req)
		httpx.OkJson(w, resp)
	}
}

// OrganizationDeleteHandler 删除组织
func OrganizationDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OrganizationDeleteReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			httpx.OkJson(w, &types.BaseResp{Code: 400, Msg: "组织请求参数无效，请检查输入"})
			return
		}

		l := logic.NewOrganizationDeleteLogic(r.Context(), svcCtx)
		resp, _ := l.OrganizationDelete(&req)
		httpx.OkJson(w, resp)
	}
}

// OrganizationUpdateStatusHandler 更新组织状态
func OrganizationUpdateStatusHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OrganizationUpdateStatusReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			httpx.OkJson(w, &types.BaseResp{Code: 400, Msg: "组织请求参数无效，请检查输入"})
			return
		}

		l := logic.NewOrganizationUpdateStatusLogic(r.Context(), svcCtx)
		resp, _ := l.OrganizationUpdateStatus(&req)
		httpx.OkJson(w, resp)
	}
}
