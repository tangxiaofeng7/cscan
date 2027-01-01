package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestConsolePolicyCoversProtectedRoutes(t *testing.T) {
	// Use the registered method and template. A newly added endpoint needs a
	// conscious access decision, and stale rules should disappear with routes.
	source, err := os.ReadFile("../handler/routes.go")
	require.NoError(t, err)
	declared := make(map[string]bool)
	route := regexp.MustCompile(`Method:\s*http.Method(Get|Post),\s*Path:\s*"([^"]+)"`)
	for _, name := range []string{"authRoutes", "adminRoutes", "openAPIRoutes"} {
		_, after, ok := strings.Cut(string(source), name+" := []rest.Route{")
		require.True(t, ok)
		block, _, ok := strings.Cut(after, "\n\t}")
		require.True(t, ok)
		paths := route.FindAllStringSubmatch(block, -1)
		require.Equal(t, strings.Count(block, "Path:"), len(paths))
		require.NotEmpty(t, paths)
		for _, match := range paths {
			k := strings.ToUpper(match[1]) + " " + match[2]
			require.False(t, declared[k], k)
			declared[k] = true
			rule, ok := consoleRules[k]
			require.True(t, ok, "access policy missing for %s", k)
			require.True(t, rule.patAction == sessionOnly || knownAction(rule.patAction), "PAT policy missing for %s", k)
			if strings.HasPrefix(match[2], "/api/v1/worker/install/") {
				require.Equal(t, "adminRoutes", name, k)
				require.Equal(t, sessionOnly, rule.patAction, k)
			}
			if name == "adminRoutes" {
				require.True(t, rule.admin, k)
			}
			for _, path := range rule.menus {
				require.True(t, model.IsValidMenuPath(path), path)
			}
		}
	}
	require.Len(t, consoleRules, len(declared))
}

func TestConsoleWorkerAdministration(t *testing.T) {
	// Grant every menu. A menu grant must not confer administrator rights,
	// even if the route wrapper omits its additional admin-only flag.
	role := &model.Role{Name: "team", MenuPaths: model.MenuPathList()}
	lookup := func(context.Context, string) (*model.Role, error) { return role, nil }
	ctx := context.WithValue(t.Context(), UserIdKey, "synthetic")
	ctx = context.WithValue(ctx, RoleKey, role.Name)
	paths := []string{
		"/api/v1/worker/install/command", "/api/v1/worker/install/refresh", "/api/v1/worker/restart",
		"/api/v1/worker/rename", "/api/v1/worker/concurrency", "/api/v1/worker/logs/export",
		// Whole-dictionary credential dumps are administrative reads.
		"/api/v1/weakpass/dict/export",
	}
	for _, path := range paths {
		// Preserve the operation names used by the historical regression ledger.
		name := strings.TrimPrefix(strings.TrimPrefix(path, "/api/v1/"), "worker/")
		t.Run(name, func(t *testing.T) {
			calls := 0
			handler := ConsoleAccess(http.MethodPost, path, lookup, false, func(w http.ResponseWriter, _ *http.Request) {
				calls++
				w.WriteHeader(http.StatusNoContent)
			})
			for _, admin := range []bool{false, true, false} {
				role.IsSuperadmin = admin
				rec := httptest.NewRecorder()
				before := calls
				handler(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, path, nil))
				if admin {
					require.Equal(t, http.StatusNoContent, rec.Code)
					require.Equal(t, before+1, calls)
				} else {
					require.Equal(t, http.StatusForbidden, rec.Code)
					require.Equal(t, before, calls)
				}
			}
		})
	}
}

func TestConsolePATNeverWidensLegacyGrants(t *testing.T) {
	for key, rule := range consoleRules {
		_, path, _ := strings.Cut(key, " ")
		group, _ := splitScope(string(RouteToScope(path)))
		read := []string{group + ":read"}
		if rule.patAction != ActionRead {
			require.False(t, registeredScopeAllowed(read, path, rule.patAction), key)
		}
		for _, scopes := range [][]string{nil, {"*"}, {group}, read, {group + ":create"}, {group + ":update"}, {group + ":delete"}} {
			if rule.patAction == sessionOnly || !ScopeAllowed(scopes, path) {
				require.False(t, registeredScopeAllowed(scopes, path, rule.patAction), key)
			}
		}
	}
	require.False(t, registeredScopeAllowed([]string{"*"}, "/api/v1/user/list", ""))
}

