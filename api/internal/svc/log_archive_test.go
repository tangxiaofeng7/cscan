package svc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"cscan/internal/model"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/errdefs"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/stretchr/testify/require"
)

// 只提供内存中的 Docker 帧和临时日志目录。不创建 SDK 客户端。
type fakeLogSource struct {
	state   string
	listErr error
	open    func(context.Context, string, container.LogsOptions) (io.ReadCloser, error)
}

func (f *fakeLogSource) ContainerList(context.Context, container.ListOptions) ([]container.Summary, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	if f.state == "" {
		return nil, nil
	}
	return []container.Summary{{ID: "fixture-id", Names: []string{"/cscan_sample"}, State: f.state}}, nil
}
func (f *fakeLogSource) ContainerLogs(ctx context.Context, id string, opts container.LogsOptions) (io.ReadCloser, error) {
	return f.open(ctx, id, opts)
}
func (f *fakeLogSource) Close() error { return nil }

func localCollector(t *testing.T, root string, source *fakeLogSource) *LogCollector {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	lc := &LogCollector{logDir: root, cli: source, prefix: "cscan", maxFileSize: 2 << 20,
		followers: map[string]logFollower{}, writers: map[string]*dayWriter{}, ctx: ctx, cancel: cancel}
	t.Cleanup(lc.Stop)
	return lc
}

func logFrames(lines ...string) io.ReadCloser {
	var buf bytes.Buffer
	w := stdcopy.NewStdWriter(&buf, stdcopy.Stdout)
	for _, line := range lines {
		_, _ = io.WriteString(w, line)
	}
	return io.NopCloser(&buf)
}

func TestContainerLogRestartAndRotation(t *testing.T) {
	const day = "2026-12-27"
	const name = "cscan_sample"
	root := t.TempDir()
	lines := []string{
		"2026-12-26T15:59:59Z before midnight\n",
		"2026-12-26T16:00:00.999999999Z first\n",
		"2026-12-26T16:00:01.000000001Z second\n",
		"2026-12-26T16:00:01.000000001Z third",
	}
	source := &fakeLogSource{state: "running"}
	for i := 0; i < 3; i++ {
		var request container.LogsOptions
		var gotID string
		source.open = func(_ context.Context, id string, opts container.LogsOptions) (io.ReadCloser, error) {
			request = opts
			gotID = id
			return logFrames(lines...), nil
		}
		lc := localCollector(t, root, source)
		lc.maxFileSize = 70
		lc.discoverAndTail()
		lc.wg.Wait()
		require.Empty(t, lc.writers)
		require.Empty(t, lc.followers)
		require.Equal(t, "fixture-id", gotID)
		if i == 0 {
			require.Empty(t, request.Since)
		} else {
			require.Equal(t, "2026-12-26T16:00:01.000000001Z", request.Since)
			require.Equal(t, "all", request.Tail)
		}
		files, err := lc.ListContainersForDate(day)
		require.NoError(t, err)
		require.Len(t, files, 1)
		require.Equal(t, name, files[0].Name)
		for _, filename := range []string{name + ".log", name + ".1.log", name + ".2.log"} {
			require.FileExists(t, filepath.Join(root, day, filename))
		}
		result, total, err := lc.ReadLog(day, name, 2)
		require.NoError(t, err)
		require.Equal(t, 3, total)
		require.Len(t, result, 2)
		require.Contains(t, result[0], "second")
		require.Contains(t, result[1], "third")
		before, total, err := lc.ReadLog("2026-12-26", name, 5)
		require.NoError(t, err)
		require.Equal(t, 1, total)
		require.Contains(t, before[0], "23:59:59+08:00")
	}
}

