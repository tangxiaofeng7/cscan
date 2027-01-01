package model

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// 仅在临时数据库中编辑停用的虚构记录，不调用任何外部服务。
const subfinderFixtureName = "fixture-provider"

func TestSubfinderProviderExistingUniqueIndexMongo(t *testing.T) {
	for _, name := range []string{"provider_1", "custom_provider_unique"} {
		t.Run(name, func(t *testing.T) {
			db, ctx := testdb.Open(t), t.Context()
			coll := db.Collection("subfinder_provider")
			// Docker 初始化脚本使用默认名称，其他部署可能显式命名了同一索引。
			opts := options.Index().SetUnique(true)
			if name != "provider_1" {
				opts.SetName(name)
			}
			created, err := coll.Indexes().CreateOne(ctx, mongo.IndexModel{
				Keys: bson.D{{Key: "provider", Value: 1}}, Options: opts,
			})
			require.NoError(t, err)
			require.Equal(t, name, created)
			store := NewSubfinderProviderModel(db)
			change := SubfinderProvider{Provider: subfinderFixtureName, Status: StatusDisable, Keys: []string{"inert-first"}}
			saved, err := store.SaveIfCurrent(ctx, nil, change, nil)
			require.NoError(t, err)
			require.NotNil(t, saved)
			change.Keys = []string{"inert-second"}
			_, err = store.SaveIfCurrent(ctx, nil, change, nil)
			require.ErrorIs(t, err, ErrProviderConflict)
			stored, err := store.FindByProvider(ctx, subfinderFixtureName)
			require.NoError(t, err)
			require.NotNil(t, stored)
			require.Equal(t, saved.Id, stored.Id)
			require.Equal(t, StatusDisable, stored.Status)
			require.True(t, slices.Equal(stored.Keys, []string{"inert-first"}))

			indexes, err := coll.Indexes().ListSpecifications(ctx)
			require.NoError(t, err)
			var unique []string
			for _, index := range indexes {
				if index.Unique != nil && *index.Unique && index.KeysDocument.Lookup("provider").Type != 0 {
					unique = append(unique, index.Name)
				}
			}
			require.Equal(t, []string{name}, unique)
		})
	}
}

func TestSubfinderProviderConcurrentEditsMongo(t *testing.T) {
	db, ctx := testdb.Open(t), t.Context()
	stores := []*SubfinderProviderModel{NewSubfinderProviderModel(db), NewSubfinderProviderModel(db)}
	coll := db.Collection("subfinder_provider")
	var previous *SubfinderProvider
	for _, stage := range []string{"create", "edit"} {
		var attempts [8]struct {
			current, saved *SubfinderProvider
			change         SubfinderProvider
			description    string
			err            error
		}
		for i := range attempts {
			p := &attempts[i]
			current, err := stores[i%len(stores)].FindByProvider(ctx, subfinderFixtureName)
			require.NoError(t, err)
			if previous == nil {
				require.True(t, current == nil)
			} else {
				require.NotNil(t, current)
				require.True(t, current.EditRevision() == previous.EditRevision())
			}
			p.current = current
			p.description = fmt.Sprintf("%s-%d", stage, i)
			p.change = SubfinderProvider{
				Provider: subfinderFixtureName, Status: StatusDisable,
				Keys: []string{"inert-first-" + p.description, "inert-second-" + p.description},
			}
		}

		start := make(chan struct{})
		var ready, done sync.WaitGroup
		ready.Add(len(attempts))
		for i := range attempts {
			done.Go(func() {
				p := &attempts[i]
				ready.Done()
				<-start
				p.saved, p.err = stores[i%len(stores)].SaveIfCurrent(ctx, p.current, p.change, &p.description)
			})
		}
		ready.Wait()
		close(start)
		done.Wait()

		var winners []int
		for i, attempt := range attempts {
			if attempt.err == nil {
				winners = append(winners, i)
			} else {
				require.ErrorIs(t, attempt.err, ErrProviderConflict, stage)
			}
		}
		require.Len(t, winners, 1, stage)
		winner := attempts[winners[0]]
		require.NotNil(t, winner.saved)
		count, err := coll.CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.EqualValues(t, 1, count)
		stored, err := stores[0].FindByProvider(ctx, subfinderFixtureName)
		require.NoError(t, err)
		require.NotNil(t, stored)
		require.False(t, stored.Id.IsZero())
		require.False(t, stored.UpdateTime.IsZero())
		require.Equal(t, stored.Id, winner.saved.Id)
		require.NotEmpty(t, stored.EditRevision())
		require.True(t, stored.EditRevision() == winner.saved.EditRevision())
		require.Equal(t, StatusDisable, stored.Status)
		require.Equal(t, winner.description, stored.Description)
		require.True(t, slices.Equal(stored.Keys, winner.change.Keys), "mixed provider revisions")
		if previous != nil {
			require.Equal(t, previous.Id, stored.Id)
			require.Equal(t, previous.CreateTime, stored.CreateTime)
			require.True(t, stored.EditRevision() != previous.EditRevision())
		}
		previous = stored
	}
}

