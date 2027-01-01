package model

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestSummaryInvalidCountsMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	coll := db.Collection("summary_counts")
	for _, tc := range []struct {
		name, conclusion string
		assets, findings int
		want             string
	}{
		{"omitted zero", VulnerabilityConclusionNoFindings, 0, 0, ""},
		{"valid finding", VulnerabilityConclusionFindings, 1, 1, ""},
		{"invalid assets", VulnerabilityConclusionNoFindings, -1, 0, "coverage_incomplete"},
		{"invalid findings", VulnerabilityConclusionNoFindings, 0, -1, "finding_count_mismatch"},
		{"missing findings", VulnerabilityConclusionFindings, 0, 0, "finding_count_mismatch"},
		{"contradictory findings", VulnerabilityConclusionNoFindings, 1, 1, "finding_count_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &TaskScanSummary{Complete: true, Outcome: TaskStatusSuccess, Assets: tc.assets, Vulnerabilities: tc.findings,
				VulnerabilityConclusion: tc.conclusion, Phases: map[string]TaskPhaseSummary{"p": phase("sub", "poc", TaskPhaseComplete, 1)}}
			_, err := coll.InsertOne(ctx, bson.M{"name": tc.name, "summary": s})
			require.NoError(t, err)
			n, err := coll.CountDocuments(ctx, bson.M{"name": tc.name, "$expr": CompleteRiskAssessmentExpr("$summary")})
			require.NoError(t, err)
			require.Equal(t, tc.want == "", n == 1)
			task := MainTask{Status: TaskStatusSuccess, ScanSummary: s}
			status, codes := task.ConfirmedOutcome(TaskStatusSuccess)
			if tc.want == "" {
				require.Equal(t, TaskStatusSuccess, status)
				require.Empty(t, codes)
			} else {
				require.Equal(t, TaskStatusPartial, status)
				require.Contains(t, codes, tc.want)
			}
		})
	}
}

func TestSummaryConfirmedOutcome(t *testing.T) {
	for _, tc := range []struct{ stored, reported, want string }{
		{TaskStatusFailure, TaskStatusSuccess, TaskStatusFailure},
		{TaskStatusSuccess, TaskStatusSuccess, TaskStatusPartial},
		{TaskStatusSuccess, TaskStatusFailure, TaskStatusFailure},
	} {
		task := MainTask{Status: tc.stored}
		status, codes := task.ConfirmedOutcome(tc.reported)
		require.Equal(t, tc.want, status)
		require.Equal(t, []string{"summary_missing"}, codes)
	}
	task := MainTask{Status: TaskStatusSuccess, ScanSummary: &TaskScanSummary{
		Outcome: TaskStatusFailure, WarningCodes: []string{"tool_unavailable"},
		Phases: map[string]TaskPhaseSummary{"one": {
			Status: TaskPhaseFailed, ReasonCodes: []string{"tool_unavailable"}, Coverage: TaskPhaseCoverage{Failed: 1},
		}},
	}}
	status, codes := task.ConfirmedOutcome(TaskStatusSuccess)
	require.Equal(t, TaskStatusFailure, status)
	require.Equal(t, []string{"execution_error", "tool_unavailable"}, codes)
	require.Equal(t, []string{"tool_unavailable"}, task.ScanSummary.WarningCodes)
}

func phase(subtask, name, status string, succeeded int) TaskPhaseSummary {
	return TaskPhaseSummary{
		SubTaskId:     subtask,
		Phase:         name,
		Status:        status,
		Coverage:      TaskPhaseCoverage{Input: 1, Attempted: 1, Succeeded: succeeded},
		UsableResults: succeeded > 0,
		Weight:        1,
	}
}

