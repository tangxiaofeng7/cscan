package scanner

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The per-attempt timeout must not double as the budget for a whole target:
// the budget scales with the credential list and is capped for huge lists.
func TestBruteAttemptBudgetScalesWithPairsAndCaps(t *testing.T) {
	cases := []struct {
		name                     string
		attempts, timeout, delay int
		want                     time.Duration
	}{
		{"single attempt", 1, 5, 0, 5 * time.Second},
		{"pairs times per-attempt", 100, 5, 100, 100 * (5*time.Second + 100*time.Millisecond)},
		{"huge list capped", 100000, 5, 0, maxBruteBudget},
		{"invalid timeout falls back", 3, 0, 0, 3 * 5 * time.Second},
		{"zero attempts counts as one", 0, 2, 0, 2 * time.Second},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := bruteAttemptBudget(c.attempts, c.timeout, c.delay); got != c.want {
				t.Fatalf("budget = %v, want %v", got, c.want)
			}
		})
	}
}

func TestWithBruteBudgetWarnsWhenCapped(t *testing.T) {
	var levels []string
	logger := func(level, _ string, _ ...interface{}) { levels = append(levels, level) }

	ctx, cancel := withBruteBudget(t.Context(), 10, &BruteScanConfig{Timeout: 1}, "ssh", logger)
	deadline, ok := ctx.Deadline()
	cancel()
	if !ok || time.Until(deadline) > 11*time.Second {
		t.Fatalf("uncapped budget should be ~10s, deadline in %v", time.Until(deadline))
	}
	for _, level := range levels {
		if level == "WARN" {
			t.Fatal("a budget within the cap must not warn")
		}
	}

	levels = nil
	ctx, cancel = withBruteBudget(t.Context(), 100000, &BruteScanConfig{Timeout: 5}, "ssh", logger)
	_, ok = ctx.Deadline()
	cancel()
	warned := false
	for _, level := range levels {
		warned = warned || level == "WARN"
	}
	if !ok || !warned {
		t.Fatalf("a capped budget must carry a deadline and warn: ok=%v levels=%v", ok, levels)
	}
}

// 命中之后预算用尽或任务停止，结果必须返回，不能当作取消丢弃。日志回调在结果写入后触发，
// 此时取消 ctx，派发协程正等待并发槽位；select 随机选择就绪分支，循环足够多次即可覆盖。
func TestBruteKeepsFoundPasswordWhenContextEnds(t *testing.T) {
	entries := []ServiceDictEntry{{Username: "root", Password: "hit"}, {Username: "root", Password: "a"}, {Username: "root", Password: "b"}}
	for name, dicts := range map[string]map[string][]ServiceDictEntry{"list": nil, "pairs": {"ssh": entries}} {
		t.Run(name, func(t *testing.T) {
			for range 100 {
				ctx, cancel := context.WithCancel(t.Context())
				result := NewBruteScanScanner().bruteService(ctx, stubBrute{accept: "hit"}, "192.0.2.1", 22,
					[]string{"root"}, []string{"hit", "a", "b"}, &BruteScanConfig{Threads: 1, Timeout: 1, ServiceDicts: dicts}, "ssh",
					func(_, format string, _ ...interface{}) {
						if strings.Contains(format, "发现弱口令") {
							cancel()
						}
					})
				cancel()
				require.True(t, result.Success)
			}
		})
	}
}