func TestContainerLogStopDeleteAndRetry(t *testing.T) {
	root := t.TempDir()
	source := &fakeLogSource{state: "running"}
	var attempts int
	source.open = func(context.Context, string, container.LogsOptions) (io.ReadCloser, error) {
		attempts++
		switch attempts {
		case 1:
			return nil, errors.New("transient")
		case 2:
			return logFrames("2026-12-26T16:00:00Z done\n"), nil
		default:
			return nil, errdefs.NotFound(errors.New("deleted"))
		}
	}
	lc := localCollector(t, root, source)
	for i := 1; i <= 2; i++ {
		lc.discoverAndTail()
		lc.wg.Wait()
		require.Equal(t, i, attempts)
	}
	file := filepath.Join(root, "2026-12-27", "cscan_sample.log")
	before, err := os.Stat(file)
	require.NoError(t, err)
	source.state = "exited"
	for range 5 {
		lc.discoverAndTail()
	}
	lc.wg.Wait()
	require.Equal(t, 2, attempts)
	source.state = "running"
	lc.discoverAndTail()
	lc.wg.Wait()
	source.state = ""
	for range 5 {
		lc.discoverAndTail()
	}
	lc.wg.Wait()
	require.Equal(t, 3, attempts)
	require.Empty(t, lc.writers)
	require.Empty(t, lc.followers)
	after, err := os.Stat(file)
	require.NoError(t, err)
	require.Equal(t, before.Size(), after.Size())
}

func TestContainerLogStoppedAndResumed(t *testing.T) {
	root := t.TempDir()
	const day = "2026-12-27"
	const boundary = "2026-12-26T16:00:01.000000001Z"
	lines := []string{boundary + " entry-01\n", boundary + " entry-02\n"}
	var positions []string
	source := &fakeLogSource{state: "running"}
	source.open = func(_ context.Context, _ string, opts container.LogsOptions) (io.ReadCloser, error) {
		positions = append(positions, opts.Since)
		return logFrames(lines...), nil
	}
	lc := localCollector(t, root, source)
	poll := func() {
		lc.discoverAndTail()
		lc.wg.Wait()
	}
	read := func() []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, day, "cscan_sample.log"))
		require.NoError(t, err)
		return data
	}
	poll()
	before := read()
	require.NotEmpty(t, before)
	source.state = "exited"
	// Simulate five minutes of the collector's 15-second discovery ticks.
	for range 20 {
		poll()
		require.Equal(t, before, read())
	}
	require.Equal(t, []string{""}, positions)
	source.state = "running"
	lines = append(lines, boundary+" entry-03\n")
	poll()
	afterRestart := read()
	require.Greater(t, len(afterRestart), len(before))
	poll()
	require.Equal(t, afterRestart, read())
	lc.Stop()
	lc = localCollector(t, root, source)
	lines = append(lines, boundary+" entry-04\n", "2026-12-26T16:00:02Z entry-05\n")
	poll()
	poll()
	require.Equal(t, []string{"", boundary, boundary, boundary, "2026-12-26T16:00:02Z"}, positions)
	rows, total, err := lc.ReadLog(day, "cscan_sample", 10)
	require.NoError(t, err)
	require.Equal(t, len(lines), total)
	require.Len(t, rows, total)
	for i, row := range rows {
		require.Contains(t, row, fmt.Sprintf("entry-%02d", i+1))
	}
}

