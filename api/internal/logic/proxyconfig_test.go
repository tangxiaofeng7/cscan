package logic

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/internal/notification"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

// pushedHistory 返回第 index 次更新命令追加到历史的记录。
func pushedHistory(mt *mtest.T, index int) model.ProxyHistoryEvent {
	mt.Helper()
	var pushed []model.ProxyHistoryEvent
	for _, event := range mt.GetAllStartedEvents() {
		if event.CommandName != "update" {
			continue
		}
		raw := event.Command.Lookup("updates").Array().Index(0).Value().Document().
			Lookup("u").Document().Lookup("$push").Document().
			Lookup("history").Document().Lookup("$each").Array().Index(0).Value().Document()
		var record model.ProxyHistoryEvent
		require.NoError(mt, bson.Unmarshal(raw, &record))
		pushed = append(pushed, record)
	}
	require.Greater(mt, len(pushed), index)
	return pushed[index]
}

func TestProxyConfigRejectsInvalidEdits(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("malformed requests never reach the store", func(mt *mtest.T) {
		ctx, db := mt.Context(), mt.DB
		rev := int64(0)
		for _, req := range []ProxyConfigRequest{
			{Nodes: []ProxyNodeEdit{}},
			{Revision: &rev},
			{Revision: &rev, Nodes: []ProxyNodeEdit{}, ScanRoute: &ProxyScanRouteEdit{}},
		} {
			_, err := SaveProxyConfig(ctx, &svc.ServiceContext{MongoDB: db}, req, ProxyActor{})
			require.ErrorIs(mt, err, ErrProxyInvalid)
		}
		require.Empty(mt, mt.GetAllStartedEvents())
	})
	mt.Run("invalid edits only append to the history", func(mt *mtest.T) {
		ctx, db := mt.Context(), mt.DB
		id := primitive.NewObjectID().Hex()
		node := ProxyNodeEdit{ProxyNode: model.ProxyNode{ID: id, Name: "Office", Enabled: true, Protocol: "http", Host: "localhost", Port: 8888}}
		duplicate := node
		duplicate.ID, duplicate.Name = primitive.NewObjectID().Hex(), " OFFICE "
		badPort := node
		badPort.Port = 0
		rev := int64(0)
		edits := [][]ProxyNodeEdit{{node, node}, {node, duplicate}, {{ProxyNode: node.ProxyNode, Password: "private", ClearPassword: true}}, {badPort}}
		for _, nodes := range edits {
			mt.AddMockResponses(reportCursor("proxy_config"), mtest.CreateSuccessResponse())
			_, err := SaveProxyConfig(ctx, &svc.ServiceContext{MongoDB: db}, ProxyConfigRequest{Revision: &rev, Nodes: nodes}, ProxyActor{})
			require.ErrorIs(mt, err, ErrProxyInvalid)
		}
		var audits int
		for _, event := range mt.GetAllStartedEvents() {
			switch event.CommandName {
			case "find":
			case "update":
				audits++
				update := event.Command.Lookup("updates").Array().Index(0).Value().Document().Lookup("u").Document()
				require.Empty(mt, update.Lookup("$set").Type)
			default:
				mt.Fatalf("unexpected command %q", event.CommandName)
			}
		}
		require.Len(mt, edits, audits)
		require.Equal(mt, "invalid", pushedHistory(mt, audits-1).Outcome)
	})
	mt.Run("incomplete stored document is rejected", func(mt *mtest.T) {
		mt.AddMockResponses(reportCursor("proxy_config", bson.D{{Key: "revision", Value: 1}, {Key: "nodes", Value: bson.A{}}}))
		_, err := GetProxyConfig(mt.Context(), mt.DB)
		require.Error(mt, err)
	})
}

