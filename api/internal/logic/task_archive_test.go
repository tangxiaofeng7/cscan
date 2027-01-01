package logic

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestArchiveValidationAndRetiredGroupDelete(t *testing.T) {
	ctx := context.Background()
	for _, state := range []string{"", "UNKNOWN", "CREATED", "PENDING", "STARTED", "PAUSED"} {
		require.False(t, canArchiveTask(&model.MainTask{Status: state, Progress: 100}))
	}
	id := primitive.NewObjectID().Hex()
	for _, ids := range [][]string{nil, {id, "missing"}, {id, id}, {primitive.NilObjectID.Hex()}} {
		require.Equal(t, 400, SetTaskArchive(ctx, nil, ids, true).Code)
	}
	res, err := NewDeleteAssetGroupLogic(ctx, nil).DeleteAssetGroup(&types.DeleteAssetGroupReq{Domain: "example.invalid"})
	require.NoError(t, err)
	require.Equal(t, 410, res.Code)
	require.Zero(t, res.DeletedCount)
}

func TestTaskArchiveRequiresActor(t *testing.T) {
	ids := []string{primitive.NewObjectID().Hex()}
	for _, actor := range []any{nil, "", " \t　", 123, []string{"user"}} {
		ctx := context.Background()
		if actor != nil {
			ctx = context.WithValue(ctx, middleware.UserIdKey, actor)
		}
		for _, archive := range []bool{false, true} {
			resp := SetTaskArchive(ctx, nil, ids, archive)
			require.Equal(t, 401, resp.Code)
			require.Contains(t, resp.Msg, "操作者")
		}
	}
}

func TestTaskArchiveHistory(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("archive and restore only change visibility", func(mt *mtest.T) {
		ctx := context.WithValue(mt.Context(), middleware.UserIdKey, "operator")
		store := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
		defer store.QueryCache.Stop()
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		store.GetMainTaskModel()
		mt.ClearMockResponses()
		mt.ClearEvents()

		id := primitive.NewObjectID()
		ids := []string{id.Hex(), primitive.NewObjectID().Hex()}
		write := func(n int) bson.D {
			return mtest.CreateSuccessResponse(bson.E{Key: "n", Value: n}, bson.E{Key: "nModified", Value: n})
		}
		count := func(n int) bson.D {
			return mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, bson.D{{Key: "n", Value: n}})
		}
		store.QueryCache.Set("dashboard_summary", &types.DashboardSummaryResp{TaskTotal: 1})
		mt.AddMockResponses(write(1))
		one, err := NewMainTaskDeleteLogic(ctx, store).MainTaskDelete(&types.MainTaskDeleteReq{Id: id.Hex()})
		require.NoError(mt, err)
		require.Zero(mt, one.Code)
		require.False(mt, store.QueryCache.Exists("dashboard_summary"))
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 1)
		require.Equal(mt, "update", events[0].CommandName)
		require.Equal(mt, "maintask", events[0].Command.Lookup("update").StringValue())
		update := events[0].Command.Lookup("updates", "0").Document()
		require.Equal(mt, id, update.Lookup("q", "_id", "$in", "0").ObjectID())
		require.True(mt, update.Lookup("q", "archived", "$ne").Boolean())
		var states []string
		require.NoError(mt, update.Lookup("q", "status", "$in").Unmarshal(&states))
		require.ElementsMatch(mt, []string{"SUCCESS", "COMPLETED", "PARTIAL", "FAILURE", "STOPPED", "REVOKED"}, states)
		changes := update.Lookup("u", "$set").Document()
		require.True(mt, changes.Lookup("archived").Boolean())
		require.Equal(mt, "operator", changes.Lookup("archive_changed_by").StringValue())
		require.Zero(mt, changes.Lookup("status").Type)
		require.Zero(mt, changes.Lookup("update_time").Type)
		mt.ClearEvents()

		mt.AddMockResponses(write(1))
		require.Zero(mt, SetTaskArchive(ctx, store, ids[:1], false).Code)
		restore := mt.GetStartedEvent().Command.Lookup("updates", "0").Document()
		require.True(mt, restore.Lookup("q", "archived").Boolean())
		var restoreStates []string
		require.NoError(mt, restore.Lookup("q", "status", "$in").Unmarshal(&restoreStates))
		require.ElementsMatch(mt, states, restoreStates)
		require.False(mt, restore.Lookup("u", "$set", "archived").Boolean())
		mt.ClearEvents()

		mt.AddMockResponses(count(1))
		batch, err := NewMainTaskBatchDeleteLogic(ctx, store).MainTaskBatchDelete(&types.MainTaskBatchDeleteReq{Ids: ids})
		require.NoError(mt, err)
		require.Equal(mt, 409, batch.Code)
		require.Len(mt, mt.GetAllStartedEvents(), 1)
		require.Equal(mt, "aggregate", mt.GetStartedEvent().CommandName)

		mt.AddMockResponses(write(0), count(2), write(1), count(2), write(2))
		require.Equal(mt, 409, SetTaskArchive(ctx, store, ids[:1], true).Code)
		partial := SetTaskArchive(ctx, store, ids, true)
		require.Equal(mt, 409, partial.Code)
		require.Contains(mt, partial.Msg, "1/2")
		require.Zero(mt, SetTaskArchive(ctx, store, ids, true).Code)
		failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "failed"})
		mt.AddMockResponses(failure, failure)
		require.Equal(mt, 500, SetTaskArchive(ctx, store, ids, false).Code)
		require.Equal(mt, 500, SetTaskArchive(ctx, store, ids[:1], false).Code)

		for _, archived := range []bool{false, true} {
			mt.ClearEvents()
			doc := bson.D{{Key: "_id", Value: id}, {Key: "status", Value: "PARTIAL"}, {Key: "archived", Value: archived}}
			read := mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, doc)
			mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "values", Value: bson.A{}}), count(1), read, read)
			list, err := NewMainTaskListLogic(ctx, store).MainTaskList(&types.MainTaskListReq{Archived: archived})
			require.NoError(mt, err)
			require.Zero(mt, list.Code)
			require.Len(mt, list.List, 1)
			require.Equal(mt, archived, list.List[0].Archived)
			require.Equal(mt, !archived, list.List[0].Archivable)
			queries := mt.GetAllStartedEvents()
			for _, query := range []bson.Raw{queries[0].Command.Lookup("query").Document(),
				queries[1].Command.Lookup("pipeline", "0", "$match").Document(),
				queries[2].Command.Lookup("filter").Document()} {
				if archived {
					require.True(mt, query.Lookup("archived").Boolean())
				} else {
					require.True(mt, query.Lookup("archived", "$ne").Boolean())
				}
			}
			detail, err := NewMainTaskDetailLogic(ctx, store).MainTaskDetail(&types.MainTaskDetailReq{Id: id.Hex()})
			require.NoError(mt, err)
			require.Zero(mt, detail.Code)
			require.Equal(mt, archived, detail.Data.Archived)
			require.Equal(mt, !archived, detail.Data.Archivable)
		}
	})
}