// Validates: Requirements 2.10, 3.14, 3.15.
func TestAggregateTaskScanSummaryStatusCombinations(t *testing.T) {
	tests := []struct {
		name     string
		current  string
		expected int
		phases   map[string]TaskPhaseSummary
		want     string
		complete bool
	}{
		{"all complete", TaskStatusStarted, 2, map[string]TaskPhaseSummary{"a": phase("s", "portscan", TaskPhaseComplete, 1), "b": phase("s", "poc", TaskPhaseComplete, 1)}, TaskStatusSuccess, true},
		{"not applicable allowed", TaskStatusStarted, 1, map[string]TaskPhaseSummary{"a": phase("s", "poc", TaskPhaseSkippedNotApplicable, 0)}, TaskStatusSuccess, true},
		{"partial with usable result", TaskStatusStarted, 1, map[string]TaskPhaseSummary{"a": phase("s", "portscan", TaskPhasePartial, 1)}, TaskStatusPartial, false},
		{"uncovered", TaskStatusStarted, 1, map[string]TaskPhaseSummary{"a": phase("s", "poc", TaskPhaseUncovered, 0)}, TaskStatusPartial, false},
		{"failed without result", TaskStatusStarted, 1, map[string]TaskPhaseSummary{"a": phase("s", "portscan", TaskPhaseFailed, 0)}, TaskStatusFailure, false},
		{"failed with retained result", TaskStatusStarted, 1, map[string]TaskPhaseSummary{"a": phase("s", "portscan", TaskPhaseFailed, 1)}, TaskStatusPartial, false},
		{"missing summary", TaskStatusStarted, 2, map[string]TaskPhaseSummary{"a": phase("s", "portscan", TaskPhaseComplete, 1)}, TaskStatusPartial, false},
		{"stopped wins", TaskStatusStopped, 1, map[string]TaskPhaseSummary{"a": phase("s", "portscan", TaskPhaseComplete, 1)}, TaskStatusStopped, false},
		{"paused wins", TaskStatusPaused, 1, map[string]TaskPhaseSummary{"a": phase("s", "portscan", TaskPhaseComplete, 1)}, TaskStatusPaused, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AggregateTaskScanSummary(tt.current, tt.expected, tt.phases)
			if got.Outcome != tt.want || got.Complete != tt.complete {
				t.Fatalf("outcome=%s complete=%t, want %s/%t", got.Outcome, got.Complete, tt.want, tt.complete)
			}
		})
	}
}

// Validates: Requirements 2.9, 2.10.
func TestAggregateTaskScanSummaryPocUncoveredNeverSucceeds(t *testing.T) {
	p := phase("sub-1", "poc", TaskPhaseUncovered, 0)
	p.VulnerabilityConclusion = VulnerabilityConclusionNotEvaluated
	got := AggregateTaskScanSummary(TaskStatusStarted, 1, map[string]TaskPhaseSummary{"poc": p})
	if got.Outcome != TaskStatusPartial {
		t.Fatalf("outcome=%s, want PARTIAL", got.Outcome)
	}
	if got.VulnerabilityConclusion != VulnerabilityConclusionNotEvaluated {
		t.Fatalf("conclusion=%s, want NOT_EVALUATED", got.VulnerabilityConclusion)
	}
}

