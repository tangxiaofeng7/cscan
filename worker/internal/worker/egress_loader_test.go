package worker

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"cscan/internal/egress"
	"cscan/internal/egress/egresstest"
	"cscan/internal/model"
	"cscan/internal/scheduler"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	egressUnconfirmed  = "扫描出口配置无法确认，已拒绝执行"
	egressNoNode       = "扫描出口不可用，已拒绝执行"
	egressNoCredential = "扫描出口节点凭据不可用，已拒绝执行"
)

// 没有任何存储可读时无法确认出口，即使从未配置过代理也必须拒绝。
func TestEgressUnavailable(t *testing.T) {
	_, err := newTestWorker(1).loadTaskEgress(t.Context(), model.ProxyScanPhases)
	require.EqualError(t, err, egressUnconfirmed)
}

func TestEgressReverifyRefusal(t *testing.T) {
	db := egressDatabase(t)
	_, err := db.Collection("proxy_config").InsertOne(context.Background(), bson.M{"_id": primitive.ObjectID{11: 1}, "revision": 1, "nodes": bson.A{}})
	require.NoError(t, err)
	replies := make(chan VulReverifyReq, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/worker/task/vul/reverify":
			var req VulReverifyReq
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			replies <- req
		case "/api/v1/worker/task/update":
		default:
			t.Error("unexpected request")
		}
		_, _ = w.Write([]byte(`{"code":0,"success":true}`))
	}))
	defer server.Close()
	w := newTestWorker(1)
	w.mongoDB = db
	w.httpClient = NewWorkerHTTPClient(server.URL, "", "test")
	w.executeTask(&scheduler.TaskInfo{TaskId: "owner", Config: `{"taskType":"vuln_reverify","vulnId":"record"}`, LeaseToken: "synthetic"})
	require.Equal(t, 1, len(replies))
	req := <-replies
	require.Equal(t, "inconclusive", req.Conclusion)
	require.Equal(t, "扫描出口不可用，未执行复验", req.Message)
	require.Equal(t, []string{"egress_unavailable"}, req.Evidence.ReasonCodes)
}

func egressDatabase(t *testing.T) *mongo.Database {
	t.Helper()
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	client, err := mongo.Connect(ctx, options.Client().SetHosts([]string{"127.0.0.1:" + port}).SetDirect(true))
	require.NoError(t, err)
	t.Cleanup(func() { client.Disconnect(context.Background()) })
	db := client.Database("egress_" + primitive.NewObjectID().Hex())
	t.Cleanup(func() { db.Drop(context.Background()) })
	// 全局黑名单必须存在且有效，任务才能走到出口检查。
	_, err = db.Collection("blacklist_config").InsertOne(ctx, bson.M{"status": "enable", "rules": "*.example.test"})
	require.NoError(t, err)
	return db
}

func egressNode(t *testing.T, addr, protocol, password string) model.ProxyNode {
	t.Helper()
	host, service, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(service)
	id := primitive.NewObjectID().Hex()
	node := model.ProxyNode{ID: id, Name: "Node-" + id[len(id)-6:], Enabled: true, Protocol: protocol, Host: host, Port: port, Username: "team"}
	if password != "" {
		require.NoError(t, model.NewProxyPasswords(os.Getenv("CSCAN_REDIS_PASSWORD")).SetPassword(&node, password))
	}
	return node
}

// saveProxyConfig 用给定的出口与节点替换单例配置；两者都为空时只清空，模拟从未保存过。
func saveProxyConfig(t *testing.T, db *mongo.Database, route *model.ProxyScanRoute, nodes ...model.ProxyNode) {
	t.Helper()
	_, err := db.Collection("proxy_config").DeleteMany(context.Background(), bson.M{})
	require.NoError(t, err)
	if route == nil && nodes == nil {
		return
	}
	ids := make([]string, len(nodes))
	for i, node := range nodes {
		ids[i] = node.ID
	}
	_, err = model.SaveProxyConfig(context.Background(), db, model.ProxyConfig{ScanRoute: route, Nodes: nodes}, nil)
	require.NoError(t, err)
}

