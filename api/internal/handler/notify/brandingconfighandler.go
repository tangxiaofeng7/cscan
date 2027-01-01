package notify

import (
	"context"
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// BrandingConfigGetHandler 获取品牌配置（Logo / 标题）
func BrandingConfigGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return middleware.PublicConfigRead(func(ctx context.Context) (*types.BrandingConfigResp, error) {
		return logic.NewBrandingConfigGetLogic(ctx, svcCtx).BrandingConfigGet()
	})
}

// BrandingConfigSaveHandler 保存品牌配置（Logo / 标题）
func BrandingConfigSaveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.BrandingConfigSaveReq
		if r.URL.RawQuery != "" || r.URL.ForceQuery || r.Header.Get("Content-Type") == "" || !middleware.ReadSettingsObject(w, r, map[string]any{
			"title": &req.Title, "logoData": &req.LogoData, "revision": &req.Revision,
		}, "title", "logoData") {
			response.ParamError(w, "品牌配置参数格式错误")
			return
		}

		l := logic.NewBrandingConfigSaveLogic(r.Context(), svcCtx)
		resp, err := l.BrandingConfigSave(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}
