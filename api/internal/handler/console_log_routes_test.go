package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/logprivacy"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
)

// Archive queries use the registered GET routes with no request body. Verify
// the entire envelope before recording the route, without its query string.
func checkConsoleRead(t *testing.T, a managementAPI, key, target string, status, code int, want map[string]any) {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	a.app.Serve(w, r)
	require.Equal(t, status, w.Code)
	require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
	var got map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, float64(code), got["code"])
	delete(got, "code")
	require.Equal(t, want, got)
	t.Logf("audit management %s %s %d %d", r.Method, r.URL.Path, w.Code, code)
}

func TestConsoleHealthRoutesMongo(t *testing.T) {
	a := newManagementAPI(t)
	for _, path := range []string{"/health", "/api/v1/health"} {
		checkConsoleRead(t, a, "", path, 200, 0, map[string]any{
			"msg": "healthy", "data": map[string]any{"status": "ok"},
		})
	}
}

// Only the two read methods are available. Nothing connects to a daemon.
type consoleLogFixture struct {
	listCalls int
	fetches   []types.ContainerLogsFetchReq
	err       error
}

func (f *consoleLogFixture) ListCscanContainers(context.Context) ([]svc.ContainerInfo, error) {
	f.listCalls++
	return []svc.ContainerInfo{{ID: "fixture", Name: "sample", Image: "sample:local", State: "running"}}, f.err
}

func (f *consoleLogFixture) FetchLogs(_ context.Context, name, tail, since string) ([]svc.ContainerLogLine, error) {
	f.fetches = append(f.fetches, types.ContainerLogsFetchReq{Name: name, Tail: tail, Since: since})
	return []svc.ContainerLogLine{{Stream: "stdout", TS: "2026-12-20T11:00:00Z", Line: "ready"}}, f.err
}

