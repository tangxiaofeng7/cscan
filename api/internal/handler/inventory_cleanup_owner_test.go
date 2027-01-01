package handler

import (
	"net/http"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredInventoryCleanupOwnershipMongo(t *testing.T) {
	const path = "/api/v1/asset/target/delete/review"
	t.Run("address labeled as domain", func(t *testing.T) {
		a := newManagementAPI(t)
		ctx, db := t.Context(), a.s.MongoDB
		_, admin := a.account(t, "archive-type", model.RoleSuperadmin)
		const id = "domain:192.0.2.41"
		_, err := db.Collection("asset_target_meta").InsertOne(ctx, bson.M{"_id": id})
		require.NoError(t, err)
		_, err = db.Collection("asset").InsertOne(ctx, bson.M{"host": "192.0.2.41"})
		require.NoError(t, err)
		var resp types.AssetTargetDeleteResp
		req := types.AssetTargetDeleteReq{TargetId: id, Preview: true, DeleteAssets: true}
		a.check(t, admin, http.MethodPost, path, req, http.StatusOK, 409, &resp)
		t.Logf("POST %s http=200 business=%d", path, resp.Code)
		require.Empty(t, resp.PreviewID)
		require.Empty(t, resp.Results)
	})
	t.Run("missing identity", func(t *testing.T) {
		a := newManagementAPI(t)
		ctx, db := t.Context(), a.s.MongoDB
		_, admin := a.account(t, "archive-guard", model.RoleSuperadmin)
		const id = "domain:broken.invalid"
		_, err := db.Collection("asset_target_meta").InsertOne(ctx, bson.M{"_id": id, "archived": false})
		require.NoError(t, err)
		rows := db.Collection("asset")
		_, err = rows.InsertMany(ctx, []any{
			bson.M{"_id": primitive.NilObjectID, "host": "broken.invalid"},
			bson.M{"host": "broken.invalid"},
		})
		require.NoError(t, err)
		var resp types.AssetTargetDeleteResp
		req := types.AssetTargetDeleteReq{TargetId: id, Preview: true, DeleteAssets: true}
		a.check(t, admin, http.MethodPost, path, req, http.StatusOK, 500, &resp)
		t.Logf("POST %s http=200 business=%d", path, resp.Code)
		require.Empty(t, resp.PreviewID)
		require.Equal(t, "failed", resp.Results["asset"].State)
		count, err := rows.CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.EqualValues(t, 2, count)
	})
	for _, tc := range []struct{ kind, value string }{
		{"domain", "review.invalid"},
		{"ip", "192.0.2.43"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			a := newManagementAPI(t)
			ctx, db := t.Context(), a.s.MongoDB
			_, admin := a.account(t, "archive-manager", model.RoleSuperadmin)
			id := tc.kind + ":" + tc.value
			meta := db.Collection("asset_target_meta")
			_, err := meta.InsertOne(ctx, bson.M{"_id": id, "target_type": tc.kind, "target_value": tc.value, "archived": false})
			require.NoError(t, err)
			check := func(req types.AssetTargetDeleteReq, code int) types.AssetTargetDeleteResp {
				t.Helper()
				var resp types.AssetTargetDeleteResp
				a.check(t, admin, http.MethodPost, path, req, http.StatusOK, code, &resp)
				t.Logf("POST %s http=200 business=%d", path, resp.Code)
				return resp
			}
			names := []string{"asset", "vul", "dirscan_result", "jsfinder"}
			snapshot := func() map[string][]bson.Raw {
				t.Helper()
				state := make(map[string][]bson.Raw)
				for _, name := range names {
					cur, err := db.Collection(name).Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
					require.NoError(t, err)
					var rows []bson.Raw
					require.NoError(t, cur.All(ctx, &rows))
					state[name] = rows
				}
				return state
			}
			for _, name := range names {
				_, err := db.Collection(name).InsertMany(ctx, []any{
					bson.M{"host": bson.A{tc.value, "other.invalid"}, "memo": "shared"},
					bson.M{"host": tc.value, "domain": bson.A{"", "other.invalid"}},
					bson.M{"host": tc.value, "domain": bson.A{tc.value, "other.invalid"}},
					bson.M{"host": tc.value, "domain": bson.A{nil}},
				})
				require.NoError(t, err)
			}
			shared := snapshot()
			key := primitive.NewObjectID()
			for _, name := range names {
				_, err := db.Collection(name).InsertMany(ctx, []any{
					bson.M{"_id": key, "host": tc.value},
					bson.M{"host": tc.value, "domain": nil},
					bson.M{"host": tc.value, "domain": ""},
					bson.M{"host": tc.value, "domain": tc.value},
				})
				require.NoError(t, err)
			}
			preview := types.AssetTargetDeleteReq{TargetId: id, Preview: true, DeleteAssets: true}
			resp := check(preview, 0)
			require.EqualValues(t, 16, resp.SharedCount)
			confirm := types.AssetTargetDeleteReq{TargetId: id, Confirm: true, DeleteAssets: true,
				PreviewID: resp.PreviewID, Expected: map[string]int64{"shared": resp.SharedCount}}
			for _, name := range names {
				require.Equal(t, types.InventoryCleanupResult{State: "pending", Count: 4}, resp.Results[name])
				confirm.Expected[name] = 4
			}
			coll := db.Collection("jsfinder")
			_, err = coll.UpdateByID(ctx, key, bson.M{"$set": bson.M{"domain": bson.A{"", "other.invalid"}}})
			require.NoError(t, err)
			before := snapshot()
			check(confirm, 409)
			require.Equal(t, before, snapshot())
			require.NoError(t, meta.FindOne(ctx, bson.M{"_id": id, "archived": false}).Err())
			_, err = coll.UpdateByID(ctx, key, bson.M{"$unset": bson.M{"domain": ""}})
			require.NoError(t, err)
			done := check(confirm, 0)
			for _, name := range names {
				require.Equal(t, types.InventoryCleanupResult{State: "success", Count: 4}, done.Results[name])
			}
			require.Equal(t, shared, snapshot())
			require.NoError(t, meta.FindOne(ctx, bson.M{"_id": id, "archived": true}).Err())
		})
	}
}
