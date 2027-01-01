package scanner

import (
	"strings"
	"testing"
)

// A range wider than the expansion limit is partially scanned. The parser must
// say exactly how much was dropped so scanners can report the gap.
func TestParseTargetsForPortScanReportsTruncation(t *testing.T) {
	cases := []struct {
		target  string
		kept    int
		dropped int
	}{
		{"10.0.0.0/20", 4094, 0}, // exactly the limit: network/broadcast removed, nothing dropped
		{"10.0.0.0/16", 4096, 65536 - 4096},
		{"10.0.0.0/8", 4096, 1<<24 - 4096},
		{"2001:db8::/64", 4096, 0}, // dropped computed below: 2^64 does not fit int
		{"10.0.0.0-10.0.15.255", 4096, 0},
		{"10.0.0.0-10.0.255.255", 4096, 65536 - 4096},
	}
	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			parsed := ParseTargetsForPortScan(tc.target)
			if len(parsed.WithoutPort) != tc.kept {
				t.Fatalf("kept %d addresses, want %d", len(parsed.WithoutPort), tc.kept)
			}
			if tc.target == "2001:db8::/64" {
				// 2^64 addresses cannot be expressed as an int; only the fact matters.
				if len(parsed.Truncated) != 1 || parsed.Truncated[0].Dropped <= 0 {
					t.Fatalf("IPv6 /64 must report truncation: %+v", parsed.Truncated)
				}
				return
			}
			if parsed.TruncatedCount() != tc.dropped {
				t.Fatalf("dropped %d, want %d (%+v)", parsed.TruncatedCount(), tc.dropped, parsed.Truncated)
			}
			if tc.dropped == 0 && len(parsed.Truncated) != 0 {
				t.Fatalf("fully expanded range must not be flagged: %+v", parsed.Truncated)
			}
		})
	}
}

func TestMergeTargetParseResultsKeepsTruncation(t *testing.T) {
	merged := MergeTargetParseResults(nil,
		ParseTargetsForPortScan("10.0.0.0/24"),
		ParseTargetsForPortScan("192.0.2.0/16"),
	)
	if len(merged.WithoutPort) != 254+4096 {
		t.Fatalf("merged %d hosts", len(merged.WithoutPort))
	}
	if merged.TruncatedCount() != 65536-4096 {
		t.Fatalf("truncation lost in merge: %+v", merged.Truncated)
	}
	parsed := ParsePortScanTargets("10.0.0.0/16", []string{"example.com", "192.0.2.5:443"})
	if len(parsed.Truncated) != 1 || len(parsed.WithoutPort) != 4096+1 || len(parsed.WithPort) != 1 {
		t.Fatalf("unexpected merged result: hosts=%d withPort=%d truncated=%+v", len(parsed.WithoutPort), len(parsed.WithPort), parsed.Truncated)
	}
}

// Truncated addresses are counted as skipped input so the phase cannot be reported COMPLETE.
func TestApplyTruncationDowngradesCoverage(t *testing.T) {
	var logs []string
	dropped := LogTruncatedTargets(func(level, format string, args ...interface{}) {
		logs = append(logs, level+" "+strings.ReplaceAll(format, "%d", "N"))
	}, ParseTargetsForPortScan("10.0.0.0/16"))
	if dropped != 65536-4096 || len(logs) != 1 || !strings.HasPrefix(logs[0], "WARN ") {
		t.Fatalf("dropped=%d logs=%v", dropped, logs)
	}

	complete := &ScanDiagnostic{Phase: "naabu", Status: PhaseComplete, Coverage: Coverage{Input: 4096, Attempted: 4096, Succeeded: 4096}}
	ApplyTruncation(complete, dropped)
	if complete.Status != PhasePartial || complete.Coverage.Skipped != dropped || complete.Coverage.Input != 65536 {
		t.Fatalf("truncation not reflected: %+v", complete)
	}
	if len(complete.WarningCodes) != 1 || complete.WarningCodes[0] != ReasonTargetTruncated {
		t.Fatalf("warning code missing: %v", complete.WarningCodes)
	}
	ApplyTruncation(complete, dropped)
	if len(complete.WarningCodes) != 1 {
		t.Fatal("warning code must not duplicate")
	}

	failed := &ScanDiagnostic{Phase: "naabu", Status: PhaseFailed}
	ApplyTruncation(failed, dropped)
	if failed.Status != PhaseFailed {
		t.Fatal("a failed scan must not be downgraded to PARTIAL")
	}

	if TruncationDiagnostic("portscan", 10, 0) != nil {
		t.Fatal("no truncation must not attach a diagnostic")
	}
	partial := TruncationDiagnostic("portscan", 10, 5)
	if partial.Status != PhasePartial || partial.Coverage.Skipped != 5 || partial.Coverage.Input != 15 {
		t.Fatalf("unexpected truncation diagnostic: %+v", partial)
	}
}

// The splitter counts targets with the same expansion limit as the scanners.
func TestTargetParserReportsRealTruncationCount(t *testing.T) {
	parsed := NewTargetParser().ParseMultiple("10.0.0.0/16\n10.0.0.0-10.0.63.255")
	want := []int{65536 - MaxExpandIPs, 16384 - MaxExpandIPs}
	for i, target := range parsed {
		if target.TruncatedCount != want[i] {
			t.Fatalf("%s: truncated %d, want %d", target.Raw, target.TruncatedCount, want[i])
		}
		if len(target.IPs) != MaxExpandIPs {
			t.Fatalf("%s: expanded %d, want %d", target.Raw, len(target.IPs), MaxExpandIPs)
		}
	}
	if MaxExpandIPs != MaxTargetCount {
		t.Fatalf("splitter limit %d differs from scanner limit %d", MaxExpandIPs, MaxTargetCount)
	}
}