func TestContainerLogDiscoveryCancelsOnlyMissingSource(t *testing.T) {
	var attempts atomic.Int32
	started := make(chan struct{}, 2)
	source := &fakeLogSource{state: "running", open: func(ctx context.Context, _ string, _ container.LogsOptions) (io.ReadCloser, error) {
		attempts.Add(1)
		started <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	lc := localCollector(t, t.TempDir(), source)
	lc.discoverAndTail()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("follower did not start")
	}
	lc.discoverAndTail()
	source.listErr = errors.New("offline")
	lc.discoverAndTail()
	lc.mu.Lock()
	n := len(lc.followers)
	lc.mu.Unlock()
	require.Equal(t, 1, n)
	source.state = ""
	source.listErr = nil
	lc.discoverAndTail()
	lc.wg.Wait()
	require.Equal(t, int32(1), attempts.Load())
	require.Empty(t, lc.followers)
}

func TestContainerLogRedaction(t *testing.T) {
	const marker = "synthetic-marker"
	const stamp = "2026-12-26T16:00:00Z "
	marked := []string{
		"Connecting to MongoDB: mongodb://mock:" + marker + "@localhost/example",
		"Connecting to Redis: " + marker,
		"[WorkerInstall] Generated new install key: " + marker,
		"[WorkerInstall] Refreshed install key: " + marker,
		"[WorkerInstall] Invalid install key attempt: " + marker,
		`{"installKey":"` + marker + `"}`,
		"mongodb+srv://" + marker + "@localhost",
		"CSCAN_WORKER_KEY=" + marker,
		"WorkerKey=" + marker,
		"{Host:local Pass:" + marker + "}",
		"{\"pwd\":\"" + marker + "\"}",
		"Set-Cookie: session=" + marker,
		"token=" + marker,
		"client_secret: " + marker,
		"refreshToken=" + marker,
		"redirect=redis%3A%2F%2F" + marker,
		"Bearer " + marker,
		"pass\x1b[31mword\x1b[0m=" + marker,
		`{\"password\":\"` + marker + `\"}`,
	}
	var frames []string
	for _, text := range marked {
		frames = append(frames, stamp+text[:4], text[4:]+"\n")
		require.NotContains(t, toEntry(model.WorkerLog{Msg: text}).Msg, marker)
	}
	frames = append(frames, stamp+strings.Repeat("a", maxLineBytes), marker+"\n", stamp+"normal")
	live, err := parseLogStream(logFrames(frames...))
	require.NoError(t, err)
	require.Len(t, live, len(marked)+2)
	require.NotContains(t, fmt.Sprint(live), marker)
	require.Contains(t, live[len(marked)].Line, "truncated")
	require.Equal(t, "normal", live[len(live)-1].Line)
	root := t.TempDir()
	source := &fakeLogSource{state: "running", open: func(context.Context, string, container.LogsOptions) (io.ReadCloser, error) {
		return logFrames(frames...), nil
	}}
	lc := localCollector(t, root, source)
	lc.discoverAndTail()
	lc.wg.Wait()
	dir := filepath.Join(root, "2026-12-27")
	raw, err := os.ReadFile(filepath.Join(dir, "cscan_sample.log"))
	require.NoError(t, err)
	require.NotContains(t, string(raw), marker)
	require.Contains(t, string(raw), "normal")
	for _, text := range marked {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "legacy.log"), []byte(stamp+"[stderr] "+text+"\n"), 0o600))
		lines, total, err := lc.ReadLog("2026-12-27", "legacy", 1)
		require.NoError(t, err)
		require.Equal(t, 1, total)
		require.NotContains(t, lines[0], marker)
		require.Contains(t, lines[0], "[stderr] [redacted]")
	}
}

func TestContainerLogDirectArchiveRedaction(t *testing.T) {
	root := t.TempDir()
	lc := localCollector(t, root, &fakeLogSource{})
	ts := time.Date(2026, 12, 27, 9, 0, 0, 0, logZone)
	require.NoError(t, lc.appendLog("sample", ts, "stdout", "client_secret=synthetic-marker"))
	require.NoError(t, lc.appendLog("sample", ts, "stdout", "ordinary message"))
	data, err := os.ReadFile(filepath.Join(root, "2026-12-27", "sample.log"))
	require.NoError(t, err)
	require.NotContains(t, string(data), "synthetic-marker")
	require.Contains(t, string(data), "[stdout] [redacted]")
	require.Contains(t, string(data), "ordinary message")
}

func TestContainerLogPrivateBlockRedaction(t *testing.T) {
	const header = "-----BEGIN PRIVATE KEY-----"
	const footer = "-----END PRIVATE KEY-----"
	const marker = "SyntheticBodyOnlyFixture1234"
	live, err := parseLogStream(logFrames(header+"\n", marker[:8], marker[8:]+"\n"+footer+"\n", "audit retained\n"))
	require.NoError(t, err)
	require.Len(t, live, 4)
	require.NotContains(t, fmt.Sprint(live), marker)
	require.Equal(t, "audit retained", live[3].Line)

	root := t.TempDir()
	const day = "2026-12-27"
	dir := filepath.Join(root, day)
	require.NoError(t, os.Mkdir(dir, 0700))
	write := func(name, data string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(dir, name+".log"), []byte(data), 0600))
	}
	write("local", day+"T01:00:00Z [stdout] "+header+"\n")
	write("local.1", day+"T01:00:01Z [stderr] alternate\n"+day+"T01:00:02Z [stdout] "+marker+"\n")
	lines, total, err := (&LogCollector{logDir: root}).ReadLog(day, "local", 2)
	require.NoError(t, err)
	require.Equal(t, 3, total)
	require.Len(t, lines, 2)
	require.Contains(t, lines[0], "[stderr] alternate")
	require.Contains(t, lines[1], "[stdout] [redacted]")
	require.NotContains(t, lines[1], marker)
}

