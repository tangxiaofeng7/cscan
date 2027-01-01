package logic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/internal/sysresources"
	"cscan/pkg/cache"

	"github.com/stretchr/testify/require"
)

func TestDashboardResourceNamePrivacy(t *testing.T) {
	s := &svc.ServiceContext{QueryCache: cache.NewLocalCache(time.Minute)}
	t.Cleanup(s.QueryCache.Stop)
	const stamp = "2026-01-02T03:04:05Z"
	workers := []ResourceNode{
		{Name: "east-01", Online: true, SampledAt: stamp, Resources: sysresources.Snapshot{CPUPercent: new(12.0)}},
		{Name: "token=private-fixture", Online: true, SampledAt: stamp, Resources: sysresources.Snapshot{MemoryPercent: new(42.0)}},
		{Name: "offline\r\nnode", SampledAt: stamp},
	}
	s.QueryCache.Set("dashboard_resources", DashboardResourceData{Workers: slices.Clone(workers)})
	host := ResourceNode{Name: "token=host-fixture", Online: true, SampledAt: stamp, Resources: sysresources.Snapshot{CPUCores: 8}}
	s.QueryCache.Set("dashboard_host_resources", host)

	const path = "/api/v1/dashboard/resources"
	roles := map[string]*model.Role{
		model.RoleAdmin: {Name: model.RoleAdmin, MenuPaths: []string{"/dashboard", "/worker"}},
		"viewer":        {Name: "viewer", MenuPaths: []string{"/dashboard"}},
	}
	lookup := func(_ context.Context, name string) (*model.Role, error) { return roles[name], nil }
	read := func(role string) DashboardResourceData {
		t.Helper()
		var data DashboardResourceData
		handler := middleware.ConsoleAccess(http.MethodPost, path, lookup, false, func(_ http.ResponseWriter, r *http.Request) {
			var err error
			data, err = DashboardResources(r.Context(), s)
			require.NoError(t, err)
		})
		ctx := context.WithValue(t.Context(), middleware.UserIdKey, "fixture")
		ctx = context.WithValue(ctx, middleware.RoleKey, role)
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, path, nil))
		require.Equal(t, http.StatusOK, rec.Code)
		require.Len(t, data.Workers, len(workers))
		require.False(t, data.WorkersUnavailable)
		return data
	}

	admin := read(model.RoleAdmin)
	view := read("viewer")
	hiddenHost := host
	hiddenHost.Name = ""
	require.Equal(t, hiddenHost, admin.Host)
	require.Equal(t, hiddenHost, view.Host)
	require.Equal(t, workers[0], admin.Workers[0])
	aliases := make(map[string]bool)
	for i, node := range view.Workers {
		require.Regexp(t, "^Worker [0-9A-F]{8}$", node.Name)
		require.False(t, aliases[node.Name], "worker aliases must remain distinct")
		aliases[node.Name] = true
		expected := workers[i]
		expected.Name = node.Name
		require.Equal(t, expected, node)
		if i > 0 {
			require.Equal(t, node, admin.Workers[i])
		}
	}
	require.Equal(t, admin, read(model.RoleAdmin))
	require.Equal(t, view, read("viewer"))

	// Neither filtering nor a caller changing a returned name may rewrite the shared snapshot.
	admin.Workers[0].Name = "changed"
	view.Workers[1].Name = "changed"
	raw, ok := s.QueryCache.Get("dashboard_resources")
	require.True(t, ok)
	require.Equal(t, DashboardResourceData{Workers: workers}, raw)
	raw, ok = s.QueryCache.Get("dashboard_host_resources")
	require.True(t, ok)
	require.Equal(t, host, raw)

	host.Name = "west-01"
	s.QueryCache.Set("dashboard_host_resources", host)
	require.Equal(t, hiddenHost, read("viewer").Host)
	require.Equal(t, host, read(model.RoleAdmin).Host)
}
