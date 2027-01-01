package model

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestOnlineImportConcurrentMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	stores := []*OnlineAssetStore{NewOnlineAssetStore(db), NewOnlineAssetStore(db)}
	const writers = 24
	for _, port := range []int{443, 0} {
		t.Run(fmt.Sprintf("port-%d", port), func(t *testing.T) {
			for iteration := 0; iteration < 10; iteration++ {
				host := fmt.Sprintf("import-%d-%d.example.test", port, iteration)
				authority := host
				if port > 0 {
					authority += ":443"
				}
				start := make(chan struct{})
				type receipt struct {
					write OnlineAssetWrite
					err   error
				}
				done := make(chan receipt, writers)
				var ready sync.WaitGroup
				ready.Add(writers)
				for i := range writers {
					go func() {
						ready.Done()
						<-start
						title := fmt.Sprintf("record-%d", i)
						row := &Asset{Host: host, Port: port, Authority: authority, Title: title, Source: "onlineapi", CreateTime: time.Now()}
						write, err := stores[i%len(stores)].Insert(ctx, row, title)
						done <- receipt{write, err}
					}()
				}
				ready.Wait()
				close(start)
				created := 0
				var errs []error
				for range writers {
					result := <-done
					if result.err != nil {
						errs = append(errs, result.err)
					}
					if result.write == OnlineAssetCreated {
						created++
					}
				}
				n, err := db.Collection("asset").CountDocuments(ctx, bson.M{"authority": authority})
				require.NoError(t, err)
				require.EqualValues(t, 1, n, "duplicate inventory rows at iteration %d", iteration)
				require.Empty(t, errs)
				require.Equal(t, 1, created)
				var saved Asset
				require.NoError(t, db.Collection("asset").FindOne(ctx, bson.M{"authority": authority}).Decode(&saved))
				require.True(t, saved.PendingImport == nil)
				var history AssetHistory
				n, err = db.Collection("asset_history").CountDocuments(ctx, bson.M{"authority": authority})
				require.NoError(t, err)
				require.EqualValues(t, 1, n)
				require.NoError(t, db.Collection("asset_history").FindOne(ctx, bson.M{"assetId": saved.Id.Hex()}).Decode(&history))
				require.Equal(t, saved.Title, history.Title)
				require.Equal(t, saved.Title, history.TaskId)
			}
		})
	}
}

func TestOnlineImportIndexMongo(t *testing.T) {
	t.Run("timeout does not poison the next import", func(t *testing.T) {
		db, cleanup := mongoTestDB(t)
		defer cleanup()
		ctx := t.Context()
		store := NewOnlineAssetStore(db)
		row := Asset{Host: "timeout.example.test", Port: 443, Authority: "timeout.example.test:443", Source: "onlineapi", CreateTime: time.Now()}
		expired, cancel := context.WithTimeout(ctx, 0)
		defer cancel()
		_, err := store.Insert(expired, &row, "expired")
		require.Error(t, err)
		require.True(t, mongo.IsTimeout(err))
		count := func(want int) {
			t.Helper()
			for _, name := range []string{"asset", "asset_history"} {
				n, err := db.Collection(name).CountDocuments(ctx, bson.M{})
				require.NoError(t, err)
				require.EqualValues(t, want, n, name)
			}
		}
		count(0)
		retry := row
		write, err := store.Insert(ctx, &retry, "retry")
		require.NoError(t, err)
		require.Equal(t, OnlineAssetCreated, write)
		write, err = store.Insert(ctx, &row, "duplicate")
		require.NoError(t, err)
		require.Equal(t, OnlineAssetSkipped, write)
		count(1)
		var saved Asset
		require.NoError(t, db.Collection("asset").FindOne(ctx, bson.M{}).Decode(&saved))
		require.Nil(t, saved.PendingImport)
		require.Equal(t, "retry", saved.FirstSeenTaskId)
	})
	t.Run("legacy duplicates untouched", func(t *testing.T) {
		db, cleanup := mongoTestDB(t)
		defer cleanup()
		ctx, coll := t.Context(), db.Collection("asset")
		host := "old.example.test"
		for _, source := range []string{"manual", "scan"} {
			_, err := coll.InsertOne(ctx, bson.M{"host": host, "port": 80, "source": source, "memo": "keep"})
			require.NoError(t, err)
		}
		store := NewOnlineAssetStore(db)
		write, err := store.Insert(ctx, &Asset{Host: host, Port: 80, Source: "onlineapi"}, "")
		require.NoError(t, err)
		require.Equal(t, OnlineAssetSkipped, write)
		n, err := coll.CountDocuments(ctx, bson.M{"host": host, "memo": "keep", "online_import": bson.M{"$exists": false}})
		require.NoError(t, err)
		require.EqualValues(t, 2, n)
		write, err = store.Insert(ctx, &Asset{Host: host, Port: 443, Source: "onlineapi", Authority: host + ":443", CreateTime: time.Now()}, "")
		require.NoError(t, err)
		require.Equal(t, OnlineAssetCreated, write)
	})
	t.Run("conflicting index refuses import", func(t *testing.T) {
		db, cleanup := mongoTestDB(t)
		defer cleanup()
		ctx, coll := t.Context(), db.Collection("asset")
		_, err := coll.Indexes().CreateOne(ctx, mongo.IndexModel{
			Keys: bson.D{{Key: "other", Value: 1}}, Options: options.Index().SetName("online_import_host_port"),
		})
		require.NoError(t, err)
		store := NewOnlineAssetStore(db)
		_, err = store.Insert(ctx, &Asset{Host: "test.example", Port: 443, Source: "onlineapi"}, "")
		require.Error(t, err)
		n, err := coll.CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.Zero(t, n)
		_, err = coll.Indexes().DropOne(ctx, "online_import_host_port")
		require.NoError(t, err)
		write, err := store.Insert(ctx, &Asset{Host: "test.example", Port: 443, Source: "onlineapi", Authority: "test.example:443", CreateTime: time.Now()}, "")
		require.NoError(t, err)
		require.Equal(t, OnlineAssetCreated, write)
	})
}
