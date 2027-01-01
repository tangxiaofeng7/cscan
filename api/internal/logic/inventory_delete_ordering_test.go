package logic

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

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

// A separate client commits a change just as the reviewed delete is sent.
func TestInventoryDeleteOrderingMongo(t *testing.T) {
	for _, action := range []string{"app", "icon", "single", "batch", "archive"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			s := newTestSvcCtxDB(t)
			coll := s.MongoDB.Collection("asset")
			id, other := primitive.NewObjectID(), primitive.NewObjectID()
			const host = "192.0.2.17"
			const target = "ip:192.0.2.17"
			_, err := coll.InsertOne(ctx, bson.M{"_id": id, "host": host, "app": bson.A{"Alpha"}, "icon_hash": "a"})
			require.NoError(t, err)
			if action == "batch" {
				_, err = coll.InsertOne(ctx, bson.M{"_id": other, "host": "other.invalid"})
				require.NoError(t, err)
			}
			var changed atomic.Bool
			monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
				if e.CommandName != "delete" || e.Command.Lookup("delete").StringValue() != "asset" || !changed.CompareAndSwap(false, true) {
					return
				}
				if action == "app" || action == "icon" {
					_, err := coll.InsertOne(ctx, bson.M{"_id": other, "host": "late.invalid", "app": bson.A{"Alpha"}, "icon_hash": "a"})
					require.NoError(t, err)
					return
				}
				_, err := coll.UpdateByID(ctx, id, bson.M{"$set": bson.M{"pending_observation": bson.M{"assetId": id.Hex()}}})
				require.NoError(t, err)
			}}
			client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
			require.NoError(t, err)
			defer func() { require.NoError(t, client.Disconnect(ctx)) }()
			writer := &svc.ServiceContext{MongoDB: client.Database(s.MongoDB.Name()), QueryCache: s.QueryCache}
			s.QueryCache.Set("asset_stat", 1)
			var reply *types.BaseResp
			switch action {
			case "app":
				reply, err = NewAppListLogic(ctx, writer).AppBatchDelete(&types.AppBatchDeleteReq{Ids: []string{"Alpha"}})
			case "icon":
				reply, err = NewIconListLogic(ctx, writer).IconBatchDelete(&types.IconBatchDeleteReq{Ids: []string{"a"}})
			case "single":
				reply, err = NewAssetDeleteLogic(ctx, writer).AssetDelete(&types.AssetDeleteReq{Id: id.Hex()})
			case "batch":
				reply, err = NewAssetBatchDeleteLogic(ctx, writer).AssetBatchDelete(&types.AssetBatchDeleteReq{Ids: []string{id.Hex(), other.Hex()}})
			case "archive":
				meta := s.MongoDB.Collection("asset_target_meta")
				_, err = meta.InsertOne(ctx, bson.M{"_id": target, "target_type": "ip", "target_value": host})
				require.NoError(t, err)
				related := s.MongoDB.Collection("jsfinder")
				_, err = related.InsertOne(ctx, bson.M{"_id": other, "host": host})
				require.NoError(t, err)
				l := NewAssetTargetDeleteLogic(ctx, writer)
				preview, err := l.AssetTargetDelete(&types.AssetTargetDeleteReq{TargetId: target, Preview: true, DeleteAssets: true})
				require.NoError(t, err)
				require.Zero(t, preview.Code)
				require.EqualValues(t, 1, preview.Results["jsfinder"].Count)
				expected := map[string]int64{"shared": preview.SharedCount}
				for name, result := range preview.Results {
					expected[name] = result.Count
				}
				res, err := l.AssetTargetDelete(&types.AssetTargetDeleteReq{
					TargetId: target, Confirm: true, DeleteAssets: true, PreviewID: preview.PreviewID, Expected: expected,
				})
				require.NoError(t, err)
				require.Equal(t, 409, res.Code)
				require.Zero(t, res.DeletedCount)
				require.NotContains(t, res.Results, "jsfinder")
				require.NoError(t, related.FindOne(ctx, bson.M{"_id": other}).Err())
				require.NoError(t, meta.FindOne(ctx, bson.M{"_id": target, "archived": bson.M{"$ne": true}}).Err())
			}
			require.NoError(t, err)
			require.True(t, changed.Load())
			count, err := coll.CountDocuments(ctx, bson.M{})
			require.NoError(t, err)
			require.EqualValues(t, 1, count)
			if action == "app" || action == "icon" {
				require.Zero(t, reply.Code)
				require.NoError(t, coll.FindOne(ctx, bson.M{"_id": other}).Err())
			} else {
				require.NoError(t, coll.FindOne(ctx, bson.M{"_id": id, "pending_observation.assetId": id.Hex()}).Err())
				if action != "archive" {
					require.Equal(t, 409, reply.Code)
				}
				if action == "batch" {
					require.Contains(t, reply.Msg, "实际删除 1 条")
				}
			}
			if action != "single" {
				require.False(t, s.QueryCache.Exists("asset_stat"))
			}
		})
	}
}

