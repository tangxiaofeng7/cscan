package worker

import (
	"testing"

	"cscan/internal/scanner"
)

func TestFormatPocPhaseLog(t *testing.T) {
	result := PhaseResult{
		Status:          scanner.PhasePartial,
		Coverage:        scanner.Coverage{Input: 6, Attempted: 3, Succeeded: 3, Uncovered: 3},
		Vulnerabilities: 8,
	}
	want := "漏洞扫描结束：状态 PARTIAL，输入资产 6，已尝试 3，成功 3，未覆盖 3，漏洞 8"
	if got := formatPocPhaseLog(result); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	result.Coverage = scanner.Coverage{
		Input: 15, Attempted: 12, Succeeded: 5, Failed: 1, TimedOut: 2, Skipped: 3, Unconfirmed: 4,
	}
	want = "漏洞扫描结束：状态 PARTIAL，输入资产 15，已尝试 12，成功 5，未覆盖 0，失败 1，超时 2，跳过 3，未确认 4，漏洞 8"
	if got := formatPocPhaseLog(result); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
