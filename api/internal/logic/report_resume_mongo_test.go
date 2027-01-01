package logic

import (
	"context"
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

func TestReportAcrossResumesMongo(t *testing.T) {
	base, db := disposableReportDatabase(t)
	ctx := context.WithValue(base, middleware.UserIdKey, "reader")
	tasks := model.NewMainTaskModel(db)
	reader := NewReportDetailLogic(ctx, &svc.ServiceContext{MongoDB: db})
	id := primitive.NewObjectID()
	key := id.Hex()
	start := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Hour)
	at := func(n int) time.Time { return start.Add(time.Duration(n) * time.Minute) }
	_, err := db.Collection("maintask").InsertOne(ctx, bson.M{
		"_id": id, "name": "local", "task_id": "local", "status": model.TaskStatusCreated, "create_time": at(-10),
	})
	require.NoError(t, err)
	begin := func(source, generation string, minute int) {
		t.Helper()
		_, err := tasks.ClaimDispatch(ctx, key, source, generation, model.DispatchIntentInitial, bson.M{
			"dispatch_create_time": at(minute), "start_time": at(minute).Add(time.Second),
		})
		require.NoError(t, err)
		_, err = tasks.ClaimTaskStarted(ctx, key, generation)
		require.NoError(t, err)
	}
	resume := func(previous, generation string, minute int) {
		t.Helper()
		intent := model.TaskControlIntent{IntentID: "pause-" + previous, Action: model.TaskControlActionPause, DispatchGeneration: previous, CreatedTime: at(minute - 1)}
		_, err := tasks.CommitControlIntent(ctx, key, previous, []string{model.TaskStatusStarted}, model.TaskStatusPaused, intent, nil)
		require.NoError(t, err)
		meta := bson.M{"dispatch_create_time": at(minute), "name": "$task_id"}
		next, err := tasks.ClaimResumeDispatch(ctx, key, previous, generation, &intent, meta)
		require.NoError(t, err)
		require.Equal(t, at(minute), *next.DispatchCreateTime)
		require.Equal(t, "$task_id", next.Name, "metadata is data, not a MongoDB field expression")
		require.Nil(t, next.ControlIntent)
		_, err = tasks.ClaimResumeDispatch(ctx, key, previous, "late", &intent, meta)
		require.ErrorIs(t, err, model.ErrTaskDispatchConflict)
		_, err = tasks.ClaimTaskStarted(ctx, key, generation)
		require.NoError(t, err)
	}
	observe := func(name string, minute int) {
		t.Helper()
		for coll, field := range map[string]string{"asset": "taskId", "vul": "task_id", "dirscan_result": "main_task_id"} {
			_, err := db.Collection(coll).InsertOne(ctx, bson.M{field: key + "-1", "create_time": at(minute), "authority": name})
			require.NoError(t, err)
		}
	}
	finish := func(generation string, minute int, names ...string) *types.ReportData {
		t.Helper()
		_, err := db.Collection("maintask").UpdateByID(ctx, id, bson.M{"$set": bson.M{
			"status": model.TaskStatusSuccess, "end_time": at(minute),
			"scan_summary": bson.M{"outcome": model.TaskStatusSuccess, "complete": true, "assets": len(names), "vulnerabilities": len(names)},
		}})
		require.NoError(t, err)
		require.NoError(t, model.CaptureTaskReportEvidence(ctx, db, key, generation))
		data, err := reader.preview(&types.ReportDetailReq{TaskId: key})
		require.NoError(t, err)
		require.Equal(t, len(names), data.AssetCount)
		require.Len(t, data.Vuls, len(names))
		require.Len(t, data.DirScans, len(names))
		for i, name := range names {
			require.Equal(t, name, data.Assets[i].Authority)
			require.Equal(t, name, data.Vuls[i].Authority)
			require.Equal(t, name, data.DirScans[i].Authority)
		}
		require.Equal(t, "captured", data.EvidenceState)
		require.NotEmpty(t, data.VersionId)
		raw, err := buildTaskXLSX(data)
		require.NoError(t, err)
		checkReportCell(t, raw, "概览", "B10", data.VersionId)
		return data
	}
	observe("previous", -1)
	begin(model.TaskStatusCreated, "first", 0)
	observe("first", 0)
	resume("first", "middle", 3)
	observe("middle", 4)
	resume("middle", "last", 6)
	observe("last", 7)
	observe("later", 9)
	_, err = db.Collection("asset").InsertMany(ctx, []any{
		bson.M{"taskId": key, "create_time": at(1), "update_time": at(9)},
		bson.M{"taskId": key, "create_time": at(2), "source": "import"},
		bson.M{"taskId": key + "-other", "create_time": at(2)},
	})
	require.NoError(t, err)
	first := finish("last", 8, "first", "middle", "last")
	begin(model.TaskStatusSuccess, "again", 10)
	observe("again", 11)
	resume("again", "second", 13)
	observe("second", 14)
	second := finish("second", 15, "again", "second")
	require.NotEqual(t, first.VersionId, second.VersionId)
	past, err := reader.preview(&types.ReportDetailReq{VersionId: first.VersionId})
	require.NoError(t, err)
	require.Equal(t, first.Assets, past.Assets)
}
