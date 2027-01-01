package dashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/pkg/cache"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestDashboardResources(t *testing.T) {
	mr := miniredis.RunT(t)
	s := &svc.ServiceContext{
		RedisClient: redis.NewClient(&redis.Options{Addr: mr.Addr()}),
		QueryCache:  cache.NewLocalCache(time.Minute),
	}
	defer s.RedisClient.Close()
	defer s.QueryCache.Stop()

	const path = "/api/v1/dashboard/resources"
	roles := map[string]*model.Role{
		model.RoleAdmin: {Name: model.RoleAdmin, MenuPaths: []string{"/dashboard", "/worker"}},
		"viewer":        {Name: "viewer", MenuPaths: []string{"/dashboard"}},
		"other":         {Name: "other", MenuPaths: []string{"/task"}},
	}
	lookup := func(_ context.Context, name string) (*model.Role, error) { return roles[name], nil }
	handler := middleware.ConsoleAccess(http.MethodPost, path, lookup, false, DashboardResourcesHandler(s))
	read := func(role string, status int) logic.DashboardResourceData {
		t.Helper()
		ctx := context.WithValue(t.Context(), middleware.UserIdKey, "fixture")
		ctx = context.WithValue(ctx, middleware.RoleKey, role)
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequestWithContext(ctx, http.MethodPost, path, nil))
		require.Equal(t, status, rec.Code)
		var resp struct {
			Code int                         `json:"code"`
			Data logic.DashboardResourceData `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		if status == http.StatusOK {
			require.Zero(t, resp.Code)
		} else {
			require.Equal(t, status, resp.Code)
			require.Zero(t, resp.Data)
		}
		return resp.Data
	}

	now := time.Now()
	stamp := now.UTC().Format(time.RFC3339)
	require.NoError(t, s.RedisClient.SAdd(t.Context(), "cscan:workers", "old", "expired", "stale", "current").Err())
	require.NoError(t, mr.Set("cscan:worker:current", `{"workerName":"current","sampledAt":"`+stamp+`",
		"updateTime":"2000-01-01 00:00:00","resources":{"cpuPercent":14,"cpuCores":8,"memoryPercent":30,
		"diskPercent":75,"diskFree":4294967296,"diskTotal":17179869184}}`))
	require.NoError(t, mr.Set("cscan:worker:old", `{"workerName":"old","updateTime":"`+now.Format(time.DateTime)+`","cpuLoad":0,"memUsed":27}`))
	require.NoError(t, mr.Set("cscan:worker:stale", `{"workerName":"stale","sampledAt":"`+now.Add(-50*time.Second).Format(time.RFC3339)+`","cpuLoad":65}`))

	admin := read(model.RoleAdmin, http.StatusOK)
	hostname, _ := os.Hostname()
	require.Equal(t, hostname, admin.Host.Name)
	require.True(t, admin.Host.Online)
	require.Positive(t, admin.Host.Resources.CPUCores)
	require.False(t, admin.WorkersUnavailable)
	require.Len(t, admin.Workers, 3)
	current, old, stale := admin.Workers[0], admin.Workers[1], admin.Workers[2]
	require.Equal(t, "current", current.Name)
	require.True(t, current.Online)
	require.Equal(t, stamp, current.SampledAt)
	require.Equal(t, new(75.0), current.Resources.DiskPercent)
	require.Equal(t, uint64(17179869184), current.Resources.DiskTotal)
	require.Equal(t, "old", old.Name)
	require.True(t, old.Online)
	require.Equal(t, new(0.0), old.Resources.CPUPercent)
	require.Equal(t, new(27.0), old.Resources.MemoryPercent)
	require.Nil(t, old.Resources.DiskPercent)
	require.Equal(t, "stale", stale.Name)
	require.False(t, stale.Online)
	require.Zero(t, stale.Resources)

	// 同一份缓存先后由管理员和普通用户读取，脱敏不能污染原始快照。
	read("other", http.StatusForbidden)
	view := read("viewer", http.StatusOK)
	require.Empty(t, view.Host.Name)
	require.Len(t, view.Workers, len(admin.Workers))
	for i, node := range view.Workers {
		require.NotEmpty(t, node.Name)
		require.NotEqual(t, admin.Workers[i].Name, node.Name)
		require.Equal(t, admin.Workers[i].Resources, node.Resources)
	}
	require.Equal(t, admin.Workers, read(model.RoleAdmin, http.StatusOK).Workers)

	s.QueryCache.Clear()
	require.NoError(t, s.RedisClient.SAdd(t.Context(), "cscan:workers", "broken").Err())
	require.NoError(t, mr.Set("cscan:worker:broken", "{"))
	partial := read("viewer", http.StatusOK)
	require.True(t, partial.WorkersUnavailable)
	require.Equal(t, view.Workers, partial.Workers)
	require.Equal(t, admin.Workers, read(model.RoleAdmin, http.StatusOK).Workers)

	// A repaired source must be visible on retry without forcing another
	// host CPU sample or reusing a redacted view for an administrator.
	require.NoError(t, mr.Set("cscan:worker:broken", `{"workerName":"broken","sampledAt":"`+stamp+`"}`))
	recovered := read(model.RoleAdmin, http.StatusOK)
	require.False(t, recovered.WorkersUnavailable)
	require.Len(t, recovered.Workers, 4)
	require.Equal(t, "broken", recovered.Workers[0].Name)
	require.Equal(t, partial.Host.SampledAt, recovered.Host.SampledAt)
	redacted := read("viewer", http.StatusOK)
	require.Empty(t, redacted.Host.Name)
	require.Equal(t, view.Workers, redacted.Workers[1:])
	require.NotEqual(t, "broken", redacted.Workers[0].Name)
	require.Equal(t, recovered, read(model.RoleAdmin, http.StatusOK))
}
