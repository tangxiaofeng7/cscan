package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"cscan/internal/scanner"
	"cscan/internal/scheduler"
)

func TestPhaseCoverageReflectsHelperOutcome(t *testing.T) {
	cases := []struct {
		name     string
		input    int
		err      error
		produced bool
		want     scanner.Coverage
		status   scanner.PhaseStatus
	}{
		{"success", 5, nil, false, scanner.Coverage{Input: 5, Attempted: 5, Succeeded: 5}, scanner.PhaseComplete},
		{"tool error", 5, errors.New("naabu not found"), false, scanner.Coverage{Input: 5, Attempted: 5, Failed: 5}, scanner.PhaseFailed},
		{"timeout without results", 5, context.DeadlineExceeded, false, scanner.Coverage{Input: 5, Attempted: 5, TimedOut: 5}, scanner.PhaseFailed},
		{"timeout with partial results", 5, context.DeadlineExceeded, true, scanner.Coverage{Input: 5, Attempted: 5, Succeeded: 4, TimedOut: 1}, scanner.PhasePartial},
		{"error with partial results", 5, errors.New("flaky"), true, scanner.Coverage{Input: 5, Attempted: 5, Succeeded: 4, Failed: 1}, scanner.PhasePartial},
		{"single input error with result", 1, errors.New("flaky"), true, scanner.Coverage{Input: 1, Attempted: 1, Succeeded: 1, Failed: 1}, scanner.PhasePartial},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := phaseCoverage(tc.input, tc.err, tc.produced)
			if got != tc.want {
				t.Fatalf("phaseCoverage = %+v, want %+v", got, tc.want)
			}
			if status := StatusFromCoverage(got, false); status != tc.status {
				t.Fatalf("status = %s, want %s", status, tc.status)
			}
		})
	}
}

// No MongoDB means the dictionaries cannot be loaded; the phase must surface that
// instead of reporting every asset as scanned with no weak password.
func TestBruteScanReportsDictionaryFailureAsError(t *testing.T) {
	w := &Worker{scanners: map[string]scanner.Scanner{"brutescan": nil}}
	assets := []*scanner.Asset{{Host: "192.0.2.10", Port: 6379, Service: "redis"}}

	_, err := w.executeBruteScan(context.Background(), &scheduler.TaskInfo{TaskId: "task-1"}, assets, &scheduler.BruteScanConfig{Services: []string{"redis"}}, "")
	if err == nil {
		t.Fatal("brute scan without loadable dictionaries must report an error, not a clean phase")
	}
	if got := phaseCoverage(len(assets), err, false); StatusFromCoverage(got, false) != scanner.PhaseFailed {
		t.Fatalf("coverage for a failed brute scan = %+v", got)
	}
}

// scanFunc 让一个函数充当扫描器。
type scanFunc func(context.Context, *scanner.ScanConfig) (*scanner.ScanResult, error)

func (scanFunc) Name() string { return "fixture" }

func (f scanFunc) Scan(ctx context.Context, config *scanner.ScanConfig) (*scanner.ScanResult, error) {
	return f(ctx, config)
}

// 等待进程名额的时间不计入时限，扫描器拿到的上下文不能带截止时间。
func TestFingerprintxPhaseHasNoDeadline(t *testing.T) {
	limited := true
	w := &Worker{scanners: map[string]scanner.Scanner{"fingerprintx": scanFunc(func(ctx context.Context, config *scanner.ScanConfig) (*scanner.ScanResult, error) {
		_, limited = ctx.Deadline()
		return &scanner.ScanResult{Assets: config.Assets}, nil
	})}}
	assets := []*scanner.Asset{{Host: "192.0.2.10", Port: 80}}

	_, err := w.executePortIdentify(context.Background(), &scheduler.TaskInfo{TaskId: "task-1"}, assets, &scheduler.PortIdentifyConfig{Tool: "fingerprintx"}, "")
	if err != nil || limited {
		t.Fatalf("phase deadline present=%v, err=%v", limited, err)
	}
}

func TestInterruptedFingerprintxIsNotReportedComplete(t *testing.T) {
	// fingerprintx 在上下文结束时不返回错误，只给出已处理的目标。
	w := &Worker{scanners: map[string]scanner.Scanner{"fingerprintx": scanFunc(func(ctx context.Context, config *scanner.ScanConfig) (*scanner.ScanResult, error) {
		<-ctx.Done()
		return &scanner.ScanResult{Assets: config.Assets[:1]}, nil
	})}}
	assets := []*scanner.Asset{{Host: "192.0.2.10", Port: 80}, {Host: "192.0.2.10", Port: 22}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()

	identified, err := w.executePortIdentify(ctx, &scheduler.TaskInfo{TaskId: "task-1"}, assets, &scheduler.PortIdentifyConfig{Tool: "fingerprintx"}, "")
	if !errors.Is(err, context.DeadlineExceeded) || len(identified) != 1 {
		t.Fatalf("interrupted scan returned %d assets, err=%v", len(identified), err)
	}
	if got := phaseCoverage(len(assets), err, true); StatusFromCoverage(got, false) != scanner.PhasePartial {
		t.Fatalf("coverage for an interrupted identification = %+v", got)
	}
}
