package logic

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestTaskReportsRejectInvalidQueries(t *testing.T) {
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, "owner")
	for _, req := range []types.ReportHistoryReq{
		{Keyword: strings.Repeat("报", 129)}, {Keyword: "a\x00b"}, {Status: "unknown"},
		{TaskId: "invalid"}, {Kind: "periodic"}, {Page: 10000000},
	} {
		for _, full := range []bool{true, false} {
			require.Equal(t, 400, TaskReports(ctx, nil, req, full).Code)
		}
	}
}

func TestTaskReportsSavedMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	s := &svc.ServiceContext{MongoDB: db}
	alice := context.WithValue(ctx, middleware.UserIdKey, "alice")
	bob := context.WithValue(ctx, middleware.UserIdKey, "bob")
	add := func(user context.Context, id, title, status string) model.ReportVersion {
		meta, data := taskVersionFixture()
		meta.TaskID, data.TaskId = id, id
		meta.TaskName, data.TaskName = title, title
		meta.Status, data.Status = status, status
		require.NoError(t, reportStore(user, s).Insert(user, meta, &data))
		return meta
	}
	a, b := primitive.NewObjectID().Hex(), primitive.NewObjectID().Hex()
	old := add(alice, a, "旧任务", "SUCCESS")
	second := add(alice, b, "Sales [QA].*", "SUCCESS")
	latest := add(alice, a, "Sales [QA].*", "PARTIAL")
	add(bob, a, "private", "SUCCESS")
	add(bob, primitive.NewObjectID().Hex(), "private", "SUCCESS")
	period := model.ReportVersion{ID: primitive.NewObjectID(), Kind: "periodic", Source: "current",
		Period: "daily", Start: "2026-12-17", End: "2026-12-17", GeneratedAt: "2026-12-18 08:00:00"}
	require.NoError(t, reportStore(alice, s).Insert(alice, period, struct{}{}))
	files := db.Collection("report_versions.files")
	_, err := files.InsertOne(ctx, bson.M{"_id": primitive.NewObjectID(), "metadata": bson.M{
		"owner": bson.A{"alice"}, "kind": "task", "task_id": primitive.NewObjectID().Hex(),
	}})
	require.NoError(t, err)
	query := func(req types.ReportHistoryReq, count int64) []taskReportRow {
		t.Helper()
		resp := TaskReports(alice, s, req, false)
		require.Zero(t, resp.Code)
		require.Equal(t, "saved", resp.Scope)
		require.Equal(t, count, resp.Total)
		return resp.List
	}
	query(types.ReportHistoryReq{Keyword: "private"}, 0)
	query(types.ReportHistoryReq{Keyword: "旧任务"}, 0)
	query(types.ReportHistoryReq{TaskId: a, Status: "SUCCESS"}, 0)
	require.Equal(t, latest.ID.Hex(), query(types.ReportHistoryReq{Keyword: strings.ToUpper(a)}, 1)[0].VersionID)
	require.Equal(t, latest.ID.Hex(), query(types.ReportHistoryReq{Keyword: "sales [QA].* ", PageSize: 1}, 2)[0].VersionID)
	require.Equal(t, second.ID.Hex(), query(types.ReportHistoryReq{Page: 2, PageSize: 1}, 2)[0].VersionID)
	require.Empty(t, query(types.ReportHistoryReq{Page: 3, PageSize: 1}, 2))
	require.EqualValues(t, 2, ReportHistory(alice, s, types.ReportHistoryReq{TaskId: a}).Total)
	data, err := readTaskVersion(alice, s, a, old.ID)
	require.NoError(t, err)
	require.Equal(t, old.TaskName, data.TaskName)
	_, err = files.UpdateByID(ctx, latest.ID, bson.M{"$set": bson.M{"metadata.version_id": old.ID}})
	require.NoError(t, err)
	row := query(types.ReportHistoryReq{TaskId: a}, 1)[0]
	require.Equal(t, taskReportRow{Invalid: true}, row)
}

func TestTaskReportsFromTasksMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	s := &svc.ServiceContext{MongoDB: db}
	user := context.WithValue(ctx, middleware.UserIdKey, "owner")
	start := time.Now().UTC().Truncate(time.Millisecond)
	end := start.Add(time.Minute)
	task := model.MainTask{
		Id: primitive.NewObjectID(), TaskId: "uuid-for-logs", Name: "同名任务", Target: "test.invalid",
		CreateTime: start, StartTime: &start, EndTime: &end, Status: "SUCCESS", DispatchGeneration: "one",
		Config: "private", ScanSummary: &model.TaskScanSummary{Outcome: "SUCCESS", Complete: true},
	}
	tasks := db.Collection("maintask")
	_, err := tasks.InsertMany(ctx, []any{task,
		model.MainTask{Id: primitive.NewObjectID(), TaskId: "started", Name: task.Name, Status: "STARTED", CreateTime: start},
		model.MainTask{Id: primitive.NewObjectID(), TaskId: "failed", Name: "失败", Status: "FAILURE", Archived: true},
		model.MainTask{Id: primitive.NewObjectID(), TaskId: "unknown", Name: "未知", Progress: 100},
	})
	require.NoError(t, err)
	require.NoError(t, model.CaptureTaskReportEvidence(ctx, db, task.Id.Hex(), "one"))
	query := func(req types.ReportHistoryReq, count int64) []taskReportRow {
		t.Helper()
		resp := TaskReports(user, s, req, true)
		require.Zero(t, resp.Code)
		require.Equal(t, "tasks", resp.Scope)
		require.Equal(t, count, resp.Total)
		return resp.List
	}
	id := task.Id.Hex()
	byID := types.ReportHistoryReq{TaskId: id}
	first := query(types.ReportHistoryReq{Keyword: task.Name, PageSize: 1}, 2)
	next := query(types.ReportHistoryReq{Keyword: task.Name, PageSize: 1, Page: 2}, 2)
	require.NotEqual(t, first[0].TaskID, next[0].TaskID)
	row := query(types.ReportHistoryReq{Keyword: "TEST.inva"}, 1)[0]
	require.Equal(t, id, row.TaskID)
	require.Empty(t, row.VersionID)
	require.Equal(t, "execution", row.Source)
	require.Zero(t, *row.AssetCount)
	require.Zero(t, *row.VulCount)
	require.Zero(t, *row.DirScanCount)
	require.EqualValues(t, 0, ReportHistory(user, s, byID).Total)
	require.True(t, query(types.ReportHistoryReq{Status: "FAILURE"}, 1)[0].Archived)
	require.NotEqual(t, "recorded", query(types.ReportHistoryReq{Status: "UNVERIFIED"}, 1)[0].StatusSource)
	require.Nil(t, query(types.ReportHistoryReq{Status: "STARTED"}, 1)[0].AssetCount)
	raw, err := json.Marshal(query(types.ReportHistoryReq{}, 4))
	require.NoError(t, err)
	require.NotContains(t, string(raw), task.Config)
	require.NotContains(t, string(raw), task.TaskId)
	require.Empty(t, TaskReports(user, s, byID, false).List)
	token := context.WithValue(user, middleware.TokenIdKey, "reports")
	require.Equal(t, "saved", TaskReports(token, s, byID, true).Scope)

	// Opening and exporting use a single automatic publication. Explicit legacy
	// versions remain readable and never add a second row for the task.
	reader := NewReportDetailLogic(user, s)
	view := func(refresh bool) string {
		t.Helper()
		data, err := reader.preview(&types.ReportDetailReq{TaskId: id, Refresh: refresh})
		require.NoError(t, err)
		require.NotEmpty(t, data.VersionId)
		return data.VersionId
	}
	version := view(false)
	require.Equal(t, version, view(false))
	buf, _, err := NewReportExportLogic(user, s).ReportExport(&types.ReportExportReq{TaskId: id, VersionId: version})
	require.NoError(t, err)
	checkReportCell(t, buf, "概览", "B10", version)
	require.NotEqual(t, version, view(true))
	require.Len(t, query(byID, 1), 1)
	require.Len(t, TaskReports(user, s, byID, false).List, 1)

	_, err = db.Collection("task_report_evidence.files").UpdateOne(ctx, bson.M{}, bson.M{"$unset": bson.M{"metadata.directories": ""}})
	require.NoError(t, err)
	require.Nil(t, query(byID, 1)[0].DirScanCount)
	_, err = db.Collection("task_report_evidence.files").UpdateOne(ctx, bson.M{}, bson.M{"$set": bson.M{"metadata.assets": 100}})
	require.NoError(t, err)
	unverified := query(byID, 1)[0]
	require.Equal(t, "preview", unverified.Source)
	require.Nil(t, unverified.AssetCount)
	_, err = db.Collection("task_report_evidence.files").UpdateOne(ctx, bson.M{}, bson.M{"$set": bson.M{"metadata.assets": 0}})
	require.NoError(t, err)
	_, err = tasks.UpdateByID(ctx, task.Id, bson.M{"$set": bson.M{"dispatch_generation": "two"}})
	require.NoError(t, err)
	rerun := query(byID, 1)[0]
	require.Equal(t, "preview", rerun.Source)
	require.Nil(t, rerun.VulCount)
	require.Empty(t, rerun.VersionID)
}