func TestContainerLogPrivateBlockAcrossDates(t *testing.T) {
	const marker = "SyntheticMidnightPayloadOnly19"
	root := t.TempDir()
	lc := &LogCollector{logDir: root}
	write := func(day, file, text string) {
		t.Helper()
		dir := filepath.Join(root, day)
		require.NoError(t, os.MkdirAll(dir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, file+".log"), []byte(text), 0600))
	}
	const day = "2026-01-02"
	const source = "demo.1.abcdef12"
	write("2025-12-31", source, "2025-12-31T23:59:58Z [stdout] -----BEGIN RSA PRIVATE KEY-----\n")
	write("2025-12-31", source+".2", "[stdout] Proc-Type: 4,ENCRYPTED\r\n")
	write("2026-01-01", source, "[stderr] audit event\n")
	write("2026-01-01", source+".10", "[stdout] \x1b[32m"+marker+"\x1b[0m\r\n")
	write(day, source, "2026-01-02T00:00:01Z [stderr] retained\n")
	write(day, source+".1", "2026-01-02T00:00:02Z [stdout] "+marker+"\n")
	write(day, "demo.2.abcdef99", "2026-01-02T00:00:03Z [stdout] separate\n")
	for _, tail := range []int{2, 500} {
		lines, total, err := lc.ReadLog(day, "demo", tail)
		require.NoError(t, err)
		require.Equal(t, 3, total)
		want := []string{
			"2026-01-02T00:00:01Z [stderr] retained",
			"2026-01-02T00:00:02Z [stdout] [redacted] sensitive log omitted",
			"2026-01-02T00:00:03Z [stdout] separate",
		}
		require.Equal(t, want[max(0, len(want)-tail):], lines)
	}
	write("2026-01-03", source, "[stdout] -----END RSA PRIVATE KEY-----\n[stdout] recovered\n")
	write("2026-01-04", source, "[stdout] ordinary\n")
	lines, total, err := lc.ReadLog("2026-01-04", "demo", 1)
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Equal(t, []string{"[stdout] ordinary"}, lines)
}

func TestContainerLogPrivateBlockLookbackLimit(t *testing.T) {
	root := t.TempDir()
	lc := &LogCollector{logDir: root}
	for day, data := range map[string]string{
		"2026-03-01": "-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("A", 1<<20) + "\n",
		"2026-03-02": "SyntheticOlderBlockFixture\n-----END PRIVATE KEY-----\nnormal event\n",
	} {
		dir := filepath.Join(root, day)
		require.NoError(t, os.Mkdir(dir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "legacy.log"), []byte(data), 0600))
	}
	lines, total, err := lc.ReadLog("2026-03-02", "legacy", 3)
	require.NoError(t, err)
	require.Equal(t, 3, total)
	require.Equal(t, []string{"[redacted] sensitive log omitted", "[redacted] sensitive log omitted", "normal event"}, lines)
}

func TestContainerLogNumericPartsAndTimestampOrder(t *testing.T) {
	root := t.TempDir()
	day := "2026-12-27"
	dir := filepath.Join(root, day)
	require.NoError(t, os.Mkdir(dir, 0o700))
	parts := map[string]string{
		"svc.log":            "2026-12-27T02:00:00Z [stdout] base\n",
		"svc.2.log":          "2026-12-27T02:00:01Z [stdout] two\n",
		"svc.10.log":         "2026-12-27T02:00:01Z [stdout] ten\n",
		"svc.1.abcdef12.log": "2026-12-27T01:00:00Z [stdout] earlier\n",
		"db.1.log":           "independent\n",
	}
	var size int64
	for file, body := range parts {
		require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600))
		if strings.HasPrefix(file, "svc") {
			size += int64(len(body))
		}
	}
	lc := &LogCollector{logDir: root}
	files, err := lc.ListContainersForDate(day)
	require.NoError(t, err)
	require.Len(t, files, 2)
	require.Equal(t, "db.1", files[0].Name)
	require.Equal(t, size, files[1].Size)
	lines, total, err := lc.ReadLog(day, "svc", 3)
	require.NoError(t, err)
	require.Equal(t, 4, total)
	require.Equal(t, []string{strings.TrimSpace(parts["svc.log"]), strings.TrimSpace(parts["svc.2.log"]), strings.TrimSpace(parts["svc.10.log"])}, lines)
}

