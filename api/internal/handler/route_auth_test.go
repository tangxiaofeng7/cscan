package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
)

func registeredRoutes(t *testing.T, s *svc.ServiceContext) []rest.Route {
	t.Helper()
	var config rest.RestConf
	require.NoError(t, conf.FillDefault(&config))
	config.DevServer.Enabled = false
	config.Name = "test"
	server, err := rest.NewServer(config)
	require.NoError(t, err)
	t.Cleanup(server.Stop)
	limiter := middleware.NewTokenRateLimiter(120, time.Minute)
	t.Cleanup(limiter.Stop)
	patLimiter := middleware.NewTokenRateLimiter(600, time.Minute)
	t.Cleanup(patLimiter.Stop)
	registerUserRoutes(server, s, limiter, patLimiter)
	return server.Routes()
}

func requestStatus(t *testing.T, route rest.Route, token string) int {
	t.Helper()
	req := httptest.NewRequest(route.Method, route.Path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	route.Handler(w, req)
	var body struct{ Code *int }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), route.Path)
	require.NotNil(t, body.Code, route.Path)
	if w.Code != http.StatusOK {
		require.Equal(t, w.Code, *body.Code, route.Path)
	} else {
		require.Zero(t, *body.Code, route.Path)
	}
	return w.Code
}

func TestUserRouteAuthenticationAndScopes(t *testing.T) {
	routes := registeredRoutes(t, &svc.ServiceContext{})
	require.NotEmpty(t, routes)
	seen := make(map[string]bool)
	for _, route := range routes {
		key := route.Method + " " + route.Path
		require.False(t, seen[key], "duplicate route: %s", key)
		seen[key] = true
		require.Equal(t, http.StatusUnauthorized, requestStatus(t, route, ""), key)
		scope := middleware.RouteToScope(route.Path)
		if scope == middleware.ScopeAll && route.Path != "/api/v1/worker/install/command" && route.Path != "/api/v1/httpservice/config" {
			t.Errorf("classify the PAT action for %s", key)
		}
		if strings.Contains(route.Path, "/clear") || strings.HasSuffix(route.Path, "/delete") {
			require.NotContains(t, string(scope), ":read", key)
		}
	}
	t.Logf("verified %d protected routes", len(seen))
}

func boundaryServer(t *testing.T, s *svc.ServiceContext) (*rest.Serverless, []rest.Route) {
	t.Helper()
	s.RedisClient = redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = s.RedisClient.Close() })
	var cfg rest.RestConf
	require.NoError(t, conf.FillDefault(&cfg))
	cfg.Name, cfg.DevServer.Enabled, cfg.Middlewares.Log = "http-boundaries", false, false
	server, err := NewHTTPServer(cfg)
	require.NoError(t, err)
	t.Cleanup(server.Stop)
	t.Cleanup(registerHTTPRoutes(server, s, nil))
	app, err := rest.NewServerless(server)
	require.NoError(t, err)
	return app, server.Routes()
}

// Exercise the production router and middleware with no credentials. Each
// exception to the default 401 must specify its own HTTP and body contract.
func TestRegisteredHTTPBoundariesMongo(t *testing.T) {
	app, routes := boundaryServer(t, isolatedConsoleDB(t))

	type result struct{ status, code int }
	const plain = -1
	exceptions := map[string]result{
		"GET /health":                            {200, 0},
		"GET /api/v1/health":                     {200, 0},
		"POST /api/v1/system/status":             {200, 0},
		"POST /api/v1/theme/config/get":          {200, 0},
		"POST /api/v1/branding/config/get":       {200, 0},
		"POST /api/v1/login":                     {200, 400},
		"POST /api/v1/register":                  {200, 400},
		"POST /api/v1/worker/validate":           {400, 400},
		"GET /api/v1/worker/download":            {404, plain},
		"GET /api/v1/worker/ws":                  {403, plain},
		"GET /api/v1/tech/icon":                  {200, 400},
		"GET /static/avatars/:filename":          {404, plain},
		"GET /static/docker-compose-worker.yaml": {200, plain},
		"GET /static/worker-tune.sh":             {200, plain},
		"GET /static/worker-tune.ps1":            {200, plain},
		"GET /api/mcp":                           {405, plain},
		"GET /api/mcp/:serviceId":                {405, plain},
		"POST /api/mcp":                          {401, plain},
		"POST /api/mcp/:serviceId":               {401, plain},
	}
	seen := make(map[string]bool)
	for _, route := range routes {
		key := route.Method + " " + route.Path
		require.False(t, seen[key], key)
		seen[key] = true
		want, ok := exceptions[key]
		if !ok {
			want = result{http.StatusUnauthorized, http.StatusUnauthorized}
		}
		delete(exceptions, key)
		t.Run(key, func(t *testing.T) {
			path := strings.NewReplacer(":serviceId", "fixture", ":filename", "missing", ":id", "000000000000000000000001").Replace(route.Path)
			if path == "/api/v1/worker/download" {
				path += "?os=private-diagnostic"
			}
			req := httptest.NewRequest(route.Method, path, strings.NewReader("{"))
			req.Header.Set("Content-Type", "application/json")
			if path == "/api/v1/worker/ws" {
				req.Header.Set("Origin", "https://other.invalid")
			}
			w := httptest.NewRecorder()
			app.Serve(w, req)
			require.Equal(t, want.status, w.Code)
			headers := w.Result().Header
			require.Contains(t, headers.Get("Cache-Control"), "no-store")
			require.Equal(t, "nosniff", headers.Get("X-Content-Type-Options"))
			require.Equal(t, "no-referrer", headers.Get("Referrer-Policy"))
			require.NotContains(t, w.Body.String(), "private-diagnostic")
			if want.code != plain {
				var reply struct{ Code *int }
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
				require.NotNil(t, reply.Code)
				require.Equal(t, want.code, *reply.Code)
			} else {
				require.NotEmpty(t, w.Body.Bytes())
				if path == "/static/worker-tune.ps1" {
					require.True(t, strings.HasPrefix(w.Body.String(), "\uFEFF"))
				}
			}
		})
	}
	require.Empty(t, exceptions)
	t.Logf("checked %d registered HTTP methods and paths", len(seen))

	// Wrong methods are handled by the router before the GET-only handlers.
	// Do not confuse their direct-call 405 with the public HTTP contract.
	for method, status := range map[string]int{http.MethodPost: http.StatusNotFound, http.MethodOptions: http.StatusNoContent} {
		req := httptest.NewRequest(method, "/api/open/v1/assets", nil)
		req.Header.Set("Origin", "https://client.invalid")
		if method == http.MethodOptions {
			req.Header.Set("Access-Control-Request-Method", http.MethodGet)
			req.Header.Set("Access-Control-Request-Headers", "Authorization")
		}
		w := httptest.NewRecorder()
		app.Serve(w, req)
		require.Equal(t, status, w.Code, method)
		headers := w.Result().Header
		require.Equal(t, "*", headers.Get("Access-Control-Allow-Origin"))
		require.Empty(t, headers.Values("Access-Control-Allow-Credentials"))
		if method == http.MethodOptions {
			// Preflight is answered by go-zero before the router.
			require.Empty(t, w.Body.Bytes())
			require.Contains(t, headers.Get("Access-Control-Allow-Headers"), "Authorization")
		} else {
			require.Equal(t, "no-store", headers.Get("Cache-Control"))
		}
	}
}
