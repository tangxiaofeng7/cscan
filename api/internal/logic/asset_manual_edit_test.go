package logic

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestManualAssetEditAudit(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("only persisted fields are reported", func(mt *mtest.T) {
		store := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
		defer store.QueryCache.Stop()
		ok := mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1})
		mt.AddMockResponses(ok, ok)
		store.GetAssetModel()
		store.GetAssetTargetMetaModel()
		mt.ClearMockResponses()
		l := NewAssetSaveLogic(mt.Context(), store)
		id := primitive.NewObjectID()
		before := mtest.CreateCursorResponse(0, "test.asset", mtest.FirstBatch, bson.D{
			{Key: "_id", Value: id}, {Key: "authority", Value: "sample.invalid:443"},
			{Key: "source", Value: "original"}, {Key: "business_task_id", Value: "kept"},
			{Key: "title", Value: "Before"}, {Key: "service", Value: "https"}, {Key: "is_http", Value: true},
			{Key: "labels", Value: bson.A{"B", "A"}}, {Key: "memo", Value: "keep"}, {Key: "color", Value: "blue"},
			{Key: "status", Value: "200"}, {Key: "server", Value: "unchanged"},
		})
		parse := func(fields string) *types.AssetSaveReq {
			r := httptest.NewRequest("POST", "/", strings.NewReader(`{"host":"sample.invalid","port":443,`+fields+`}`))
			r.Header.Set("Content-Type", "application/json")
			var req types.AssetSaveReq
			require.NoError(mt, httpx.Parse(r, &req))
			return &req
		}
		run := func(fields string, result bson.M, expected []model.FieldChange) bson.Raw {
			mt.ClearEvents()
			mt.AddMockResponses(before, mtest.CreateSuccessResponse(bson.E{Key: "value", Value: result}), ok, ok, ok)
			resp, err := l.AssetSave(parse(fields))
			require.NoError(mt, err)
			require.Zero(mt, resp.Code)
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, 5)
			require.Equal(mt, "asset", events[4].Command.Lookup("update").StringValue())
			require.Equal(mt, "", events[4].Command.Lookup("updates", "0", "u", "$unset", "pending_manual").StringValue())
			meta := events[3].Command.Lookup("updates", "0", "u").Document()
			require.Zero(mt, meta.Lookup("$set", "labels").Type)
			if strings.Contains(fields, "labels") {
				require.Equal(mt, "C", meta.Lookup("$addToSet", "labels", "$each", "0").StringValue())
			}
			write := events[1].Command
			require.True(mt, write.Lookup("new").Boolean())
			require.Equal(mt, id, write.Lookup("query", "_id").ObjectID())
			require.Equal(mt, "B", write.Lookup("query", "labels", "0").StringValue())
			set := write.Lookup("update", "$set").Document()
			for _, key := range []string{"source", "taskId", "business_task_id", "color", "labels"} {
				require.Zero(mt, set.Lookup(key).Type, key)
			}
			require.Equal(mt, "asset_history", events[2].Command.Lookup("insert").StringValue())
			var history model.AssetHistory
			require.NoError(mt, bson.Unmarshal(events[2].Command.Lookup("documents", "0").Document(), &history))
			require.Equal(mt, history.Id, set.Lookup("pending_manual", "_id").ObjectID())
			require.Nil(mt, history.ManualTarget)
			require.Equal(mt, "original", history.Source)
			require.Equal(mt, "kept", *history.BusinessTaskID)
			require.Equal(mt, expected, history.Changes)
			return write.Lookup("update").Document()
		}
		update := run(`"title":" After "`,
			bson.M{"title": "After", "service": "https", "memo": "keep", "labels": bson.A{"B", "A"}},
			[]model.FieldChange{{Field: "title", OldValue: "Before", NewValue: "After"}})
		require.Equal(mt, "After", update.Lookup("$set", "title").StringValue())
		for _, key := range []string{"memo", "is_http", "service"} {
			require.Zero(mt, update.Lookup("$set", key).Type)
		}
		require.Zero(mt, update.Lookup("$addToSet").Type)
		update = run(`"memo":"","protocol":"http","labels":["C","C","B"]`,
			bson.M{"title": "Before", "service": "http", "memo": "", "labels": bson.A{"B", "A", "C"}},
			[]model.FieldChange{
				{Field: "service", OldValue: "https", NewValue: "http"},
				{Field: "labels", OldValue: "A, B", NewValue: "A, B, C"},
				{Field: "memo", OldValue: "keep", NewValue: ""},
			})
		require.Empty(mt, update.Lookup("$set", "memo").StringValue())
		require.Equal(mt, "C", update.Lookup("$addToSet", "labels", "$each", "0").StringValue())

		for _, fields := range []string{`"title":"Before","labels":[]`, `"labels":["B","B"]`} {
			mt.ClearEvents()
			mt.AddMockResponses(before, ok)
			_, err := l.AssetSave(parse(fields))
			require.NoError(mt, err)
			require.Len(mt, mt.GetAllStartedEvents(), 2)
			require.Equal(mt, "asset_target_meta", mt.GetAllStartedEvents()[1].Command.Lookup("update").StringValue())
		}

		mt.ClearEvents()
		mt.AddMockResponses(before, mtest.CreateSuccessResponse(bson.E{Key: "value", Value: nil}))
		_, err := l.AssetSave(parse(`"title":"stale"`))
		var conflict *xerr.CodeError
		require.ErrorAs(mt, err, &conflict)
		require.Equal(mt, 409, conflict.Code)
		require.Len(mt, mt.GetAllStartedEvents(), 2)

		mt.ClearEvents()
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.asset", mtest.FirstBatch))
		_, err = l.AssetSave(parse(`"title":"deleted"`))
		require.ErrorAs(mt, err, &conflict)
		require.Equal(mt, 400, conflict.Code)
		require.Len(mt, mt.GetAllStartedEvents(), 1)

		mt.ClearEvents()
		mt.AddMockResponses(before, mtest.CreateSuccessResponse(bson.E{Key: "value", Value: bson.M{
			"title": "New", "service": "https", "memo": "keep", "labels": bson.A{"B", "A"},
		}}),
			mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "synthetic-history-private-text"}))
		_, err = l.AssetSave(parse(`"title":"New"`))
		require.ErrorAs(mt, err, &conflict)
		require.Contains(mt, conflict.Msg, "修改已保存")
		require.NotContains(mt, conflict.Msg, "synthetic-history-private-text")

		mt.ClearEvents()
		mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 13, Message: "read failed"}))
		_, err = l.AssetSave(parse(`"title":"unverified"`))
		require.Error(mt, err)
		require.Len(mt, mt.GetAllStartedEvents(), 1)
	})
}