// Exercise only middleware and a counter, without invoking application routes.
func TestConsolePATBoundAction(t *testing.T) {
	const token = "cscan_pat_synthetic"
	userID, tokenID := primitive.NewObjectID(), primitive.NewObjectID()
	role := &model.Role{Name: model.RoleAdmin, MenuPaths: model.MenuPathList()}
	lookup := func(context.Context, string) (*model.Role, error) { return role, nil }
	check := func(method, path, url string, scopes []string, want int) {
		t.Helper()
		auth := buildMW(map[string]lookupResult{token: {
			userId: userID, role: role.Name, status: model.StatusEnable, tokenId: tokenID, scopes: scopes,
		}})
		called := false
		handler := auth.Handle(ConsoleAccess(method, path, lookup, false, func(w http.ResponseWriter, _ *http.Request) {
			called = true
			w.WriteHeader(http.StatusNoContent)
		}))
		req := httptest.NewRequest(method, url, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler(w, req)
		require.Equal(t, want, w.Code, path)
		require.Equal(t, want == http.StatusNoContent, called, path)
	}
	post := func(path string, scopes []string, want int) {
		t.Helper()
		const prefix = "/api/v1/"
		check(http.MethodPost, prefix+path, prefix+path, scopes, want)
	}
	for _, path := range []string{
		"user/profile/update", "user/avatar/update", "user/password/change", "user/token/create",
		"user/token/setStatus", "user/token/list", "user/resetPassword", "user/approve",
		"user/update", "role/update", "registration/config/save", "mcp/clients", "asset/target/registration/history",
		"ai/config/models", "ai/config/test", "proxy/config/get", "proxy/config/save", "proxy/config/history",
		"proxy/status/get", "proxy/status/check",
	} {
		post(path, []string{"*"}, 403)
		post(path, nil, 403)
	}
	post("user/profile/get", []string{"user:read"}, 204)
	post("user/onboarding/complete", []string{"user:read"}, 403)
	post("user/onboarding/complete", []string{"user:read", "user:update"}, 204)
	post("user/list", []string{"user:read"}, 204)
	post("organization/updateStatus", []string{"organization:read"}, 403)
	post("organization/updateStatus", []string{"organization:update"}, 204)
	post("organization/updateStatus", []string{"organization"}, 204)
	post("worker/logs/clear", []string{"worker:update"}, 403)
	post("worker/logs/clear", []string{"worker:delete"}, 403)
	post("worker/logs/clear", []string{"worker:update", "worker:delete"}, 204)
	const config = "/api/v1/httpservice/config"
	check(http.MethodGet, config, config, []string{"httpservice:read"}, 204)
	check(http.MethodPost, config, config, []string{"httpservice:read"}, 403)
	check(http.MethodPost, "/api/v1/organization/updateStatus", "/api/v1/user/list", []string{"user:read"}, 403)
	check(http.MethodGet, "/api/open/v1/assets/:id", "/api/open/v1/assets/fixture", []string{"readonly:read"}, 204)
	role.MenuPaths = nil
	post("user/list", []string{"*"}, 403)
}

func TestConsolePATLookupFailure(t *testing.T) {
	auth := NewAuthMiddleware("test-only")
	auth.PATLookup = func(context.Context, string) (PATIdentity, error) {
		return PATIdentity{}, errors.New("synthetic-private-details")
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/list", nil)
	req.Header.Set("Authorization", "Bearer cscan_pat_synthetic")
	w := httptest.NewRecorder()
	auth.Handle(func(http.ResponseWriter, *http.Request) { t.Fatal("unexpected handler call") })(w, req)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.Contains(t, w.Body.String(), `"code":503`)
	require.NotContains(t, w.Body.String(), "synthetic-private-details")
}

func TestConsoleAccess(t *testing.T) {
	const inventory = "/asset-management/space-search"
	var grant *model.Role
	var lookupError error
	lookup := func(_ context.Context, role string) (*model.Role, error) { return grant, lookupError }
	var applied int
	next := func(w http.ResponseWriter, r *http.Request) { applied++; w.WriteHeader(204) }
	check := func(method, path, role string, expected int) {
		t.Helper()
		ctx := context.WithValue(context.Background(), UserIdKey, "synthetic")
		ctx = context.WithValue(ctx, RoleKey, role)
		req := httptest.NewRequest(method, "/", nil).WithContext(ctx)
		rec := httptest.NewRecorder()
		before := applied
		ConsoleAccess(method, path, lookup, false, next)(rec, req)
		require.Equal(t, expected, rec.Code, path)
		if expected == 204 {
			before++
		}
		require.Equal(t, before, applied, "unauthorized handler must have no side effects")
	}
	post := func(path string, status int) { t.Helper(); check(http.MethodPost, "/api/v1/"+path, "team", status) }
	grant = &model.Role{Name: "team"}
	post("user/profile/get", 204)
	post("role/menus/sync", 204)
	post("asset/list", 403)
	post("task/create", 403)
	post("theme/config/save", 403)
	post("unknown", 403)
	// 列表、模板、报告和编辑权限不包含新建权限。两个新建入口独立授权。
	grant.MenuPaths = []string{"/task", "/cron-task", "/task/template", "/report", "/task/edit/:id", "/cron-task/edit/:id"}
	post("task/create", 403)
	post("task/cron/create", 403)
	post("task/cron/save", 403)
	grant.MenuPaths = []string{"/task/create"}
	post("task/list", 403)
	post("task/cron/list", 403)
	post("task/create", 204)
	post("task/cron/create", 403)
	post("task/cron/save", 403)
	post("task/update", 403)
	grant.MenuPaths = []string{"/cron-task/create"}
	post("task/list", 403)
	post("task/cron/list", 403)
	post("task/create", 403)
	post("task/cron/create", 204)
	post("task/cron/save", 204)
	post("task/cron/update", 403)
	grant.MenuPaths = []string{"/task", "/task/create", "/cron-task"}
	post("task/list", 204)
	post("task/create", 204)
	post("task/cron/list", 204)
	post("task/cron/create", 403)
	post("task/cron/save", 403)
	grant.MenuPaths = []string{inventory, "/fingerprint"}
	post("asset/list", 204)
	check("GET", "/api/open/v1/assets", "team", 204)
	check("GET", "/api/v1/httpservice/config", "team", 204)
	post("httpservice/config", 403)
	post("asset/batchDelete", 403)
	post("asset/target/delete/review", 403)
	post("vul/clear/review", 403)
	grant.MenuPaths = model.MenuPathList()
	for _, route := range []string{
		"asset/target/registration/history", "onlineapi/config/save", "subfinder/provider/save", "notify/config/list",
		"proxy/config/get", "proxy/config/save", "proxy/config/history",
		"proxy/status/get", "proxy/status/check",
		"ai/config/get", "ai/config/models", "ai/config/test", "theme/config/save", "user/list", "user/resetPassword",
		"asset/batchDelete", "fingerprint/clearCustom", "poc/custom/clearAll", "dirscan/result/clear/review", "jsfinder/clear/review",
	} {
		post(route, 403)
		grant.IsSuperadmin = true
		post(route, 204)
		grant.IsSuperadmin = false
		post(route, 403)
	}
	grant.IsSuperadmin = true
	grant.MenuPaths = []string{"/dashboard"}
	post("proxy/config/get", 403)
	post("proxy/config/save", 403)
	post("proxy/config/history", 403)
	post("proxy/status/check", 403)
	post("ai/config/models", 403)
	post("ai/config/test", 403)
	post("asset/batchDelete", 403)
	post("dashboard/summary", 204)
	post("asset/target/registration/history", 403)
	grant = nil
	post("dashboard/summary", 403)
	check("GET", "/api/open/v1/assets", "team", 403)
	lookupError = errors.New("fixture")
	post("dashboard/summary", 503)
	post("user/profile/get", 204)
}

// 代理相关的每个接口只允许持有 /proxy-pool 菜单的管理员在登录会话中调用，个人令牌一律不可用。
func TestConsoleProxyRoutesAreSessionOnly(t *testing.T) {
	const prefix = http.MethodPost + " /api/v1/proxy/"
	var actions []string
	for key, rule := range consoleRules {
		action, ok := strings.CutPrefix(key, prefix)
		if !ok {
			continue
		}
		actions = append(actions, action)
		require.Equal(t, sessionOnly, rule.patAction, key)
		require.True(t, rule.admin, key)
		require.Equal(t, []string{"/proxy-pool"}, rule.menus, key)
	}
	require.ElementsMatch(t, []string{"config/get", "config/save", "config/history", "import", "status/get", "status/check",
		"pool/request-logs"}, actions)
}
