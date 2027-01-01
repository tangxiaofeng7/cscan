package svc

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func localLogs(t *testing.T) *LogCollector {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	lc := &LogCollector{logDir: t.TempDir(), retention: 7, maxFileSize: 1 << 20,
		writers: make(map[string]*dayWriter), followers: make(map[string]logFollower), ctx: ctx, cancel: cancel}
	t.Cleanup(lc.Stop)
	return lc
}

func TestReadOnlyLogArchiveLifecycle(t *testing.T) {
	require.Nil(t, NewLogArchive(""))
	root := t.TempDir()
	missing := filepath.Join(root, "missing")
	empty := NewLogArchive(missing)
	empty.Start()
	empty.Stop()
	require.NoDirExists(t, missing)

	const day = "2001-02-03"
	dir := filepath.Join(root, day)
	require.NoError(t, os.Mkdir(dir, 0o700))
	path := filepath.Join(dir, "sample.log")
	require.NoError(t, os.WriteFile(path, []byte("fixture"), 0o600))
	archive := NewLogArchive(root)
	archive.Start()
	archive.Stop()
	archive.Stop()
	dates, err := archive.ListDates()
	require.NoError(t, err)
	require.Equal(t, []string{day}, dates)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "fixture", string(content))
}

func TestLogRetentionOnlyRemovesExpiredDateDirectories(t *testing.T) {
	lc := localLogs(t)
	today := time.Now().In(logZone).Format(time.DateOnly)
	for _, name := range []string{today, "2000-01-01", "2000-02-31", "0000-notes"} {
		dir := filepath.Join(lc.logDir, name)
		require.NoError(t, os.Mkdir(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "entry.log"), []byte("example"), 0o600))
	}
	lc.cleanup()
	require.NoDirExists(t, filepath.Join(lc.logDir, "2000-01-01"))
	for _, name := range []string{"2000-02-31", "0000-notes"} {
		require.FileExists(t, filepath.Join(lc.logDir, name, "entry.log"))
		_, err := lc.ListContainersForDate(name)
		require.Error(t, err)
	}
	dates, err := lc.ListDates()
	require.NoError(t, err)
	require.Equal(t, []string{today}, dates)
	mixed := filepath.Join(lc.logDir, "2001-01-01")
	require.NoError(t, os.Mkdir(mixed, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(mixed, "note.txt"), []byte("keep"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(mixed, "expired.log"), []byte("expire"), 0o600))
	lc.cleanup()
	require.FileExists(t, filepath.Join(mixed, "note.txt"))
	require.NoFileExists(t, filepath.Join(mixed, "expired.log"))
}

func TestLogWriterStartsEachDayAtFirstPart(t *testing.T) {
	lc := localLogs(t)
	lc.maxFileSize = 3
	now := time.Now().In(logZone)
	previous := now.AddDate(0, 0, -1)
	for range 3 {
		require.NoError(t, lc.appendLog("example", previous, "stdout", "previous"))
	}
	require.NoError(t, lc.appendLog("example", now, "stdout", "first"))
	require.Equal(t, "example.log", filepath.Base(lc.writers["example"].file.Name()))
}

func TestLogRotationAfterRestart(t *testing.T) {
	lc := localLogs(t)
	lc.maxFileSize = 3
	dir := filepath.Join(lc.logDir, time.Now().In(logZone).Format(time.DateOnly))
	require.NoError(t, os.Mkdir(dir, 0o755))
	for _, part := range []string{"example.log", "example.1.log"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, part), []byte("old"), 0o600))
	}
	require.NoError(t, lc.appendLog("example", time.Now(), "stdout", "next"))
	f := lc.writers["example"].file
	require.Equal(t, "example.2.log", filepath.Base(f.Name()))
}
