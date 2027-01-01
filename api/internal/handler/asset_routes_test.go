package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
)

func TestInventoryNoDirectClear(t *testing.T) {
	routes, err := os.ReadFile("routes.go")
	require.NoError(t, err)
	require.NotRegexp(t, `/api/v1/asset/([^"/]+/)?clear"`, string(routes))
	require.Contains(t, string(routes), "/api/v1/asset/target/delete/review")
}

func TestInventoryReviewRemoved(t *testing.T) {
	routes, err := os.ReadFile("routes.go")
	require.NoError(t, err)

	// 只运行控制台权限检查，用空响应替代实际处理器。
	role := &model.Role{Name: model.RoleAdmin, MenuPaths: model.MenuPathList()}
	lookup := func(context.Context, string) (*model.Role, error) { return role, nil }
	checkAccess := func(path string, want int) {
		t.Helper()
		ctx := context.WithValue(t.Context(), middleware.UserIdKey, "fixture")
		ctx = context.WithValue(ctx, middleware.RoleKey, role.Name)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, nil)
		w := httptest.NewRecorder()
		middleware.ConsoleAccess(http.MethodPost, path, lookup, false, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})(w, req)
		require.Equal(t, want, w.Code, path)
	}
	for _, prefix := range []string{"/api/v1/dirscan/", "/api/v1/jsfinder/"} {
		require.NotContains(t, string(routes), prefix+"ai/")
		for _, action := range []string{"analyze", "batch-analyze", "batch-progress", "stop-batch", "batch-stop"} {
			checkAccess(prefix+"ai/"+action, http.StatusForbidden)
		}
	}
	for _, path := range []string{"dirscan/result/list", "dirscan/result/detail", "jsfinder/list", "jsfinder/detail", "ai/generatePoc"} {
		require.Contains(t, string(routes), `Path: "/api/v1/`+path+`"`)
		checkAccess("/api/v1/"+path, http.StatusNoContent)
	}
}
