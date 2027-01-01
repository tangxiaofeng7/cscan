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

func TestInventoryDeleteReceiptsMongo(t *testing.T) {
	api := newManagementAPI(t)
	ctx := t.Context()
	_, admin := api.account(t, "inventory-manager", model.RoleSuperadmin)
	require.NoError(t, api.s.RoleModel.Insert(ctx, &model.Role{Name: "inventory-none", MenuPaths: []string{"/dashboard"}}))
	_, viewer := api.account(t, "inventory-reader", "inventory-none")
	coll := api.s.MongoDB.Collection("asset")
	snapshot := func(t *testing.T) []bson.Raw {
		t.Helper()
		cursor, err := coll.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var rows []bson.Raw
		require.NoError(t, cursor.All(ctx, &rows))
		return rows
	}
	for _, field := range []string{"pending_import", "pending_observation", "pending_manual"} {
		for _, op := range []string{
			"delete", "batchDelete", "site/delete", "site/batchDelete", "domain/delete",
			"domain/batchDelete", "ip/delete", "ip/batchDelete", "app/batchDelete", "icon/batchDelete",
		} {
			t.Run(field+"/"+op, func(t *testing.T) {
				id := primitive.NewObjectID()
				second := primitive.NewObjectID()
				key := id.Hex()
				host := key + ".invalid"
				address := "192.0.2.1"
				if field == "pending_observation" {
					address = "192.0.2.2"
				}
				pending := bson.M{"_id": primitive.NewObjectID(), "assetId": key, "org_id": primitive.NewObjectID().Hex()}
				first := bson.M{"_id": id, "host": host, "category": "domain", "is_http": true, "app": bson.A{key}, "icon_hash": key, field: pending}
				other := bson.M{"_id": second, "host": host, "category": "domain", "is_http": true, "app": bson.A{key}, "icon_hash": key}
				args := bson.M{"ids": []string{key, second.Hex(), key}}
				n := 2
				switch op {
				case "delete", "site/delete":
					args, n = bson.M{"id": key}, 1
				case "domain/delete":
					args = bson.M{"id": key}
				case "ip/delete", "ip/batchDelete":
					first["host"], other["host"] = address, address
					if op == "ip/delete" {
						args = bson.M{"ip": address}
					} else {
						args = bson.M{"ips": []string{address, address}}
					}
				case "app/batchDelete", "icon/batchDelete":
					args = bson.M{"ids": []string{key, key}}
				}
				before := snapshot(t)
				insert := []any{first}
				if n > 1 {
					insert = append(insert, other)
				}
				_, err := coll.InsertMany(ctx, insert)
				require.NoError(t, err)
				unchanged := snapshot(t)
				path := "/api/v1/asset/" + op
				check := func(token string, status, code int) types.BaseResp {
					t.Helper()
					var reply types.BaseResp
					api.check(t, token, http.MethodPost, path, args, status, code, &reply)
					t.Logf("POST %s http=%d business=%d", path, status, reply.Code)
					return reply
				}
				check("", 401, 401)
				require.Equal(t, unchanged, snapshot(t))
				check(viewer, 403, 403)
				require.Equal(t, unchanged, snapshot(t))
				reply := check(admin, 200, 409)
				require.Contains(t, reply.Msg, "待补")
				require.Equal(t, unchanged, snapshot(t))
				// Only the fixture resolves the original receipt. Replay the same
				// selection to verify that the ordinary delete contract still works.
				result, err := coll.UpdateByID(ctx, id, bson.M{"$unset": bson.M{field: ""}})
				require.NoError(t, err)
				require.EqualValues(t, 1, result.ModifiedCount)
				reply = check(admin, 200, 0)
				require.Contains(t, reply.Msg, "成功删除")
				require.Equal(t, before, snapshot(t))
				t.Logf("inventory-delete POST %s denied=403 pending=409 completed=0 removed=%d", path, n)
			})
		}
	}
}