func TestTaskArchivePartialAndRestoreConditions(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("partial archive, restore and archive again require recorded terminal states", func(mt *mtest.T) {
		ctx := context.WithValue(mt.Context(), middleware.UserIdKey, "operator")
		store := &svc.ServiceContext{MongoDB: mt.DB}
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		store.GetMainTaskModel()
		mt.ClearMockResponses()
		ids := []string{primitive.NewObjectID().Hex(), primitive.NewObjectID().Hex(), primitive.NewObjectID().Hex()}
		operations := map[primitive.ObjectID]bool{}
		for _, tc := range []struct {
			archive bool
			ids     []string
			matched int
			code    int
		}{
			{true, ids, 2, 409},
			{false, ids[:2], 2, 0},
			{true, ids[:2], 2, 0},
			{false, ids[:2], 0, 409},
		} {
			mt.ClearEvents()
			mt.AddMockResponses(
				mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, bson.D{{Key: "n", Value: len(tc.ids)}}),
				mtest.CreateSuccessResponse(bson.E{Key: "n", Value: tc.matched}, bson.E{Key: "nModified", Value: tc.matched}),
			)
			resp := SetTaskArchive(ctx, store, tc.ids, tc.archive)
			require.Equal(mt, tc.code, resp.Code)
			if tc.matched == 2 && len(tc.ids) == 3 {
				require.Contains(mt, resp.Msg, "仅确认归档 2/3")
			}
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, 2)
			require.Equal(mt, "aggregate", events[0].CommandName)
			require.Equal(mt, "update", events[1].CommandName)
			update := events[1].Command.Lookup("updates", "0").Document()
			for _, filter := range []bson.Raw{
				events[0].Command.Lookup("pipeline", "0", "$match").Document(),
				update.Lookup("q").Document(),
			} {
				var states []string
				require.NoError(mt, filter.Lookup("status", "$in").Unmarshal(&states))
				require.ElementsMatch(mt, []string{"SUCCESS", "COMPLETED", "PARTIAL", "FAILURE", "STOPPED", "REVOKED"}, states)
				guard := filter.Lookup("$expr", "$and").Array()
				require.Equal(mt, "$status", guard.Lookup("0", "$eq", "0", "$type").StringValue())
				require.Equal(mt, "string", guard.Lookup("0", "$eq", "1").StringValue())
				require.Equal(mt, "$archived", guard.Lookup("1", "$in", "0", "$type").StringValue())
				var allowedTypes []string
				require.NoError(mt, guard.Lookup("1", "$in", "1").Unmarshal(&allowedTypes))
				if tc.archive {
					require.True(mt, filter.Lookup("archived", "$ne").Boolean())
					require.ElementsMatch(mt, []string{"bool", "missing"}, allowedTypes)
				} else {
					require.True(mt, filter.Lookup("archived").Boolean())
					require.Equal(mt, []string{"bool"}, allowedTypes)
				}
			}
			set := update.Lookup("u", "$set").Document()
			require.Equal(mt, tc.archive, set.Lookup("archived").Boolean())
			require.Zero(mt, set.Lookup("status").Type)
			require.Zero(mt, set.Lookup("update_time").Type)
			// 计数与追加在同一条受条件保护的更新中，不能按请求数量另发审计写入。
			require.EqualValues(mt, 1, update.Lookup("u", "$inc", "archive_change_count").AsInt64())
			push := update.Lookup("u", "$push", "archive_changes").Document()
			require.EqualValues(mt, -50, push.Lookup("$slice").AsInt64())
			entries, err := push.Lookup("$each").Array().Values()
			require.NoError(mt, err)
			require.Len(mt, entries, 1)
			entry := entries[0].Document()
			fields, err := entry.Elements()
			require.NoError(mt, err)
			require.Len(mt, fields, 5)
			op := entry.Lookup("operation_id").ObjectID()
			require.False(mt, op.IsZero() || operations[op])
			operations[op] = true
			require.Equal(mt, "operator", entry.Lookup("actor_id").StringValue())
			require.Equal(mt, set.Lookup("archive_changed_at").DateTime(), entry.Lookup("at").DateTime())
			require.Equal(mt, !tc.archive, entry.Lookup("from_archived").Boolean())
			require.Equal(mt, tc.archive, entry.Lookup("to_archived").Boolean())
		}
	})
}