func TestEgressGuardMongo(t *testing.T) {
	db := egressDatabase(t)
	t.Setenv("CSCAN_PROXY_KEY", "")
	// 更换共享配置后，之前保存的密码不能再解开。
	t.Setenv("CSCAN_REDIS_PASSWORD", strings.Repeat("21", 32))
	const proceeds = "Target is empty"
	// 出口只在任务包含经代理的阶段时才需要确认。
	const proxied = `{"portscan":{"enable":true}}`
	healthy := egresstest.NewHTTP(t, "", "")
	dead := egressNode(t, egresstest.ClosedAddr(t), "http", "")
	rejected := egressNode(t, egresstest.NewHTTP(t, "team", "private-fixture").Address(), "http", "wrong-fixture")
	locked := egressNode(t, egresstest.NewSocks(t, "team", "private-fixture").Address(), "socks5", "private-fixture")
	plain := egressNode(t, healthy.Address(), "http", "")
	route := func(enabled bool, nodes ...model.ProxyNode) *model.ProxyScanRoute {
		ids := make([]string, len(nodes))
		for i, node := range nodes {
			ids[i] = node.ID
		}
		return &model.ProxyScanRoute{Enabled: enabled, NodeIDs: ids}
	}
	for _, tc := range []struct {
		name   string
		key    string
		route  *model.ProxyScanRoute
		nodes  []model.ProxyNode
		legacy bool
		want   string
	}{
		{"no document", "21", nil, nil, false, proceeds},
		{"legacy document", "21", route(false, dead), []model.ProxyNode{dead}, true, proceeds},
		{"disabled route", "21", route(false, dead), []model.ProxyNode{dead}, false, proceeds},
		{"healthy node", "21", route(true, plain), []model.ProxyNode{plain}, false, proceeds},
		{"authenticated node", "21", route(true, locked), []model.ProxyNode{locked}, false, proceeds},
		{"dead node", "21", route(true, dead), []model.ProxyNode{dead}, false, egressNoNode + "：没有可用的代理节点：不可达 1"},
		{"wrong credentials", "21", route(true, rejected), []model.ProxyNode{rejected}, false, egressNoNode + "：没有可用的代理节点：认证被拒 1"},
		{"undecryptable credential", "22", route(true, locked), []model.ProxyNode{locked}, false, egressNoCredential},
		{"skips dead and locked", "22", route(true, dead, plain, locked), []model.ProxyNode{dead, plain, locked}, false, proceeds},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CSCAN_REDIS_PASSWORD", strings.Repeat(tc.key, 32))
			saveProxyConfig(t, db, tc.route, tc.nodes...)
			if tc.legacy {
				// 旧格式只有通知字段，并未写入 scan_route。
				_, err := db.Collection("proxy_config").UpdateOne(context.Background(), bson.M{}, bson.M{
					"$unset": bson.M{"scan_route": ""},
					"$set":   bson.M{"notify_node_id": ""},
				})
				require.NoError(t, err)
			}
			assertExclusionStop(t, db, proxied, tc.want)
		})
	}
	t.Run("corrupt document", func(t *testing.T) {
		saveProxyConfig(t, db, nil)
		_, err := db.Collection("proxy_config").InsertOne(context.Background(),
			bson.M{"_id": primitive.ObjectID{11: 1}, "revision": 1, "nodes": bson.A{}})
		require.NoError(t, err)
		assertExclusionStop(t, db, "{}", egressUnconfirmed)
	})
	t.Run("handshake reaches the proxy", func(t *testing.T) {
		proxy := egresstest.NewHTTP(t, "", "")
		node := egressNode(t, proxy.Address(), "http", "")
		saveProxyConfig(t, db, route(true, node), node)
		assertExclusionStop(t, db, proxied, proceeds)
		require.NotEmpty(t, proxy.Requests())
	})
	t.Run("task without a proxied phase", func(t *testing.T) {
		selected := route(true, dead)
		selected.Phases = []string{"poc"}
		saveProxyConfig(t, db, selected, dead)
		assertExclusionStop(t, db, proxied, proceeds)
	})
}

