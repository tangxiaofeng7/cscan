package model

import (
	"context"
	"testing"
	"time"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// 升级后 worker_log 应有 30 天全量 TTL 与 3 天 DEBUG 局部 TTL，且旧的 7 天索引被移除。
func TestWorkerLogTTLIndexMigration(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	client, err := mongo.Connect(ctx, options.Client().SetHosts([]string{"127.0.0.1:" + port}).SetDirect(true))
	require.NoError(t, err)
	t.Cleanup(func() { client.Disconnect(context.Background()) })
	db := client.Database("worker_log_ttl_" + primitive.NewObjectID().Hex())
	t.Cleanup(func() { db.Drop(context.Background()) })

	// 预置旧的 7 天全量 TTL 索引（自动命名 create_time_1），模拟升级前的部署。
	_, err = db.Collection("worker_log").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "create_time", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(7 * 24 * 3600),
	})
	require.NoError(t, err)

	NewWorkerLogModel(db)

	cursor, err := db.Collection("worker_log").Indexes().List(ctx)
	require.NoError(t, err)
	var indexes []bson.M
	require.NoError(t, cursor.All(ctx, &indexes))

	ttl := map[string]bson.M{}
	for _, idx := range indexes {
		if _, ok := idx["expireAfterSeconds"]; ok {
			ttl[idx["name"].(string)] = idx
		}
	}
	require.NotContains(t, ttl, "create_time_1", "旧的 7 天 TTL 索引应被删除")
	require.Len(t, ttl, 2, "应恰好有两个 TTL 索引")

	require.EqualValues(t, workerLogRetentionSeconds, ttl["ttl_all"]["expireAfterSeconds"])
	require.Nil(t, ttl["ttl_all"]["partialFilterExpression"], "全量 TTL 不应带局部过滤")
	require.EqualValues(t, workerLogDebugRetentionSeconds, ttl["ttl_debug"]["expireAfterSeconds"])
	require.Equal(t, bson.M{"level": workerLogDebugLevel}, ttl["ttl_debug"]["partialFilterExpression"])

	// 重复调用须幂等（不报错、索引不变）。
	NewWorkerLogModel(db)
	cursor, err = db.Collection("worker_log").Indexes().List(ctx)
	require.NoError(t, err)
	var again []bson.M
	require.NoError(t, cursor.All(ctx, &again))
	require.Len(t, again, len(indexes))
}
