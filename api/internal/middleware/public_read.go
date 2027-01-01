package middleware

import (
	"context"
	"net/http"
	"time"

	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// PublicConfigRead bounds only the three login-page reads. In particular a
// timeout must not be interpreted as an empty system or a default theme.
func PublicConfigRead[T any](read func(context.Context) (*T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if ctx.Err() == nil {
			result, err := read(ctx)
			if err == nil && result != nil && ctx.Err() == nil {
				httpx.OkJson(w, result)
				return
			}
		}
		response.StatusError(w, http.StatusServiceUnavailable, "配置暂时无法读取，请稍后重试")
	}
}