func TestSummaryRejectsContradictoryReceipts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		edit    func(p, end *TaskPhaseSummary)
		warning string
	}{
		{"failed final", func(_, end *TaskPhaseSummary) {
			end.Status, end.ReasonCodes = TaskPhaseFailed, []string{"execution_error"}
		}, "execution_error"},
		{"partial child", func(_, end *TaskPhaseSummary) {
			end.Phase, end.Status = "subtask_complete", TaskPhasePartial
		}, "coverage_incomplete"},
		{"old missing", func(_, end *TaskPhaseSummary) {
			end.Status, end.ReasonCodes = "UNKNOWN", []string{"legacy_summary_missing"}
		}, "legacy_summary_missing"},
		{"partial timeout", func(p, _ *TaskPhaseSummary) {
			p.Status = TaskPhasePartial
			p.Coverage = TaskPhaseCoverage{Input: 2, Attempted: 2, Succeeded: 1, TimedOut: 1}
		}, "timeout"},
		{"complete timeout", func(p, _ *TaskPhaseSummary) { p.Coverage.TimedOut = 1 }, "timeout"},
		{"failed", func(p, _ *TaskPhaseSummary) { p.Coverage.Failed = 1 }, "execution_error"},
		{"unconfirmed", func(p, _ *TaskPhaseSummary) { p.Coverage.Unconfirmed = 1 }, "unconfirmed"},
		{"uncovered", func(p, _ *TaskPhaseSummary) { p.Coverage.Uncovered = 1 }, "coverage_incomplete"},
		{"skipped", func(p, _ *TaskPhaseSummary) { p.Coverage.Skipped = 1 }, "coverage_incomplete"},
		{"missing success", func(p, _ *TaskPhaseSummary) { p.Coverage.Input = 2 }, "coverage_incomplete"},
		{"missing attempt", func(p, _ *TaskPhaseSummary) { p.Coverage.Attempted = 2 }, "coverage_incomplete"},
		{"invalid count", func(p, _ *TaskPhaseSummary) { p.Coverage.Failed = -1 }, "coverage_incomplete"},
		{"partial conclusion", func(p, _ *TaskPhaseSummary) {
			p.VulnerabilityConclusion = VulnerabilityConclusionPartiallyEvaluated
		}, "coverage_incomplete"},
		{"count mismatch", func(p, _ *TaskPhaseSummary) { p.Vulnerabilities = 1 }, "finding_count_mismatch"},
		{"contradictory finding", func(p, _ *TaskPhaseSummary) { p.VulnerabilityConclusion = VulnerabilityConclusionFindings }, "finding_count_mismatch"},
		{"explicitly unevaluated", func(p, _ *TaskPhaseSummary) { p.VulnerabilityConclusion = VulnerabilityConclusionNotEvaluated }, "coverage_incomplete"},
		{"parse warning", func(p, _ *TaskPhaseSummary) { p.ReasonCodes = []string{"parse_error"} }, "parse_error"},
		{"missing tool", func(_, end *TaskPhaseSummary) { end.ReasonCodes = []string{"tool_unavailable"} }, "tool_unavailable"},
		{"third party", func(p, _ *TaskPhaseSummary) { p.Phase, p.ReasonCodes = "provider", []string{"provider_error"} }, "provider_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := phase("s", "poc", TaskPhaseComplete, 1)
			end := TaskPhaseSummary{Phase: "complete", Status: TaskPhaseComplete}
			tc.edit(&p, &end)
			got := AggregateTaskScanSummary(TaskStatusStarted, 2, map[string]TaskPhaseSummary{"p": p, "end": end})
			if got.Complete || (got.Outcome != TaskStatusPartial && got.Outcome != TaskStatusFailure) ||
				got.VulnerabilityConclusion == VulnerabilityConclusionNoFindings || !containsString(got.WarningCodes, tc.warning) {
				t.Fatalf("expected incomplete with %s, got %+v", tc.warning, got)
			}
			if got.PhaseCount != 2 || got.Phases["p"].Coverage != p.Coverage || got.Phases["end"].Status != end.Status {
				t.Fatalf("lost receipt: %+v", got)
			}
			if p.Vulnerabilities > 0 && (got.Vulnerabilities != 1 || got.VulnerabilityConclusion != VulnerabilityConclusionFindings) {
				t.Fatalf("lost finding: %+v", got)
			}
			if tc.name == "partial timeout" && got.VulnerabilityConclusion != VulnerabilityConclusionPartiallyEvaluated {
				t.Fatalf("lost partial evidence: %+v", got)
			}
		})
	}
}

func TestSummaryRejectsEarlyFinalizationMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	m := NewMainTaskModel(db)
	for _, tc := range []struct {
		name     string
		done     int
		evidence int
	}{
		{"early failure", 1, 1},
		{"missing receipt", 2, 1},
		{"missing count", 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := primitive.NewObjectID()
			phases := map[string]TaskPhaseSummary{
				"first": {SubTaskId: "first", Phase: "complete", Status: TaskPhaseFailed},
			}
			if tc.evidence == 2 {
				phases["second"] = TaskPhaseSummary{SubTaskId: "second", Phase: "complete", Status: TaskPhaseComplete}
			}
			_, err := m.coll.InsertOne(ctx, &MainTask{
				Id: id, TaskId: id.Hex(), Status: TaskStatusStarted, DispatchGeneration: "g",
				SubTaskCount: 2, SubTaskDone: tc.done,
				CompletionReconciliation: &TaskCompletionReconciliation{DispatchGeneration: "g"},
				ScanSummary:              &TaskScanSummary{PhaseCount: tc.evidence, Phases: phases},
			})
			require.NoError(t, err)
			_, changed, err := m.FinalizeFromScanSummaryForDispatch(ctx, id.Hex(), "g")
			require.ErrorIs(t, err, ErrTaskFinalizationPending)
			require.False(t, changed)
			record, err := m.FindById(ctx, id.Hex())
			require.NoError(t, err)
			require.Equal(t, TaskStatusStarted, record.Status)
			require.Nil(t, record.EndTime)
			require.Equal(t, tc.done, record.SubTaskDone)
		})
	}
}

func TestSummaryFinalizationMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	m := NewMainTaskModel(db)
	for _, tc := range []struct {
		name, status, issue, conclusion string
	}{
		{"timeout", TaskStatusPartial, "timeout", VulnerabilityConclusionPartiallyEvaluated},
		{"failure", TaskStatusFailure, "execution_error", VulnerabilityConclusionNotEvaluated},
		{"no assessment", TaskStatusPartial, "coverage_incomplete", VulnerabilityConclusionNotEvaluated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := primitive.NewObjectID()
			start := time.Now().Add(-time.Second)
			p := phase("child", "poc", TaskPhaseComplete, 1)
			end := TaskPhaseSummary{Phase: "complete", Status: TaskPhaseComplete}
			switch tc.name {
			case "timeout":
				p.Coverage.TimedOut = 1
			case "failure":
				end.Status = TaskPhaseFailed
			case "no assessment":
				p.VulnerabilityConclusion = VulnerabilityConclusionNotEvaluated
			}
			_, err := m.coll.InsertOne(ctx, &MainTask{Id: id, TaskId: id.Hex(), Status: TaskStatusStarted, StartTime: &start,
				DispatchGeneration: "g", SubTaskDone: 2, SubTaskCount: 2,
				CompletionReconciliation: &TaskCompletionReconciliation{DispatchGeneration: "g"},
				ScanSummary:              &TaskScanSummary{PhaseCount: 2, Phases: map[string]TaskPhaseSummary{"p": p, "end": end}}})
			require.NoError(t, err)
			for i := range 2 {
				summary, updated, err := m.FinalizeFromScanSummaryForDispatch(ctx, id.Hex(), "g")
				require.NoError(t, err)
				require.Equal(t, i == 0, updated)
				require.NotNil(t, summary)
				require.Equal(t, tc.status, summary.Outcome)
				require.False(t, summary.Complete)
				require.Contains(t, summary.WarningCodes, tc.issue)
				require.Equal(t, tc.conclusion, summary.VulnerabilityConclusion)
			}
			task, err := m.FindById(ctx, id.Hex())
			require.NoError(t, err)
			require.Equal(t, tc.status, task.Status)
			require.Contains(t, task.Result, "Coverage:"+strings.ToLower(tc.status))
			evidence, err := ReadTaskReportEvidence(ctx, db, task)
			require.NoError(t, err)
			if tc.status == TaskStatusFailure {
				require.Nil(t, evidence)
			} else {
				require.NotNil(t, evidence)
				require.Equal(t, tc.conclusion, evidence.Conclusion)
			}
		})
	}
}