func archiveTestEvent(at time.Time, archived bool) bson.M {
	return bson.M{
		"operation_id": primitive.NewObjectID(), "actor_id": "private-operator", "at": at,
		"from_archived": !archived, "to_archived": archived,
	}
}

func TestTaskArchiveHistoryDetail(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("only detail includes recent events and never the actor or operation id", func(mt *mtest.T) {
		store := &svc.ServiceContext{MongoDB: mt.DB}
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		store.GetMainTaskModel()
		mt.ClearMockResponses()
		id := primitive.NewObjectID()
		at := time.Date(2026, 1, 2, 8, 0, 0, 0, time.FixedZone("local", 8*60*60))
		first := archiveTestEvent(at, true)
		doc := bson.D{
			{Key: "_id", Value: id}, {Key: "status", Value: "PARTIAL"},
			{Key: "archive_change_count", Value: int64(2)},
			{Key: "archive_changes", Value: bson.A{first, archiveTestEvent(at.Add(time.Minute), false)}},
		}
		read := mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, doc)
		mt.AddMockResponses(
			mtest.CreateSuccessResponse(bson.E{Key: "values", Value: bson.A{}}),
			mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, bson.D{{Key: "n", Value: 1}}), read, read,
		)
		list, err := NewMainTaskListLogic(mt.Context(), store).MainTaskList(&types.MainTaskListReq{})
		require.NoError(mt, err)
		require.Zero(mt, list.Code)
		require.Len(mt, list.List, 1)
		detail, err := NewMainTaskDetailLogic(mt.Context(), store).MainTaskDetail(&types.MainTaskDetailReq{Id: id.Hex()})
		require.NoError(mt, err)
		require.Zero(mt, detail.Code)
		body, err := json.Marshal(list.List[0])
		require.NoError(mt, err)
		require.NotContains(mt, string(body), "archiveHistory")
		body, err = json.Marshal(detail.Data.ArchiveHistory)
		require.NoError(mt, err)
		require.JSONEq(mt, `{"recordedCount":2,"truncated":false,"events":[
			{"at":"2026-01-02T00:01:00Z","fromArchived":true,"toArchived":false},
			{"at":"2026-01-02T00:00:00Z","fromArchived":false,"toArchived":true}
		]}`, string(body))
		raw, err := bson.Marshal(doc)
		require.NoError(mt, err)
		var task model.MainTask
		require.NoError(mt, bson.Unmarshal(raw, &task))
		for _, value := range []any{list, detail, task} {
			data, err := json.Marshal(value)
			require.NoError(mt, err)
			require.NotContains(mt, string(data), "private-operator")
			require.NotContains(mt, string(data), first["operation_id"].(primitive.ObjectID).Hex())
			require.NotContains(mt, string(data), "archive_changes")
		}
	})
}

