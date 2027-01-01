package notify

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/internal/egress"
	"cscan/internal/egress/egresstest"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestProxyStatusHandlerInput(t *testing.T) {
	proxyRequest(t, ProxyRequestsHandler(nil), `{"kind":"traffic","items":[{"token":"fixture-private"}]}`, http.StatusBadRequest)
	for _, body := range []string{`{"kind":"fixture-private"}`, `{"kind":"checks","token":"fixture-private"}`, `{"kind":1}`} {
		proxyRequest(t, ProxyRequestsHandler(nil), body, http.StatusBadRequest)
	}
	for _, body := range []string{"", "null", "[]", `{} {}`, `{"nodeIds":"x"}`, `{"nodeIds":[1]}`, `{"fixture-private":1}`} {
		proxyRequest(t, ProxyStatusCheckHandler(nil), body, http.StatusBadRequest)
	}
}

func TestProxyTrafficLogsMongo(t *testing.T) {
	s, ctx, db := proxyTestStore(t)
	read := func() string {
		return proxyRequest(t, ProxyRequestsHandler(s), `{"kind":"traffic"}`, http.StatusOK)
	}
	const empty = `{"code":0,"msg":"success","data":{"items":[]}}`
	require.NoError(t, model.RecordProxyTraffic(ctx, db, nil))
	require.JSONEq(t, empty, read())
	node := primitive.NewObjectID().Hex()
	// 遗留目录字段即便无法解析，也不应影响日志读取。
	_, err := db.Collection("proxy_config").InsertOne(ctx, bson.M{
		"_id": primitive.ObjectID{11: 1}, "catalog": "fixture-private",
	})
	require.NoError(t, err)
	batch := make([]model.ProxyTrafficRecord, model.ProxyRequestLimit+2)
	for i := range batch {
		batch[i] = model.ProxyTrafficRecord{At: time.Unix(int64(i), 0).UTC(), NodeID: node, NodeName: "Node",
			TaskID: "018d9213-cd9f-7e0a-8dc2-59f17f9b2d7a-13", Method: "POST", Status: 200, DurationMS: int64(i)}
	}
	batch[len(batch)-1].Status = 0
	require.NoError(t, model.RecordProxyTraffic(ctx, db, batch[1:]))
	require.NoError(t, model.RecordProxyTraffic(ctx, db, batch[:1])) // 慢请求最后才上报
	var logs struct{ Data model.ProxyTraffic }
	body := read()
	require.NotContains(t, body, "platforms")
	require.NoError(t, json.Unmarshal([]byte(body), &logs))
	require.Len(t, logs.Data.Items, model.ProxyRequestLimit)
	require.Equal(t, batch[len(batch)-1], logs.Data.Items[0])
	require.Equal(t, batch[2], logs.Data.Items[model.ProxyRequestLimit-1])
	for _, body := range []string{"{}", `{"kind":"admin"}`, `{"kind":"checks"}`} {
		require.JSONEq(t, empty, proxyRequest(t, ProxyRequestsHandler(s), body, http.StatusOK))
	}
}

