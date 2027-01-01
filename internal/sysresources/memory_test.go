package sysresources

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCgroupLimit(t *testing.T) {
	for _, tc := range []struct {
		file, content string
		want          uint64
	}{
		{"memory.max", "4294967296\n", 4 << 30},
		{"memory.max", "max\n", 0},
		{"memory/memory.limit_in_bytes", "2147483648\n", 2 << 30},
		{"other", "1", 0},
	} {
		root := t.TempDir()
		path := filepath.Join(root, filepath.FromSlash(tc.file))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := cgroupLimit(root); got != tc.want {
			t.Errorf("%s=%q: got %d, want %d", tc.file, tc.content, got, tc.want)
		}
	}
}

func TestMemoryLimitNeverExceedsPhysicalMemory(t *testing.T) {
	if limit, total := MemoryLimit(), Collect().MemoryTotal; limit == 0 || limit > total {
		t.Fatalf("limit=%d total=%d", limit, total)
	}
}
