package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestLegacyReportTaskIsolationMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	// 旧记录没有业务 ID。两份报告的空业务 ID 不能成为共享的查询键。
	legacy := &MainTask{Id: primitive.NewObjectID()}
	other := &MainTask{Id: primitive.NewObjectID()}
	id := legacy.Id.Hex()
	for collection, field := range map[string]string{"asset": "taskId", "vul": "task_id"} {
		rows := []any{
			bson.M{field: id, "authority": "self.invalid"},
			bson.M{field: id + "-12", "authority": "child.invalid"},
			bson.M{field: other.Id.Hex(), "authority": "other.invalid"},
			bson.M{field: other.Id.Hex() + "-12", "authority": "other-child.invalid"},
			bson.M{field: "", "authority": "unassigned.invalid"},
			bson.M{field: "-12", "authority": "empty-parent.invalid"},
			bson.M{field: nil, "authority": "null.invalid"},
			bson.M{"authority": "missing.invalid"},
			bson.M{field: id + "-12-extra", "authority": "wrong-suffix.invalid"},
			bson.M{field: "other-" + id + "-12", "authority": "wrong-prefix.invalid"},
		}
		_, err := db.Collection(collection).InsertMany(ctx, rows)
		require.NoError(t, err)
	}

	assets, err := NewAssetModel(db).FindForReport(ctx, ReportTaskFilter("taskId", legacy))
	require.NoError(t, err)
	vuls, err := NewVulModel(db).Find(ctx, ReportTaskFilter("task_id", legacy), 0, 0)
	require.NoError(t, err)
	want := []string{"self.invalid", "child.invalid"}
	require.Len(t, assets, len(want))
	require.ElementsMatch(t, want, []string{assets[0].Authority, assets[1].Authority})
	require.Len(t, vuls, len(want))
	require.ElementsMatch(t, want, []string{vuls[0].Authority, vuls[1].Authority})
}

func TestReportEvidenceConclusion(t *testing.T) {
	end := time.Date(2026, 12, 24, 8, 30, 0, 0, time.UTC)
	start := end.Add(-time.Minute)
	summary := &TaskScanSummary{Outcome: TaskStatusSuccess, Complete: true, VulnerabilityConclusion: VulnerabilityConclusionNoFindings}
	task := &MainTask{Id: primitive.NewObjectID(), Status: TaskStatusSuccess, StartTime: &start, EndTime: &end, ScanSummary: summary}
	evidence := &TaskReportEvidence{EndedAt: end}
	summary.Phases = map[string]TaskPhaseSummary{"p": {Phase: "poc", Status: TaskPhaseSkippedNotApplicable}}
	evidence.reconcile(task)
	require.True(t, evidence.Reconciled)
	require.Equal(t, VulnerabilityConclusionNotEvaluated, evidence.Conclusion)

	summary.Phases["p"] = TaskPhaseSummary{Phase: "poc", Status: TaskPhaseComplete, Coverage: TaskPhaseCoverage{Succeeded: 1}}
	evidence.reconcile(task)
	require.Equal(t, VulnerabilityConclusionNoFindings, evidence.Conclusion)

	task.Status, summary.Outcome, summary.Complete = TaskStatusPartial, TaskStatusPartial, false
	evidence.reconcile(task)
	require.True(t, evidence.Reconciled)
	require.Equal(t, VulnerabilityConclusionPartiallyEvaluated, evidence.Conclusion)
	summary.Vulnerabilities = 1
	evidence.reconcile(task)
	require.False(t, evidence.Reconciled)
	require.Equal(t, VulnerabilityConclusionNotEvaluated, evidence.Conclusion)
	evidence.Vuls = []Vul{{}}
	summary.VulnerabilityConclusion = VulnerabilityConclusionFindings
	evidence.reconcile(task)
	require.True(t, evidence.Reconciled)
	require.Equal(t, VulnerabilityConclusionFindings, evidence.Conclusion)

	late := end.Add(time.Second)
	task.DispatchCreateTime = &late
	evidence.reconcile(task)
	require.False(t, evidence.Reconciled)
	require.Equal(t, VulnerabilityConclusionNotEvaluated, evidence.Conclusion)
}

