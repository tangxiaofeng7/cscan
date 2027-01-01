package worker

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/internal/model"
	"cscan/internal/scanner"
	"cscan/internal/scheduler"
)

func TestReverifyEvidence(t *testing.T) {
	complete := scanner.ScanDiagnostic{
		Phase:    "poc",
		Status:   scanner.PhaseComplete,
		Coverage: scanner.Coverage{Input: 1, Attempted: 1, Succeeded: 1},
	}
	for _, tc := range []struct {
		name string
		edit func(*scanner.ScanDiagnostic)
	}{
		{"missing tool", func(d *scanner.ScanDiagnostic) { d.Status = scanner.PhaseUncovered }},
		{"nonzero exit", func(d *scanner.ScanDiagnostic) { d.Status = scanner.PhaseFailed }},
		{"canceled", func(d *scanner.ScanDiagnostic) { d.Status = scanner.PhaseCanceled }},
		{"partial", func(d *scanner.ScanDiagnostic) { d.Status = scanner.PhasePartial }},
		{"timeout", func(d *scanner.ScanDiagnostic) { d.Coverage.TimedOut = 1 }},
		{"unconfirmed", func(d *scanner.ScanDiagnostic) { d.Coverage.Unconfirmed = 1 }},
		{"inconsistent", func(d *scanner.ScanDiagnostic) { d.Coverage.Failed = 1 }},
		{"parse warning", func(d *scanner.ScanDiagnostic) { d.WarningCodes = []string{scanner.ReasonParseError} }},
		{"unknown warning", func(d *scanner.ScanDiagnostic) { d.WarningCodes = []string{"arbitrary"} }},
		{"zero update", func(d *scanner.ScanDiagnostic) { d.Coverage.ZeroUpdate = 1 }},
		{"target exception", func(d *scanner.ScanDiagnostic) { d.Targets = []scanner.TargetDiagnostic{{}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := complete
			tc.edit(&d)
			for _, result := range []*scanner.ScanResult{nil, {}, {Diagnostic: &d}} {
				evidence := reverifyEvidence(result, nil)
				if got, msg := model.ReverifyOutcome(evidence); got != "inconclusive" || msg == "" {
					t.Fatalf("got %q instead of pending confirmation", got)
				}
			}
		})
	}
	result := &scanner.ScanResult{Diagnostic: &complete}
	for err, reason := range map[error]string{
		errors.New("synthetic"):  scanner.ReasonExecutionError,
		context.Canceled:         scanner.ReasonCanceled,
		context.DeadlineExceeded: scanner.ReasonTimeout,
	} {
		e := reverifyEvidence(result, err)
		if got, _ := model.ReverifyOutcome(e); got != "inconclusive" || len(e.ReasonCodes) != 1 || e.ReasonCodes[0] != reason {
			t.Fatalf("error did not override complete receipt: %+v", e)
		}
	}
	if got, _ := model.ReverifyOutcome(reverifyEvidence(result, nil)); got != "fixed" {
		t.Fatal("missing explicit negative outcome")
	}
	result.Vulnerabilities = []*scanner.Vulnerability{{}}
	if got, _ := model.ReverifyOutcome(reverifyEvidence(result, nil)); got != "still_vuln" {
		t.Fatal("missing explicit positive outcome")
	}
	result.Vulnerabilities[0] = nil
	if got, _ := model.ReverifyOutcome(reverifyEvidence(result, nil)); got != "inconclusive" {
		t.Fatal("invalid finding was accepted")
	}
}

func TestReverifyEvidenceTransport(t *testing.T) {
	replies := make(chan VulReverifyReq, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var receipt VulReverifyReq
		if err := json.NewDecoder(r.Body).Decode(&receipt); err != nil {
			t.Error(err)
		}
		replies <- receipt
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer server.Close()
	worker := &Worker{httpClient: NewWorkerHTTPClient(server.URL, "", "test")}
	task := &scheduler.TaskInfo{TaskId: "local"}
	cfg := map[string]any{"vulnId": "record"}
	for _, scenario := range []string{"missing_target", "tool_unavailable", "template_unavailable", "missing_store", "canceled", "timeout", "execution_error"} {
		code := scenario
		switch scenario {
		case "missing_target":
			worker.executeVulnReverifyTask(t.Context(), task, cfg, time.Now())
		case "tool_unavailable":
			cfg["host"] = "fixture.invalid"
			worker.executeVulnReverifyTask(t.Context(), task, cfg, time.Now())
		case "template_unavailable", "missing_store":
			if scenario == "missing_store" {
				cfg["pocFile"] = "missing"
				code = "template_unavailable"
			}
			cfg["host"] = "fixture.invalid"
			worker.scanners = map[string]scanner.Scanner{"nuclei": nil}
			worker.executeVulnReverifyTask(t.Context(), task, cfg, time.Now())
		case "canceled":
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			worker.reportReverifyResult(ctx, task, cfg, nil)
		case "timeout":
			ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
			cancel()
			worker.reportReverifyResult(ctx, task, cfg, nil)
		case "execution_error":
			worker.reportReverifyResult(t.Context(), task, cfg, reverifyFailure(code))
		}
		select {
		case r := <-replies:
			if r.TaskID != task.TaskId {
				t.Fatal("missing receipt owner")
			}
			if r.Conclusion != "inconclusive" || r.Message == "" || r.Evidence == nil ||
				len(r.Evidence.ReasonCodes) != 1 || r.Evidence.ReasonCodes[0] != code {
				t.Fatalf("expected %s in receipt, got %+v", code, r)
			}
		default:
			t.Fatalf("missing receipt for %s", code)
		}
	}
}
