package svc

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"cscan/api/internal/config"

	"github.com/docker/docker/pkg/stdcopy"
	"github.com/stretchr/testify/require"
)

func dockerLogFixture(t *testing.T, mode string) (*DockerService, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			w.Header().Set("API-Version", "1.48")
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `[
				{"Id":"allowed-id","Names":["/cscan_api"],"Image":"test"},
				{"Id":"other-id","Names":["/other"],"Image":"test"},
				{"Id":"replica1","Names":["/cscan_web.1.abcdef12"],"Image":"test"},
				{"Id":"replica2","Names":["/cscan_web.2.abcdef13"],"Image":"test"}
			]`)
		case strings.HasSuffix(r.URL.Path, "/logs"):
			calls.Add(1)
			out := stdcopy.NewStdWriter(w, stdcopy.Stdout)
			switch mode {
			case "broken":
				_, _ = io.WriteString(stdcopy.NewStdWriter(w, stdcopy.Systemerr), "mock docker failure")
			case "excess":
				_, _ = io.WriteString(out, strings.Repeat("line\n", 10001))
			default:
				_, _ = io.WriteString(out, "plain text line\n2026-01-02T12:34:56.001Z message\nlast fragment")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	docker, err := NewDockerService(config.DockerConfig{Host: "tcp://" + server.Listener.Addr().String()})
	require.NoError(t, err)
	t.Cleanup(docker.Close)
	return docker, &calls
}

func TestDockerLogsScopedToListedContainers(t *testing.T) {
	docker, calls := dockerLogFixture(t, "ok")
	for _, name := range []string{"other", "other-id", "missing", "cscan_web"} {
		_, err := docker.FetchLogs(t.Context(), name, "100", "")
		require.Error(t, err, name)
	}
	for _, tail := range []string{"all", "-2", "10001", "bad"} {
		_, err := docker.FetchLogs(t.Context(), "cscan_api", tail, "")
		require.Error(t, err, tail)
	}
	require.Zero(t, calls.Load())
	for _, name := range []string{"allowed-id", "cscan_api", "replica1"} {
		lines, err := docker.FetchLogs(t.Context(), name, "", "")
		require.NoError(t, err)
		require.Len(t, lines, 3)
		require.Equal(t, "plain text line", lines[0].Line)
		require.Empty(t, lines[0].TS)
		require.Equal(t, "2026-01-02T12:34:56.001Z", lines[1].TS)
		require.Equal(t, "last fragment", lines[2].Line)
	}
}

func TestDockerLogStreamFinishesAfterLastLine(t *testing.T) {
	docker, _ := dockerLogFixture(t, "ok")
	var seen []string
	err := docker.StreamLogs(t.Context(), "cscan_api", "3", "", func(line ContainerLogLine) {
		seen = append(seen, line.Line)
	}, func(string) { seen = append(seen, "<EOF>") })
	require.NoError(t, err)
	require.Equal(t, []string{"plain text line", "message", "last fragment", "<EOF>"}, seen)
}

func TestDockerLogsRejectIncompleteResult(t *testing.T) {
	for _, mode := range []string{"broken", "excess"} {
		t.Run(mode, func(t *testing.T) {
			docker, _ := dockerLogFixture(t, mode)
			lines, err := docker.FetchLogs(t.Context(), "cscan_api", "10000", "")
			require.Error(t, err)
			require.Nil(t, lines)
		})
	}
}

func TestDockerLongFrameDoesNotExposeFragments(t *testing.T) {
	var parts []string
	w := newLineWriter("stdout", func(line ContainerLogLine) { parts = append(parts, line.Line) })
	value := strings.Repeat("a", maxLineBytes+7)
	n, err := w.Write([]byte(value + "\n"))
	require.NoError(t, err)
	require.Equal(t, len(value)+1, n)
	require.Equal(t, []string{"[truncated] line exceeds 1 MiB"}, parts)
	_, err = w.Write([]byte("next\n"))
	require.NoError(t, err)
	require.Equal(t, []string{"[truncated] line exceeds 1 MiB", "next"}, parts)
}
