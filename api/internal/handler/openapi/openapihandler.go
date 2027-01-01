package openapi

import (
	"errors"
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// Keep the existing 400 contract for missing resources. Only known business
// errors can supply a public message, never driver or parser diagnostics.
func writeOpenLogicErr(w http.ResponseWriter, err error) {
	var business *xerr.CodeError
	if errors.As(err, &business) {
		switch business.Code {
		case xerr.ParamError:
			response.StatusError(w, http.StatusBadRequest, business.Msg)
			return
		case xerr.AssetNotFound, xerr.VulNotFound, xerr.CertNotFound:
			response.StatusError(w, http.StatusBadRequest, xerr.GetMsg(business.Code))
			return
		}
	}
	response.StatusError(w, http.StatusInternalServerError, xerr.GetMsg(xerr.ServerError))
}

func parseOpenRequest(w http.ResponseWriter, r *http.Request, req any) bool {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		response.StatusError(w, http.StatusMethodNotAllowed, "开放 API 仅支持 GET（只读）")
		return false
	}
	if err := httpx.Parse(r, req); err != nil {
		response.StatusError(w, http.StatusBadRequest, "参数解析失败")
		return false
	}
	return true
}

// ---- 资产 ----

func OpenAssetsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OpenAssetsReq
		if !parseOpenRequest(w, r, &req) {
			return
		}
		resp, err := logic.NewOpenAssetsLogic(r.Context(), svcCtx).Assets(&req)
		if err != nil {
			writeOpenLogicErr(w, err)
			return
		}
		response.WriteJSON(w, http.StatusOK, resp)
	}
}

func OpenAssetDetailHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OpenAssetDetailReq
		if !parseOpenRequest(w, r, &req) {
			return
		}
		resp, err := logic.NewOpenAssetDetailLogic(r.Context(), svcCtx).AssetDetail(&req)
		if err != nil {
			writeOpenLogicErr(w, err)
			return
		}
		response.WriteJSON(w, http.StatusOK, resp)
	}
}

// ---- 漏洞 ----

func OpenVulnsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OpenVulnsReq
		if !parseOpenRequest(w, r, &req) {
			return
		}
		resp, err := logic.NewOpenVulnsLogic(r.Context(), svcCtx).Vulns(&req)
		if err != nil {
			writeOpenLogicErr(w, err)
			return
		}
		response.WriteJSON(w, http.StatusOK, resp)
	}
}

func OpenVulnDetailHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OpenVulnDetailReq
		if !parseOpenRequest(w, r, &req) {
			return
		}
		resp, err := logic.NewOpenVulnDetailLogic(r.Context(), svcCtx).VulnDetail(&req)
		if err != nil {
			writeOpenLogicErr(w, err)
			return
		}
		response.WriteJSON(w, http.StatusOK, resp)
	}
}

// ---- 证书 ----

func OpenCertsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OpenCertsReq
		if !parseOpenRequest(w, r, &req) {
			return
		}
		resp, err := logic.NewOpenCertsLogic(r.Context(), svcCtx).Certs(&req)
		if err != nil {
			writeOpenLogicErr(w, err)
			return
		}
		response.WriteJSON(w, http.StatusOK, resp)
	}
}

func OpenCertDetailHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OpenCertDetailReq
		if !parseOpenRequest(w, r, &req) {
			return
		}
		resp, err := logic.NewOpenCertDetailLogic(r.Context(), svcCtx).CertDetail(&req)
		if err != nil {
			writeOpenLogicErr(w, err)
			return
		}
		response.WriteJSON(w, http.StatusOK, resp)
	}
}