func TestInventoryArchiveAmbiguousHostMongo(t *testing.T) {
	for _, field := range []string{"host", "domain"} {
		t.Run(field, func(t *testing.T) {
			ctx, db := t.Context(), testdb.Open(t)
			const host = "reviewed.invalid"
			target := model.EncodeTargetID(model.AssetTargetTypeDomain, host)
			meta := db.Collection("asset_target_meta")
			_, err := meta.InsertOne(ctx, bson.M{"_id": target, "target_type": "domain", "target_value": host, "archived": false})
			require.NoError(t, err)
			assets := db.Collection("asset")
			id := primitive.NewObjectID()
			row := bson.M{"_id": id, "host": host, "domain": host}
			_, err = assets.InsertOne(ctx, row)
			require.NoError(t, err)

			// MongoDB can match the original value inside an array. Change it
			// after confirmation reads so only the delete filter can protect it.
			ambiguous := bson.A{host, "unrelated.invalid"}
			var changed atomic.Bool
			monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
				if e.CommandName != "delete" || e.Command.Lookup("delete").StringValue() != assets.Name() || !changed.CompareAndSwap(false, true) {
					return
				}
				update, err := assets.UpdateByID(ctx, id, bson.M{"$set": bson.M{field: ambiguous}})
				require.NoError(t, err)
				require.EqualValues(t, 1, update.ModifiedCount)
			}}
			client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
			require.NoError(t, err)
			defer func() { require.NoError(t, client.Disconnect(ctx)) }()
			l := NewAssetTargetDeleteLogic(ctx, &svc.ServiceContext{MongoDB: client.Database(db.Name())})
			confirm := archiveCleanupPreview(t, l, target)
			require.EqualValues(t, 1, confirm.Expected["asset"])
			require.False(t, changed.Load())
			result, err := l.AssetTargetDelete(confirm)
			require.NoError(t, err)
			require.True(t, changed.Load())
			require.Equal(t, 409, result.Code)
			require.Zero(t, result.DeletedCount)
			require.Equal(t, types.InventoryCleanupResult{State: "failed"}, result.Results["asset"])
			require.NotContains(t, result.Results, "target")
			var after bson.M
			require.NoError(t, assets.FindOne(ctx, bson.M{"_id": id}).Decode(&after))
			row[field] = ambiguous
			require.Equal(t, row, after)
			require.NoError(t, meta.FindOne(ctx, bson.M{"_id": target, "archived": false}).Err())
		})
	}
}