func TestSubfinderProviderLegacyEditMongo(t *testing.T) {
	db, ctx := testdb.Open(t), t.Context()
	store := NewSubfinderProviderModel(db)
	coll := db.Collection("subfinder_provider")
	id := primitive.NewObjectID()
	_, err := coll.InsertOne(ctx, bson.M{
		"_id": id, "provider": subfinderFixtureName, "status": StatusDisable,
		"keys": bson.A{"inert-old-one", "inert-old-two"}, "description": "old",
		"create_time": time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		"legacy":      bson.M{"extra": true},
	})
	require.NoError(t, err)
	raw := func() bson.Raw {
		t.Helper()
		row, err := coll.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		return row
	}
	before := raw()
	old, err := store.FindByProvider(ctx, subfinderFixtureName)
	require.NoError(t, err)
	require.NotNil(t, old)
	require.True(t, old.UpdateTime.IsZero())
	require.NotEmpty(t, old.EditRevision())
	require.True(t, bytes.Equal(before, raw()), "read rewrote a legacy record")

	change := SubfinderProvider{Provider: subfinderFixtureName, Status: StatusDisable, Keys: []string{}}
	description := "updated"
	saved, err := store.SaveIfCurrent(ctx, old, change, &description)
	require.NoError(t, err)
	require.NotNil(t, saved)
	require.Equal(t, id, saved.Id)
	require.False(t, saved.UpdateTime.IsZero())
	after := raw()
	for _, name := range []string{"_id", "provider", "status", "keys", "create_time", "legacy"} {
		require.True(t, before.Lookup(name).Equal(after.Lookup(name)), "unexpected change to %s", name)
	}
	require.Equal(t, description, after.Lookup("description").StringValue())
	require.Equal(t, bson.TypeDateTime, after.Lookup("update_time").Type)
	current, err := store.FindByProvider(ctx, subfinderFixtureName)
	require.NoError(t, err)
	require.NotNil(t, current)
	require.True(t, current.EditRevision() == saved.EditRevision())
	require.True(t, current.EditRevision() != old.EditRevision())
	change.Keys = []string{"inert-replacement"}
	_, err = store.SaveIfCurrent(ctx, old, change, nil)
	require.ErrorIs(t, err, ErrProviderConflict)
	require.True(t, bytes.Equal(after, raw()), "stale legacy edit changed the row")

	replaced, err := store.SaveIfCurrent(ctx, current, change, nil)
	require.NoError(t, err)
	require.NotNil(t, replaced)
	final := raw()
	for _, name := range []string{"_id", "provider", "status", "description", "create_time", "legacy"} {
		require.True(t, after.Lookup(name).Equal(final.Lookup(name)), "replacement changed %s", name)
	}
	loaded, err := store.FindByProvider(ctx, subfinderFixtureName)
	require.NoError(t, err)
	require.NotNil(t, loaded)
	require.True(t, slices.Equal(loaded.Keys, change.Keys))
	require.True(t, loaded.EditRevision() == replaced.EditRevision())
	require.True(t, loaded.EditRevision() != current.EditRevision())
}

func TestSubfinderProviderEditConflictsMongo(t *testing.T) {
	for _, scenario := range []string{"timestamp", "keys at same time", "rename", "delete", "recreate", "duplicate"} {
		t.Run(scenario, func(t *testing.T) {
			db, ctx := testdb.Open(t), t.Context()
			coll := db.Collection("subfinder_provider")
			at := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
			seed := SubfinderProvider{
				Id: primitive.NewObjectID(), Provider: subfinderFixtureName, Status: StatusDisable,
				Keys: []string{"inert-old"}, Description: "original", CreateTime: at, UpdateTime: at,
			}
			insert := func(row SubfinderProvider) {
				t.Helper()
				_, err := coll.InsertOne(ctx, row)
				require.NoError(t, err)
			}
			insert(seed)
			other := seed
			other.Id = primitive.NewObjectID()
			if scenario == "duplicate" {
				insert(other)
			}
			store := NewSubfinderProviderModel(db)
			current, err := store.FindByProvider(ctx, subfinderFixtureName)
			if scenario == "duplicate" {
				require.ErrorIs(t, err, ErrProviderConflict)
				require.True(t, current == nil)
			} else {
				require.NoError(t, err)
				require.NotNil(t, current)
			}
			filter := bson.M{"_id": seed.Id}
			switch scenario {
			case "timestamp", "keys at same time", "rename":
				set := bson.M{"update_time": at.Add(time.Second)}
				if scenario == "keys at same time" {
					set = bson.M{"keys": bson.A{"inert-newer"}}
				} else if scenario == "rename" {
					set = bson.M{"provider": "fixture-provider-renamed"}
				}
				result, err := coll.UpdateOne(ctx, filter, bson.M{"$set": set})
				require.NoError(t, err)
				require.EqualValues(t, 1, result.ModifiedCount)
			case "delete", "recreate":
				result, err := coll.DeleteOne(ctx, filter)
				require.NoError(t, err)
				require.EqualValues(t, 1, result.DeletedCount)
				if scenario == "recreate" {
					insert(other)
				}
			}
			snapshot := func() []bson.Raw {
				t.Helper()
				cur, err := coll.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
				require.NoError(t, err)
				var rows []bson.Raw
				require.NoError(t, cur.All(ctx, &rows))
				return rows
			}
			before := snapshot()
			change := SubfinderProvider{Provider: subfinderFixtureName, Status: StatusDisable, Keys: []string{"inert-stale"}}
			_, err = store.SaveIfCurrent(ctx, current, change, nil)
			require.ErrorIs(t, err, ErrProviderConflict)
			require.True(t, reflect.DeepEqual(before, snapshot()), "conflicting save changed provider records")
		})
	}
}