func TestProxyStatusHandlerStoreFailure(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("history outage leaves the completed status available", func(mt *mtest.T) {
		rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(mt).Addr()})
		mt.Cleanup(func() { _ = rdb.Close() })
		id := primitive.NewObjectID().Hex()
		// 使用仅登记节点，无需访问任何外部网络。
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.proxy_config", mtest.FirstBatch, bson.D{
			{Key: "revision", Value: int32(1)}, {Key: "scan_route", Value: nil},
			{Key: "nodes", Value: []model.ProxyNode{{ID: id, Name: "Local", Protocol: "socks4", Host: "127.0.0.1", Port: 1}}},
		}), mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "fixture-private"}))
		s := &svc.ServiceContext{MongoDB: mt.DB, RedisClient: rdb}
		resp := proxyRequest(mt.T, ProxyStatusCheckHandler(s), "{}", http.StatusOK)
		require.Contains(mt, resp, `"ok":false`)
		require.Equal(mt, int64(1), rdb.Exists(mt.Context(), "cscan:proxy:status:"+id).Val())
		require.Len(mt, mt.GetAllStartedEvents(), 2)
	})
	mt.Run("store unavailable", func(mt *mtest.T) {
		closed := redis.NewClient(&redis.Options{Addr: miniredis.RunT(mt).Addr()})
		closed.Close()
		s := &svc.ServiceContext{MongoDB: mt.DB, RedisClient: closed}
		config := mtest.CreateCursorResponse(0, "test.proxy_config", mtest.FirstBatch, bson.D{
			{Key: "revision", Value: int32(1)}, {Key: "scan_route", Value: nil},
			{Key: "nodes", Value: bson.A{bson.D{{Key: "id", Value: "0123456789abcdef01234567"}, {Key: "name", Value: "Dead"},
				{Key: "protocol", Value: "socks5"}, {Key: "host", Value: "127.0.0.1"}, {Key: "port", Value: 1}, {Key: "enabled", Value: true}}}},
		})
		for _, handler := range []http.HandlerFunc{ProxyStatusGetHandler(s), ProxyStatusCheckHandler(s)} {
			mt.AddMockResponses(config)
			proxyRequest(mt.T, handler, `{}`, http.StatusServiceUnavailable)
		}
	})
}

// proxyTestStore 连接一次性 MongoDB 与 Redis；未提供端口时跳过。
func proxyTestStore(t *testing.T) (*svc.ServiceContext, context.Context, *mongo.Database) {
	t.Helper()
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	client, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://127.0.0.1:"+port).SetDirect(true))
	require.NoError(t, err)
	db := client.Database("cscan_test_proxy_status_" + primitive.NewObjectID().Hex())
	t.Cleanup(func() {
		_ = db.Drop(context.Background())
		_ = client.Disconnect(context.Background())
	})
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return &svc.ServiceContext{MongoDB: db, RedisClient: rdb}, ctx, db
}

