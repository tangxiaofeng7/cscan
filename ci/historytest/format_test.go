//go:build regressionhistory

package historytest

import (
	"bytes"
	"go/format"
	"testing"
)

func TestHistoricalFormatting(t *testing.T) {
	for _, tc := range []struct {
		commit, path string
		formatOnly   bool
	}{
		{"73987de", "api/internal/handler/worker/workerhandler.go", true},
		{"9ae3f53", "api/cscan.go", true},
		{"6538d1c", "scanner/jsfinder.go", true},
		{"20a9c2e", "worker/worker.go", false},
		{"69a4bd8", "scanner/fingerprint.go", true},
		{"a70065b", "rpc/task/internal/logic/savevulresultlogic.go", true},
		{"65832df", "worker/httpclient.go", true},
		{"40c737f", "api/internal/types/types.go", true},
		{"64bca03", "worker/internal/worker/worker.go", false},
		{"24badcb", "worker/internal/worker/filelogger.go", true},
		{"aa2389e", "internal/scanner/certcheck.go", true},
	} {
		t.Run(tc.commit, func(t *testing.T) {
			before, after := sourcePair(t, tc.commit, tc.path)
			formatted, err := format.Source(before)
			if err != nil || bytes.Equal(before, formatted) {
				t.Fatalf("expected a parseable file with formatting errors: %v", err)
			}
			if tc.formatOnly && !bytes.Equal(formatted, after) {
				t.Fatal("repair differs from gofmt output")
			}
			if tc.commit == "64bca03" {
				// The same commit added a feature. Check that all existing
				// lines survive in order, exactly as gofmt rendered them.
				remaining := formatted
				for line := range bytes.Lines(after) {
					if bytes.HasPrefix(remaining, line) {
						remaining = remaining[len(line):]
					}
				}
				if len(remaining) != 0 {
					t.Fatal("reformatted parent differs beyond added lines")
				}
			}
			if fixed, err := format.Source(after); err != nil || !bytes.Equal(after, fixed) {
				t.Fatalf("repair must pass gofmt: %v", err)
			}
		})
	}
}
