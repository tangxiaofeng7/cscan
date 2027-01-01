package model

import (
	"slices"
	"sync"
	"testing"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestIndexIsolationMongo(t *testing.T) {
	ctx := t.Context()
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	indexes := []mongo.IndexModel{{
		Keys: bson.D{{Key: "receipt", Value: 1}}, Options: options.Index().SetUnique(true),
	}}
	row := bson.M{"receipt": "first"}

	t.Run("same collection name in independent databases", func(t *testing.T) {
		other, closeOther := mongoTestDB(t)
		defer closeOther()
		name := "shared_" + primitive.NewObjectID().Hex()
		for _, current := range []*mongo.Database{db, other} {
			coll := current.Collection(name)
			require.NoError(t, ensureIndexes(coll, indexes))
			_, err := coll.InsertOne(ctx, row)
			require.NoError(t, err)
			_, err = coll.InsertOne(ctx, row)
			require.True(t, mongo.IsDuplicateKeyError(err), "duplicate accepted in %s", current.Name())
		}
	})

	t.Run("legacy definition tolerated but not cached", func(t *testing.T) {
		coll := db.Collection("legacy_" + primitive.NewObjectID().Hex())
		name, err := coll.Indexes().CreateOne(ctx, mongo.IndexModel{Keys: indexes[0].Keys})
		require.NoError(t, err)
		require.NoError(t, ensureIndexes(coll, indexes))
		_, err = coll.Indexes().DropOne(ctx, name)
		require.NoError(t, err)
		require.NoError(t, ensureIndexes(coll, indexes))
		_, err = coll.InsertOne(ctx, row)
		require.NoError(t, err)
		_, err = coll.InsertOne(ctx, row)
		require.True(t, mongo.IsDuplicateKeyError(err))
	})

	t.Run("failed creation never grants concurrent success", func(t *testing.T) {
		coll := db.Collection("retry_" + primitive.NewObjectID().Hex())
		_, err := coll.InsertOne(ctx, row)
		require.NoError(t, err)
		duplicate, err := coll.InsertOne(ctx, row)
		require.NoError(t, err)
		var group sync.WaitGroup
		errs := make([]error, 6)
		for i := range errs {
			group.Go(func() { errs[i] = ensureIndexes(coll, indexes) })
		}
		group.Wait()
		for _, err := range errs {
			require.True(t, mongo.IsDuplicateKeyError(err), "expected duplicate during index creation, got %v", err)
		}
		_, err = coll.DeleteOne(ctx, bson.M{"_id": duplicate.InsertedID})
		require.NoError(t, err)
		require.NoError(t, ensureIndexes(coll, indexes))
		_, err = coll.InsertOne(ctx, row)
		require.True(t, mongo.IsDuplicateKeyError(err))
	})
}

func TestCompoundIndexIdentityMongo(t *testing.T) {
	db := testdb.Open(t)
	ctx := t.Context()
	certs := NewCertModel(db)
	rows := NewJSFinderResultModel(db)
	// Initialization is repeated on restart. A different value in any key
	// field must permit a new record. An unrelated field must not.
	for range 2 {
		require.NoError(t, certs.EnsureIndexes(ctx))
		require.NoError(t, rows.EnsureIndexes(ctx))
	}
	check := func(coll *mongo.Collection, identity bson.M) {
		t.Helper()
		_, err := coll.InsertOne(ctx, identity)
		require.NoError(t, err)
		identity["note"] = "changed"
		_, err = coll.InsertOne(ctx, identity)
		require.True(t, mongo.IsDuplicateKeyError(err), "duplicate accepted in %s", coll.Name())
		for field, value := range identity {
			if field == "note" {
				continue
			}
			identity[field] = "other"
			if field == "port" {
				identity[field] = 443
			}
			_, err := coll.InsertOne(ctx, identity)
			require.NoError(t, err, "%s.%s", coll.Name(), field)
			identity[field] = value
		}
	}
	check(certs.coll, bson.M{"host": "fixture.invalid", "port": 80, "serial_number": "one"})
	check(rows.coll, bson.M{"main_task_id": "one", "authority": "fixture.invalid", "url": "/",
		"vul_name": "sample", "result": "value"})
}

func TestIndexesSurviveLegacyDuplicatesAndDistinctDatabases(t *testing.T) {
	for range 2 {
		db := testdb.Open(t)
		collection := db.Collection("dirscan_result")
		entry := bson.M{"url": "fixture"}
		_, err := collection.InsertMany(t.Context(), []any{entry, entry})
		require.NoError(t, err)
		NewDirScanResultModel(db)
		assertIndex(t, collection, "url")
		count, err := collection.CountDocuments(t.Context(), entry)
		require.NoError(t, err)
		require.EqualValues(t, 2, count)
		assertIndex(t, NewVulModel(db).coll, "host", "port", "pocfile", "url")
	}
}

func assertIndex(t *testing.T, coll *mongo.Collection, fields ...string) {
	t.Helper()
	specs, err := coll.Indexes().ListSpecifications(t.Context())
	require.NoError(t, err)
	for _, spec := range specs {
		elements, err := spec.KeysDocument.Elements()
		require.NoError(t, err)
		var keys []string
		for _, entry := range elements {
			keys = append(keys, entry.Key())
		}
		if slices.Equal(keys, fields) {
			require.False(t, spec.Unique != nil && *spec.Unique)
			return
		}
	}
	t.Fatalf("missing index on %s %v", coll.Name(), fields)
}

func TestFailedIndexCanRetry(t *testing.T) {
	coll := testdb.Open(t).Collection("contract")
	index := []mongo.IndexModel{{Keys: bson.D{{Key: "key", Value: 1}}, Options: options.Index().SetUnique(true)}}
	entry := bson.M{"key": "duplicate"}
	_, err := coll.InsertMany(t.Context(), []any{entry, entry})
	require.NoError(t, err)
	require.Error(t, ensureIndexes(coll, index))
	_, err = coll.DeleteOne(t.Context(), entry)
	require.NoError(t, err)
	require.NoError(t, ensureIndexes(coll, index))
	_, err = coll.InsertOne(t.Context(), entry)
	require.True(t, mongo.IsDuplicateKeyError(err))
}

func TestEnsureIndexesScopedToDatabaseAndDefinition(t *testing.T) {
	for range 2 {
		db, cleanup := mongoTestDB(t)
		t.Cleanup(cleanup)
		coll := db.Collection("index_scope")
		for _, field := range []string{"a", "b"} {
			require.NoError(t, ensureIndexes(coll, []mongo.IndexModel{{Keys: bson.D{{Key: field, Value: 1}}}}))
		}
		names, err := coll.Indexes().ListSpecifications(t.Context())
		require.NoError(t, err)
		require.Len(t, names, 3)
	}
}

func TestEnsureIndexesConcurrentFailureCanRetry(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	coll := db.Collection("index_retry")
	ctx := t.Context()
	_, err := coll.InsertMany(ctx, []any{bson.M{"a": 1}, bson.M{"a": 1}})
	require.NoError(t, err)
	idx := []mongo.IndexModel{{Keys: bson.D{{Key: "a", Value: 1}}, Options: options.Index().SetUnique(true)}}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := ensureIndexes(coll, idx); !mongo.IsDuplicateKeyError(err) {
				t.Errorf("expected duplicate key failure, got %v", err)
			}
		})
	}
	wg.Wait()
	_, err = coll.DeleteOne(ctx, bson.M{"a": 1})
	require.NoError(t, err)
	require.NoError(t, ensureIndexes(coll, idx))
	_, err = coll.InsertOne(ctx, bson.M{"a": 1})
	require.True(t, mongo.IsDuplicateKeyError(err))
}
