package logic

import (
	"context"
	"maps"
	"math"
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
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestTaskArchiveInvalidJournalMongo(t *testing.T) {
	db := testdb.Open(t)
	s := &svc.ServiceContext{MongoDB: db}
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, "reviewer")
	tasks := s.GetMainTaskModel().Collection()
	for _, tc := range []struct {
		name string
		data bson.M
	}{
		{"wrong count type", bson.M{"archive_change_count": "1", "archive_changes": bson.A{}}},
		{"negative count", bson.M{"archive_change_count": -1, "archive_changes": bson.A{}}},
		{"counter overflow", bson.M{"archive_change_count": int64(math.MaxInt64), "archive_changes": bson.A{}}},
		{"missing count", bson.M{"archive_changes": bson.A{}}},
		{"missing history", bson.M{"archive_change_count": 1}},
		{"invalid history", bson.M{"archive_change_count": 1, "archive_changes": "invalid"}},
		{"inconsistent length", bson.M{"archive_change_count": 1, "archive_changes": bson.A{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, archived := range []bool{false, true} {
				healthy, broken := primitive.NewObjectID(), primitive.NewObjectID()
				row := func(id primitive.ObjectID, data bson.M) bson.M {
					data["_id"], data["task_id"], data["status"], data["archived"] = id, id.Hex(), "SUCCESS", archived
					return data
				}
				_, err := tasks.InsertMany(ctx, []any{row(healthy, bson.M{}), row(broken, maps.Clone(tc.data))})
				require.NoError(t, err)
				read := func(id primitive.ObjectID) bson.Raw {
					t.Helper()
					raw, err := tasks.FindOne(ctx, bson.M{"_id": id}).Raw()
					require.NoError(t, err)
					return raw
				}
				before, bad := read(healthy), read(broken)
				for _, ids := range [][]string{{healthy.Hex(), broken.Hex()}, {broken.Hex()}} {
					result := SetTaskArchive(ctx, s, ids, !archived)
					require.Equal(t, 409, result.Code)
					require.Equal(t, before, read(healthy))
					require.Equal(t, bad, read(broken))
				}
			}
		})
	}
}

// Explicit opt-in only. Use a random database on a disposable loopback container.
func TestTaskArchiveHistoryMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, middleware.UserIdKey, "reviewer")
	client, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://"+net.JoinHostPort("127.0.0.1", port)).SetDirect(true))
	require.NoError(t, err)
	db := client.Database("cscan_test_" + primitive.NewObjectID().Hex())
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := db.Drop(cleanup); err != nil {
			t.Errorf("drop disposable DB: %v", err)
		}
		if err := client.Disconnect(cleanup); err != nil {
			t.Errorf("disconnect disposable client: %v", err)
		}
	}()
	s := &svc.ServiceContext{MongoDB: db}
	tasks := s.GetMainTaskModel().Collection()
	id := primitive.NewObjectID()
	ids := []string{id.Hex()}
	updated := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	_, err = tasks.InsertOne(ctx, bson.M{
		"_id": id, "task_id": "history-only", "status": "PARTIAL", "update_time": updated,
		"archive_changed_at": updated, "archive_changed_by": "prior-operator",
	})
	require.NoError(t, err)
	assetID := primitive.NewObjectID()
	related := map[string]bson.M{
		"asset":         {"_id": assetID, "taskId": id.Hex()},
		"asset_history": {"_id": primitive.NewObjectID(), "asset_id": assetID.Hex(), "version_id": "first"},
		"vul":           {"_id": primitive.NewObjectID(), "task_id": id.Hex(), "status": "open"},
		"worker_log":    {"_id": primitive.NewObjectID(), "task_id": "history-only", "message": "retained"},
	}
	for coll, doc := range related {
		_, err = db.Collection(coll).InsertOne(ctx, doc)
		require.NoError(t, err)
	}
	versions := model.NewReportVersionModel(db, "reviewer")
	meta := model.ReportVersion{ID: primitive.NewObjectID(), Kind: "task", TaskID: id.Hex()}
	payload := map[string]string{"taskId": id.Hex(), "versionId": meta.ID.Hex(), "note": "original"}
	require.NoError(t, versions.Insert(ctx, meta, payload))

	history := func() *types.TaskArchiveHistory {
		t.Helper()
		resp, err := NewMainTaskDetailLogic(ctx, s).MainTaskDetail(&types.MainTaskDetailReq{Id: id.Hex()})
		require.NoError(t, err)
		require.Zero(t, resp.Code)
		require.NotNil(t, resp.Data.ArchiveHistory)
		return resp.Data.ArchiveHistory
	}
	require.Zero(t, history().RecordedCount)
	anonymous := context.WithValue(ctx, middleware.UserIdKey, "　\t ")
	require.Equal(t, 401, SetTaskArchive(anonymous, s, ids, true).Code)
	require.Zero(t, history().RecordedCount)
	require.Zero(t, SetTaskArchive(ctx, s, ids, true).Code)
	require.Equal(t, 401, SetTaskArchive(anonymous, s, ids, false).Code)
	require.EqualValues(t, 1, history().RecordedCount)
	require.Zero(t, SetTaskArchive(ctx, s, ids, false).Code)

	// Both clients see the same unarchived record. Only the successful change may add an event.
	type outcome struct {
		actor string
		code  int
	}
	start := make(chan struct{})
	results := make(chan outcome, 2)
	for _, actor := range []string{"alice", "bob"} {
		go func() {
			<-start
			userCtx := context.WithValue(ctx, middleware.UserIdKey, actor)
			results <- outcome{actor, SetTaskArchive(userCtx, s, ids, true).Code}
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.code != 0 {
		first, second = second, first
	}
	require.Zero(t, first.code)
	require.Equal(t, 409, second.code)
	h := history()
	require.EqualValues(t, 3, h.RecordedCount)
	require.False(t, h.Truncated)
	require.Len(t, h.Events, 3)
	require.True(t, h.Events[0].ToArchived)
	require.False(t, h.Events[1].ToArchived)
	require.True(t, h.Events[2].ToArchived)
	raw, err := tasks.FindOne(ctx, bson.M{"_id": id}).Raw()
	require.NoError(t, err)
	require.Equal(t, first.actor, raw.Lookup("archive_changes", "2", "actor_id").StringValue())
	require.Equal(t, first.actor, raw.Lookup("archive_changed_by").StringValue())

	for change := 4; change <= 53; change++ {
		require.Zero(t, SetTaskArchive(ctx, s, ids, change%2 == 1).Code)
	}
	h = history()
	require.EqualValues(t, 53, h.RecordedCount)
	require.True(t, h.Truncated)
	require.Len(t, h.Events, 50)
	for i, event := range h.Events {
		require.Equal(t, i%2 == 0, event.ToArchived)
		require.Equal(t, !event.ToArchived, event.FromArchived)
	}
	raw, err = tasks.FindOne(ctx, bson.M{"_id": id}).Raw()
	require.NoError(t, err)
	require.Equal(t, "PARTIAL", raw.Lookup("status").StringValue())
	require.True(t, updated.Equal(raw.Lookup("update_time").Time()))
	entries, err := raw.Lookup("archive_changes").Array().Values()
	require.NoError(t, err)
	require.Len(t, entries, 50)
	for _, event := range entries {
		require.Equal(t, "reviewer", event.Document().Lookup("actor_id").StringValue())
	}
	for coll, original := range related {
		var got bson.M
		require.NoError(t, db.Collection(coll).FindOne(ctx, bson.M{"_id": original["_id"]}).Decode(&got))
		require.Equal(t, original, got, coll)
	}
	var saved map[string]string
	versionID, err := versions.Read(ctx, meta.Kind, meta.TaskID, meta.ID, &saved)
	require.NoError(t, err)
	require.Equal(t, meta.ID, versionID)
	require.Equal(t, payload, saved)

	// 标量查询也可能匹配数组成员。实际核对损坏的元数据不会导致可见性改变或新增留痕。
	for _, tc := range []struct{ status, archived any }{
		{"SUCCESS", nil}, {"SUCCESS", 0}, {"SUCCESS", 1}, {"SUCCESS", "false"},
		{"SUCCESS", bson.A{false}}, {"SUCCESS", bson.A{true}},
		{bson.A{"SUCCESS"}, false}, {bson.A{"COMPLETED"}, true},
		{"UNKNOWN", true}, {nil, false},
	} {
		badID := primitive.NewObjectID()
		doc := bson.M{"_id": badID, "task_id": badID.Hex(), "status": tc.status, "archived": tc.archived}
		_, err = tasks.InsertOne(ctx, doc)
		require.NoError(t, err)
		before, err := tasks.FindOne(ctx, bson.M{"_id": badID}).Raw()
		require.NoError(t, err)
		for _, archive := range []bool{true, false} {
			resp := SetTaskArchive(ctx, s, []string{badID.Hex()}, archive)
			require.Equal(t, 409, resp.Code, "record=%v, archive=%t", doc, archive)
		}
		after, err := tasks.FindOne(ctx, bson.M{"_id": badID}).Raw()
		require.NoError(t, err)
		require.Equal(t, before, after)
	}

	// 最旧一条操作者不可信时，详情保留基础信息，不展示部分事件链。
	_, err = tasks.UpdateByID(ctx, id, bson.M{"$set": bson.M{"archive_changes.0.actor_id": " 　"}})
	require.NoError(t, err)
	invalid := history()
	require.EqualValues(t, 53, invalid.RecordedCount)
	require.True(t, invalid.Truncated)
	require.Empty(t, invalid.Events)
}