func TestConsoleLogRoutesMongo(t *testing.T) {
	a := newManagementAPI(t)
	require.Nil(t, a.s.DockerService)
	require.Nil(t, a.s.LogCollector)
	require.NoError(t, a.s.RoleModel.Insert(t.Context(), &model.Role{
		Name: "archive-admin", IsSuperadmin: true, MenuPaths: []string{"/worker-logs"},
	}))
	require.NoError(t, a.s.RoleModel.Insert(t.Context(), &model.Role{
		Name: "directory-admin", IsSuperadmin: true, MenuPaths: []string{"/user"},
	}))
	_, admin := a.account(t, "reader", "archive-admin")
	_, other := a.account(t, "other", "directory-admin")
	_, member := a.account(t, "member", model.RoleUser)
	const (
		base    = "/api/v1/container/logs/"
		date    = "2026-12-20"
		files   = base + "files?date=" + date
		history = base + "history?date=" + date + "&name=sample"
	)
	gets := []string{base + "dates", files, history}
	fetch := types.ContainerLogsFetchReq{Name: "sample", Tail: "1", Since: "2026-12-20T10:59:00Z"}
	posts := map[string]any{"container/list": struct{}{}, "container/logs/fetch": fetch}
	t.Run("unavailable sources", func(t *testing.T) {
		for _, path := range gets {
			checkConsoleRead(t, a, admin, path, 200, 503, map[string]any{"msg": "log collector unavailable"})
		}
		for path, req := range posts {
			var reply map[string]any
			a.post(t, admin, path, req, 503, &reply)
			require.Equal(t, map[string]any{"code": float64(503), "msg": "docker service unavailable", "list": nil}, reply)
		}
	})

	root := t.TempDir()
	for _, day := range []string{date, "2026-12-18", "2026-02-30", "other"} {
		require.NoError(t, os.Mkdir(filepath.Join(root, day), 0o700))
	}
	const first = "2026-12-20T11:00:00Z [stdout] ready\n2026-12-20T11:00:02Z [stdout] done\n"
	const rotated = "2026-12-20T11:00:01Z [stderr] token=synthetic-marker\n"
	for name, contents := range map[string]string{"sample.log": first, "sample.1.log": rotated, "ignored.txt": "ignored"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, date, name), []byte(contents), 0o600))
	}
	a.s.LogCollector = svc.NewLogArchive(root)
	fixture := &consoleLogFixture{}
	a.s.DockerService = fixture
	t.Run("access denied without data or backend calls", func(t *testing.T) {
		for _, tc := range []struct {
			key    string
			status int
			msg    string
		}{{"", 401, "未提供认证信息"}, {member, 403, "无权访问该功能"}, {other, 403, "无权访问该功能"}} {
			for _, path := range gets {
				checkConsoleRead(t, a, tc.key, path, tc.status, tc.status, map[string]any{"msg": tc.msg})
			}
			for path, req := range posts {
				var reply map[string]any
				a.check(t, tc.key, http.MethodPost, "/api/v1/"+path, req, tc.status, tc.status, &reply)
				require.Equal(t, map[string]any{"code": float64(tc.status), "msg": tc.msg}, reply)
			}
		}
		require.Zero(t, fixture.listCalls)
		require.Empty(t, fixture.fetches)
	})
	t.Run("archive dates and rotation", func(t *testing.T) {
		checkConsoleRead(t, a, admin, base+"dates", 200, 0, map[string]any{
			"msg": "success", "dates": []any{date, "2026-12-18"},
		})
		var latest time.Time
		for _, name := range []string{"sample.log", "sample.1.log"} {
			info, err := os.Stat(filepath.Join(root, date, name))
			require.NoError(t, err)
			if info.ModTime().After(latest) {
				latest = info.ModTime()
			}
		}
		checkConsoleRead(t, a, admin, files, 200, 0, map[string]any{
			"msg": "success", "files": []any{map[string]any{
				"name": "sample", "date": date, "size": float64(len(first) + len(rotated)), "modTime": latest.Format(time.RFC3339),
			}},
		})
		checkConsoleRead(t, a, admin, base+"files?date=2026-12-18", 200, 0, map[string]any{"msg": "success", "files": []any{}})
	})
	t.Run("redacted history sorted across parts", func(t *testing.T) {
		lines := []any{"2026-12-20T11:00:00Z [stdout] ready", "2026-12-20T11:00:01Z [stderr] " + logprivacy.Omitted,
			"2026-12-20T11:00:02Z [stdout] done"}
		checkConsoleRead(t, a, admin, history, 200, 0, map[string]any{
			"msg": "success", "lines": lines, "returned": float64(3), "total": float64(3), "truncated": false,
		})
		checkConsoleRead(t, a, admin, history+"&tail=2", 200, 0, map[string]any{
			"msg": "success", "lines": lines[1:], "returned": float64(2), "total": float64(3), "truncated": true,
		})
	})
	t.Run("invalid and missing history", func(t *testing.T) {
		checkConsoleRead(t, a, admin, base+"files?date=2026-02-30", 200, 400, map[string]any{"msg": "date param required (YYYY-MM-DD)"})
		checkConsoleRead(t, a, admin, base+"history?date="+date, 200, 400, map[string]any{"msg": "date and name params required"})
		checkConsoleRead(t, a, admin, history+"-missing", 200, 500, map[string]any{"msg": "log history unavailable"})
	})
	t.Run("synthetic source reads and partial errors", func(t *testing.T) {
		var list types.ContainerListResp
		a.post(t, admin, "container/list", struct{}{}, 0, &list)
		require.Equal(t, []types.ContainerInfo{{
			ID: "fixture", Name: "sample", Image: "sample:local", State: "running", Ports: []types.ContainerPort{},
		}}, list.List)
		require.Equal(t, 1, fixture.listCalls)
		a.post(t, admin, "container/logs/fetch", struct{}{}, 400, nil)
		require.Empty(t, fixture.fetches)
		var logs types.ContainerLogsFetchResp
		a.post(t, admin, "container/logs/fetch", fetch, 0, &logs)
		require.Equal(t, []types.ContainerLogsFetchReq{fetch}, fixture.fetches)
		require.Equal(t, []types.ContainerLogLine{{Stream: "stdout", TS: "2026-12-20T11:00:00Z", Line: "ready"}}, logs.List)
		fixture.err = errors.New("synthetic backend detail")
		for path, req := range posts {
			var reply map[string]any
			a.post(t, admin, path, req, 500, &reply)
			msg := "container list unavailable"
			if path == "container/logs/fetch" {
				msg = "container logs unavailable"
			}
			require.Equal(t, map[string]any{"code": float64(500), "msg": msg, "list": nil}, reply)
		}
		for _, tc := range []struct {
			err  error
			code int
			msg  string
		}{
			{svc.ErrLogSourceUnavailable, 404, "log source unavailable"},
			{svc.ErrLogTail, 400, "tail must be between 1 and 10000"},
		} {
			fixture.err = tc.err
			var reply map[string]any
			a.post(t, admin, "container/logs/fetch", fetch, tc.code, &reply)
			require.Equal(t, map[string]any{"code": float64(tc.code), "msg": tc.msg, "list": nil}, reply)
		}
	})
}
