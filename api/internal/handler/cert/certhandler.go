package cert

import (
	"encoding/json"
	"io"
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"
)

// go-zero 已在这里解压请求体，Content-Length 仍可能只是压缩后的大小。
func readCertQuery(w http.ResponseWriter, r *http.Request, req any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil || json.Unmarshal(body, req) != nil {
		response.ParamError(w, "请求参数格式错误")
		return false
	}
	return true
}

// CertListHandler 证书列表
func CertListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CertListReq
		if !readCertQuery(w, r, &req) {
			return
		}
		l := logic.NewCertLogic(r.Context(), svcCtx)
		resp, err := l.GetCertList(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		_ = json.NewEncoder(w).Encode(resp)
	}
}

// CertDetailHandler 证书详情
func CertDetailHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CertDetailReq
		if !readCertQuery(w, r, &req) {
			return
		}
		l := logic.NewCertLogic(r.Context(), svcCtx)
		resp, err := l.GetCertDetail(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		_ = json.NewEncoder(w).Encode(resp)
	}
}