func TestInventoryGroupOrderingMongo(t *testing.T) {
	for _, group := range []string{"domain", "ip"} {
		for _, change := range []string{"reassigned", "departed", "joined", "invalid-owner"} {
			t.Run(group+"/"+change, func(t *testing.T) {
				s := newTestSvcCtxDB(t)
				ctx := t.Context()
				coll := s.MongoDB.Collection("asset")
				id, second, late := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
				a, b := primitive.NewObjectID().Hex(), primitive.NewObjectID().Hex()
				host, other := "a.invalid", "b.invalid"
				if group == "ip" {
					host, other = "192.0.2.9", "192.0.2.10"
				}
				row := bson.M{"_id": id, "host": host, "category": "domain", "org_id": a}
				if change == "invalid-owner" {
					row["org_id"] = bson.A{a}
				}
				_, err := coll.InsertMany(ctx, []any{row,
					bson.M{"_id": second, "host": other, "category": "domain", "org_id": a}})
				require.NoError(t, err)
				var changed atomic.Bool
				monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
					if changed.Load() || e.Command.Lookup(e.CommandName).Type != bson.TypeString ||
						e.Command.Lookup(e.CommandName).StringValue() != "asset" {
						return
					}
					switch change {
					case "reassigned":
						if e.CommandName != "delete" {
							return
						}
						_, err := coll.UpdateByID(ctx, id, bson.M{"$set": bson.M{"org_id": b}})
						require.NoError(t, err)
					case "departed":
						// Remove a selected group immediately before the membership read.
						if e.Command.Lookup("key").String() != `"_id"` && e.Command.Lookup("projection", "org_id").Type == 0 {
							return
						}
						_, err := coll.DeleteOne(ctx, bson.M{"_id": second})
						require.NoError(t, err)
					case "joined":
						if group == "domain" && e.CommandName != "aggregate" || group == "ip" && e.CommandName != "distinct" {
							return
						}
						_, err := coll.InsertOne(ctx, bson.M{"_id": late, "host": host, "category": "domain", "org_id": a})
						require.NoError(t, err)
					default:
						return
					}
					changed.Store(true)
				}}
				client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
				require.NoError(t, err)
				defer func() { require.NoError(t, client.Disconnect(ctx)) }()
				writer := &svc.ServiceContext{MongoDB: client.Database(s.MongoDB.Name()), QueryCache: s.QueryCache}
				var res *types.BaseResp
				if group == "domain" {
					res, err = NewDomainLogic(ctx, writer).DomainBatchDelete(&types.DomainBatchDeleteReq{Ids: []string{id.Hex(), second.Hex()}})
				} else {
					res, err = NewIPLogic(ctx, writer).IPBatchDelete(&types.IPBatchDeleteReq{IPs: []string{host, other}})
				}
				require.NoError(t, err)
				require.Equal(t, change != "invalid-owner", changed.Load())
				switch change {
				case "joined":
					require.Zero(t, res.Code)
					require.NoError(t, coll.FindOne(ctx, bson.M{"_id": late}).Err())
				case "departed":
					require.Equal(t, 404, res.Code)
					require.NoError(t, coll.FindOne(ctx, row).Err())
				case "reassigned":
					require.Equal(t, 409, res.Code)
					require.NoError(t, coll.FindOne(ctx, bson.M{"_id": id, "org_id": b}).Err())
				case "invalid-owner":
					require.Equal(t, 409, res.Code)
					n, err := coll.CountDocuments(ctx, bson.M{})
					require.NoError(t, err)
					require.EqualValues(t, 2, n)
				}
			})
		}
	}
}

func TestInventoryDeleteHistoryCompletedDuringCheckMongo(t *testing.T) {
	for _, action := range []string{"single", "batch"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			s := newTestSvcCtxDB(t)
			coll := s.MongoDB.Collection("asset")
			id, other := primitive.NewObjectID(), primitive.NewObjectID()
			_, err := coll.InsertMany(ctx, []any{
				bson.M{"_id": id, "pending_import": bson.M{}},
				bson.M{"_id": other},
			})
			require.NoError(t, err)
			var completed atomic.Bool
			monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
				if e.CommandName == "find" && e.Command.Lookup("find").StringValue() == "asset" && completed.CompareAndSwap(false, true) {
					_, err := coll.UpdateByID(ctx, id, bson.M{"$unset": bson.M{"pending_import": ""}})
					require.NoError(t, err)
				}
			}}
			client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
			require.NoError(t, err)
			defer func() { require.NoError(t, client.Disconnect(ctx)) }()
			writer := &svc.ServiceContext{MongoDB: client.Database(s.MongoDB.Name()), QueryCache: s.QueryCache}
			ids := []string{id.Hex()}
			if action == "batch" {
				ids = append(ids, other.Hex())
			}
			reply := deleteAssetSelection(ctx, writer, ids, bson.M{}, "资产")
			require.True(t, completed.Load())
			require.Equal(t, 409, reply.Code)
			require.Contains(t, reply.Msg, "变化")
			n, err := coll.CountDocuments(ctx, bson.M{"pending_import": bson.M{"$exists": false}})
			require.NoError(t, err)
			require.EqualValues(t, 2, n)
		})
	}
}

