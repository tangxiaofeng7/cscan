package model

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestBuiltinSeedRetryMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	require.NoError(t, db.CreateCollection(ctx, "dirscan_dict", options.CreateCollection().
		SetValidator(bson.M{"enabled": true})))
	dicts := NewDirScanDictModel(db)
	doc := DirScanDict{Name: "example", Content: "placeholder"}
	n, err := dicts.SeedBuiltin(ctx, doc)
	require.Error(t, err)
	require.Zero(t, n)
	doc.Enabled = true
	n, err = dicts.SeedBuiltin(ctx, doc)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	_, err = dicts.coll.UpdateOne(ctx, bson.M{"name": doc.Name}, bson.M{"$set": bson.M{"name": "renamed"}})
	require.NoError(t, err)
	n, err = dicts.SeedBuiltin(ctx, doc)
	require.NoError(t, err)
	require.Zero(t, n)
	count, err := dicts.coll.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = dicts.SeedBuiltin(canceled, doc)
	require.Error(t, err)
}

func TestBuiltinSeedConcurrentMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	type outcome struct {
		inserted int
		err      error
	}
	start := make(chan struct{})
	results := make(chan outcome, 6)
	for range cap(results) {
		go func() {
			<-start
			n, err := NewDirScanDictModel(db).SeedBuiltin(ctx, DirScanDict{Name: "shared"})
			results <- outcome{n, err}
		}()
	}
	close(start)
	total := 0
	for range cap(results) {
		r := <-results
		if r.err != nil {
			t.Error(r.err)
		}
		total += r.inserted
	}
	require.Equal(t, 1, total)
	count, err := db.Collection("dirscan_dict").CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}

func TestBuiltinSeedBatchMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	coll := db.Collection("seed_test")
	n, err := seedBuiltins(ctx, coll, nil)
	require.NoError(t, err)
	require.Zero(t, n)
	makeSeed := func(key string) builtinSeed {
		doc := &DirScanDict{Name: key}
		return builtinSeed{key, bson.M{"name": key}, doc, &doc.Id}
	}
	n, err = seedBuiltins(ctx, coll, []builtinSeed{makeSeed("one"), makeSeed("two"), makeSeed("one")})
	require.NoError(t, err)
	require.Equal(t, 2, n)
	n, err = seedBuiltins(ctx, coll, []builtinSeed{makeSeed("one"), makeSeed("added")})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	_, err = db.Collection("builtin_seed_history").InsertOne(ctx, bson.M{"_id": "seed_test:invalid"})
	require.NoError(t, err)
	_, err = seedBuiltins(ctx, coll, []builtinSeed{makeSeed("invalid")})
	require.Error(t, err)
	count, err := coll.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 3, count)
}

func TestBuiltinSeedConflictMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	dicts := NewDirScanDictModel(db)
	_, err := dicts.coll.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "description", Value: 1}}, Options: options.Index().SetUnique(true),
	})
	require.NoError(t, err)
	_, err = dicts.coll.InsertOne(ctx, bson.M{"name": "other", "description": "conflict"})
	require.NoError(t, err)
	doc := DirScanDict{Name: "new", Description: "conflict"}
	n, err := dicts.SeedBuiltin(ctx, doc)
	require.True(t, mongo.IsDuplicateKeyError(err))
	require.Zero(t, n)
	doc.Description = "different"
	n, err = dicts.SeedBuiltin(ctx, doc)
	require.NoError(t, err)
	require.Equal(t, 1, n)
}
