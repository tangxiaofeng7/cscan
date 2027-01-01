package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/bsoncodec"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestObservationHistoryMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	writer := NewAssetWriteService(db)
	previous := primitive.NewObjectID().Hex()
	current := primitive.NewObjectID()
	_, err := db.Collection("maintask").InsertOne(ctx, bson.M{
		"_id": current, "task_id": current.Hex(), "tags": bson.A{"batch", "batch"},
	})
	require.NoError(t, err)
	save := func(t *testing.T, task string, rows ...*ScannerAsset) *SaveAssetsResult {
		t.Helper()
		res, err := writer.SaveAssets(ctx, task, "", rows)
		require.NoError(t, err)
		require.Equal(t, int32(len(rows)), res.TotalAsset)
		require.Zero(t, res.FailedWrites)
		return res
	}
	read := func(t *testing.T, sample *ScannerAsset) *Asset {
		t.Helper()
		record, err := writer.assetModel.FindByHostPort(ctx, sample.Host, sample.Port)
		require.NoError(t, err)
		require.NotNil(t, record)
		return record
	}
	history := func(t *testing.T, row *Asset, n int) []AssetHistory {
		t.Helper()
		rows, err := writer.historyModel.FindByAssetId(ctx, row.Id.Hex(), 0)
		require.NoError(t, err)
		require.Len(t, rows, n)
		return rows
	}
	const originalBanner = `{"status":"200 OK","statusCode":200,"responseHeaders":{}}`
	a := &ScannerAsset{Host: "a.invalid", Authority: "a.invalid:80", Port: 80, Title: "same", Banner: originalBanner}
	b := &ScannerAsset{Host: "b.invalid", Authority: "b.invalid:80", Port: 80, Title: "old", HttpStatus: "200", App: []string{"one"}, IPV4: []ScannerIPInfo{{IP: "192.0.2.5"}}}
	require.Equal(t, int32(2), save(t, previous, a, b).NewAsset)
	for _, sample := range []*ScannerAsset{a, b} {
		row := read(t, sample)
		require.NoError(t, writer.assetModel.UpdateLabels(ctx, row.Id.Hex(), []string{"manual", "batch"}))
		require.Empty(t, history(t, row, 1)[0].Changes)
	}
	// A sparse first receipt changes task ownership, but no observed fields.
	a.Banner = `{"responseHeaders":{},"status":"200 OK","statusCode":200}`
	sparse := &ScannerAsset{Host: b.Host, Port: b.Port, Authority: b.Authority}
	require.Equal(t, int32(2), save(t, current.Hex(), a, sparse).UpdateAsset)
	unchanged := read(t, a)
	require.Equal(t, originalBanner, unchanged.Banner)
	history(t, unchanged, 1)
	original := read(t, b)
	history(t, original, 1)
	require.Equal(t, previous, original.LastTaskId)
	require.Equal(t, "192.0.2.5", ipSummary(original.Ip))
	updated := *b
	updated.Title, updated.HttpStatus, updated.App = "new", "301", []string{"two"}
	require.Zero(t, save(t, current.Hex(), a, &updated).UpdateAsset)
	// A fresh writer represents resuming the same task. Replaying evidence
	// must not change the timestamp or duplicate either event stream.
	stamp := time.Now().Add(-time.Minute).UTC().Truncate(time.Millisecond)
	_, err = db.Collection("asset").UpdateByID(ctx, original.Id, bson.M{"$set": bson.M{"update_time": stamp}})
	require.NoError(t, err)
	writer = NewAssetWriteService(db)
	save(t, current.Hex(), a, &updated)
	got := read(t, b)
	require.Equal(t, current.Hex(), got.TaskId)
	require.Equal(t, previous, got.LastTaskId)
	require.Equal(t, []string{"manual", "batch"}, got.Labels)
	expected := []FieldChange{
		{Field: "title", OldValue: "old", NewValue: "new"},
		{Field: "httpStatus", OldValue: "200", NewValue: "301"},
		{Field: "app", OldValue: "one", NewValue: "one, two"},
	}
	t.Run("history", func(t *testing.T) {
		rows := history(t, got, 2)
		for _, row := range rows {
			if len(row.Changes) > 0 {
				require.Equal(t, current.Hex(), row.TaskId)
				require.Equal(t, "old", row.Title)
				require.ElementsMatch(t, expected, row.Changes)
				return
			}
		}
		t.Fatal("missing update")
	})
	t.Run("snapshot", func(t *testing.T) {
		diffs, n, err := writer.diffModel.FindByTaskId(ctx, current.Hex(), ScanDiffTypeAsset, ScanDiffChangeUpdated, 1, 10)
		require.NoError(t, err)
		require.Equal(t, int64(1), n)
		require.Equal(t, b.Authority, diffs[0].TargetKey)
		require.ElementsMatch(t, expected, diffs[0].Changes)
	})
	t.Run("replay", func(t *testing.T) { require.Equal(t, stamp, got.UpdateTime) })
	t.Run("cross-task address and tags", func(t *testing.T) {
		next := primitive.NewObjectID()
		_, err := db.Collection("maintask").InsertOne(ctx, bson.M{"_id": next, "task_id": next.Hex(), "tags": bson.A{"review"}})
		require.NoError(t, err)
		updated.IPV4 = []ScannerIPInfo{{IP: "192.0.2.6"}}
		save(t, next.Hex(), &updated)
		save(t, next.Hex(), &updated)
		history(t, read(t, a), 1)
		rows := history(t, read(t, b), 3)
		diffs, n, err := writer.diffModel.FindByTaskId(ctx, next.Hex(), ScanDiffTypeAsset, ScanDiffChangeUpdated, 1, 10)
		require.NoError(t, err)
		require.Equal(t, int64(1), n)
		require.ElementsMatch(t, []FieldChange{
			{Field: "ip", OldValue: "192.0.2.5", NewValue: "192.0.2.6"},
			{Field: "labels", OldValue: "batch, manual", NewValue: "batch, manual, review"},
		}, diffs[0].Changes)
		for _, row := range rows {
			if row.TaskId == next.Hex() {
				require.ElementsMatch(t, diffs[0].Changes, row.Changes)
				return
			}
		}
		t.Fatal("history belongs to the wrong task")
	})
}

func TestObservationBaseMetadataMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	writer := NewAssetWriteService(db)
	const host = "sample.invalid"
	base := &ScannerAsset{
		Host: host, Authority: host, Category: "domain", CName: "original.invalid",
		IPV4: []ScannerIPInfo{{IP: "192.0.2.1"}},
	}
	save := func(org string, row *ScannerAsset) {
		t.Helper()
		res, err := writer.SaveAssets(ctx, "fixture", org, []*ScannerAsset{row})
		require.NoError(t, err)
		require.EqualValues(t, 1, res.TotalAsset)
		require.Zero(t, res.FailedWrites)
	}
	save("original", base)
	// A supplied address must not prevent inheritance of the other fields.
	save("", &ScannerAsset{Host: host, Authority: host + ":80", Port: 80,
		IPV4: []ScannerIPInfo{{IP: "192.0.2.2"}}})
	save("explicit", &ScannerAsset{Host: host, Authority: host + ":443", Port: 443, CName: "explicit.invalid"})
	check := func(authority, org, alias, ip string) {
		t.Helper()
		record, err := writer.assetModel.FindByAuthorityOnly(ctx, authority)
		require.NoError(t, err)
		require.NotNil(t, record, authority)
		require.Equal(t, org, record.OrgId, authority)
		require.Equal(t, alias, record.CName, authority)
		require.Equal(t, host, record.Domain, authority)
		require.Equal(t, ip, ipSummary(record.Ip), authority)
	}
	check(host, "original", "original.invalid", "192.0.2.1")
	check(host+":80", "original", "original.invalid", "192.0.2.2")
	check(host+":443", "explicit", "explicit.invalid", "192.0.2.1")
}

func TestObservationReadFailureMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	assets := db.Collection("asset")
	row := &ScannerAsset{Host: "read.invalid", Port: 80, Authority: "read.invalid:80", Title: "replacement"}
	// An existing document with the wrong field type fails on read, while
	// the database remains writable. This distinguishes a failed lookup
	// from an absent document or an insert conflict.
	id := primitive.NewObjectID()
	broken := bson.M{"_id": id, "host": row.Host, "port": row.Port, "authority": row.Authority, "title": bson.A{"old"}}
	_, err := assets.InsertOne(ctx, broken)
	require.NoError(t, err)
	writer := NewAssetWriteService(db)
	res, err := writer.SaveAssets(ctx, "fixture", "", []*ScannerAsset{row})
	require.Error(t, err)
	require.NotNil(t, res)
	require.Equal(t, 1, res.FailedWrites)
	var decode *bsoncodec.DecodeError
	require.ErrorAs(t, res.FirstWriteErr, &decode)
	require.Equal(t, []string{"title"}, decode.Keys())
	require.Zero(t, res.TotalAsset)
	require.Zero(t, res.NewAsset)
	for collection, want := range map[string]int64{"asset": 1, "asset_history": 0, "scan_diff": 0} {
		n, err := db.Collection(collection).CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.Equal(t, want, n, collection)
	}
	// Repair just the unreadable field. The next receipt must update this
	// same document, which also proves this test did not disable writes.
	require.NoError(t, assets.FindOne(ctx, broken).Err())
	_, err = assets.UpdateByID(ctx, id, bson.M{"$set": bson.M{"title": "old"}})
	require.NoError(t, err)
	res, err = writer.SaveAssets(ctx, "fixture", "", []*ScannerAsset{row})
	require.NoError(t, err)
	require.Zero(t, res.NewAsset)
	require.NoError(t, assets.FindOne(ctx, bson.M{"_id": id, "title": row.Title}).Err())
}

