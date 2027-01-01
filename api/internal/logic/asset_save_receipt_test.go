package logic

import (
	"context"
	"sync/atomic"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestInventoryManualSaveRecoveryMongo(t *testing.T) {
	for _, op := range []string{"create", "edit"} {
		for _, blocked := range []string{"asset_history", "asset_target_meta"} {
			t.Run(op+"/"+blocked, func(t *testing.T) {
				ctx := t.Context()
				s := newTestSvcCtxDB(t)
				db := s.MongoDB
				require.NoError(t, db.CreateCollection(ctx, blocked, options.CreateCollection().SetValidator(bson.M{"blocked": true})))
				const host = "192.0.2.32"
				const address = host + ":443"
				parent := "ip:" + host
				if op == "edit" {
					parent = "domain:example.org"
					require.NoError(t, s.GetAssetModel().Insert(ctx, &model.Asset{
						Host: host, Port: 443, Authority: address, Domain: "www.example.org", Title: "Before", Labels: []string{"original"},
					}))
				}
				req := &types.AssetSaveReq{Host: host, Port: 443, Protocol: new("https"), Title: new("After"), Memo: new("memo"), Labels: []string{"added", "added"}}
				save := NewAssetSaveLogic(ctx, s)
				s.QueryCache.Set("asset_stat", 1)
				_, err := save.AssetSave(req)
				require.Error(t, err)
				require.False(t, s.QueryCache.Exists("asset_stat"))
				var stored struct {
					ID      primitive.ObjectID  `bson:"_id"`
					Pending *model.AssetHistory `bson:"pending_manual"`
				}
				assets := db.Collection("asset")
				require.NoError(t, assets.FindOne(ctx, bson.M{"authority": address, "title": "After"}).Decode(&stored))
				require.NotNil(t, stored.Pending)
				require.Equal(t, stored.ID.Hex(), stored.Pending.AssetId)
				require.False(t, stored.Pending.Id.IsZero())
				reply, err := NewAssetDeleteLogic(ctx, s).AssetDelete(&types.AssetDeleteReq{Id: stored.ID.Hex()})
				require.NoError(t, err)
				require.Equal(t, 409, reply.Code)
				_, err = save.AssetSave(req)
				require.Error(t, err)
				require.NoError(t, db.RunCommand(ctx, bson.D{
					{Key: "collMod", Value: blocked}, {Key: "validator", Value: bson.M{}},
				}).Err())
				// A later label request must finish the previous save, even if the
				// requested label already exists. Do not depend on the original form.
				add, err := NewAssetAddLabelLogic(ctx, s).AssetAddLabel(&types.AssetAddLabelReq{Id: stored.ID.Hex(), Label: "added"})
				require.NoError(t, err)
				require.Zero(t, add.Code)
				require.NoError(t, assets.FindOne(ctx, bson.M{"_id": stored.ID, "pending_manual": bson.M{"$exists": false}}).Err())
				meta := db.Collection("asset_target_meta")
				require.NoError(t, meta.FindOne(ctx, bson.M{"_id": parent, "labels": bson.A{"added"}}).Err())
				n, err := meta.CountDocuments(ctx, bson.M{})
				require.NoError(t, err)
				require.EqualValues(t, 1, n)
				res, err := save.AssetSave(req)
				require.NoError(t, err)
				require.Zero(t, res.Code)
				history, err := s.GetAssetHistoryModel().FindByAssetId(ctx, stored.ID.Hex(), 0)
				require.NoError(t, err)
				require.Len(t, history, 1)
				require.Equal(t, stored.Pending.Id, history[0].Id)
				require.Equal(t, stored.Pending.CreateTime, history[0].CreateTime)
				if op == "edit" {
					require.Equal(t, "Before", history[0].Title)
					require.Equal(t, []string{"original"}, history[0].Labels)
					require.Len(t, history[0].Changes, 4)
				} else {
					require.Equal(t, "After", history[0].Title)
					require.Equal(t, []string{"added"}, history[0].Labels)
					require.Empty(t, history[0].Changes)
				}
			})
		}
	}
}

func TestInventoryManualCreateInterleavingMongo(t *testing.T) {
	ctx := t.Context()
	s := newTestSvcCtxDB(t)
	coll := s.MongoDB.Collection("asset")
	const host = "create.invalid"
	row := bson.M{"_id": primitive.NewObjectID(), "host": host, "authority": host + ":443", "port": 443, "title": "preserve", "memo": "original"}
	var inserted atomic.Bool
	monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
		if e.CommandName != "update" && e.CommandName != "findAndModify" {
			return
		}
		if e.Command.Lookup(e.CommandName).StringValue() == "asset" && inserted.CompareAndSwap(false, true) {
			_, err := coll.InsertOne(ctx, row)
			require.NoError(t, err)
		}
	}}
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
	require.NoError(t, err)
	defer func() { require.NoError(t, client.Disconnect(ctx)) }()
	writer := &svc.ServiceContext{MongoDB: client.Database(s.MongoDB.Name()), QueryCache: s.QueryCache}
	_, err = NewAssetSaveLogic(ctx, writer).AssetSave(&types.AssetSaveReq{
		Host: host, Port: 443, Title: new("changed"), Protocol: new("https"), Labels: []string{}, Memo: new("new"),
	})
	require.True(t, inserted.Load())
	var conflict *xerr.CodeError
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, 409, conflict.Code)
	require.NoError(t, coll.FindOne(ctx, row).Err())
	for name, want := range map[string]int64{"asset": 1, "asset_history": 0, "asset_target_meta": 0} {
		n, err := s.MongoDB.Collection(name).CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.Equal(t, want, n)
	}
}
