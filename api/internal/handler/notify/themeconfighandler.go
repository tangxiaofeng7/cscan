package notify

import (
	"context"
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"
)

// ThemeConfigGetHandler 获取主题配置
func ThemeConfigGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return middleware.PublicConfigRead(func(ctx context.Context) (*types.ThemeConfigResp, error) {
		return logic.NewThemeConfigGetLogic(ctx, svcCtx).ThemeConfigGet()
	})
}

// ThemeConfigSaveHandler 保存主题配置
func ThemeConfigSaveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ThemeConfigSaveReq
		if r.URL.RawQuery != "" || r.URL.ForceQuery || !middleware.ReadSettingsObject(w, r, map[string]any{
			"theme": &req.Theme, "themeStyle": &req.ThemeStyle,
		}, "theme") {
			response.StatusError(w, http.StatusBadRequest, "主题配置参数格式错误")
			return
		}
		l := logic.NewThemeConfigSaveLogic(r.Context(), svcCtx)
		resp, err := l.ThemeConfigSave(&req)
		if err != nil || resp == nil {
			response.StatusError(w, http.StatusInternalServerError, "保存主题配置失败")
			return
		}
		response.WriteJSON(w, http.StatusOK, resp)
	}
}