func TestSummaryKeepsApplicableSuccessfulEvidence(t *testing.T) {
	p := TaskPhaseSummary{Phase: "pocscan", Status: TaskPhaseComplete, Coverage: TaskPhaseCoverage{Succeeded: 1}, ReasonCodes: []string{"no_match"}}
	na := TaskPhaseSummary{Phase: "poc", Status: TaskPhaseSkippedNotApplicable, ReasonCodes: []string{"not_applicable"}}
	end := TaskPhaseSummary{Phase: "complete", Status: TaskPhaseComplete}
	for n := range 2 {
		p.Vulnerabilities, end.Vulnerabilities = n, n
		got := AggregateTaskScanSummary(TaskStatusStarted, 3, map[string]TaskPhaseSummary{"p": p, "na": na, "end": end})
		if !got.Complete || got.Outcome != TaskStatusSuccess || got.Vulnerabilities != n ||
			got.VulnerabilityConclusion != []string{VulnerabilityConclusionNoFindings, VulnerabilityConclusionFindings}[n] {
			t.Fatalf("unexpected summary: %+v", got)
		}
	}
}

// Validates: Requirements 3.15.
func TestTaskScanSummaryOptionalCompatibilityAndResultPrefix(t *testing.T) {
	legacy := []byte(`{"taskId":"legacy","status":"SUCCESS","result":"Assets:2 Vuls:0 Duration:3s"}`)
	var task MainTask
	if err := json.Unmarshal(legacy, &task); err != nil {
		t.Fatal(err)
	}
	if task.ScanSummary != nil {
		t.Fatalf("legacy summary=%#v, want nil", task.ScanSummary)
	}
	if _, err := bson.Marshal(task); err != nil {
		t.Fatalf("BSON marshal legacy task: %v", err)
	}

	summary := AggregateTaskScanSummary(TaskStatusStarted, 1, map[string]TaskPhaseSummary{
		"p": phase("s", "poc", TaskPhaseUncovered, 0),
	})
	result := AppendCoverageHint("Assets:2 Vuls:0 Duration:3s", summary)
	if !strings.HasPrefix(result, "Assets:2 Vuls:0 Duration:3s") {
		t.Fatalf("legacy prefix changed: %q", result)
	}
	if !strings.Contains(result, "Coverage:partial:poc") {
		t.Fatalf("coverage hint missing: %q", result)
	}
}

func TestTaskPhaseReportKeyIsStableAndMongoSafe(t *testing.T) {
	a := TaskPhaseReportKey("main.sub-$1", "poc.scan")
	b := TaskPhaseReportKey("main.sub-$1", "poc.scan")
	if a != b || strings.ContainsAny(a, ".$") {
		t.Fatalf("unsafe or unstable report key: %q / %q", a, b)
	}
}

func TestAggregateTaskScanSummaryWeightedCompletionCannotHideMissingPhase(t *testing.T) {
	completion := phase("sub-1", "complete", TaskPhaseComplete, 1)
	completion.Weight = 2
	got := AggregateTaskScanSummary(TaskStatusStarted, 2, map[string]TaskPhaseSummary{
		"complete": completion,
	})
	if got.Outcome != TaskStatusPartial || got.Complete {
		t.Fatalf("weighted completion outcome=%s complete=%t, want PARTIAL/false", got.Outcome, got.Complete)
	}
	if !containsString(got.WarningCodes, "weighted_completion_compensation") || !containsString(got.WarningCodes, "summary_missing") {
		t.Fatalf("weighted completion warnings=%v", got.WarningCodes)
	}
}

func TestIsTerminalTaskStatusIncludesLegacyCompleted(t *testing.T) {
	for _, status := range []string{TaskStatusSuccess, TaskStatusPartial, TaskStatusFailure, TaskStatusStopped, TaskStatusRevoked, TaskStatusPaused, TaskStatusLegacyCompleted} {
		if !IsTerminalTaskStatus(status) {
			t.Fatalf("status %q was not treated as terminal", status)
		}
	}
	if IsTerminalTaskStatus(TaskStatusStarted) {
		t.Fatal("STARTED must remain reportable")
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