func TestInventoryDeleteLegacyMarkersMongo(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	domains := NewDomainLogic(ctx, s)
	coll := s.MongoDB.Collection("asset")
	for _, action := range []string{"single", "batch"} {
		for _, tc := range []struct {
			name   string
			marker bson.M
			code   int
		}{
			{"absent", bson.M{}, 0},
			{"null", bson.M{"pending_import": nil, "pending_observation": nil}, 0},
			{"array", bson.M{"pending_import": bson.A{nil}}, 409},
			{"string", bson.M{"pending_observation": "legacy"}, 409},
			{"nested", bson.M{"pending_import": bson.M{"assetId": bson.A{}}}, 409},
		} {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				id := primitive.NewObjectID()
				row := tc.marker
				row["_id"], row["category"], row["host"] = id, "domain", id.Hex()+".invalid"
				_, err := coll.InsertOne(ctx, row)
				require.NoError(t, err)
				var reply *types.BaseResp
				if action == "single" {
					reply, err = domains.DomainDelete(&types.DomainDeleteReq{Id: id.Hex()})
				} else {
					reply, err = domains.DomainBatchDelete(&types.DomainBatchDeleteReq{Ids: []string{id.Hex()}})
				}
				require.NoError(t, err)
				require.Equal(t, tc.code, reply.Code)
				if tc.code == 0 {
					require.ErrorIs(t, coll.FindOne(ctx, bson.M{"_id": id}).Err(), mongo.ErrNoDocuments)
				} else {
					require.Contains(t, reply.Msg, "待补")
					require.NoError(t, coll.FindOne(ctx, row).Err())
				}
			})
		}
	}
}

func TestInventoryDeleteWhileHistoryPendingMongo(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	store := model.NewOrganizationModel(s.MongoDB)
	org := &model.Organization{Name: "Ledger"}
	require.NoError(t, store.Insert(ctx, org))
	row := &model.Asset{Source: "import", OrgId: org.Id.Hex(), Host: "ledger.invalid", Domain: "ledger.invalid",
		Authority: "ledger.invalid:443", Port: 443, CreateTime: time.Now()}
	assets := s.GetAssetModel()
	saved, err := assets.InsertPendingImport(ctx, row, "")
	require.NoError(t, err)
	require.NotNil(t, saved.PendingImport)
	remove := NewAssetDeleteLogic(ctx, s)
	req := &types.AssetDeleteReq{Id: saved.Id.Hex()}
	s.QueryCache.Set("asset_stat", 1)
	result, err := remove.AssetDelete(req)
	require.NoError(t, err)
	require.Equal(t, 409, result.Code)
	require.True(t, s.QueryCache.Exists("asset_stat"))
	require.ErrorIs(t, store.Delete(ctx, org.Id.Hex()), model.ErrOrganizationInUse)
	first := saved.PendingImport
	require.NoError(t, s.GetAssetHistoryModel().EnsureImportHistory(ctx, first))
	require.NoError(t, s.GetAssetTargetMetaModel().EnsureForAsset(ctx, first.Host, first.Domain, nil))
	require.NoError(t, assets.CompleteImport(ctx, saved))
	result, err = remove.AssetDelete(req)
	require.NoError(t, err)
	require.Zero(t, result.Code)
	require.False(t, s.QueryCache.Exists("asset_stat"))
	refs, err := store.ReferenceCounts(ctx, org)
	require.NoError(t, err)
	require.Zero(t, refs["assets"])
	require.EqualValues(t, 1, refs["history"])
	require.ErrorIs(t, store.Delete(ctx, org.Id.Hex()), model.ErrOrganizationInUse)
}
