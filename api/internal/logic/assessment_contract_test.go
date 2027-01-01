package logic

import (
	"context"
	"net"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestEvidenceAndReminderRules(t *testing.T) {
	summary := model.AggregateTaskScanSummary(model.TaskStatusStarted, 1, map[string]model.TaskPhaseSummary{
		"p": {Phase: "poc", Status: model.TaskPhaseSkippedNotApplicable},
	})
	require.True(t, summary.Complete)
	require.Equal(t, model.TaskStatusSuccess, summary.Outcome)
	require.Equal(t, model.VulnerabilityConclusionNotEvaluated, summary.VulnerabilityConclusion)
	summary.VulnerabilityConclusion = model.VulnerabilityConclusionNoFindings
	require.False(t, model.HasRiskAssessmentEvidence(&summary))
	summary.Phases["ok"] = model.TaskPhaseSummary{Phase: "poc", Status: model.TaskPhaseComplete, Coverage: model.TaskPhaseCoverage{Succeeded: 1}}
	require.True(t, model.HasRiskAssessmentEvidence(&summary))
	for _, endpoint := range []string{"archive", "restore"} {
		require.EqualValues(t, "task:delete", middleware.RouteToScope("/api/v1/task/"+endpoint))
	}
	require.EqualValues(t, "asset:read", middleware.RouteToScope("/api/v1/asset/target/registrationAdvice"))
	when := time.Date(2026, 1, 31, 15, 59, 59, 0, time.UTC)
	decision := model.RiskDisposition{Owner: "owner", Remark: "documented", ReviewDate: "2026-02-01"}
	require.Error(t, decision.Validate(model.VulStatusAccepted, when))
	decision.ApprovalRef = "approved-1"
	require.NoError(t, decision.Validate(model.VulStatusAccepted, when))
	risk := model.Vul{Status: model.VulStatusAccepted, Disposition: &decision}
	require.Equal(t, model.VulStatusAccepted, model.EffectiveVulStatus(&risk, when))
	require.Equal(t, model.VulStatusOpen, model.EffectiveVulStatus(&risk, when.Add(time.Second)))
	require.Error(t, decision.Validate(model.VulStatusDeferred, when.Add(time.Second)))
}

// Explicit opt-in. A random disposable local DB only, with no application data.
func TestAssessmentAndRetentionMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, middleware.UserIdKey, "reviewer")
	client, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://"+net.JoinHostPort("127.0.0.1", port)).SetDirect(true))
	require.NoError(t, err)
	defer client.Disconnect(ctx)
	db := client.Database("cscan_test_" + primitive.NewObjectID().Hex())
	defer db.Drop(ctx)
	s := &svc.ServiceContext{MongoDB: db}
	dashboard := NewDashboardSummaryLogic(ctx, s)
	id := primitive.NewObjectID()
	task := bson.M{"_id": id, "status": "SUCCESS", "archived": true, "scan_summary": bson.M{"complete": true,
		"vulnerability_conclusion": "NO_FINDINGS", "phases": bson.M{"p": bson.M{"phase": "poc", "status": "SKIPPED_NOT_APPLICABLE"}}}}
	_, err = db.Collection("maintask").InsertOne(ctx, task)
	require.NoError(t, err)
	end := time.Now().UTC().Truncate(time.Millisecond)
	_, err = db.Collection("asset").InsertMany(ctx, []any{
		bson.M{"taskId": id.Hex(), "authority": "first.invalid", "source": "observed", "create_time": end},
		bson.M{"taskId": id.Hex(), "authority": "second.invalid", "source": "import"},
		bson.M{"taskId": "", "authority": "third.invalid", "source": "import", "business_task_id": id.Hex()},
	})
	require.NoError(t, err)
	check := func(n int) {
		t.Helper()
		count, e := dashboard.evaluatedAssets()
		require.NoError(t, e)
		require.Equal(t, n, count)
		var d types.DashboardSummaryResp
		dashboard.fillTaskSummary(&d, time.Now())
		require.Empty(t, d.Unavailable)
		require.Equal(t, n > 0, d.Evaluated)
		require.Equal(t, 0, d.TaskTotal)
	}
	check(0)
	_, err = db.Collection("maintask").UpdateByID(ctx, id, bson.M{"$set": bson.M{
		"scan_summary.phases.p.status": "COMPLETE", "scan_summary.phases.p.coverage.succeeded": 1,
		"scan_summary.outcome": "SUCCESS", "scan_summary.assets": 1, "dispatch_generation": "a",
		"dispatch_create_time": end.Add(-time.Minute), "end_time": end}})
	require.NoError(t, err)
	require.NoError(t, model.CaptureTaskReportEvidence(ctx, db, id.Hex(), "a"))
	check(1)
	// 老任务可能已经留证。数量未变时新增的失败信号也必须阻止评分和再次发布。
	collTasks := db.Collection("maintask")
	var originalTask model.MainTask
	require.NoError(t, collTasks.FindOne(ctx, bson.M{"_id": id}).Decode(&originalTask))
	for _, tc := range []struct {
		name, field string
		value       any
	}{
		{"partial", "phases.p.status", "PARTIAL"},
		{"timeout", "phases.p.coverage.timed_out", 1},
		{"unconfirmed", "phases.p.coverage.unconfirmed", 1},
		{"missing", "phases.p.coverage.input", 2},
		{"contradiction", "phases.p.vulnerabilities", 1},
		{"finding without count", "phases.p.vulnerability_conclusion", "FINDINGS"},
		{"negative assets", "phases.p.assets", -1},
		{"unevaluated", "phases.p.vulnerability_conclusion", "NOT_EVALUATED"},
		{"failed sibling", "phases.finish", bson.M{"phase": "complete", "status": "FAILED"}},
		{"parse", "phases.p.reason_codes", bson.A{"parse_error"}},
		{"warning", "warning_codes", bson.A{"result_persistence_degraded"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := collTasks.UpdateByID(ctx, id, bson.M{"$set": bson.M{"scan_summary." + tc.field: tc.value}})
			require.NoError(t, err)
			defer func() {
				_, err := collTasks.UpdateByID(ctx, id, bson.M{"$set": bson.M{"scan_summary": originalTask.ScanSummary}})
				require.NoError(t, err)
			}()
			t.Run("asset coverage", func(t *testing.T) {
				count, err := dashboard.evaluatedAssets()
				require.NoError(t, err)
				require.Zero(t, count)
			})
			t.Run("score", func(t *testing.T) {
				var d types.DashboardSummaryResp
				dashboard.fillTaskSummary(&d, time.Now())
				require.Empty(t, d.Unavailable)
				require.False(t, d.Evaluated)
			})
			t.Run("preview", func(t *testing.T) {
				data, err := NewReportDetailLogic(ctx, s).preview(&types.ReportDetailReq{TaskId: id.Hex()})
				require.NoError(t, err)
				require.Empty(t, data.VersionId)
				require.Equal(t, "incomplete", data.EvidenceState)
				require.Equal(t, model.VulnerabilityConclusionNotEvaluated, data.VulnerabilityConclusion)
			})
		})
	}
	check(1)
	t.Run("non-numeric success", func(t *testing.T) {
		_, err := collTasks.UpdateByID(ctx, id, bson.M{"$set": bson.M{"scan_summary.phases.p.coverage.succeeded": "1"}})
		require.NoError(t, err)
		defer func() {
			_, err := collTasks.UpdateByID(ctx, id, bson.M{"$set": bson.M{"scan_summary": originalTask.ScanSummary}})
			require.NoError(t, err)
		}()
		count, err := dashboard.evaluatedAssets()
		require.NoError(t, err)
		require.Zero(t, count)
	})
	_, err = db.Collection("asset").UpdateMany(ctx, bson.M{"authority": bson.M{"$in": bson.A{"first.invalid", "third.invalid"}}}, bson.M{"$set": bson.M{"taskId": id.Hex(), "update_time": end.Add(time.Second)}})
	require.NoError(t, err)
	check(1) // Associating a second record after capture cannot prove assessment.
	_, err = db.Collection("maintask").UpdateByID(ctx, id, bson.M{"$set": bson.M{"scan_summary.assets": 2, "dispatch_generation": "b", "end_time": end.Add(time.Second)}})
	require.NoError(t, err)
	unverified, err := dashboard.evaluatedAssets()
	require.NoError(t, err)
	require.Zero(t, unverified)
	require.NoError(t, model.CaptureTaskReportEvidence(ctx, db, id.Hex(), "b"))
	check(2)
	// The same generation and end time do not excuse a changed summary.
	_, err = db.Collection("maintask").UpdateByID(ctx, id, bson.M{"$set": bson.M{"scan_summary.assets": 3}})
	require.NoError(t, err)
	unverified, err = dashboard.evaluatedAssets()
	require.NoError(t, err)
	require.Zero(t, unverified)

	now := time.Now()
	risk := primitive.NewObjectID()
	coll := db.Collection("vul")
	_, err = coll.InsertOne(ctx, bson.M{"_id": risk, "authority": "do-not-retain.invalid", "severity": "critical"})
	require.NoError(t, err)
	service := NewVulUpdateStatusLogic(ctx, s)
	req := &types.VulUpdateStatusReq{Ids: []string{risk.Hex()}, Owner: "team", ApprovalRef: "approval", ReviewDate: now.Add(48 * time.Hour).Format(time.DateOnly), Remark: "sensitive rationale"}
	update := func(status string) {
		t.Helper()
		req.Status = status
		r, e := service.VulUpdateStatus(req)
		require.NoError(t, e)
		require.Zero(t, r.Code)
		require.Equal(t, 1, r.Updated)
	}
	for _, status := range []string{"ignored", "false_positive", "accepted", "deferred"} {
		update(status)
		stats, e := s.GetVulModel().AggregateStats(ctx, now)
		require.NoError(t, e)
		require.Zero(t, stats.Open)
		require.Equal(t, int64(1), stats.Accepted+stats.Deferred+stats.Ignored+stats.FalsePositive)
		page, e := NewVulListLogic(ctx, s).VulList(&types.VulListReq{Status: status, Sort: "severity"})
		require.NoError(t, e)
		require.Len(t, page.List, 1)
		require.Equal(t, status, page.List[0].Status)
	}
	_, err = coll.UpdateByID(ctx, risk, bson.M{"$set": bson.M{"disposition.review_date": "2020-01-01"}})
	require.NoError(t, err)
	page, err := NewVulListLogic(ctx, s).VulList(&types.VulListReq{Status: "open", CriticalOrHigh: true})
	require.NoError(t, err)
	require.Len(t, page.List, 1)
	require.Equal(t, "open", page.List[0].Status)
	update("fixed")
	update("open")
	update("fixed")
	checkEvents := func() {
		t.Helper()
		n, e := s.GetVulModel().CountFixEvents(ctx, now.Add(-time.Hour), now.Add(time.Hour))
		require.NoError(t, e)
		require.EqualValues(t, 2, n)
		changes, e := s.GetVulModel().AggregateChangesStats(ctx, now.Add(-time.Hour))
		require.NoError(t, e)
		require.EqualValues(t, 2, changes.FixedInWindow)
		require.Zero(t, changes.Open)
	}
	checkEvents()
	// 保存清理前的个人版本，随后分别核对当前存量、期间次数和原版本。
	reader := NewReportPeriodicGenerateLogic(ctx, s)
	periodReq := &types.ReportPeriodicGenerateReq{Period: "weekly", End: time.Now().In(reportLocation).Format(time.DateOnly)}
	original, err := reader.preview(periodReq)
	require.NoError(t, err)
	require.NotEmpty(t, original.VersionId)
	require.EqualValues(t, 2, original.Fixed)
	fixed, err := s.GetVulModel().CountByStatus(ctx, "fixed")
	require.NoError(t, err)
	require.EqualValues(t, 1, fixed)
	// A copy left behind before a failed deletion cannot double count.
	history := db.Collection("risk_resolution_history")
	_, err = history.InsertOne(ctx, bson.M{"_id": risk, "count": 1, "resolution_events": bson.A{bson.M{"status": "fixed", "at": now}}})
	require.NoError(t, err)
	checkEvents()
	review := newInventoryReview("example")
	_, err = review.read(ctx, coll, bson.M{}, true)
	require.NoError(t, err)
	n, err := review.remove(ctx, coll, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	checkEvents()
	fixed, err = s.GetVulModel().CountByStatus(ctx, "fixed")
	require.NoError(t, err)
	require.Zero(t, fixed)
	after, err := reader.preview(periodReq)
	require.NoError(t, err)
	require.Empty(t, after.Unavailable)
	require.EqualValues(t, 2, after.Fixed)
	replay, err := reader.preview(&types.ReportPeriodicGenerateReq{VersionId: original.VersionId})
	require.NoError(t, err)
	require.Equal(t, "recorded", original.ContentCheck)
	wantReplay := *original
	wantReplay.ContentCheck = "matched"
	require.Equal(t, &wantReplay, replay)
	book, err := buildPeriodicXLSX(replay)
	require.NoError(t, err)
	checkReportCell(t, book, "概览", "B12", "2")
	checkReportCell(t, book, "概览", "B16", original.VersionId)
	var retained bson.M
	require.NoError(t, history.FindOne(ctx, bson.M{"_id": risk}).Decode(&retained))
	require.NotContains(t, retained, "authority")
	raw, err := bson.MarshalExtJSON(retained, false, false)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "sensitive rationale")
	require.Contains(t, string(raw), "reviewer")

	s.QueryCache = cache.NewLocalCache(time.Minute)
	defer s.QueryCache.Stop()
	deleteLogic := NewVulLogic(ctx, s)
	remaining := primitive.NewObjectID()
	_, err = coll.InsertOne(ctx, bson.M{"_id": remaining})
	require.NoError(t, err)
	for _, ids := range [][]string{nil, {remaining.Hex(), "invalid"}, {remaining.Hex(), remaining.Hex()}} {
		res, e := deleteLogic.VulBatchDelete(&types.VulBatchDeleteReq{Ids: ids})
		require.NoError(t, e)
		require.EqualValues(t, 400, res.Code)
	}
	s.QueryCache.Set("dashboard_summary", "old")
	s.QueryCache.Set("vul_stat", "old")
	partial, err := deleteLogic.VulBatchDelete(&types.VulBatchDeleteReq{Ids: []string{remaining.Hex(), risk.Hex()}})
	require.NoError(t, err)
	require.EqualValues(t, 207, partial.Code)
	require.EqualValues(t, 1, partial.DeletedCount)
	require.Equal(t, 2, partial.RequestedCount)
	require.Contains(t, partial.Msg, "1/2")
	for _, key := range []string{"dashboard_summary", "vul_stat"} {
		_, cached := s.QueryCache.Get(key)
		require.False(t, cached)
	}
	missing, err := deleteLogic.VulDelete(&types.VulDeleteReq{Id: remaining.Hex()})
	require.NoError(t, err)
	require.EqualValues(t, 404, missing.Code)
	require.Zero(t, missing.DeletedCount)
	require.Equal(t, 1, missing.RequestedCount)
	checkEvents()
}