type logCatalog struct {
	*fakeLogSource
	rows []container.Summary
}

func (c *logCatalog) ContainerList(context.Context, container.ListOptions) ([]container.Summary, error) {
	return c.rows, c.listErr
}

func TestContainerLogScope(t *testing.T) {
	const first = "fixture-one"
	const second = "fixture-two"
	catalog := &logCatalog{fakeLogSource: &fakeLogSource{}, rows: []container.Summary{
		{ID: first, Names: []string{"/cscan_api.1.abcdef12"}, Labels: map[string]string{"debug": "synthetic-private-label"}},
		{ID: "other", Names: []string{"/unrelated"}, Image: "demo/repo-suffix:tag"},
		{ID: "foreign", Names: []string{"/outside"}, Image: "demo/repo:tag"},
		{ID: "", Names: []string{"/cscan_missing"}},
	}}
	var targets []string
	catalog.open = func(_ context.Context, id string, opts container.LogsOptions) (io.ReadCloser, error) {
		targets = append(targets, id)
		return logFrames("one\n"), nil
	}
	service := &DockerService{cli: catalog, prefix: "cscan", registry: "demo/repo"}
	check := func(t *testing.T, requested, want string) {
		for _, stream := range []bool{false, true} {
			targets = nil
			var err error
			if stream {
				err = service.StreamLogs(t.Context(), requested, "", "", func(ContainerLogLine) {}, nil)
			} else {
				_, err = service.FetchLogs(t.Context(), requested, "", "")
			}
			if want == "" {
				require.Error(t, err)
				require.Empty(t, targets)
			} else {
				require.NoError(t, err)
				require.Equal(t, []string{want}, targets)
			}
		}
	}
	t.Run("minimal list", func(t *testing.T) {
		rows, err := service.ListCscanContainers(t.Context())
		require.NoError(t, err)
		require.NotContains(t, fmt.Sprint(rows), "synthetic-private-label")
		require.Len(t, rows, 2)
		require.Equal(t, "cscan_api", rows[0].Name)
	})
	for _, name := range []string{"other", "unrelated", "cscan_missing", "cscan_unknown", "fixture", " cscan_api", "../unrelated"} {
		t.Run("reject "+name, func(t *testing.T) { check(t, name, "") })
	}
	t.Run("use resolved ID", func(t *testing.T) {
		check(t, "cscan_api", first)
		check(t, first, first)
		check(t, "outside", "foreign")
	})
	t.Run("ambiguous aliases", func(t *testing.T) {
		catalog.rows = append(catalog.rows, container.Summary{ID: second, Names: []string{"/cscan_api.2.abcdef13"}})
		check(t, "cscan_api", "")
		check(t, second, second)
	})
	t.Run("recheck current scope", func(t *testing.T) {
		catalog.rows = catalog.rows[1:]
		check(t, "cscan_api", second)
		check(t, first, "")
		catalog.listErr = errors.New("synthetic-private")
		check(t, second, "")
	})
}

type logCloseFixture struct {
	io.Reader
	closed  int
	failure error
}

func (f *logCloseFixture) Close() error { f.closed++; return f.failure }

