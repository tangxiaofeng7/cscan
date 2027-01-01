package logic

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/bsontype"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestProxyAdminImportMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	t.Setenv("CSCAN_PROXY_KEY", "")
	service := &svc.ServiceContext{MongoDB: db}
	service.Config.Redis.Pass = "shared-redis-fixture"
	actor := ProxyActor{Name: "Editor", IP: "127.0.0.1"}
	var revision int64
	result, err := ImportProxies(ctx, service, ProxyImportRequest{Revision: &revision,
		Content: "\ufeff# comment\r\nexample.test:80\nEXAMPLE.TEST:80\nbad\napp:fixture-private@branch.example:8080"}, actor)
	require.NoError(t, err)
	require.Equal(t, 2, result.Imported)
	require.Equal(t, 1, result.Existed)
	require.Equal(t, 1, result.Invalid)
	require.Equal(t, 4, result.InvalidLines[0].Line)
	cfg, err := GetProxyConfig(ctx, db)
	require.NoError(t, err)
	require.Equal(t, result.Config, cfg)
	require.False(t, cfg.ScanRoute.Enabled)
	require.Empty(t, cfg.ScanRoute.NodeIDs)
	require.True(t, cfg.Nodes[1].HasPassword)
	// 过期的版本号被拒绝；重复导入只计为已存在，不改动配置。
	_, err = ImportProxies(ctx, service, ProxyImportRequest{Revision: &revision, Content: "other.test:80"}, actor)
	require.ErrorIs(t, err, ErrProxyConflict)
	dupe, err := ImportProxies(ctx, service, ProxyImportRequest{Revision: &cfg.Revision, Content: "app@branch.example:8080"}, actor)
	require.NoError(t, err)
	require.Equal(t, 1, dupe.Existed)
	require.Equal(t, cfg, dupe.Config)
	history, err := GetProxyHistory(ctx, db, ProxyHistoryRequest{Page: 1, PageSize: 30})
	require.NoError(t, err)
	require.Equal(t, 2, history.Total)
	require.Equal(t, 1, func() int {
		total := 0
		for _, ev := range history.List {
			if ev.Outcome == "success" {
				total++
			}
			require.Equal(t, "Editor", ev.ActorName)
		}
		return total
	}())
	for _, value := range []any{result, history} {
		raw, err := json.Marshal(value)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "fixture-private")
	}
	raw, err := db.Collection("proxy_config").FindOne(ctx, bson.M{}).Raw()
	require.NoError(t, err)
	require.NotContains(t, string(raw), "fixture-private")
}

// 旧文档里的订阅资料随下一次保存清除，节点与审计历史不受影响。
func TestProxyLegacyCatalogRemovedMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	t.Setenv("CSCAN_PROXY_KEY", "")
	id := primitive.NewObjectID().Hex()
	node := model.ProxyNode{ID: primitive.NewObjectID().Hex(), Name: "Node", Protocol: "http", Host: "node.example", Port: 80}
	_, err := db.Collection("proxy_config").InsertOne(ctx, bson.M{
		"_id": primitive.ObjectID{11: 1}, "revision": 4, "scan_route": nil, "nodes": []model.ProxyNode{node},
		"catalog": bson.M{"items": bson.A{bson.M{"kind": "subscription", "id": id, "name": "Office", "source": []byte("legacy-private")}}},
	})
	require.NoError(t, err)
	var revision int64 = 4
	_, err = SaveProxyConfig(ctx, &svc.ServiceContext{MongoDB: db},
		ProxyConfigRequest{Revision: &revision, Nodes: []ProxyNodeEdit{{ProxyNode: node}}}, ProxyActor{})
	require.NoError(t, err)
	raw, err := db.Collection("proxy_config").FindOne(ctx, bson.M{}).Raw()
	require.NoError(t, err)
	require.Equal(t, bsontype.Type(0), raw.Lookup("catalog").Type, "legacy catalog removed")
	require.NotContains(t, string(raw), "legacy-private")
	cfg, err := model.LoadProxyConfig(ctx, db)
	require.NoError(t, err)
	require.Len(t, cfg.Nodes, 1)
	require.Equal(t, int64(5), cfg.Revision)
}

func TestProxyAdminRequestsMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	page, err := model.ReadProxyRequests(ctx, db)
	require.NoError(t, err)
	require.NotNil(t, page.Items)
	for i := 0; i < model.ProxyRequestLimit+2; i++ {
		require.NoError(t, model.RecordProxyRequest(ctx, db, model.ProxyRequestRecord{
			Operation: "config/get", Actor: fmt.Sprint(i), Status: 200, At: time.Now().UTC()}))
	}
	page, err = model.ReadProxyRequests(ctx, db)
	require.NoError(t, err)
	require.Len(t, page.Items, model.ProxyRequestLimit)
	require.Equal(t, fmt.Sprint(model.ProxyRequestLimit+1), page.Items[0].Actor)
	require.Equal(t, "2", page.Items[len(page.Items)-1].Actor)
}

func TestProxyCheckLogLimitMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	require.NoError(t, model.RecordProxyRequest(ctx, db, model.ProxyRequestRecord{Operation: "status/check"}))
	require.NoError(t, model.RecordProxyChecks(ctx, db, nil))
	empty, err := model.ReadProxyChecks(ctx, db)
	require.NoError(t, err)
	require.NotNil(t, empty.Items)
	require.Empty(t, empty.Items)
	batch := make([]model.ProxyCheckRecord, model.ProxyRequestLimit+2)
	for i := range batch {
		batch[i] = model.ProxyCheckRecord{At: time.Unix(int64(i), 0).UTC(), NodeName: fmt.Sprint(i)}
	}
	require.NoError(t, model.RecordProxyChecks(ctx, db, batch))
	require.NoError(t, model.RecordProxyChecks(ctx, db, batch[:1]))
	page, err := model.ReadProxyChecks(ctx, db)
	require.NoError(t, err)
	require.Len(t, page.Items, model.ProxyRequestLimit)
	require.Equal(t, batch[len(batch)-1], page.Items[0])
	require.Equal(t, batch[2], page.Items[len(page.Items)-1])
	admin, err := model.ReadProxyRequests(ctx, db)
	require.NoError(t, err)
	require.Len(t, admin.Items, 1)
	require.Equal(t, "status/check", admin.Items[0].Operation)
}
