package logic

import (
	"encoding/json"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/cache"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestManualImportArchivedTargetMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	s := &svc.ServiceContext{MongoDB: db, QueryCache: cache.NewLocalCache(time.Minute)}
	t.Cleanup(s.QueryCache.Stop)
	meta := db.Collection("asset_target_meta")
	const archived = "domain:qa-t101.test"
	_, err := meta.InsertOne(ctx, bson.M{
		"_id": archived, "target_type": "domain", "target_value": "qa-t101.test", "archived": true,
		"memo": "private notes", "labels": []string{"private label"},
	})
	require.NoError(t, err)
	// Reproduce F03-061 with a new child, a duplicate, and an unrelated target.
	result, err := NewAssetImportLogic(ctx, s).AssetImport(&types.AssetImportReq{Targets: []string{
		"hidden.qa-t101.test", "visible.other.test", "http://HIDDEN.QA-T101.TEST:80",
	}})
	require.NoError(t, err)
	require.Zero(t, result.Code)
	require.Equal(t, 2, result.NewCount)
	require.Equal(t, 1, result.SkipCount)
	raw, err := json.Marshal(result.Rows)
	require.NoError(t, err)
	require.JSONEq(t, `[
		{"index":0,"status":"created","targetArchive":"archived"},
		{"index":1,"status":"created"},
		{"index":2,"status":"skipped","targetArchive":"archived"}
	]`, string(raw))
	require.NoError(t, meta.FindOne(ctx, bson.M{"_id": archived, "archived": true, "memo": "private notes"}).Err())
	_, err = meta.UpdateByID(ctx, archived, bson.M{"$unset": bson.M{"archived": ""}})
	require.NoError(t, err)
	retry, err := NewAssetImportLogic(ctx, s).AssetImport(&types.AssetImportReq{Targets: []string{"hidden.qa-t101.test"}})
	require.NoError(t, err)
	raw, err = json.Marshal(retry.Rows)
	require.NoError(t, err)
	require.JSONEq(t, `[{"index":0,"status":"skipped"}]`, string(raw))

	// Missing metadata cannot be reported as an active target or a failed write.
	_, err = meta.DeleteOne(ctx, bson.M{"_id": archived})
	require.NoError(t, err)
	orphan, err := NewAssetImportLogic(ctx, s).AssetImport(&types.AssetImportReq{Targets: []string{"hidden.qa-t101.test"}})
	require.NoError(t, err)
	require.Zero(t, orphan.Code)
	require.Equal(t, 1, orphan.SkipCount)
	require.Equal(t, "unknown", orphan.Rows[0].TargetArchive)
}

func TestInventoryArchiveSurvivesSyncMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	s := &svc.ServiceContext{MongoDB: db, QueryCache: cache.NewLocalCache(time.Minute)}
	t.Cleanup(s.QueryCache.Stop)
	const id = "ip:192.0.2.17"
	_, err := db.Collection("asset_target_meta").InsertOne(ctx, bson.M{
		"_id": id, "target_type": "ip", "target_value": "192.0.2.17", "memo": "keep",
	})
	require.NoError(t, err)
	assets := db.Collection("asset")
	_, err = assets.InsertMany(ctx, []any{bson.M{"host": "192.0.2.17"}, bson.M{"host": "192.0.2.18"}})
	require.NoError(t, err)
	change := func(restore bool) {
		t.Helper()
		res, err := NewAssetTargetDeleteLogic(ctx, s).AssetTargetDelete(&types.AssetTargetDeleteReq{
			TargetId: id, Confirm: true, Restore: restore,
		})
		require.NoError(t, err)
		require.Zero(t, res.Code)
		require.Zero(t, res.DeletedCount)
	}
	meta := s.GetAssetTargetMetaModel()
	checkPage := func(archived bool, want ...string) {
		t.Helper()
		rows, total, err := meta.FindPage(ctx, "", "", nil, 1, 20, "last_scan_time", "", "", "", archived)
		require.NoError(t, err)
		require.EqualValues(t, len(want), total)
		var ids []string
		for _, row := range rows {
			ids = append(ids, row.Id)
			if row.Id == id {
				require.Equal(t, "keep", row.Memo)
			}
		}
		require.ElementsMatch(t, want, ids)
	}
	change(false)
	// Exercise the actual refresh without waiting for the process-wide timer.
	// A second record must appear, so a skipped refresh cannot satisfy the test.
	NewAssetTargetListLogic(ctx, s).syncTargetsFromAssets(meta)
	require.NoError(t, assets.FindOne(ctx, bson.M{"host": "192.0.2.17"}).Err())
	checkPage(false, "ip:192.0.2.18")
	checkPage(true, id)
	change(true)
	checkPage(false, id, "ip:192.0.2.18")
	checkPage(true)
}

func TestManualInventoryInvalidAddressMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	s := &svc.ServiceContext{MongoDB: db, QueryCache: cache.NewLocalCache(time.Minute)}
	t.Cleanup(s.QueryCache.Stop)
	result, err := NewAssetImportLogic(ctx, s).AssetImport(&types.AssetImportReq{
		Targets: []string{"https://198.51.100", "https://203.0.113.05:8443", "https://198.51.100.300"},
	})
	require.NoError(t, err)
	require.Equal(t, 422, result.Code)
	require.Equal(t, 3, result.ErrorCount)
	count, err := db.Collection("asset").CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestInventoryReceiptsMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	s := &svc.ServiceContext{MongoDB: db, QueryCache: cache.NewLocalCache(time.Minute)}
	t.Cleanup(s.QueryCache.Stop)
	id := primitive.NewObjectID()
	_, err := db.Collection("asset").InsertMany(ctx, []any{
		bson.M{"_id": id, "icon_hash": "absent"},
		bson.M{"icon_hash": "empty", "icon_hash_bytes": []byte{}},
		bson.M{"icon_hash": "present", "icon_hash_bytes": []byte{}},
		bson.M{"icon_hash": "present", "icon_hash_bytes": []byte{1}},
	})
	require.NoError(t, err)
	t.Run("icon totals", func(t *testing.T) {
		icons := NewIconListLogic(ctx, s)
		for hash, want := range map[string]int{"absent": 0, "empty": 0, "present": 1, "": 1} {
			res, err := icons.IconList(&types.IconListReq{Page: 1, PageSize: 1, IconHash: hash})
			require.NoError(t, err)
			require.EqualValues(t, want, res.Total, hash)
			require.Len(t, res.List, want)
		}
	})
	t.Run("delete exactly once", func(t *testing.T) {
		remove := NewAssetDeleteLogic(ctx, s)
		for _, want := range []int{0, 404} {
			res, err := remove.AssetDelete(&types.AssetDeleteReq{Id: id.Hex()})
			require.NoError(t, err)
			require.Equal(t, want, res.Code)
		}
	})
}
