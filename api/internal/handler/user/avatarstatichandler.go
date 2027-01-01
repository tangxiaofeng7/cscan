package user

import (
	"bytes"
	"net/http"
	"strings"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
)

// AvatarStaticHandler 提供 /static/avatars/:filename 下的静态文件访问
// 直接走文件系统，禁止目录列表，防止路径穿越。
func AvatarStaticHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 仅允许 HEAD/GET
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		// 验证完整后缀，不能把多段路径截成某个已有头像名。
		filename, ok := strings.CutPrefix(r.URL.Path, "/static/avatars/")
		if !ok {
			http.NotFound(w, r)
			return
		}
		avatar, err := logic.ReadAvatarFile(r.Context(), filename)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/"+avatar.Format)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, filename, avatar.ModTime, bytes.NewReader(avatar.Data))
	}
}
