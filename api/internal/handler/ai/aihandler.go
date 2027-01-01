package ai

import (
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

func GeneratePocHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GeneratePocReq
		if err := httpx.Parse(r, &req); err != nil {
			httpx.WriteJson(w, http.StatusOK, &types.GeneratePocResp{Code: 400, Msg: "请求参数格式错误"})
			return
		}

		l := logic.NewGeneratePocLogic(r.Context(), svcCtx)
		resp, err := l.GeneratePoc(&req)
		if err != nil {
			httpx.WriteJson(w, http.StatusOK, &types.GeneratePocResp{Code: 500, Msg: "生成失败"})
			return
		}

		httpx.WriteJson(w, http.StatusOK, resp)
	}
}

// AIConfigGetHandler 获取AI配置
func AIConfigGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewAIConfigLogic(r.Context(), svcCtx)
		resp, err := l.GetConfig()
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.WriteJson(w, http.StatusOK, resp)
	}
}

// AIConfigSaveHandler 保存AI配置
func AIConfigSaveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AIConfigSaveReq
		if r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Content-Type") == "" ||
			!middleware.ReadSettingsObject(w, r, map[string]any{
				"id": &req.Id, "revision": &req.Revision, "protocol": &req.Protocol,
				"baseUrl": &req.BaseUrl, "model": &req.Model, "apiKey": &req.ApiKey,
				"clearApiKey": &req.ClearApiKey,
			}, "protocol", "baseUrl", "model") {
			response.ParamError(w, "AI 配置参数格式错误")
			return
		}

		l := logic.NewAIConfigLogic(r.Context(), svcCtx)
		resp, err := l.SaveConfig(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.WriteJson(w, http.StatusOK, resp)
	}
}

func AIConfigModelsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return aiConfigAction(svcCtx, (*logic.AIConfigLogic).FetchModels)
}

func AIConfigTestHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return aiConfigAction(svcCtx, (*logic.AIConfigLogic).TestConnection)
}

func aiConfigAction(
	svcCtx *svc.ServiceContext,
	action func(*logic.AIConfigLogic, *types.AIConfigActionReq) (*types.AIConfigActionResp, error),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AIConfigActionReq
		if r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Content-Type") == "" ||
			!middleware.ReadSettingsObject(w, r, map[string]any{
				"id": &req.Id, "revision": &req.Revision, "protocol": &req.Protocol,
				"baseUrl": &req.BaseUrl, "model": &req.Model,
			}, "protocol", "baseUrl") {
			response.ParamError(w, "AI 配置参数格式错误")
			return
		}
		resp, err := action(logic.NewAIConfigLogic(r.Context(), svcCtx), &req)
		if err != nil {
			response.Error(w, err)
			return
		}
		response.WriteJSON(w, http.StatusOK, resp)
	}
}
