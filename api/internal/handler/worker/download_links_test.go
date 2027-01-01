package worker

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"cscan/api/internal/types"
)

func TestDownloadPlatformNames(t *testing.T) {
	for _, invalid := range []string{"", " ", "a/b", "a\\b", "a:b", ".", "..", strings.Repeat("a", 33)} {
		for _, pair := range [][2]string{{invalid, "amd64"}, {"windows", invalid}} {
			_, path := workerDownloadFile(pair[0], pair[1], func(string) (fs.FileInfo, error) {
				t.Fatal("invalid platform must be rejected before a file lookup")
				return nil, fs.ErrNotExist
			})
			if path != "" {
				t.Fatal("invalid platform returned a file")
			}
		}
	}
}

func TestDownloadLinkAvailability(t *testing.T) {
	s, _ := newHeartbeatTestContext(t)
	defer s.RedisClient.Close()
	s.WorkerDefaultKey = "fixture"
	// An in-memory file list isolates the test from the runner's own files.
	files := fstest.MapFS{}
	handler := installMetadataHandler(s, func(path string) (fs.FileInfo, error) {
		return fs.Stat(files, filepath.ToSlash(path))
	})
	check := func(linux, windows bool) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler(rec, req)
		var reply types.WorkerInstallCommandResp
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Code != 0 || reply.Commands == nil {
			t.Fatal("expected a successful metadata response with a commands object")
		}
		for key, want := range map[string]bool{
			"linux": linux, "linux_daemon": linux, "windows": windows, "windows_cmd": windows,
		} {
			if link, exists := reply.Commands[key]; exists != want || exists && link == "" {
				t.Errorf("unexpected download availability for %s", key)
			}
		}
	}
	check(false, false)
	files["bin/linux_"+runtime.GOARCH+"/cscan-worker"] = &fstest.MapFile{}
	check(true, false)
	files["bin/cscan-worker.exe"] = &fstest.MapFile{}
	check(true, true)
	files["bin/linux_"+runtime.GOARCH+"/cscan-worker"].Mode = fs.ModeDir
	check(false, true)
}
