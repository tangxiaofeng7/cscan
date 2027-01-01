package handler

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest"
)

// Use go-zero's real middleware chain, including its verbose and 5xx paths.
func TestHTTPAccessLogPrivacy(t *testing.T) {
	var cfg rest.RestConf
	require.NoError(t, conf.LoadFromJsonBytes([]byte(`{"Name":"test-access","Port":8888,"Mode":"test"}`), &cfg))
	require.True(t, cfg.Middlewares.Log)
	for _, tc := range []struct {
		name     string
		verbose  bool
		disabled bool
		status   int
	}{
		{"unavailable", false, false, 503},
		{"verbose", true, false, 200},
		{"disabled", true, true, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg.Verbose = tc.verbose
			cfg.Middlewares.Log = !tc.disabled
			server, err := NewHTTPServer(cfg)
			require.NoError(t, err)
			t.Cleanup(server.Stop)
			var logs bytes.Buffer
			old := logx.Reset()
			logx.SetWriter(logx.NewWriter(&logs))
			t.Cleanup(func() {
				logx.Reset()
				if old != nil {
					logx.SetWriter(old)
				}
			})
			const payload = `{"password":"private-body"}`
			server.AddRoute(rest.Route{
				Method: http.MethodPost, Path: "/api/v1/login",
				Handler: func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					if err != nil || string(body) != payload || r.Header.Get("Authorization") != "Bearer private-header" ||
						r.URL.Query().Get("token") != "private-query" {
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					w.WriteHeader(tc.status)
					w.Write([]byte(`{"token":"private-response"}`))
				},
			})
			server.AddRoute(rest.Route{
				Method: http.MethodGet, Path: "/api/v1/tech/icon",
				Handler: func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Cache-Control", "public, max-age=86400")
					w.WriteHeader(http.StatusOK)
				},
			})
			app, err := rest.NewServerless(server)
			require.NoError(t, err)
			icon := httptest.NewRecorder()
			app.Serve(icon, httptest.NewRequest(http.MethodGet, "/api/v1/tech/icon", nil))
			require.Equal(t, "public, max-age=86400", icon.Result().Header.Get("Cache-Control"))
			for _, path := range []string{"/api/v1/login", "/missing/private-path"} {
				req := httptest.NewRequest(http.MethodPost, path+"?token=private-query", strings.NewReader(payload))
				req.Header.Set("Authorization", "Bearer private-header")
				req.Header.Set("Cookie", "session=private-cookie")
				req.Header.Set("User-Agent", "private-agent")
				w := httptest.NewRecorder()
				app.Serve(w, req)
				require.Equal(t, "no-store", w.Result().Header.Get("Cache-Control"))
				require.Equal(t, "nosniff", w.Result().Header.Get("X-Content-Type-Options"))
				require.Equal(t, "no-referrer", w.Result().Header.Get("Referrer-Policy"))
				if path == "/api/v1/login" {
					require.Equal(t, tc.status, w.Code)
					require.Contains(t, w.Body.String(), "private-response")
				} else {
					require.Equal(t, http.StatusNotFound, w.Code)
				}
				require.Contains(t, req.RequestURI, "private-query")
			}
			if tc.disabled {
				require.NotContains(t, logs.String(), "[HTTP]")
			} else {
				require.Contains(t, logs.String(), "/api/v1/login")
				require.Contains(t, logs.String(), "404")
			}
			require.NotContains(t, logs.String(), "private-")
		})
	}
}