func TestManualAssetLedgerSource(t *testing.T) {
	task := &model.MainTask{Id: primitive.NewObjectID(), TaskId: "old-id"}
	for _, row := range []struct {
		source string
		link   *string
		want   bool
	}{
		{"original", nil, false}, {"manual", nil, false}, {"import", nil, true},
		{"import", new(""), false}, {"manual", new("other"), false},
		{"original", new(task.Id.Hex()), true}, {"original", new("old-id"), true},
		{"import", new("old-id-2"), true}, {"import", new("old-id-next"), false},
	} {
		a := &model.Asset{Source: row.source, BusinessTaskID: row.link}
		require.Equal(t, row.want, manualAssetLedgerLink(a, task), "%+v", row)
	}
}

func TestManualAssetEditMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	store := &svc.ServiceContext{MongoDB: db, QueryCache: cache.NewLocalCache(time.Minute)}
	defer store.QueryCache.Stop()
	save := NewAssetSaveLogic(ctx, store)
	for _, name := range []string{"missing", "empty", "populated"} {
		t.Run(name, func(t *testing.T) {
			id := primitive.NewObjectID()
			host := name + ".invalid"
			row := bson.M{
				"_id": id, "host": host, "port": 443, "authority": host + ":443",
				"title": "Before", "memo": "keep", "source": "original", "service": "https",
				"is_http": true, "color": "blue", "taskId": "old-task", "business_task_id": "linked",
			}
			switch name {
			case "empty":
				row["labels"] = bson.A{}
			case "populated":
				row["labels"] = bson.A{"B", "A"}
			}
			_, err := db.Collection("asset").InsertOne(ctx, row)
			require.NoError(t, err)
			req := &types.AssetSaveReq{Host: host, Port: 443, Title: new(" After ")}
			for range 2 {
				resp, err := save.AssetSave(req)
				require.NoError(t, err)
				require.Zero(t, resp.Code)
			}
			var current bson.M
			require.NoError(t, db.Collection("asset").FindOne(ctx, bson.M{"_id": id}).Decode(&current))
			require.Equal(t, "After", current["title"])
			for _, key := range []string{"source", "memo", "service", "is_http", "color", "taskId", "business_task_id", "labels"} {
				require.Equal(t, row[key], current[key], key)
			}
			if name == "missing" {
				require.NotContains(t, current, "labels")
			}
			history, total, err := store.GetAssetHistoryModel().FieldChangesPage(ctx, id.Hex(), 1, 20)
			require.NoError(t, err)
			require.EqualValues(t, 1, total)
			require.Len(t, history, 1)
			require.Equal(t, "Before", history[0].Title)
			require.Equal(t, "keep", history[0].Memo)
			require.Equal(t, "original", history[0].Source)
			require.Equal(t, []model.FieldChange{{Field: "title", OldValue: "Before", NewValue: "After"}}, history[0].Changes)
		})
	}
}