func TestProxyConfigRecordsRejectedAttempts(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("conflict", func(mt *mtest.T) {
		mt.AddMockResponses(reportCursor("proxy_config", bson.D{{Key: "revision", Value: int64(3)}, {Key: "scan_route", Value: nil}, {Key: "nodes", Value: bson.A{}}}),
			mtest.CreateSuccessResponse())
		rev, actor := int64(2), primitive.NewObjectID().Hex()
		_, err := SaveProxyConfig(mt.Context(), &svc.ServiceContext{MongoDB: mt.DB}, ProxyConfigRequest{Revision: &rev, Nodes: []ProxyNodeEdit{}},
			ProxyActor{ID: actor, Name: "Taylor", IP: "192.0.2.10"})
		require.ErrorIs(mt, err, ErrProxyConflict)
		pushed := pushedHistory(mt, 0)
		require.Equal(mt, model.ProxyHistoryEvent{ActorID: actor, ActorName: "Taylor", IP: "192.0.2.10", Outcome: "conflict", Revision: 2, At: pushed.At}, pushed)
	})
	mt.Run("actor details are cleaned", func(mt *mtest.T) {
		mt.AddMockResponses(reportCursor("proxy_config"), mtest.CreateSuccessResponse())
		id, rev := primitive.NewObjectID().Hex(), int64(0)
		node := model.ProxyNode{ID: id, Name: "Office", Protocol: "http", Host: "", Port: 8888}
		_, err := SaveProxyConfig(mt.Context(), &svc.ServiceContext{MongoDB: mt.DB}, ProxyConfigRequest{Revision: &rev, Nodes: []ProxyNodeEdit{{ProxyNode: node}}},
			ProxyActor{ID: "not-an-id", Name: "bad\nname", IP: "not-an-ip"})
		require.ErrorIs(mt, err, ErrProxyInvalid)
		pushed := pushedHistory(mt, 0)
		require.Equal(mt, model.ProxyHistoryEvent{Outcome: "invalid", At: pushed.At}, pushed)
	})
}

func TestProxyConfigMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	t.Setenv("CSCAN_PROXY_KEY", "")
	service := &svc.ServiceContext{MongoDB: db}
	service.Config.Redis.Pass = "shared-redis-fixture"
	empty, err := GetProxyConfig(ctx, db)
	require.NoError(t, err)
	require.Equal(t, ProxyConfigSnapshot{ScanRoute: ProxyScanRouteView{NodeIDs: []string{}, Phases: model.ProxyScanPhases}, Nodes: []ProxyNodeView{}}, empty)
	node := model.ProxyNode{
		ID: primitive.NewObjectID().Hex(), Name: " Office ", Enabled: true, Protocol: "socks5",
		Host: "[2001:db8::1]", Port: 1080, Username: "fixture",
	}
	req := ProxyConfigRequest{
		Revision: &empty.Revision,
		Nodes:    []ProxyNodeEdit{{ProxyNode: node, Password: "private-marker"}},
	}
	saved, err := SaveProxyConfig(ctx, service, req, ProxyActor{})
	require.NoError(t, err)
	require.EqualValues(t, 1, saved.Revision)
	require.True(t, saved.Nodes[0].HasPassword)
	require.Empty(t, saved.Nodes[0].Ciphertext)
	require.Equal(t, "2001:db8::1", saved.Nodes[0].Host)
	require.Equal(t, "Office", saved.Nodes[0].Name)
	body, err := json.Marshal(saved)
	require.NoError(t, err)
	require.NotContains(t, string(body), "private-marker")
	require.NotContains(t, string(body), `"password":`)
	require.NotContains(t, string(body), "passwordReady")
	stored, err := model.LoadProxyConfig(ctx, db)
	require.NoError(t, err)
	require.NotEmpty(t, stored.Nodes[0].Ciphertext)
	raw, err := db.Collection("proxy_config").FindOne(ctx, bson.M{}).Raw()
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private-marker")
	require.NotContains(t, string(raw), service.Config.Redis.Pass)
	passwords := model.NewProxyPasswords(service.Config.Redis.Pass)
	password, err := passwords.Password(stored.Nodes[0])
	require.NoError(t, err)
	require.Equal(t, "private-marker", password)
	got, err := GetProxyConfig(ctx, db)
	require.NoError(t, err)
	require.Equal(t, saved, got)
	_, err = SaveProxyConfig(ctx, service, req, ProxyActor{})
	require.ErrorIs(t, err, ErrProxyConflict)
	// Simulate concurrent writers past the initial read, including a first-write race.
	for _, revision := range []int64{0, 2} {
		_, err = model.SaveProxyConfig(ctx, db, model.ProxyConfig{Revision: revision, Nodes: []model.ProxyNode{}}, nil)
		require.ErrorIs(t, err, ErrProxyConflict)
	}
	req.Revision = &saved.Revision
	req.Nodes[0].Password = ""
	req.Nodes[0].Remark = "updated"
	edited, err := SaveProxyConfig(ctx, service, req, ProxyActor{})
	require.NoError(t, err)
	require.True(t, edited.Nodes[0].HasPassword)
	kept, err := model.LoadProxyConfig(ctx, db)
	require.NoError(t, err)
	require.Equal(t, stored.Nodes[0].Ciphertext, kept.Nodes[0].Ciphertext)
	password, err = passwords.Password(kept.Nodes[0])
	require.NoError(t, err)
	require.Equal(t, "private-marker", password)
	req.Revision = &edited.Revision
	req.Nodes[0].Host = "other.example"
	_, err = SaveProxyConfig(ctx, service, req, ProxyActor{})
	require.ErrorIs(t, err, ErrProxyInvalid)
	req.Nodes[0].ClearPassword = true
	cleared, err := SaveProxyConfig(ctx, service, req, ProxyActor{})
	require.NoError(t, err)
	require.False(t, cleared.Nodes[0].HasPassword)
	without, err := model.LoadProxyConfig(ctx, db)
	require.NoError(t, err)
	require.Empty(t, without.Nodes[0].Ciphertext)
	require.Zero(t, without.Nodes[0].PasswordVersion)
	req.Revision = &cleared.Revision
	req.Nodes = []ProxyNodeEdit{}
	removed, err := SaveProxyConfig(ctx, service, req, ProxyActor{})
	require.NoError(t, err)
	require.Empty(t, removed.Nodes)
}

func TestProxyConfigLargePoolMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	current, err := GetProxyConfig(ctx, db)
	require.NoError(t, err)
	// 节点数量没有上限，超过旧版 64 项的配置也要能完整保存并读回。
	nodes := make([]ProxyNodeEdit, 65)
	for i := range nodes {
		nodes[i] = ProxyNodeEdit{ProxyNode: model.ProxyNode{
			ID: primitive.NewObjectID().Hex(), Name: fmt.Sprintf("Node %d", i), Enabled: true, Protocol: "http", Host: "proxy.example", Port: 8080,
		}}
	}
	saved, err := SaveProxyConfig(ctx, &svc.ServiceContext{MongoDB: db}, ProxyConfigRequest{Revision: &current.Revision, Nodes: nodes}, ProxyActor{})
	require.NoError(t, err)
	require.Len(t, saved.Nodes, 65)
	got, err := GetProxyConfig(ctx, db)
	require.NoError(t, err)
	require.Equal(t, saved, got)
}

func TestProxyLegacyNotificationBindingMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	node := model.ProxyNode{ID: primitive.NewObjectID().Hex(), Name: "Office", Protocol: "http", Host: "localhost", Port: 8080, Enabled: true}
	_, err := model.SaveProxyConfig(ctx, db, model.ProxyConfig{Nodes: []model.ProxyNode{node}}, nil)
	require.NoError(t, err)
	collection := db.Collection("proxy_config")
	_, err = collection.UpdateOne(ctx, bson.M{}, bson.M{"$set": bson.M{"notify_node_id": node.ID}})
	require.NoError(t, err)

	// 旧绑定不会出现在配置响应中，也不能再阻止停用或删除节点。
	snapshot, err := GetProxyConfig(ctx, db)
	require.NoError(t, err)
	body, err := json.Marshal(snapshot)
	require.NoError(t, err)
	require.NotContains(t, string(body), "notifyNodeId")
	node.Enabled = false
	saved, err := SaveProxyConfig(ctx, &svc.ServiceContext{MongoDB: db}, ProxyConfigRequest{
		Revision: &snapshot.Revision, Nodes: []ProxyNodeEdit{{ProxyNode: node}},
	}, ProxyActor{})
	require.NoError(t, err)
	require.False(t, saved.Nodes[0].Enabled)
	raw, err := collection.FindOne(ctx, bson.M{}).Raw()
	require.NoError(t, err)
	require.Zero(t, raw.Lookup("notify_node_id").Type)
	page, err := GetProxyHistory(ctx, db, ProxyHistoryRequest{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, page.List, 1)
	require.Equal(t, []model.ProxyChange{{Target: "node:" + node.ID, Name: "Office", Action: "update",
		Fields: map[string][]any{"enabled": {true, false}}}}, page.List[0].Changes)
	removed, err := SaveProxyConfig(ctx, &svc.ServiceContext{MongoDB: db}, ProxyConfigRequest{Revision: &saved.Revision, Nodes: []ProxyNodeEdit{}}, ProxyActor{})
	require.NoError(t, err)
	require.Empty(t, removed.Nodes)
}

func TestProxyNotificationDeliveryMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	var viaProxy atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		viaProxy.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	deliveries := make(chan string, 4)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deliveries <- r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer origin.Close()

	// 模拟旧版本已选中的代理。即使凭据无法解密，通知也不再读取该配置。
	t.Setenv("CSCAN_PROXY_KEY", "")
	node := model.ProxyNode{ID: primitive.NewObjectID().Hex(), Name: "Office", Protocol: "http", Host: "127.0.0.1",
		Port: proxy.Listener.Addr().(*net.TCPAddr).Port, Enabled: true, Username: "office"}
	require.NoError(t, model.NewProxyPasswords("previous-redis-fixture").SetPassword(&node, "private-fixture"))
	_, err := model.SaveProxyConfig(ctx, db, model.ProxyConfig{Nodes: []model.ProxyNode{node}}, nil)
	require.NoError(t, err)
	_, err = db.Collection("proxy_config").UpdateOne(ctx, bson.M{}, bson.M{"$set": bson.M{"notify_node_id": node.ID}})
	require.NoError(t, err)
	checkDelivery := func(path string) {
		t.Helper()
		select {
		case actual := <-deliveries:
			require.Equal(t, path, actual)
		case <-time.After(3 * time.Second):
			t.Fatal("no notification reached the local receiver")
		}
		require.Zero(t, viaProxy.Load())
	}
	s := &svc.ServiceContext{MongoDB: db}
	test := func(provider, config string) {
		t.Helper()
		res, err := NewNotifyConfigTestLogic(ctx, s).NotifyConfigTest(&types.NotifyConfigTestReq{Provider: provider, Config: config})
		require.NoError(t, err)
		require.Zero(t, res.Code, res.Msg)
	}
	test("webhook", `{"url":"`+origin.URL+`/test"}`)
	checkDelivery("/test")
	test("slack", `{"webhookUrl":"`+origin.URL+`/slack"}`)
	checkDelivery("/slack")

	config := `{"url":"` + origin.URL + `/task"}`
	_, err = db.Collection("notify_config").InsertOne(ctx, model.NotifyConfig{Provider: "webhook", Status: "enable", Config: config})
	require.NoError(t, err)
	task := primitive.NewObjectID()
	_, err = db.Collection("maintask").InsertOne(ctx, model.MainTask{Id: task, TaskId: task.Hex(), Name: "fixture", Status: "SUCCESS"})
	require.NoError(t, err)
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { rdb.Close() })
	require.NoError(t, notification.NewService(db, rdb).NotifyTaskCompleted(ctx, task.Hex(), "SUCCESS"))
	checkDelivery("/task")
}
