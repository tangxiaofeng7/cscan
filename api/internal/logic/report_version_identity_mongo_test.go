package logic

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net"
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
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Only use a dedicated, disposable loopback instance. No application configuration is read.
func disposableReportDatabase(t *testing.T) (context.Context, *mongo.Database) {
	t.Helper()
	return disposableMonitoredDatabase(t, nil)
}

func disposableMonitoredDatabase(t *testing.T, monitor *event.CommandMonitor) (context.Context, *mongo.Database) {
	t.Helper()
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	opts := options.Client().ApplyURI("mongodb://" + net.JoinHostPort("127.0.0.1", port)).SetDirect(true).SetMonitor(monitor)
	client, err := mongo.Connect(ctx, opts)
	require.NoError(t, err)
	db := client.Database("cscan_test_report_versions_" + primitive.NewObjectID().Hex())
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := db.Drop(cleanup); err != nil {
			t.Errorf("drop disposable report database: %v", err)
		}
		if err := client.Disconnect(cleanup); err != nil {
			t.Errorf("disconnect disposable client: %v", err)
		}
	})
	return ctx, db
}

func TestReportVersionIdentityMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)

	s := &svc.ServiceContext{MongoDB: db}
	files := db.Collection("report_versions.files")
	alice := context.WithValue(ctx, middleware.UserIdKey, "alice")
	bob := context.WithValue(ctx, middleware.UserIdKey, "bob")
	taskID := primitive.NewObjectID().Hex()
	insert := func(user context.Context, title, bodyTaskID string) types.ReportData {
		t.Helper()
		meta, data := taskVersionFixture()
		meta.TaskID, meta.TaskName = taskID, title
		data.TaskId, data.TaskName = bodyTaskID, title
		require.NoError(t, reportStore(user, s).Insert(user, meta, &data))
		return data
	}
	history := func(user context.Context, count int) []model.ReportVersion {
		t.Helper()
		resp := ReportHistory(user, s, types.ReportHistoryReq{TaskId: taskID})
		require.Zero(t, resp.Code)
		require.EqualValues(t, count, resp.Total)
		require.Len(t, resp.List, count)
		return resp.List
	}
	denied := func(user context.Context, id string, code int) {
		t.Helper()
		resp, err := NewReportDetailLogic(user, s).ReportDetail(&types.ReportDetailReq{VersionId: id})
		require.NoError(t, err)
		require.Equal(t, code, resp.Code)
		require.Nil(t, resp.Data)
		buf, name, err := NewReportExportLogic(user, s).ReportExport(&types.ReportExportReq{VersionId: id})
		require.Error(t, err)
		require.Empty(t, buf)
		require.Empty(t, name)
		status, _ := ReportErrorStatus(err)
		require.Equal(t, code, status)
	}

	// Both accounts have saved the same task. Older reference versions omit evidenceState.
	saved := make(map[string]types.ReportData)
	for _, title := range []string{"甲一", "甲二", "甲三"} {
		data := insert(alice, title, taskID)
		saved[data.VersionId] = data
	}
	private := insert(bob, "乙的私有报告", taskID)
	before := history(alice, 3)
	for _, row := range before {
		require.Equal(t, "alice", row.Owner)
		require.Contains(t, saved, row.ID.Hex())
		got, err := readTaskVersion(alice, s, "", row.ID)
		require.NoError(t, err)
		want := saved[row.ID.Hex()]
		want.ContentCheck = "matched"
		require.Equal(t, want, *got)
		require.Equal(t, "current", got.Source)
		require.Empty(t, got.EvidenceState)
	}
	other := history(bob, 1)[0]
	require.Equal(t, private.VersionId, other.ID.Hex())
	got, err := readTaskVersion(bob, s, taskID, other.ID)
	require.NoError(t, err)
	private.ContentCheck = "matched"
	require.Equal(t, private, *got)
	denied(alice, private.VersionId, 404)
	denied(bob, before[0].ID.Hex(), 404)
	buf, _, err := NewReportExportLogic(alice, s).ReportExport(&types.ReportExportReq{VersionId: before[0].ID.Hex()})
	require.NoError(t, err)
	checkReportCell(t, buf, "概览", "A1", "台账参考版")
	checkReportCell(t, buf, "概览", "B10", before[0].ID.Hex())

	// A file falsely pointing at another account's version keeps its slot but exposes no fields.
	bad := before[1]
	res, err := files.UpdateByID(ctx, bad.ID, bson.M{"$set": bson.M{"metadata.version_id": other.ID}})
	require.NoError(t, err)
	require.EqualValues(t, 1, res.ModifiedCount)
	after := history(alice, 3)
	require.Equal(t, []model.ReportVersion{before[0], {Invalid: true}, before[2]}, after)
	raw, err := json.Marshal(after[1])
	require.NoError(t, err)
	require.Equal(t, `{"invalid":true}`, string(raw))
	page := ReportHistory(alice, s, types.ReportHistoryReq{TaskId: taskID, Page: 2, PageSize: 1})
	require.Zero(t, page.Code)
	require.EqualValues(t, 3, page.Total)
	require.Equal(t, after[1:2], page.List)
	denied(alice, bad.ID.Hex(), 409)
	denied(bob, bad.ID.Hex(), 404)
	require.Equal(t, other, history(bob, 1)[0])

	// A body-only discrepancy is discovered on preview/export, without downloading every history row.
	conflict := insert(alice, "正文任务不符", primitive.NewObjectID().Hex())
	denied(alice, conflict.VersionId, 409)
	denied(bob, conflict.VersionId, 404)
	// A scalar equality query alone could otherwise match either element of this owner array.
	conflictID, err := primitive.ObjectIDFromHex(conflict.VersionId)
	require.NoError(t, err)
	res, err = files.UpdateByID(ctx, conflictID, bson.M{"$set": bson.M{"metadata.owner": bson.A{"alice", "bob"}}})
	require.NoError(t, err)
	require.EqualValues(t, 1, res.ModifiedCount)
	denied(alice, conflict.VersionId, 404)
	denied(bob, conflict.VersionId, 404)
	require.Equal(t, after, history(alice, 3))
	require.Equal(t, other, history(bob, 1)[0])
	total, err := files.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 5, total, "failed reads must never publish replacement versions")

	t.Run("personal versions reject equal-count row replacement after preview", func(t *testing.T) {
		reader := context.WithValue(ctx, middleware.UserIdKey, "report-reviewer")
		store := reportStore(reader, s)
		taskMeta, task := taskVersionFixture()
		taskMeta.AssetCount, task.AssetCount = 1, 1
		task.Assets = []types.ReportAsset{{Authority: "record-A"}}
		periodMeta := model.ReportVersion{
			ID: primitive.NewObjectID(), Kind: periodicReportKind, Source: "current",
			GeneratedAt: task.GeneratedAt, Period: "daily", Start: "2026-12-23", End: "2026-12-23",
		}
		period := types.ReportPeriodicData{
			ReportVersionInfo: types.ReportVersionInfo{VersionId: periodMeta.ID.Hex(), GeneratedAt: periodMeta.GeneratedAt, Source: periodMeta.Source},
			Period:            periodMeta.Period, Start: periodMeta.Start, End: periodMeta.End,
			PrevStart: "2026-12-22", PrevEnd: "2026-12-22", NewVulns: 1,
			NewVulnsBySeverity: types.ReportPeriodicSeverityStat{High: 1},
			TopItems:           []types.ReportPeriodicItem{{Key: "record-A", Severity: "high", RefType: "vul", CreateTime: "2026-12-23 12:00:00"}},
		}
		require.NoError(t, store.Insert(reader, taskMeta, &task))
		require.NoError(t, store.Insert(reader, periodMeta, &period))
		versions := func() []model.ReportVersion {
			t.Helper()
			rows, count, err := store.History(reader, "", "", 1, 10)
			require.NoError(t, err)
			require.EqualValues(t, 2, count)
			require.Len(t, rows, 2)
			return rows
		}
		original := versions()
		taskReq := &types.ReportDetailReq{VersionId: task.VersionId, TaskId: task.TaskId}
		taskExport := &types.ReportExportReq{VersionId: task.VersionId, TaskId: task.TaskId}
		periodReq := &types.ReportPeriodicGenerateReq{VersionId: period.VersionId, Period: period.Period, End: period.End}
		periodExport := &types.ReportPeriodicExportReq{VersionId: period.VersionId, Period: period.Period, End: period.End}

		detail, err := NewReportDetailLogic(reader, s).ReportDetail(taskReq)
		require.NoError(t, err)
		require.Zero(t, detail.Code)
		wantTask := task
		wantTask.ContentCheck = "matched"
		require.Equal(t, &wantTask, detail.Data)
		book, name, err := NewReportExportLogic(reader, s).ReportExport(taskExport)
		require.NoError(t, err)
		require.Equal(t, "ledger_reference_"+task.VersionId+".xlsx", name)
		checkReportCell(t, book, "概览", "B10", task.VersionId)
		checkReportCell(t, book, "概览", "B17", "正文与保存时的摘要一致")
		checkReportCell(t, book, "资产列表", "A2", "record-A")

		preview, err := NewReportPeriodicGenerateLogic(reader, s).PeriodicGenerate(periodReq)
		require.NoError(t, err)
		require.Zero(t, preview.Code)
		wantPeriod := period
		wantPeriod.ContentCheck = "matched"
		require.Equal(t, &wantPeriod, preview.Data)
		book, name, err = NewReportPeriodicExportLogic(reader, s).PeriodicExport(periodExport)
		require.NoError(t, err)
		require.Equal(t, "report_daily_2026-12-23_2026-12-23_"+period.VersionId+".xlsx", name)
		checkReportCell(t, book, "概览", "B16", period.VersionId)
		checkReportCell(t, book, "概览", "B19", "正文与保存时的摘要一致")
		checkReportCell(t, book, "本期新增严重及高危前 10", "B2", "record-A")

		// Keep the original metadata and digest. Update only the single chunk
		// and its compressed length so both replacement streams remain valid.
		replaceBody := func(id primitive.ObjectID, body any) {
			t.Helper()
			var compressed bytes.Buffer
			z := gzip.NewWriter(&compressed)
			require.NoError(t, json.NewEncoder(z).Encode(body))
			require.NoError(t, z.Close())
			result, err := db.Collection("report_versions.chunks").UpdateOne(ctx,
				bson.M{"files_id": id, "n": 0}, bson.M{"$set": bson.M{"data": compressed.Bytes()}})
			require.NoError(t, err)
			require.EqualValues(t, 1, result.ModifiedCount)
			result, err = files.UpdateByID(ctx, id, bson.M{"$set": bson.M{"length": int64(compressed.Len())}})
			require.NoError(t, err)
			require.EqualValues(t, 1, result.MatchedCount)
		}
		task.Assets[0].Authority, period.TopItems[0].Key = "record-B", "record-B"
		replaceBody(taskMeta.ID, &task)
		replaceBody(periodMeta.ID, &period)
		require.Equal(t, original, versions())

		rejected := func(data []byte, filename string, err error) {
			t.Helper()
			require.ErrorIs(t, err, model.ErrReportVersionMismatch)
			code, _ := ReportErrorStatus(err)
			require.Equal(t, 409, code)
			require.Nil(t, data)
			require.Empty(t, filename)
		}
		rejected(NewReportExportLogic(reader, s).ReportExport(taskExport))
		detail, err = NewReportDetailLogic(reader, s).ReportDetail(taskReq)
		require.NoError(t, err)
		require.Equal(t, 409, detail.Code)
		require.Nil(t, detail.Data)
		rejected(NewReportPeriodicExportLogic(reader, s).PeriodicExport(periodExport))
		preview, err = NewReportPeriodicGenerateLogic(reader, s).PeriodicGenerate(periodReq)
		require.NoError(t, err)
		require.Equal(t, 409, preview.Code)
		require.Nil(t, preview.Data)
		require.Equal(t, original, versions(), "preview and export must not publish or repair versions")
		count, err := files.CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.Equal(t, total+2, count)
	})
}
