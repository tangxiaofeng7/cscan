package blacklist

import (
	"encoding/json"
	"io"
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// BlacklistConfigGetHandler 获取黑名单配置
func BlacklistConfigGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewBlacklistLogic(r.Context(), svcCtx)
		resp, err := l.GetBlacklistConfig()
		if err != nil {
			http.Error(w, "读取配置失败", http.StatusBadRequest)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// BlacklistConfigSaveHandler 保存黑名单配置
func BlacklistConfigSaveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, ok := readBlacklistRequest(http.MaxBytesReader(w, r.Body, 8<<20))
		if !ok {
			response.ParamError(w, "黑名单参数错误")
			return
		}

		l := logic.NewBlacklistLogic(r.Context(), svcCtx)
		httpx.OkJsonCtx(r.Context(), w, l.SaveBlacklistConfig(&req))
	}
}

// 普通结构体解码会忽略大小写并覆盖同名值，可能把拒绝规则意外清空。
func readBlacklistRequest(body io.Reader) (types.BlacklistConfigSaveReq, bool) {
	status := "enable"
	req := types.BlacklistConfigSaveReq{Status: &status}
	d := json.NewDecoder(body)
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return req, false
	}
	remaining := map[string]**string{"rules": &req.Rules, "status": &req.Status, "revision": &req.Revision}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		dest := remaining[key]
		if err != nil || !ok || dest == nil || d.Decode(dest) != nil || *dest == nil {
			return req, false
		}
		delete(remaining, key)
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') {
		return req, false
	}
	_, err := d.Token()
	return req, err == io.EOF
}

// BlacklistRulesHandler 获取黑名单规则列表（供Worker调用）
func BlacklistRulesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewBlacklistLogic(r.Context(), svcCtx)
		resp, err := l.GetBlacklistRules()
		if err != nil {
			http.Error(w, "读取规则失败", http.StatusBadRequest)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}