func TestObservationWriteErrorsMongo(t *testing.T) {
	for _, name := range []string{"asset", "asset_history", "scan_diff"} {
		t.Run(name, func(t *testing.T) {
			db, cleanup := mongoTestDB(t)
			defer cleanup()
			ctx := t.Context()
			require.NoError(t, db.CreateCollection(ctx, name, options.CreateCollection().SetValidator(bson.M{"required_fixture": true})))
			writer := NewAssetWriteService(db)
			row := &ScannerAsset{Host: "a.invalid", Authority: "a.invalid:80", Port: 80, Title: "new"}
			if name == "asset" {
				_, err := db.Collection("asset").InsertOne(ctx, bson.M{
					"required_fixture": true, "taskId": "prior", "title": "old", "authority": row.Authority, "host": row.Host, "port": row.Port,
				})
				require.NoError(t, err)
				require.NoError(t, db.RunCommand(ctx, bson.D{{Key: "collMod", Value: "asset"}, {Key: "validator", Value: bson.M{"title": "old"}}}).Err())
			}
			_, err := writer.SaveAssets(ctx, "current", "", []*ScannerAsset{row})
			require.Error(t, err)
			if name == "asset" {
				n, err := db.Collection("asset_history").CountDocuments(ctx, bson.M{})
				require.NoError(t, err)
				require.Zero(t, n)
				return
			}
			require.NoError(t, db.RunCommand(ctx, bson.D{{Key: "collMod", Value: name}, {Key: "validator", Value: bson.M{}}}).Err())
			// Retry after a later edit. The pending event must retain its original task and values.
			changed := *row
			changed.Title = "next"
			for range 2 {
				_, err = writer.SaveAssets(ctx, "next-task", "", []*ScannerAsset{&changed})
				require.NoError(t, err)
			}
			record, err := writer.assetModel.FindByHostPort(ctx, row.Host, row.Port)
			require.NoError(t, err)
			rows, err := writer.historyModel.FindByAssetId(ctx, record.Id.Hex(), 0)
			require.NoError(t, err)
			require.Len(t, rows, 2)
			var first AssetHistory
			require.NoError(t, db.Collection("asset_history").FindOne(ctx, bson.M{"taskId": "current"}).Decode(&first))
			require.Equal(t, "new", first.Title)
			for task, kind := range map[string]string{"current": ScanDiffChangeAdded, "next-task": ScanDiffChangeUpdated} {
				_, n, err := writer.diffModel.FindByTaskId(ctx, task, ScanDiffTypeAsset, kind, 1, 10)
				require.NoError(t, err)
				require.Equal(t, int64(1), n)
			}
			n, err := db.Collection("asset").CountDocuments(ctx, bson.M{"pending_observation": bson.M{"$exists": true}})
			require.NoError(t, err)
			require.Zero(t, n)
		})
	}
	t.Run("missing record", func(t *testing.T) {
		db, cleanup := mongoTestDB(t)
		defer cleanup()
		err := NewAssetModel(db).UpdateWithRaw(t.Context(), primitive.NewObjectID().Hex(), bson.M{"$set": bson.M{"title": "replacement"}})
		require.ErrorIs(t, err, mongo.ErrNoDocuments)
	})
}

func TestObservationRetryMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	require.NoError(t, db.CreateCollection(ctx, "asset_history", options.CreateCollection().SetValidator(bson.M{
		"taskId": bson.M{"$ne": "blocked"},
	})))
	writer := NewAssetWriteService(db)
	sample := &ScannerAsset{Host: "one.invalid", Authority: "one.invalid:80", Port: 80, Title: "before"}
	other := &ScannerAsset{Host: "two.invalid", Authority: "two.invalid:80", Port: 80}
	_, err := writer.SaveAssets(ctx, "initial", "", []*ScannerAsset{sample, other})
	require.NoError(t, err)
	sample.Title = "after"
	result, err := writer.SaveAssets(ctx, "blocked", "", []*ScannerAsset{sample, other})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "one.invalid")
	require.Equal(t, int32(2), result.AttemptedWrites)
	require.Equal(t, 1, result.FailedWrites)
	require.Error(t, result.FirstWriteErr)
	row, err := writer.assetModel.FindByHostPort(ctx, sample.Host, sample.Port)
	require.NoError(t, err)
	event := row.PendingObservation
	require.NotNil(t, event)
	require.Equal(t, "before", event.Title)
	require.Equal(t, "after", row.Title)
	require.NoError(t, db.RunCommand(ctx, bson.D{{Key: "collMod", Value: "asset_history"}, {Key: "validator", Value: bson.M{}}}).Err())
	require.NoError(t, writer.finishObservation(ctx, row.Id, event))
	require.NoError(t, writer.finishObservation(ctx, row.Id, event), "duplicate acknowledgement")
	diffs, n, err := writer.diffModel.FindByTaskId(ctx, "blocked", ScanDiffTypeAsset, ScanDiffChangeUpdated, 1, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), n)
	require.Equal(t, event.Id, diffs[0].Id)
	require.Equal(t, event.Changes, diffs[0].Changes)
}
