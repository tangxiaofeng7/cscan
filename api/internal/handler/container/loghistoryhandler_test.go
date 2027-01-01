package container

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/zeromicro/go-zero/core/logx"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/svc"
	"github.com/stretchr/testify/require"
)

type historyFixture struct {
	dates []string
	files []svc.LogFileInfo
	lines []string
	total int
	err   error
}

func (f historyFixture) ListDates() ([]string, error) { return f.dates, f.err }
func (f historyFixture) ListContainersForDate(string) ([]svc.LogFileInfo, error) {
	return f.files, f.err
}
func (f historyFixture) ReadLog(string, string, int) ([]string, int, error) {
	return f.lines, f.total, f.err
}

func TestContainerLogHistoryResponses(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/?date=2026-12-20&name=sample&tail=2", nil)
	for key, serve := range map[string]func(http.ResponseWriter, *http.Request, logHistorySource){
		"dates": serveLogDates, "files": serveLogFiles, "lines": serveLogHistory,
	} {
		t.Run(key, func(t *testing.T) {
			call := func(source historyFixture) map[string]any {
				t.Helper()
				w := httptest.NewRecorder()
				serve(w, request, source)
				var data map[string]any
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &data))
				require.NotContains(t, w.Body.String(), "internal detail")
				return data
			}
			empty := call(historyFixture{dates: []string{}, files: []svc.LogFileInfo{}, lines: []string{}})
			require.Equal(t, float64(0), empty["code"])
			require.Equal(t, []any{}, empty[key])
			for _, bad := range []historyFixture{
				{},
				{dates: []string{"partial"}, files: []svc.LogFileInfo{{Name: "partial"}},
					lines: []string{"partial"}, total: 1, err: errors.New("internal detail")},
			} {
				failed := call(bad)
				require.Equal(t, float64(500), failed["code"])
				require.NotContains(t, failed, key)
			}
			if key == "lines" {
				good := call(historyFixture{lines: []string{"second", "third"}, total: 3})
				require.Equal(t, float64(2), good["returned"])
				require.Equal(t, float64(3), good["total"])
				require.Equal(t, true, good["truncated"])
				require.Equal(t, float64(500), call(historyFixture{lines: []string{}, total: 1})["code"])
			}
		})
	}
	for _, handler := range []func(*svc.ServiceContext) http.HandlerFunc{
		ContainerLogDatesHandler, ContainerLogFilesHandler, ContainerLogHistoryHandler,
	} {
		w := httptest.NewRecorder()
		handler(&svc.ServiceContext{})(w, request)
		var data map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &data))
		require.Equal(t, float64(503), data["code"])
	}
}

type logBackend struct {
	calls int
}

func (b *logBackend) ListCscanContainers(context.Context) ([]svc.ContainerInfo, error) {
	b.calls++
	return nil, errors.New("private-fixture-storage")
}
func (b *logBackend) FetchLogs(context.Context, string, string, string) ([]svc.ContainerLogLine, error) {
	b.calls++
	return []svc.ContainerLogLine{{Line: "partial"}}, errors.New("private-fixture-storage")
}

func TestContainerLogRequestPrivacy(t *testing.T) {
	var logs bytes.Buffer
	previous := logx.Reset()
	defer logx.SetWriter(previous)
	logx.SetWriter(logx.NewWriter(&logs))
	backend := &logBackend{}
	ctx := &svc.ServiceContext{DockerService: backend}
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		body    string
		backend bool
	}{
		{"list error", ContainerListHandler(ctx), "{}", true},
		{"fetch error", ContainerLogsFetchHandler(ctx), `{"name":"private-fixture-name"}`, true},
		{"malformed", ContainerLogsFetchHandler(ctx), `{"name":"private-fixture-name",`, false},
		{"oversized", ContainerLogsFetchHandler(ctx), `{"name":"private-fixture-name","other":"` + strings.Repeat("q", 65536) + `"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend.calls = 0
			logs.Reset()
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			tc.handler(rec, req)
			var data map[string]any
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &data))
			if tc.backend {
				require.Equal(t, 1, backend.calls)
				require.Equal(t, float64(500), data["code"])
			} else {
				require.Zero(t, backend.calls)
				require.NotZero(t, data["code"])
			}
			require.Nil(t, data["list"])
			require.NotContains(t, rec.Body.String(), "private-fixture")
			require.NotContains(t, logs.String(), "private-fixture")
		})
	}
}