func TestContainerLogReadOutcome(t *testing.T) {
	const marker = "synthetic-private"
	const name = "cscan_sample"
	prefix := "2026-12-27T10:45:00Z "
	encode := func(body string) []byte {
		data, err := io.ReadAll(logFrames(body))
		require.NoError(t, err)
		return data
	}
	frame := encode(prefix + "incomplete\n")
	good := encode(prefix + "complete\n")
	var system bytes.Buffer
	_, err := io.WriteString(stdcopy.NewStdWriter(&system, stdcopy.Systemerr), marker)
	require.NoError(t, err)
	for _, tc := range []struct {
		name     string
		final    []byte
		closeErr error
	}{
		{"short header", frame[:4], nil}, {"short payload", frame[:len(frame)-1], nil},
		{"reserved header", []byte{1, 1, 0, 0, 0, 0, 0, 0}, nil},
		{"unknown stream", []byte{9, 0, 0, 0, 0, 0, 0, 0}, nil},
		{"system message", system.Bytes(), nil}, {"close error", nil, errors.New(marker)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reader *logCloseFixture
			src := &fakeLogSource{state: "running", open: func(context.Context, string, container.LogsOptions) (io.ReadCloser, error) {
				reader = &logCloseFixture{Reader: io.MultiReader(bytes.NewReader(good), bytes.NewReader(tc.final)), failure: tc.closeErr}
				return reader, nil
			}}
			service := &DockerService{cli: src, prefix: "cscan"}
			got, err := service.FetchLogs(t.Context(), name, "", "")
			require.Error(t, err)
			require.NotContains(t, err.Error(), marker)
			require.Nil(t, got)
			require.Equal(t, 1, reader.closed)
			ended := false
			err = service.StreamLogs(t.Context(), name, "", "", func(ContainerLogLine) {}, func(string) { ended = true })
			require.Error(t, err)
			require.NotContains(t, err.Error(), marker)
			require.False(t, ended)
			require.Equal(t, 1, reader.closed)
			collector := localCollector(t, t.TempDir(), src)
			require.Error(t, collector.streamToFile(t.Context(), name, "fixture-id"))
			require.Equal(t, 1, reader.closed)
		})
	}
	t.Run("end follows both tails", func(t *testing.T) {
		var data bytes.Buffer
		for _, stream := range []stdcopy.StdType{stdcopy.Stdout, stdcopy.Stderr} {
			_, err := io.WriteString(stdcopy.NewStdWriter(&data, stream), "final")
			require.NoError(t, err)
		}
		src := &fakeLogSource{state: "running", open: func(context.Context, string, container.LogsOptions) (io.ReadCloser, error) {
			return io.NopCloser(&data), nil
		}}
		var events []string
		service := &DockerService{cli: src, prefix: "cscan"}
		err := service.StreamLogs(t.Context(), name, "", "", func(line ContainerLogLine) { events = append(events, line.Stream+":"+line.Line) }, func(string) { events = append(events, "end") })
		require.NoError(t, err)
		require.Equal(t, []string{"stdout:final", "stderr:final", "end"}, events)
	})
}

func TestContainerLogOversizedPrivateBoundary(t *testing.T) {
	const header = "-----BEGIN PRIVATE KEY-----"
	const marker = "SyntheticContinuationOnly9"
	for _, offset := range []int{0, maxLineBytes - 8, maxLineBytes + 16} {
		t.Run(fmt.Sprint(offset), func(t *testing.T) {
			var lines []ContainerLogLine
			writer := newLineWriter("stdout", func(line ContainerLogLine) { lines = append(lines, line) })
			body := strings.Repeat("!", offset) + header + strings.Repeat("A", max(64, maxLineBytes-offset))
			for _, chunk := range []string{body[:maxLineBytes], body[maxLineBytes:] + "\n", marker + "\n-----END PRIVATE KEY-----\naudit restored\n"} {
				_, err := io.WriteString(writer, chunk)
				require.NoError(t, err)
			}
			require.Len(t, lines, 4)
			require.Contains(t, lines[0].Line, "truncated")
			require.NotContains(t, fmt.Sprint(lines), marker)
			require.Equal(t, "audit restored", lines[3].Line)
		})
	}
}

func TestContainerLogLimits(t *testing.T) {
	var calls int
	src := &fakeLogSource{state: "running"}
	service := &DockerService{cli: src, prefix: "cscan"}
	src.open = func(_ context.Context, id string, opts container.LogsOptions) (io.ReadCloser, error) {
		calls++
		require.Equal(t, "fixture-id", id)
		require.True(t, opts.Timestamps && opts.ShowStdout && opts.ShowStderr)
		require.Equal(t, "10000", opts.Tail)
		return logFrames("first\n", "tail"), nil
	}
	for _, tail := range []string{"all", "-1", "0", "10001", "1.5", " 2", "4294967296"} {
		lines, err := service.FetchLogs(t.Context(), "cscan_sample", tail, "")
		require.ErrorIs(t, err, ErrLogTail)
		require.Nil(t, lines)
	}
	require.Zero(t, calls)
	lines, err := service.FetchLogs(t.Context(), "cscan_sample", "10000", "")
	require.NoError(t, err)
	require.Len(t, lines, 2)
	require.Equal(t, 1, calls)

	// Ensure bounds also apply if the remote end ignores the requested count.
	lines, err = parseLogStream(logFrames(strings.Repeat("line\n", 10001)))
	require.Error(t, err)
	require.Nil(t, lines)
	tooBig := []byte{1, 0, 0, 0, 1, 0, 0, 1}
	lines, err = parseLogStream(io.NopCloser(bytes.NewReader(tooBig)))
	require.Error(t, err)
	require.Nil(t, lines)
}