func TestInventoryArchiveReceiptsMongo(t *testing.T) {
	api := newManagementAPI(t)
	ctx := t.Context()
	_, admin := api.account(t, "archive-owner", model.RoleSuperadmin)
	const path = "/api/v1/asset/target/delete/review"
	check := func(token string, req types.AssetTargetDeleteReq, status, code int) types.AssetTargetDeleteResp {
		t.Helper()
		var reply types.AssetTargetDeleteResp
		api.check(t, token, http.MethodPost, path, req, status, code, &reply)
		t.Logf("POST %s http=%d business=%d", path, status, reply.Code)
		return reply
	}
	const target = "ip:192.0.2.27"
	meta := api.s.MongoDB.Collection("asset_target_meta")
	_, err := meta.InsertOne(ctx, bson.M{"_id": target, "target_type": "ip", "target_value": "192.0.2.27"})
	require.NoError(t, err)
	rows := api.s.MongoDB.Collection("asset")
	id := primitive.NewObjectID()
	_, err = rows.InsertMany(ctx, []any{
		bson.M{"_id": id, "host": "192.0.2.27"},
		bson.M{"host": "retained.invalid", "ip": bson.M{"ipv4": bson.A{bson.M{"ip": "192.0.2.27"}}}, "pending_import": bson.M{}},
	})
	require.NoError(t, err)
	preview := types.AssetTargetDeleteReq{TargetId: target, Preview: true, DeleteAssets: true}
	check("", preview, 401, 401)
	reviewed := check(admin, preview, 200, 0)
	require.EqualValues(t, 1, reviewed.SharedCount)
	require.EqualValues(t, 1, reviewed.Results["asset"].Count)
	confirm := types.AssetTargetDeleteReq{TargetId: target, Confirm: true, DeleteAssets: true,
		PreviewID: reviewed.PreviewID, Expected: map[string]int64{"shared": reviewed.SharedCount}}
	for k, v := range reviewed.Results {
		confirm.Expected[k] = v.Count
	}
	check("", confirm, 401, 401)
	for _, field := range []string{"pending_import", "pending_observation", "pending_manual"} {
		_, err = rows.UpdateByID(ctx, id, bson.M{"$set": bson.M{field: bson.M{"assetId": id.Hex()}}})
		require.NoError(t, err)
		for _, req := range []types.AssetTargetDeleteReq{preview, confirm} {
			result := check(admin, req, 200, 409)
			require.Equal(t, "history_pending", result.Reason)
			require.Zero(t, result.DeletedCount)
			require.Empty(t, result.PreviewID)
			require.Contains(t, result.Msg, "待补")
			require.NoError(t, rows.FindOne(ctx, bson.M{"_id": id, field: bson.M{"$exists": true}}).Err())
			require.NoError(t, meta.FindOne(ctx, bson.M{"_id": target, "archived": bson.M{"$ne": true}}).Err())
		}
		_, err = rows.UpdateByID(ctx, id, bson.M{"$unset": bson.M{field: ""}})
		require.NoError(t, err)
	}
	done := check(admin, confirm, 200, 0)
	require.EqualValues(t, 1, done.DeletedCount)
	require.Equal(t, "success", done.Results["target"].State)
	require.NoError(t, meta.FindOne(ctx, bson.M{"_id": target, "archived": true}).Err())
	count, err := rows.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	require.NoError(t, rows.FindOne(ctx, bson.M{"host": "retained.invalid", "pending_import": bson.M{"$exists": true}}).Err())
	t.Log("inventory-archive POST /api/v1/asset/target/delete/review preview=0 pending=409 blocked=6 completed=0 removed=1 retained=1")
}

func TestInventoryArchiveWithoutCleanupMongo(t *testing.T) {
	api := newManagementAPI(t)
	ctx := t.Context()
	_, admin := api.account(t, "archive-only", model.RoleSuperadmin)
	const target = "ip:192.0.2.18"
	meta := api.s.MongoDB.Collection("asset_target_meta")
	_, err := meta.InsertOne(ctx, bson.M{"_id": target, "target_type": "ip", "target_value": "192.0.2.18"})
	require.NoError(t, err)
	rows := api.s.MongoDB.Collection("asset")
	id := primitive.NewObjectID()
	_, err = rows.InsertOne(ctx, bson.M{"_id": id, "host": "192.0.2.18", "pending_import": bson.M{}})
	require.NoError(t, err)
	row := bson.M{"_id": id}
	original, err := rows.FindOne(ctx, row).Raw()
	require.NoError(t, err)
	for _, restore := range []bool{false, true} {
		var resp types.AssetTargetDeleteResp
		req := types.AssetTargetDeleteReq{TargetId: target, Confirm: true, Restore: restore}
		api.post(t, admin, "asset/target/delete/review", req, 0, &resp)
		require.Empty(t, resp.Reason)
		require.Zero(t, resp.DeletedCount)
		require.NoError(t, meta.FindOne(ctx, bson.M{"_id": target, "archived": !restore}).Err())
		after, err := rows.FindOne(ctx, row).Raw()
		require.NoError(t, err)
		require.Equal(t, original, after)
	}
}