func TestProxyStatusHandlersMongo(t *testing.T) {
	s, ctx, db := proxyTestStore(t)
	t.Setenv("CSCAN_PROXY_KEY", "")
	serve := func(body string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	// 探测目标换成本地服务，避免测试访问外网：国内链路经 baidu 判定可达并由 ipip.net 给出国内出口，海外链路由 trace 给出海外出口。
	previousDomestic, previousOverseas := egress.DomesticTargets, egress.OverseasTargets
	egress.DomesticTargets = egress.Targets{
		Liveness: []egress.Target{{URL: serve("<html>百度一下</html>"), Status: http.StatusOK}},
		Echo:     []string{serve("当前 IP：183.129.105.30  来自于：中国 浙江 杭州\n")},
	}
	egress.OverseasTargets = egress.Targets{Liveness: []egress.Target{{URL: serve("ip=203.0.113.7\nloc=US\n"), Status: http.StatusOK, Echo: true}}}
	t.Cleanup(func() { egress.DomesticTargets, egress.OverseasTargets = previousDomestic, previousOverseas })
	proxy := egresstest.NewHTTP(t, "", "")
	_, service, err := net.SplitHostPort(proxy.Address())
	require.NoError(t, err)
	port, err := strconv.Atoi(service)
	require.NoError(t, err)
	id := primitive.NewObjectID().Hex()
	node := model.ProxyNode{ID: id, Name: "Office", Enabled: true, Protocol: "http", Host: "127.0.0.1", Port: port}
	_, err = model.SaveProxyConfig(ctx, db, model.ProxyConfig{Nodes: []model.ProxyNode{node}}, nil)
	require.NoError(t, err)

	result := proxyRequest(t, ProxyStatusGetHandler(s), "", http.StatusOK)
	require.JSONEq(t, `{"code":0,"msg":"success","data":{"list":[]}}`, result)
	result = proxyRequest(t, ProxyStatusCheckHandler(s), `{"nodeIds":["`+id+`"]}`, http.StatusOK)
	var reply struct {
		Data struct{ List []map[string]any } `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(result), &reply))
	require.Len(t, reply.Data.List, 1)
	checked := reply.Data.List[0]
	domestic, overseas := checked["domestic"].(map[string]any), checked["overseas"].(map[string]any)
	require.Equal(t, map[string]any{"nodeId": id, "ok": true, "latencyMs": checked["latencyMs"], "exitIp": "203.0.113.7",
		"region": "us", "checkedAt": checked["checkedAt"], "domestic": domestic, "overseas": overseas}, checked)
	require.Equal(t, map[string]any{"ok": true, "latencyMs": domestic["latencyMs"], "exitIp": "183.129.105.30", "region": "cn"}, domestic)
	require.Equal(t, map[string]any{"ok": true, "latencyMs": overseas["latencyMs"], "exitIp": "203.0.113.7", "region": "us"}, overseas)
	require.GreaterOrEqual(t, checked["latencyMs"], float64(0))
	require.GreaterOrEqual(t, domestic["latencyMs"], float64(0))
	require.NotEmpty(t, checked["checkedAt"])
	result = proxyRequest(t, ProxyStatusGetHandler(s), `{}`, http.StatusOK)
	require.Contains(t, result, `"exitIp":"203.0.113.7"`)
	proxyRequest(t, ProxyStatusCheckHandler(s), `{"nodeIds":["unknown"]}`, http.StatusBadRequest)

	// 刷新状态和无效检测都不能产生额外记录。日志与 Redis 中的最近状态独立。
	require.NoError(t, s.RedisClient.FlushDB(ctx).Err())
	for _, body := range []string{"", "{}", `{"kind":"admin"}`} {
		result = proxyRequest(t, ProxyRequestsHandler(s), body, http.StatusOK)
		require.JSONEq(t, `{"code":0,"msg":"success","data":{"items":[]}}`, result)
	}
	var logs struct{ Data model.ProxyChecks }
	result = proxyRequest(t, ProxyRequestsHandler(s), `{"kind":"checks"}`, http.StatusOK)
	require.NoError(t, json.Unmarshal([]byte(result), &logs))
	require.Len(t, logs.Data.Items, 1)
	row := logs.Data.Items[0]
	require.Equal(t, id, row.NodeID)
	require.Equal(t, "Office", row.NodeName)
	require.True(t, row.OK)
	require.Equal(t, "203.0.113.7", row.ExitIP)
	require.Equal(t, "us", row.Region)
	require.Equal(t, model.ProxyCheckLink{OK: true, LatencyMS: row.Domestic.LatencyMS, ExitIP: "183.129.105.30", Region: "cn"}, row.Domestic)
	require.Equal(t, model.ProxyCheckLink{OK: true, LatencyMS: row.Overseas.LatencyMS, ExitIP: "203.0.113.7", Region: "us"}, row.Overseas)
	require.Equal(t, checked["latencyMs"], float64(row.LatencyMS))
	require.False(t, row.At.IsZero())
	require.NotContains(t, result, "127.0.0.1")
}

func TestProxyCheckLogsOmitSecretsMongo(t *testing.T) {
	s, ctx, db := proxyTestStore(t)
	t.Setenv("CSCAN_PROXY_KEY", "")
	node := model.ProxyNode{ID: primitive.NewObjectID().Hex(), Name: "Lab", Protocol: "http",
		Host: "127.0.0.1", Port: 8080, Username: "private-user"}
	require.NoError(t, model.NewProxyPasswords("previous-redis-fixture").SetPassword(&node, "fixture-private"))
	_, err := model.SaveProxyConfig(ctx, db, model.ProxyConfig{Nodes: []model.ProxyNode{node}}, nil)
	require.NoError(t, err)
	s.Config.Redis.Pass = "shared-redis-fixture"
	proxyRequest(t, ProxyStatusCheckHandler(s), "{}", http.StatusOK)
	result := proxyRequest(t, ProxyRequestsHandler(s), `{"kind":"checks"}`, http.StatusOK)
	require.Contains(t, result, `"ok":false`)
	require.Contains(t, result, `"error":"凭据无法`)
	require.NotContains(t, result, "private-user")
	raw, err := db.Collection("proxy_request_log").FindOne(ctx, bson.M{"_id": "checks"}).Raw()
	require.NoError(t, err)
	for _, secret := range []string{"private-user", "fixture-private", string(node.Ciphertext)} {
		require.NotContains(t, string(raw), secret)
	}
}
