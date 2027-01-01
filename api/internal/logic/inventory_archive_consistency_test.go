package logic

import (
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

func archiveCleanupPreview(t *testing.T, l *AssetTargetDeleteLogic, id string) *types.AssetTargetDeleteReq {
	t.Helper()
	preview, err := l.AssetTargetDelete(&types.AssetTargetDeleteReq{TargetId: id, Preview: true, DeleteAssets: true})
	require.NoError(t, err)
	require.Zero(t, preview.Code)
	expected := map[string]int64{"shared": preview.SharedCount}
	for name, result := range preview.Results {
		expected[name] = result.Count
	}
	return &types.AssetTargetDeleteReq{
		TargetId: id, Confirm: true, DeleteAssets: true, PreviewID: preview.PreviewID, Expected: expected,
	}
}

func TestInventoryArchiveStopsOnRelatedFailureMongo(t *testing.T) {
	ctx, db := t.Context(), testdb.Open(t)
	l := NewAssetTargetDeleteLogic(ctx, &svc.ServiceContext{MongoDB: db})
	const host = "192.0.2.57"
	id := model.EncodeTargetID(model.AssetTargetTypeIP, host)
	meta := db.Collection("asset_target_meta")
	_, err := meta.InsertOne(ctx, bson.M{"_id": id, "target_type": "ip", "target_value": host})
	require.NoError(t, err)
	for _, name := range []string{"asset", "vul", "related_rows", "jsfinder"} {
		_, err = db.Collection(name).InsertOne(ctx, bson.M{"host": host})
		require.NoError(t, err)
	}
	// A view permits preview and confirmation reads, but rejects the third removal.
	require.NoError(t, db.CreateView(ctx, "dirscan_result", "related_rows", mongo.Pipeline{}))
	confirm := archiveCleanupPreview(t, l, id)
	require.Equal(t, map[string]int64{"asset": 1, "vul": 1, "dirscan_result": 1, "jsfinder": 1, "shared": 0}, confirm.Expected)
	result, err := l.AssetTargetDelete(confirm)
	require.NoError(t, err)
	require.Equal(t, 409, result.Code)
	require.EqualValues(t, 1, result.DeletedCount)
	for _, name := range []string{"asset", "vul"} {
		require.Equal(t, types.InventoryCleanupResult{State: "success", Count: 1}, result.Results[name])
		require.ErrorIs(t, db.Collection(name).FindOne(ctx, bson.M{"host": host}).Err(), mongo.ErrNoDocuments)
	}
	require.Equal(t, types.InventoryCleanupResult{State: "unconfirmed"}, result.Results["dirscan_result"])
	require.NoError(t, meta.FindOne(ctx, bson.M{"_id": id, "archived": bson.M{"$ne": true}}).Err())
	require.NotContains(t, result.Results, "target")
	require.NoError(t, db.Collection("jsfinder").FindOne(ctx, bson.M{"host": host}).Err())
	require.NotContains(t, result.Results, "jsfinder")
}

func TestInventoryArchiveCleanupIdentityMongo(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind model.AssetTargetType
		host string
	}{
		{"encoded IPv6", model.AssetTargetTypeIP, "2001:db8::57"},
		{"legacy IPv4", model.AssetTargetTypeIP, "192.0.2.57"},
		{"legacy domain", model.AssetTargetTypeDomain, "sample.invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, db := t.Context(), testdb.Open(t)
			l := NewAssetTargetDeleteLogic(ctx, &svc.ServiceContext{MongoDB: db})
			id := model.EncodeTargetID(tc.kind, tc.host)
			meta := bson.M{"_id": id}
			other := "unrelated.invalid"
			if tc.name == "encoded IPv6" {
				meta["target_type"], meta["target_value"] = tc.kind, tc.host
				// This literal host resembles the ID suffix but belongs to another row.
				other = "2001_db8__57"
			}
			_, err := db.Collection("asset_target_meta").InsertOne(ctx, meta)
			require.NoError(t, err)
			rows := db.Collection("asset")
			_, err = rows.InsertMany(ctx, []any{bson.M{"host": tc.host}, bson.M{"host": other}})
			require.NoError(t, err)
			confirm := archiveCleanupPreview(t, l, id)
			require.EqualValues(t, 1, confirm.Expected["asset"])
			result, err := l.AssetTargetDelete(confirm)
			require.NoError(t, err)
			require.Zero(t, result.Code)
			require.EqualValues(t, 1, result.DeletedCount)
			require.NoError(t, rows.FindOne(ctx, bson.M{"host": other}).Err())
			require.ErrorIs(t, rows.FindOne(ctx, bson.M{"host": tc.host}).Err(), mongo.ErrNoDocuments)
			require.NoError(t, db.Collection("asset_target_meta").FindOne(ctx, bson.M{"_id": id, "archived": true}).Err())
		})
	}
}

func TestInventoryArchiveRejectsMismatchMongo(t *testing.T) {
	const host = "2001:db8::57"
	id := model.EncodeTargetID(model.AssetTargetTypeIP, host)
	for _, tc := range []struct {
		name string
		meta bson.M
	}{
		{"missing original", bson.M{}},
		{"missing type", bson.M{"target_value": host}},
		{"wrong type", bson.M{"target_type": "domain", "target_value": host}},
		{"wrong address", bson.M{"target_type": "ip", "target_value": "2001:db8::58"}},
		{"literal ID suffix", bson.M{"target_type": "ip", "target_value": "2001_db8__57"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, db := t.Context(), testdb.Open(t)
			l := NewAssetTargetDeleteLogic(ctx, &svc.ServiceContext{MongoDB: db})
			meta := db.Collection("asset_target_meta")
			_, err := meta.InsertOne(ctx, bson.M{"_id": id, "target_type": "ip", "target_value": host})
			require.NoError(t, err)
			rows := db.Collection("asset")
			_, err = rows.InsertOne(ctx, bson.M{"host": host})
			require.NoError(t, err)
			confirm := archiveCleanupPreview(t, l, id)
			_, err = meta.ReplaceOne(ctx, bson.M{"_id": id}, tc.meta)
			require.NoError(t, err)
			preview := &types.AssetTargetDeleteReq{TargetId: id, DeleteAssets: true, Preview: true}
			for _, req := range []*types.AssetTargetDeleteReq{preview, confirm} {
				result, err := l.AssetTargetDelete(req)
				require.NoError(t, err)
				require.Equal(t, 409, result.Code)
				require.Empty(t, result.Results)
				require.Empty(t, result.PreviewID)
			}
			require.NoError(t, rows.FindOne(ctx, bson.M{"host": host}).Err())
			require.NoError(t, meta.FindOne(ctx, bson.M{"_id": id, "archived": bson.M{"$ne": true}}).Err())
		})
	}
}
