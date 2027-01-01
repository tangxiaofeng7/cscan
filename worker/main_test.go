package main

import "testing"

func TestMemoryConcurrency(t *testing.T) {
	for _, tc := range []struct {
		limit uint64
		want  int
	}{
		{0, 0}, {256 << 20, 1}, {1 << 30, 1}, {2 << 30, 3}, {4 << 30, 6}, {64 << 30, 102},
	} {
		if got := memoryConcurrency(tc.limit); got != tc.want {
			t.Errorf("memoryConcurrency(%d MB)=%d, want %d", tc.limit>>20, got, tc.want)
		}
	}
	if got := deriveConcurrencyFromMemory(); got < 1 || got > defaultConcurrency {
		t.Errorf("default concurrency out of range: %d", got)
	}
}