func TestLoadTaskEgress(t *testing.T) {
	db := egressDatabase(t)
	t.Setenv("CSCAN_REDIS_PASSWORD", strings.Repeat("23", 32))
	firstProxy, secondProxy := egresstest.NewHTTP(t, "", ""), egresstest.NewSocks(t, "", "")
	first := egressNode(t, firstProxy.Address(), "http", "")
	second := egressNode(t, secondProxy.Address(), "socks5", "")
	locked := egressNode(t, egresstest.NewHTTP(t, "", "").Address(), "http", "private-fixture")
	w := newTestWorker(1)
	w.mongoDB = db
	enabled := func(nodes ...model.ProxyNode) *model.ProxyScanRoute {
		ids := make([]string, len(nodes))
		for i, node := range nodes {
			ids[i] = node.ID
		}
		return &model.ProxyScanRoute{Enabled: true, NodeIDs: ids}
	}

	saveProxyConfig(t, db, enabled(first, second), first, second)
	scanEgressSelector = &egress.Selector{}
	exit, err := w.loadTaskEgress(t.Context(), model.ProxyScanPhases)
	require.NoError(t, err)
	require.Zero(t, exit.locked)
	require.Equal(t, first.ID, exit.route.NodeID)
	require.Equal(t, "http://"+firstProxy.Address(), exit.route.SafeString())
	// 节点只有用户名时仍以空密码做 Basic 认证。
	require.Equal(t, []egresstest.Request{egresstest.Seen("GET", firstProxy.Address()+"/", egresstest.Basic("team", ""))}, firstProxy.Requests())
	exit, err = w.loadTaskEgress(t.Context(), model.ProxyScanPhases)
	require.NoError(t, err)
	require.Equal(t, second.ID, exit.route.NodeID, "tasks rotate across healthy nodes")

	// 凭据无法在此 Worker 解开的节点被跳过，不影响其余节点。
	t.Setenv("CSCAN_REDIS_PASSWORD", strings.Repeat("24", 32))
	saveProxyConfig(t, db, enabled(first, locked), first, locked)
	exit, err = w.loadTaskEgress(t.Context(), model.ProxyScanPhases)
	require.NoError(t, err)
	require.Equal(t, 1, exit.locked)
	require.Equal(t, first.ID, exit.route.NodeID)

	saveProxyConfig(t, db, nil)
	exit, err = w.loadTaskEgress(t.Context(), model.ProxyScanPhases)
	require.NoError(t, err)
	require.Nil(t, exit.route)
	require.Zero(t, exit.locked, "no scan route means direct")

	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = w.loadTaskEgress(expired, model.ProxyScanPhases)
	require.EqualError(t, err, egressUnconfirmed)
}

// 只有任务包含经代理的阶段才选定出口；其余任务直连，节点不可用也不受影响。
func TestLoadTaskEgressFollowsPhases(t *testing.T) {
	db := egressDatabase(t)
	t.Setenv("CSCAN_REDIS_PASSWORD", strings.Repeat("25", 32))
	dead := egressNode(t, egresstest.ClosedAddr(t), "http", "")
	healthy := egressNode(t, egresstest.NewHTTP(t, "", "").Address(), "http", "")
	w := newTestWorker(1)
	w.mongoDB = db
	selected := func(phases []string, nodes ...model.ProxyNode) *model.ProxyScanRoute {
		route := routeFor(nodes...)
		route.Phases = phases
		return route
	}

	saveProxyConfig(t, db, selected([]string{"fingerprint", "poc"}, dead), dead)
	exit, err := w.loadTaskEgress(t.Context(), []string{"portscan", "domainscan"})
	require.NoError(t, err)
	require.Nil(t, exit.route)
	_, err = w.loadTaskEgress(t.Context(), []string{"portscan", "poc"})
	require.EqualError(t, err, egressNoNode+"：没有可用的代理节点：不可达 1")

	// 未配置阶段的旧文档按全部阶段经代理处理。
	saveProxyConfig(t, db, selected(nil, healthy), healthy)
	exit, err = w.loadTaskEgress(t.Context(), []string{"portscan"})
	require.NoError(t, err)
	require.Equal(t, healthy.ID, exit.route.NodeID)
}

// 阶段上下文只让勾选的阶段经出口，其余阶段与直连完全一致。
func TestScanEgressContext(t *testing.T) {
	proxy := egresstest.NewHTTP(t, "team", "private-fixture")
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(origin.Close)
	route := egressRoute(t, proxy, "Office")
	base := egress.WithRoute(t.Context(), route)
	subset := scanEgress{route: route, policy: &model.ProxyScanRoute{Enabled: true, Phases: []string{"fingerprint"}}}

	require.Same(t, base, subset.context(base, "fingerprint"))
	require.Same(t, base, subset.context(base, "portscan", "fingerprint"))
	direct := subset.context(base, "portscan", "poc")
	require.Nil(t, egress.FromContext(direct))
	resp, err := egress.FromContext(direct).Client(&http.Client{}).Get(origin.URL)
	require.NoError(t, err)
	resp.Body.Close()
	require.Empty(t, proxy.Requests(), "未勾选的阶段不经过出口")
	bare := t.Context()
	require.Same(t, bare, scanEgress{}.context(bare, "poc"), "未选定出口时保持直连")

	legacy := scanEgress{route: route, policy: &model.ProxyScanRoute{Enabled: true}}
	require.Same(t, base, legacy.context(base, "poc"), "旧配置的全部阶段都经出口")
	require.Contains(t, legacy.describe([]string{"poc"}), "全部扫描流量")
	require.Contains(t, subset.describe([]string{"portscan", "fingerprint"}), "指纹识别经代理「Office」")
	require.Contains(t, subset.describe([]string{"portscan", "fingerprint"}), "其余阶段直连")
}
