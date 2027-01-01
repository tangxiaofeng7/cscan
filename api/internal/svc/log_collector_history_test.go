package svc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestContainerLogHistoryDirectory(t *testing.T) {
	// 仅绑定测试目录，不创建 Docker 客户端，也不启动采集器。
	root := t.TempDir()
	reader := &LogCollector{logDir: root}
	dates, err := reader.ListDates()
	require.NoError(t, err)
	require.Equal(t, []string{}, dates)

	date := "2026-12-20"
	dir := filepath.Join(root, date)
	for _, day := range []string{date, "2026-12-19", "2026-02-30", "other"} {
		require.NoError(t, os.Mkdir(filepath.Join(root, day), 0o700))
	}
	dates, err = reader.ListDates()
	require.NoError(t, err)
	require.Equal(t, []string{date, "2026-12-19"}, dates)
	files, err := reader.ListContainersForDate(date)
	require.NoError(t, err)
	require.Equal(t, []LogFileInfo{}, files)
	_, err = reader.ListContainersForDate("2026-02-30")
	require.Error(t, err)
	_, err = reader.ListContainersForDate("2026-12-18")
	require.ErrorIs(t, err, os.ErrNotExist)

	path := filepath.Join(dir, "sample.log")
	require.NoError(t, os.WriteFile(path, nil, 0o600))
	files, err = reader.ListContainersForDate(date)
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Equal(t, "sample", files[0].Name)
	require.Equal(t, date, files[0].Date)
	lines, total, err := reader.ReadLog(date, "sample", 2)
	require.NoError(t, err)
	require.Equal(t, []string{}, lines)
	require.Zero(t, total)
	require.NoError(t, os.WriteFile(path, []byte("first\nsecond\nthird\n"), 0o600))
	lines, total, err = reader.ReadLog(date, "sample", 2)
	require.NoError(t, err)
	require.Equal(t, []string{"second", "third"}, lines)
	require.Equal(t, 3, total)

	require.NoError(t, os.Remove(path))
	_, _, err = reader.ReadLog(date, "sample", 2)
	require.ErrorIs(t, err, os.ErrNotExist)
	reader.logDir = filepath.Join(root, "missing")
	_, err = reader.ListDates()
	require.ErrorIs(t, err, os.ErrNotExist)
}
