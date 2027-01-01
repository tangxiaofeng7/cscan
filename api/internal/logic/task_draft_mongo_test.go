package logic

import (
	"context"
	"net"
	"strconv"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Both editors load the same revision before either can rename the record.
// Only opt in with a disposable local database. No application config is read.
func TestMainTaskDraftConcurrentMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	name := "cscan_test_drafts_" + primitive.NewObjectID().Hex()
	editors := make([]*svc.ServiceContext, 2)
	for i := range editors {
		client, err := mongo.Connect(ctx, options.Client().
			ApplyURI("mongodb://"+net.JoinHostPort("127.0.0.1", port)).SetDirect(true))
		require.NoError(t, err)
		defer client.Disconnect(ctx)
		editors[i] = &svc.ServiceContext{MongoDB: client.Database(name)}
	}
	db := editors[0].MongoDB
	defer func() { require.NoError(t, db.Drop(ctx)) }()
	id := primitive.NewObjectID()
	records := db.Collection("maintask")
	// Legacy drafts have no draft_revision field yet.
	_, err := records.InsertOne(ctx, bson.M{
		"_id": id, "name": "original", "status": "CREATED",
		"org_id": "group-a", "tags": bson.A{"retained"}, "legacy_note": "unchanged",
	})
	require.NoError(t, err)
	type outcome struct {
		name string
		res  *types.BaseResp
		err  error
	}
	for rev := int64(0); rev < 5; rev++ {
		before, err := records.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		rejected, err := NewMainTaskUpdateLogic(ctx, editors[1]).MainTaskUpdate(&types.MainTaskUpdateReq{
			Id: id.Hex(), Name: "missing-revision",
		})
		require.NoError(t, err)
		require.Equal(t, 409, rejected.Code)
		after, err := records.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		require.Equal(t, before, after)
		var requests [2]types.MainTaskUpdateReq
		for i, editor := range editors {
			detail, err := NewMainTaskDetailLogic(ctx, editor).MainTaskDetail(&types.MainTaskDetailReq{Id: id.Hex()})
			require.NoError(t, err)
			require.Zero(t, detail.Code)
			require.NotNil(t, detail.Data.DraftRevision)
			require.Equal(t, rev, *detail.Data.DraftRevision)
			requests[i] = types.MainTaskUpdateReq{
				Id: id.Hex(), Name: "revision-" + strconv.FormatInt(rev, 10) + "-" + strconv.Itoa(i),
				DraftRevision: detail.Data.DraftRevision,
			}
		}
		begin := make(chan struct{})
		results := make(chan outcome, len(editors))
		for i := range editors {
			go func(index int) {
				<-begin
				req := requests[index]
				res, err := NewMainTaskUpdateLogic(ctx, editors[index]).MainTaskUpdate(&req)
				results <- outcome{req.Name, res, err}
			}(i)
		}
		close(begin)
		first, second := <-results, <-results
		require.NoError(t, first.err)
		require.NoError(t, second.err)
		require.NotNil(t, first.res)
		require.NotNil(t, second.res)
		if first.res.Code != 0 {
			first, second = second, first
		}
		require.Zero(t, first.res.Code)
		require.Equal(t, 409, second.res.Code)
		var saved bson.M
		require.NoError(t, records.FindOne(ctx, bson.M{"_id": id}).Decode(&saved))
		require.Equal(t, first.name, saved["name"])
		require.EqualValues(t, rev+1, saved["draft_revision"])
		require.Equal(t, "CREATED", saved["status"])
		require.Equal(t, "group-a", saved["org_id"])
		require.Equal(t, bson.A{"retained"}, saved["tags"])
		require.Equal(t, "unchanged", saved["legacy_note"])
	}

	// 清空标签不会清空名称或旧文档的自定义字段。
	revision := int64(5)
	var before bson.M
	require.NoError(t, records.FindOne(ctx, bson.M{"_id": id}).Decode(&before))
	resp, err := NewMainTaskUpdateLogic(ctx, editors[0]).MainTaskUpdate(&types.MainTaskUpdateReq{
		Id: id.Hex(), DraftRevision: &revision, Tags: []string{},
	})
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	var cleared bson.M
	require.NoError(t, records.FindOne(ctx, bson.M{"_id": id}).Decode(&cleared))
	require.Equal(t, bson.A{}, cleared["tags"])
	require.EqualValues(t, revision+1, cleared["draft_revision"])
	for _, field := range []string{"name", "status", "legacy_note", "org_id"} {
		require.Equal(t, before[field], cleared[field], field)
	}

	// 初次读取之后的状态变化、归档或损坏字段，不得被旧草稿覆盖。
	for _, fields := range []bson.M{
		{"status": "SUCCESS"}, {"status": bson.A{"CREATED"}},
		{"archived": true}, {"archived": 0}, {"archived": nil}, {"archived": bson.A{false}},
		{"draft_revision": float64(0)}, {"draft_revision": bson.A{0}}, {"draft_revision": nil},
	} {
		other := primitive.NewObjectID()
		doc := bson.M{"_id": other, "status": "CREATED", "name": "original", "task_id": other.Hex()}
		for key, value := range fields {
			doc[key] = value
		}
		_, err = records.InsertOne(ctx, doc)
		require.NoError(t, err)
		matched, err := editors[1].GetMainTaskModel().UpdateDraft(ctx, other, 0, bson.M{"name": "renamed"})
		require.NoError(t, err)
		require.False(t, matched, "fields=%v", fields)
		var saved bson.M
		require.NoError(t, records.FindOne(ctx, bson.M{"_id": other}).Decode(&saved))
		require.Equal(t, "original", saved["name"])
		require.NotContains(t, saved, "update_time")
	}
}