func TestReportEvidenceRejectsContradictorySuccess(t *testing.T) {
	end := time.Now()
	start := end.Add(-time.Minute)
	for _, status := range []string{TaskPhasePartial, TaskPhaseComplete} {
		p := phase("sub", "poc", status, 1)
		p.Coverage.TimedOut = 1
		s := &TaskScanSummary{Outcome: TaskStatusSuccess, Complete: true,
			VulnerabilityConclusion: VulnerabilityConclusionNoFindings, Phases: map[string]TaskPhaseSummary{"p": p}}
		e := &TaskReportEvidence{}
		e.reconcile(&MainTask{Status: TaskStatusSuccess, StartTime: &start, EndTime: &end, ScanSummary: s})
		require.False(t, e.Reconciled)
		require.Equal(t, VulnerabilityConclusionNotEvaluated, e.Conclusion)
		require.True(t, HasRiskAssessmentEvidence(s)) // 仍有部分评估依据
	}
}

func TestReportEvidenceResumeWindow(t *testing.T) {
	end := time.Now().UTC().Truncate(time.Millisecond)
	dispatch := end.Add(-time.Minute)
	first := dispatch.Add(-time.Minute)
	task := &MainTask{DispatchCreateTime: &dispatch, DispatchIntent: DispatchIntentResume, EndTime: &end}
	// Legacy resumes cannot infer a wider window from task creation.
	require.Equal(t, &dispatch, evidenceStart(task))
	task.ReportStartTime = &first
	require.Equal(t, &first, evidenceStart(task))
	task.DispatchIntent = DispatchIntentInitial
	require.Equal(t, &dispatch, evidenceStart(task))
	task.DispatchIntent = DispatchIntentResume
	task.ReportStartTime = &end
	require.Nil(t, evidenceStart(task))
	task.ReportStartTime = &time.Time{}
	require.Nil(t, evidenceStart(task))
}

func TestReportEvidenceKeyUsesExecutionIdentity(t *testing.T) {
	end := time.Now()
	task := &MainTask{Id: primitive.NewObjectID(), Status: TaskStatusSuccess, DispatchGeneration: "a", EndTime: &end}
	key := evidenceKey(task)
	require.NotEmpty(t, key)
	task.UpdateTime = time.Now()
	require.Equal(t, key, evidenceKey(task))
	task.DispatchGeneration = "b"
	require.NotEqual(t, key, evidenceKey(task))
	for _, status := range []string{TaskStatusLegacyCompleted, TaskStatusPending, TaskStatusStopped, TaskStatusFailure} {
		task.Status = status
		require.Empty(t, evidenceKey(task))
	}
}

// The summary carries counts, not a separate list of original record IDs.
// A matching count therefore cannot establish which rows were present.
func TestReportEvidenceCountsDoNotIdentifyRows(t *testing.T) {
	end := time.Date(2026, 12, 24, 8, 30, 0, 0, time.UTC)
	start := end.Add(-time.Minute)
	observed := start.Add(time.Second)
	task := &MainTask{Id: primitive.NewObjectID(), Status: TaskStatusSuccess, StartTime: &start, EndTime: &end,
		ScanSummary: &TaskScanSummary{Outcome: TaskStatusSuccess, Complete: true, Assets: 1, Vulnerabilities: 1,
			VulnerabilityConclusion: VulnerabilityConclusionFindings}}
	snapshot := func() TaskReportEvidence {
		return TaskReportEvidence{
			Key: evidenceKey(task), Status: task.Status, EndedAt: end,
			Assets: []Asset{{Id: primitive.NewObjectID(), CreateTime: observed}},
			Vuls:   []Vul{{Id: primitive.NewObjectID(), CreateTime: observed}},
			Dirs:   []DirScanResult{{Id: primitive.NewObjectID(), CreateTime: observed}},
		}
	}
	first, replaced := snapshot(), snapshot()
	require.Equal(t, first.Key, replaced.Key)
	require.NotEqual(t, first.Assets[0].Id, replaced.Assets[0].Id)
	require.NotEqual(t, first.Vuls[0].Id, replaced.Vuls[0].Id)
	require.NotEqual(t, first.Dirs[0].Id, replaced.Dirs[0].Id)
	first.reconcile(task)
	replaced.reconcile(task)
	require.True(t, first.Reconciled)
	require.True(t, replaced.Reconciled)
	replaced.Assets = nil
	replaced.reconcile(task)
	require.False(t, replaced.Reconciled)
}