func TestContainerLogCloseAndCancellation(t *testing.T) {
	t.Run("partial frame and interrupted source", func(t *testing.T) {
		r := &logCloseFixture{Reader: io.MultiReader(logFrames("complete\n", "trailing"), iotest.ErrReader(errors.New("synthetic-private-stream")))}
		rows, err := parseLogStream(r)
		require.ErrorIs(t, err, errLogRead)
		require.NotContains(t, err.Error(), "synthetic-private-stream")
		require.Nil(t, rows)
		require.Equal(t, 1, r.closed)
	})
	t.Run("writer error during final flush", func(t *testing.T) {
		failed := errors.New("test storage fault")
		dst := &lineWriter{onLine: func(ContainerLogLine) error { return failed }}
		r := &logCloseFixture{Reader: logFrames("withheld"), failure: errors.New("secondary")}
		require.ErrorIs(t, consumeLogStream(r, dst, dst), failed)
		require.Equal(t, 1, r.closed)
	})
	t.Run("cancel does not signal success", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		src := &fakeLogSource{state: "running"}
		observed := &logCloseFixture{Reader: iotest.ErrReader(context.Canceled)}
		src.open = func(_ context.Context, _ string, _ container.LogsOptions) (io.ReadCloser, error) {
			cancel()
			return observed, nil
		}
		service := &DockerService{cli: src, prefix: "cscan"}
		err := service.StreamLogs(ctx, "fixture-id", "", "", func(ContainerLogLine) { t.Fatal("unexpected line") }, func(string) { t.Fatal("unexpected completion") })
		require.NoError(t, err)
		require.Equal(t, 1, observed.closed)
	})
	t.Run("single byte chunks", func(t *testing.T) {
		r := io.NopCloser(iotest.OneByteReader(logFrames("safe message\npassword=", "synthetic-private-value\nlast message")))
		rows, err := parseLogStream(r)
		require.NoError(t, err)
		require.Len(t, rows, 3)
		require.Equal(t, "safe message", rows[0].Line)
		require.Equal(t, "last message", rows[2].Line)
		require.NotContains(t, fmt.Sprint(rows), "synthetic-private-value")
	})
}

func TestContainerLogStructuredBlock(t *testing.T) {
	const header = `{"level":"info","content":"-----BEGIN PRIVATE KEY-----"}`
	const body = `{"level":"info","content":"SyntheticLogxBlockOnly99"}`
	const footer = `{"level":"info","content":"-----END PRIVATE KEY-----"}`
	const public = `{"level":"info","content":"audit retained"}`
	t.Run("stream", func(t *testing.T) {
		frames := logFrames(header+"\n", body[:18], body[18:]+"\n"+footer+"\n", public+"\n")
		live, err := parseLogStream(frames)
		require.NoError(t, err)
		require.Len(t, live, 4)
		for _, line := range live[:3] {
			require.Equal(t, "[redacted] sensitive log omitted", line.Line)
		}
		require.Equal(t, public, live[3].Line)
	})
	t.Run("archive across dates", func(t *testing.T) {
		root := t.TempDir()
		for day, text := range map[string]string{
			"2026-01-01": "[stdout] " + header + "\r\n[stdout] " + body + "\r\n",
			"2026-01-02": "[stderr] alternate\n[stdout] " + body + "\n[stdout] " + footer + "\n[stdout] " + public + "\n",
		} {
			dir := filepath.Join(root, day)
			require.NoError(t, os.Mkdir(dir, 0700))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "local.log"), []byte(text), 0600))
		}
		lines, count, err := (&LogCollector{logDir: root}).ReadLog("2026-01-02", "local", 4)
		require.NoError(t, err)
		require.Equal(t, 4, count)
		require.Equal(t, []string{
			"[stderr] alternate", "[stdout] [redacted] sensitive log omitted",
			"[stdout] [redacted] sensitive log omitted", "[stdout] " + public,
		}, lines)
	})
}
