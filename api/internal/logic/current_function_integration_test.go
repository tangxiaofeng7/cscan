package logic

import (
	"context"
	"net"
	"strconv"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Use a disposable local container. Never select the application's database.
func TestReportCurrentFunctionsMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, middleware.UserIdKey, "owner")
	client, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://"+net.JoinHostPort("127.0.0.1", port)).SetDirect(true))
	require.NoError(t, err)
	defer client.Disconnect(ctx)
	db := client.Database("cscan_test_" + primitive.NewObjectID().Hex())
	defer db.Drop(ctx)
	s := &svc.ServiceContext{MongoDB: db}
	id := primitive.NewObjectID()
	ids := []string{id.Hex()}
	start := time.Now().Add(-time.Minute)
	_, err = db.Collection("vul").InsertOne(ctx, bson.M{"_id": id, "status": "open", "severity": " HIGH "})
	require.NoError(t, err)
	v := s.GetVulModel()
	for i, want := range []int64{1, 1, 1, 2} {
		if i == 2 {
			_, err = v.MarkOpen(ctx, ids, "manual")
		} else {
			_, err = v.MarkFixed(ctx, ids, "manual")
		}
		require.NoError(t, err)
		stats, err := v.AggregateChangesStats(ctx, start)
		require.NoError(t, err)
		require.Equal(t, want, stats.FixedInWindow)
		fixed, err := v.CountByStatus(ctx, "fixed")
		require.NoError(t, err)
		require.Equal(t, []int64{1, 1, 0, 1}[i], fixed)
		period := NewReportPeriodicGenerateLogic(ctx, s).periodCounters(start, time.Now().Add(time.Minute))
		require.Empty(t, period.missing)
		require.Equal(t, want, period.fixed)
	}
	require.NoError(t, v.ApplyReverifyResult(ctx, id.Hex(), &model.VulReverifyResult{Conclusion: model.ReverifyConclusionFixed, Message: "$literal"}))
	n, err := v.CountFixEvents(ctx, start, time.Now().Add(time.Minute))
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
	periodic, err := NewReportPeriodicGenerateLogic(ctx, s).preview(&types.ReportPeriodicGenerateReq{Period: "daily", End: time.Now().In(reportLocation).Format(time.DateOnly)})
	require.NoError(t, err)
	require.EqualValues(t, 2, periodic.Fixed)
	book, err := buildPeriodicXLSX(periodic)
	require.NoError(t, err)
	checkReportCell(t, book, "概览", "B12", "2")
	_, err = v.MarkOpen(ctx, ids, "manual")
	require.NoError(t, err)
	for range 9 {
		_, err = db.Collection("vul").InsertOne(ctx, bson.M{"severity": "low", "status": "open"})
		require.NoError(t, err)
	}
	filter, err := vulListFilter(&types.VulListReq{Status: "open", CriticalOrHigh: true})
	require.NoError(t, err)
	n, err = db.Collection("vul").CountDocuments(ctx, filter)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)

	tasks := s.GetMainTaskModel()
	task := &model.MainTask{TaskId: "first", Target: "example.com"}
	require.NoError(t, tasks.Insert(ctx, task))
	newer := &model.MainTask{TaskId: "second", Target: "https://shop.example.com"}
	require.NoError(t, tasks.Insert(ctx, newer))
	require.NotEmpty(t, task.TargetIDs)
	require.Equal(t, task.TargetIDs, newer.TargetIDs)
	change := func(task *model.MainTask, status string, at time.Time) {
		_, err := db.Collection("maintask").UpdateByID(ctx, task.Id, bson.M{"$set": bson.M{"status": status, "update_time": at}})
		require.NoError(t, err)
	}
	change(task, "SUCCESS", start)
	change(newer, "PARTIAL", start.Add(time.Second))
	var other []any
	for i := range 205 {
		other = append(other, bson.M{"task_id": strconv.Itoa(i), "update_time": time.Now(), "target_ids": bson.A{"unrelated"}})
	}
	_, err = db.Collection("maintask").InsertMany(ctx, other)
	require.NoError(t, err)
	states, err := s.GetAssetTargetMetaModel().LatestTargetStates(ctx, task.TargetIDs)
	require.NoError(t, err)
	require.Equal(t, "partial", states[task.TargetIDs[0]])
	edited := &model.MainTask{TaskId: "edited", Target: "example.com"}
	require.NoError(t, tasks.Insert(ctx, edited))
	require.NoError(t, tasks.Update(ctx, edited.Id.Hex(), bson.M{"target": "different.invalid"}))
	updated, err := tasks.FindById(ctx, edited.Id.Hex())
	require.NoError(t, err)
	require.NotEqual(t, task.TargetIDs, updated.TargetIDs)
	require.NotEmpty(t, updated.TargetIDs)
	states, err = s.GetAssetTargetMetaModel().LatestTargetStates(ctx, nil)
	require.NoError(t, err)
	require.Equal(t, "partial", states[task.TargetIDs[0]])
	reader := NewReportDetailLogic(ctx, s)
	req := &types.ReportDetailReq{TaskId: task.Id.Hex()}
	change(task, "STARTED", time.Now())
	preview, err := reader.preview(req)
	require.NoError(t, err)
	require.Empty(t, preview.VersionId)
	preview.VersionId = id.Hex()
	_, err = buildTaskXLSX(preview)
	require.Error(t, err)
	// The task finishes with one observed asset. Another task updates it
	// before the first user opens a report. Imported rows are ledger-only.
	assetID := primitive.NewObjectID()
	ended := time.Now().UTC().Truncate(time.Millisecond)
	_, err = db.Collection("asset").InsertMany(ctx, []any{
		bson.M{"_id": assetID, "taskId": task.Id.Hex(), "authority": "first.invalid", "create_time": ended, "update_time": ended},
		bson.M{"taskId": task.Id.Hex(), "authority": "old-import.invalid", "create_time": ended, "source": "import"},
	})
	require.NoError(t, err)
	_, err = db.Collection("maintask").UpdateByID(ctx, task.Id, bson.M{"$set": bson.M{
		"status": "SUCCESS", "dispatch_generation": "first", "dispatch_create_time": start, "end_time": ended,
		"scan_summary": bson.M{"outcome": "SUCCESS", "complete": true, "assets": 1, "vulnerability_conclusion": "NO_FINDINGS"},
	}})
	require.NoError(t, err)
	require.NoError(t, model.CaptureTaskReportEvidence(ctx, db, task.Id.Hex(), "first"))
	_, err = db.Collection("asset").UpdateByID(ctx, assetID, bson.M{"$set": bson.M{"taskId": newer.Id.Hex(), "authority": "updated.invalid"}})
	require.NoError(t, err)
	_, err = db.Collection("asset").InsertOne(ctx, bson.M{"business_task_id": task.Id.Hex(), "authority": "manual.invalid", "source": "import", "create_time": ended.Add(time.Millisecond)})
	require.NoError(t, err)
	// A duplicate completion notification cannot replace the first capture.
	require.NoError(t, model.CaptureTaskReportEvidence(ctx, db, task.Id.Hex(), "first"))
	first, err := reader.preview(req)
	require.NoError(t, err)
	require.NotEmpty(t, first.VersionId)
	require.Equal(t, "execution", first.Source)
	require.Equal(t, model.VulnerabilityConclusionNotEvaluated, first.VulnerabilityConclusion)
	require.Len(t, first.Assets, 1)
	require.Equal(t, "first.invalid", first.Assets[0].Authority)
	same, err := reader.preview(req)
	require.NoError(t, err)
	require.Equal(t, first.VersionId, same.VersionId)
	current, err := reader.preview(&types.ReportDetailReq{TaskId: task.Id.Hex(), Current: true})
	require.NoError(t, err)
	require.Empty(t, current.VersionId)
	require.Len(t, current.Assets, 2)
	require.True(t, current.Assets[0].Manual && current.Assets[1].Manual)
	period := NewReportPeriodicGenerateLogic(ctx, s).periodCounters(start, ended.Add(time.Second))
	require.Empty(t, period.missing)
	require.EqualValues(t, 3, period.assets)
	revised, err := reader.preview(&types.ReportDetailReq{TaskId: task.Id.Hex(), Refresh: true})
	require.NoError(t, err)
	require.NotEmpty(t, revised.VersionId)
	require.NotEqual(t, first.VersionId, revised.VersionId)
	require.Equal(t, 1, revised.AssetCount)
	old, err := reader.preview(&types.ReportDetailReq{VersionId: first.VersionId})
	require.NoError(t, err)
	require.Equal(t, first.Assets, old.Assets)
	raw, err := buildTaskXLSX(revised)
	require.NoError(t, err)
	checkReportCell(t, raw, "概览", "B10", revised.VersionId)
	checkReportCell(t, raw, "概览", "B15", "缺少可核实的评估证据，记录数为零不能证明未发现风险")

	dashboard := NewDashboardSummaryLogic(ctx, s)
	evaluated, err := dashboard.evaluatedAssets()
	require.NoError(t, err)
	require.Zero(t, evaluated)
	next := ended.Add(time.Minute)
	_, err = db.Collection("asset").UpdateByID(ctx, assetID, bson.M{"$set": bson.M{"taskId": task.Id.Hex(), "update_time": next}})
	require.NoError(t, err)
	_, err = db.Collection("maintask").UpdateByID(ctx, task.Id, bson.M{"$set": bson.M{
		"scan_summary.complete": true, "scan_summary.vulnerability_conclusion": model.VulnerabilityConclusionNoFindings,
		"scan_summary.phases.p": bson.M{"phase": "poc", "status": "COMPLETE", "coverage": bson.M{"succeeded": 1}},
		"dispatch_generation":   "next", "dispatch_create_time": ended.Add(time.Second), "end_time": next,
	}})
	require.NoError(t, err)
	missing, err := reader.preview(req)
	require.NoError(t, err)
	require.Empty(t, missing.VersionId)
	require.Equal(t, "unverified", missing.EvidenceState)
	require.NoError(t, model.CaptureTaskReportEvidence(ctx, db, task.Id.Hex(), "next"))
	rerun, err := reader.preview(req)
	require.NoError(t, err)
	require.NotEmpty(t, rerun.VersionId)
	require.NotEqual(t, revised.VersionId, rerun.VersionId)
	require.Equal(t, model.VulnerabilityConclusionNoFindings, rerun.VulnerabilityConclusion)
	raw, err = buildTaskXLSX(rerun)
	require.NoError(t, err)
	checkReportCell(t, raw, "概览", "B15", "在已评估范围内未发现风险")
	checkReportCell(t, raw, "概览", "B16", reportTime(next))
	evaluated, err = dashboard.evaluatedAssets()
	require.NoError(t, err)
	require.Equal(t, 1, evaluated)
	// A stale notice cannot be used as proof of the latest execution.
	require.Error(t, model.CaptureTaskReportEvidence(ctx, db, task.Id.Hex(), "first"))
	_, err = db.Collection("maintask").UpdateByID(ctx, task.Id, bson.M{"$set": bson.M{
		"scan_summary.assets": 2, "dispatch_generation": "missing", "end_time": next.Add(time.Second),
	}})
	require.NoError(t, err)
	require.NoError(t, model.CaptureTaskReportEvidence(ctx, db, task.Id.Hex(), "missing"))
	incomplete, err := reader.preview(req)
	require.NoError(t, err)
	require.Empty(t, incomplete.VersionId)
	require.Equal(t, "incomplete", incomplete.EvidenceState)
	countAfterMismatch, err := dashboard.evaluatedAssets()
	require.NoError(t, err)
	require.Zero(t, countAfterMismatch)
	require.Equal(t, model.VulnerabilityConclusionNotEvaluated, incomplete.VulnerabilityConclusion)
	_, err = buildTaskXLSX(incomplete)
	require.Error(t, err)
	change(task, model.TaskStatusLegacyCompleted, next.Add(time.Second))
	legacy, err := reader.preview(req)
	require.NoError(t, err)
	require.Empty(t, legacy.VersionId)
	require.Equal(t, "unverified", legacy.EvidenceState)
	require.Equal(t, model.TaskStatusLegacyCompleted, legacy.Status)
	old, err = reader.preview(&types.ReportDetailReq{VersionId: first.VersionId})
	require.NoError(t, err)
	require.Equal(t, "recorded", first.ContentCheck)
	wantOld := *first
	wantOld.ContentCheck = "matched"
	require.Equal(t, &wantOld, old)
	logs := model.NewWorkerLogModel(db)
	ts := time.Now().Truncate(time.Millisecond)
	for i, seq := range []int{999, 2, 2, 1} {
		at := ts
		if i == 0 {
			at = start
		}
		if i == 3 {
			at = ts.Add(time.Second)
		}
		_, err = db.Collection("worker_log").InsertOne(ctx, bson.M{"task_id": "test", "create_time": at, "seq": seq, "msg": strconv.Itoa(i)})
		require.NoError(t, err)
	}
	q := model.TaskLogQuery{TaskID: "test", AfterTime: ts.Add(-time.Second).Format(time.RFC3339Nano), Limit: 1}
	for i := 1; i <= 3; i++ {
		page, _, err := logs.ReadTaskLogPage(ctx, q)
		require.NoError(t, err)
		require.Len(t, page, 1)
		require.Equal(t, strconv.Itoa(i), page[0].Msg)
		q.AfterTime = page[0].CreateTime.Format(time.RFC3339Nano)
		q.AfterSeq = page[0].Seq
		q.AfterID = page[0].Id.Hex()
	}
	q.AfterTime = "bad"
	require.False(t, q.ValidCursor())
}