func TestTaskArchiveHistoryBounds(t *testing.T) {
	decode := func(doc bson.M) *types.TaskArchiveHistory {
		t.Helper()
		raw, err := bson.Marshal(doc)
		require.NoError(t, err)
		var task model.MainTask
		require.NoError(t, bson.Unmarshal(raw, &task))
		return taskArchiveHistory(&task)
	}
	// Existing tasks must not acquire invalid zero-value BSON fields on an ordinary insert.
	blank, err := bson.Marshal(model.MainTask{})
	require.NoError(t, err)
	require.Zero(t, bson.Raw(blank).Lookup("archive_changes").Type)
	require.Zero(t, bson.Raw(blank).Lookup("archive_change_count").Type)
	old := decode(bson.M{"archived": true, "archive_changed_at": time.Now(), "archive_changed_by": "old"})
	require.False(t, old.Truncated)
	require.Zero(t, old.RecordedCount)
	require.Equal(t, []types.TaskArchiveEvent{}, old.Events)

	at := time.Now().UTC().Truncate(time.Second)
	entries := bson.A{}
	for i := range 50 {
		entries = append(entries, archiveTestEvent(at.Add(time.Duration(i)*time.Second), i%2 == 0))
	}
	for _, count := range []int{50, 51} {
		h := decode(bson.M{"archive_change_count": count, "archive_changes": entries})
		require.Equal(t, count > 50, h.Truncated)
		require.EqualValues(t, count, h.RecordedCount)
		require.Len(t, h.Events, 50)
		require.Equal(t, at.Add(49*time.Second).Format(time.RFC3339), h.Events[0].At)
	}
	bad := archiveTestEvent(at, false)
	bad["at"] = "unknown"
	for _, actor := range []any{nil, "", "　\t ", 1, bson.A{"operator"}} {
		missing := archiveTestEvent(at, true)
		if actor == nil {
			delete(missing, "actor_id")
		} else {
			missing["actor_id"] = actor
		}
		h := decode(bson.M{"archive_change_count": 2, "archive_changes": bson.A{missing, entries[1]}})
		require.True(t, h.Truncated)
		require.Equal(t, []types.TaskArchiveEvent{}, h.Events)
	}
	for _, doc := range []bson.M{
		{"archive_change_count": 3, "archive_changes": entries[:2]},
		{"archive_change_count": 1, "archive_changes": entries[:2]},
		{"archive_change_count": -1, "archive_changes": entries},
		{"archive_change_count": "bad", "archive_changes": entries},
		{"archive_change_count": 1, "archive_changes": "bad"},
		{"archive_change_count": 1, "archive_changes": bson.A{bad}},
		{"archive_change_count": 1, "archive_changes": bson.A{entries[0]}},
		{"archive_change_count": 2, "archive_changes": bson.A{entries[1], entries[1]}},
		{"archive_change_count": 2},
		{"archive_changes": entries},
	} {
		h := decode(doc)
		require.True(t, h.Truncated)
		require.Equal(t, []types.TaskArchiveEvent{}, h.Events)
	}
}

func TestRetryTaskResponseDistinguishesCreationFromStart(t *testing.T) {
	res := retryTaskResponse("new-id", errors.New("failure"))
	require.NotZero(t, res.Code)
	require.Equal(t, "new-id", res.Id)
	require.Contains(t, res.Msg, "启动结果未确认")
	ok := retryTaskResponse("new-id", nil)
	require.Zero(t, ok.Code)
	require.Equal(t, "new-id", ok.Id)
	require.NotContains(t, ok.Msg, "开始执行")
}
