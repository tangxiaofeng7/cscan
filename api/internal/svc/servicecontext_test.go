package svc

import (
	"sync"
	"testing"
	"time"

	"cscan/api/internal/config"
	"cscan/pkg/cache"
	"cscan/pkg/testdb"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var _ func(config.Config) (*ServiceContext, error) = NewServiceContext

func TestNewServiceContext_InvalidMongoUri_ReturnsError(t *testing.T) {
	var c config.Config
	c.Mongo.Uri = "invalid-scheme://"
	if service, err := NewServiceContext(c); service != nil || err == nil || err.Error() != "MongoDB connection failed" {
		t.Fatalf("expected URI validation failure, got %v", err)
	}
}

func TestNewServiceContext_InvalidRedis_ReturnsError(t *testing.T) {
	db, uri := testdb.OpenPort(t)
	var c config.Config
	c.Mongo.Uri, c.Mongo.DbName = uri, db.Name()
	// A syntactically invalid address fails before any Redis dial or DNS lookup.
	c.Redis.Host = "127.0.0.1:65536"
	if service, err := NewServiceContext(c); service != nil || err == nil || err.Error() != "Redis ping failed" {
		t.Fatalf("expected Redis ping failure, got %v", err)
	}
}

func TestStartupUserConstraints(t *testing.T) {
	for _, state := range []string{"missing", "custom-name", "duplicates", "non-unique"} {
		t.Run(state, func(t *testing.T) {
			db := testdb.Open(t)
			var c config.Config
			c.Mongo.Uri, c.Mongo.DbName = testdb.URI(t), db.Name()
			// Stop after the Mongo checks, without starting any other services.
			c.Redis.Host = "127.0.0.1:65536"
			coll := db.Collection("user")
			if state == "duplicates" {
				_, err := coll.InsertMany(t.Context(), []any{bson.M{"username": "same"}, bson.M{"username": "same"}})
				require.NoError(t, err)
			}
			if state == "custom-name" || state == "non-unique" {
				opts := options.Index().SetUnique(state == "custom-name")
				if state == "custom-name" {
					opts.SetName("custom_username_index")
				}
				_, err := coll.Indexes().CreateOne(t.Context(), mongo.IndexModel{Keys: bson.D{{Key: "username", Value: 1}}, Options: opts})
				require.NoError(t, err)
			}
			service, err := NewServiceContext(c)
			require.Nil(t, service)
			switch state {
			case "duplicates":
				require.ErrorContains(t, err, "duplicate users")
				count, err := coll.CountDocuments(t.Context(), bson.M{"username": "same"})
				require.NoError(t, err)
				require.EqualValues(t, 2, count)
			case "non-unique":
				require.ErrorContains(t, err, "cannot ensure user indexes")
			default:
				require.EqualError(t, err, "Redis ping failed")
				_, err = coll.InsertOne(t.Context(), bson.M{"username": "one", "role": "superadmin", "first_deploy": true})
				require.NoError(t, err)
				for _, row := range []bson.M{{"username": "one"}, {"username": "two", "role": "superadmin"}, {"username": "three", "first_deploy": true}} {
					_, err = coll.InsertOne(t.Context(), row)
					require.True(t, mongo.IsDuplicateKeyError(err))
				}
			}
		})
	}
}

func TestServiceContextClose(t *testing.T) {
	ctx := t.Context()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://127.0.0.1:1").SetServerSelectionTimeout(100*time.Millisecond))
	require.NoError(t, err)
	s := &ServiceContext{
		MongoClient: client,
		RedisClient: redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()}),
		QueryCache:  cache.NewLocalCache(time.Minute),
	}
	require.NoError(t, s.RedisClient.Ping(ctx).Err())
	var calls sync.WaitGroup
	for range 5 {
		calls.Go(s.Close)
	}
	calls.Wait()
	require.ErrorIs(t, s.MongoClient.Ping(ctx, nil), mongo.ErrClientDisconnected)
	require.ErrorIs(t, s.RedisClient.Ping(ctx).Err(), redis.ErrClosed)
	(&ServiceContext{}).Close()
}
