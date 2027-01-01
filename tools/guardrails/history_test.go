//go:build regressionhistory

package guardrails

import (
	"go/ast"
	"go/token"
	"testing"

	"cscan/ci/historytest"
)

func TestHistoricalInventoryBoundary(t *testing.T) {
	t.Run("fe46676", func(t *testing.T) {
		historytest.Check(t, "fe46676", "api/internal/logic/common/task_builder.go", func(file *ast.File) bool {
			return len(draftInventoryWrites(file)) != 0
		})
	})
}

func TestHistoricalTaskBoundary(t *testing.T) {
	t.Run("07fed39", func(t *testing.T) {
		historytest.Check(t, "07fed39", "worker/worker.go", func(file *ast.File) bool {
			entries := taskBoundaries(file)
			if len(entries) != 1 {
				t.Fatalf("expected one historical worker task entry, got %d", len(entries))
			}
			return !handlesTaskPanic(entries[0].Body)
		})
	})
}

func TestHistoricalEncoding(t *testing.T) {
	for _, tc := range []struct {
		commit, path  string
		before, after int
	}{
		{"d248917", "pkg/notify/providers.go", 1, 0},
		{"810c925", "scheduler/task_recovery.go", 2, 0},
		{"2b6cb3c", "scheduler/scheduler.go", 4, 1},
		{"32dbf79", "internal/scheduler/scheduler.go", 1, 0},
	} {
		t.Run(tc.commit, func(t *testing.T) {
			historytest.CheckCounts(t, tc.commit, tc.path, [2]int{tc.before, tc.after}, func(file *ast.File) int {
				count := 0
				discardedEncodings(file, func(token.Pos, string, string) { count++ })
				return count
			})
		})
	}
}

func TestHistoricalLifecycle(t *testing.T) {
	for _, tc := range []struct {
		commit, path string
		reject       func(ast.Node, []ast.Node) bool
	}{
		{"9c25f1a", "worker/worker.go", matchNode(unguardedClose)},
		{"9dd7a1f", "worker/wsclient.go", matchNode(duplicateLog)},
		{"6d930e5", "worker/httpclient.go", matchNode(consolePrint)},
		{"20341ac", "scanner/fingerprint.go", matchNode(requestOwnedAllocator)},
		{"5842118", "scanner/fingerprint.go", matchNode(timedBrowserSession)},
		{"0a88b8c", "internal/scanner/fingerprint.go", matchNode(browserOptionsOnChild)},
		{"85164ca", "scanner/fingerprint.go", matchNode(unboundedCapture)},
		{"091b059", "scanner/masscan.go", matchNode(discardedWait)},
		{"4c2648f", "scanner/pipeline.go", matchNode(sharedCollection)},
		{"92d8ba7", "scanner/adaptive_config.go", matchNode(lazyGlobal)},
		{"66e15dc", "api/internal/svc/servicecontext.go", matchNode(excessiveReserve)},
		{"6baede0", "cmd/worker/main.go", matchNode(deferredBodyInLoop)},
		{"d7f89b4", "scheduler/cron.go", matchNode(discardedScheduleParse)},
		{"2d05677", "scanner/subfinder.go", matchNode(unsafeTempWrite)},
		{"e139455", "scanner/subdomain_bruteforce.go", matchNode(unsafeTempWrite)},
		{"797efe6", "rpc/task/internal/logic/updatetasklogic.go", matchNode(permanentStatus)},
		{"eac04d1", "internal/scheduler/task_recovery.go", matchNode(incompatibleStateTime)},
		{"598b0a7", "scheduler/task_recovery.go", localRetryIncrement},
	} {
		t.Run(tc.commit, func(t *testing.T) {
			historytest.Check(t, tc.commit, tc.path, func(file *ast.File) bool {
				found := false
				ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
					found = found || tc.reject(n, stack)
					return !found
				})
				return found
			})
		})
	}
}
