package logic

import (
	"encoding/json"
	"fmt"
	"testing"

	"cscan/api/internal/svc"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestProxyChanges(t *testing.T) {
	passwords := model.NewProxyPasswords("shared-redis-fixture")
	one := model.ProxyNode{ID: "0123456789abcdef01234567", Name: "Office", Enabled: true, Protocol: "http", Host: "proxy.example", Port: 8080, Username: "team"}
	two := model.ProxyNode{ID: "89abcdef0123456701234567", Name: "Branch", Enabled: true, Protocol: "socks5", Host: "branch.example", Port: 1080}
	before := model.ProxyConfig{Nodes: []model.ProxyNode{one, two}}
	edited := one
	edited.Host, edited.Port, edited.Remark = "new.example", 8443, "moved"
	require.NoError(t, passwords.SetPassword(&edited, "private-marker"))
	after := model.ProxyConfig{ScanRoute: &model.ProxyScanRoute{Enabled: true, NodeIDs: []string{edited.ID}}, Nodes: []model.ProxyNode{edited}}

	require.Equal(t, []model.ProxyChange{
		{Target: "scan", Action: "update", Fields: map[string][]any{"enabled": {false, true}, "nodes": {[]string{}, []string{"Office"}}}},
		{Target: "node:" + one.ID, Name: "Office", Action: "update", Fields: map[string][]any{
			"host": {"proxy.example", "new.example"}, "port": {8080, 8443}, "remark": {"", "moved"}, "password": {nil, "set"},
		}},
		{Target: "node:" + two.ID, Name: "Branch", Action: "remove", Fields: map[string][]any{
			"name": {"Branch", nil}, "protocol": {"socks5", nil}, "host": {"branch.example", nil}, "port": {1080, nil},
			"username": {"", nil}, "enabled": {true, nil}, "remark": {"", nil}, "password": {nil, nil},
		}},
	}, proxyChanges(before, after))
	body, err := json.Marshal(proxyChanges(before, after))
	require.NoError(t, err)
	require.NotContains(t, string(body), "private-marker")

	// Replacing a password is reported without exposing either value.
	replaced := after.Nodes[0]
	require.NoError(t, passwords.SetPassword(&replaced, "another-marker"))
	changes := proxyChanges(after, model.ProxyConfig{ScanRoute: after.ScanRoute, Nodes: []model.ProxyNode{replaced}})
	require.Equal(t, []model.ProxyChange{{Target: "node:" + edited.ID, Name: "Office", Action: "update",
		Fields: map[string][]any{"password": {"set", "set"}}}}, changes)
	body, err = json.Marshal(changes)
	require.NoError(t, err)
	require.NotContains(t, string(body), "marker")

	// An unchanged configuration produces no changes; an omitted and an empty scan route are equivalent.
	untouched := before
	untouched.ScanRoute = &model.ProxyScanRoute{}
	require.Empty(t, proxyChanges(before, untouched))
}

func TestProxyHistoryQuery(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, req := range []ProxyHistoryRequest{{Page: 0}, {Page: -1}, {PageSize: 0}, {PageSize: 51}, {Page: 1 << 20}, {Page: 1, Outcome: "other"}} {
		_, err := GetProxyHistory(mt.Context(), mt.DB, req)
		require.ErrorIs(mt, err, ErrProxyInvalid, "%+v", req)
	}
	require.Empty(mt, mt.GetAllStartedEvents())

	event := model.ProxyHistoryEvent{ActorName: "Taylor", Outcome: "success", Revision: 3, Changes: []model.ProxyChange{{Target: "notify"}}}
	mt.Run("page", func(mt *mtest.T) {
		mt.AddMockResponses(reportCursor("proxy_config", bson.D{{Key: "total", Value: int32(7)}, {Key: "list", Value: bson.A{event}}}))
		page, err := GetProxyHistory(mt.Context(), mt.DB, ProxyHistoryRequest{Page: 2, PageSize: 1})
		require.NoError(mt, err)
		require.Equal(mt, ProxyHistoryPage{Total: 7, List: []model.ProxyHistoryEvent{event}}, page)
		events := mt.GetAllStartedEvents()
		slice := events[len(events)-1].Command.Lookup("pipeline").Array().Index(1).Value().Document().
			Lookup("$project").Document().Lookup("list").Document().Lookup("$slice").Array()
		require.Equal(mt, int64(1), slice.Index(1).Value().AsInt64())
		require.Equal(mt, int64(1), slice.Index(2).Value().AsInt64())
	})
	mt.Run("omit private fields from old records", func(mt *mtest.T) {
		legacy := model.ProxyHistoryEvent{Changes: []model.ProxyChange{{
			Target: "node:legacy", Action: "update", Fields: map[string][]any{
				"host": {"before.example", "after.example"}, "password": {nil, "private-password"},
				"managementURL": {nil, "https://private.example"}, "token": {"private-token", nil},
				"platform": {"old", "retired"},
			},
		}}}
		mt.AddMockResponses(reportCursor("proxy_config", bson.D{{Key: "total", Value: 1}, {Key: "list", Value: bson.A{legacy}}}))
		page, err := GetProxyHistory(mt.Context(), mt.DB, ProxyHistoryRequest{Page: 1, PageSize: 10})
		require.NoError(mt, err)
		require.Len(mt, page.List, 1)
		require.Len(mt, page.List[0].Changes, 1)
		require.Equal(mt, map[string][]any{
			"host": {"before.example", "after.example"}, "password": {nil, "set"},
		}, page.List[0].Changes[0].Fields)
	})
	mt.Run("outcome filter", func(mt *mtest.T) {
		mt.AddMockResponses(reportCursor("proxy_config"))
		page, err := GetProxyHistory(mt.Context(), mt.DB, ProxyHistoryRequest{Page: 1, PageSize: 50, Outcome: "conflict"})
		require.NoError(mt, err)
		require.Equal(mt, ProxyHistoryPage{List: []model.ProxyHistoryEvent{}}, page)
		events := mt.GetAllStartedEvents()
		pipeline, err := events[len(events)-1].Command.Lookup("pipeline").Array().Elements()
		require.NoError(mt, err)
		require.Len(mt, pipeline, 3)
		require.Equal(mt, "conflict", pipeline[1].Value().Document().Lookup("$addFields").Document().Lookup("list").Document().
			Lookup("$filter").Document().Lookup("cond").Document().Lookup("$eq").Array().Index(1).Value().StringValue())
	})
}

func TestProxyScanRouteMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	t.Setenv("CSCAN_PROXY_KEY", "")
	service := &svc.ServiceContext{MongoDB: db}
	service.Config.Redis.Pass = "shared-redis-fixture"
	actor := ProxyActor{ID: primitive.NewObjectID().Hex(), Name: "Taylor", IP: "192.0.2.10"}
	one := model.ProxyNode{ID: primitive.NewObjectID().Hex(), Name: "Office", Enabled: true, Protocol: "socks5h", Host: "proxy.example", Port: 1080, Username: "team"}
	two := model.ProxyNode{ID: primitive.NewObjectID().Hex(), Name: "Branch", Enabled: false, Protocol: "http", Host: "branch.example", Port: 8080}
	saved, err := SaveProxyConfig(ctx, service, ProxyConfigRequest{Revision: new(int64), ScanRoute: &ProxyScanRouteEdit{Enabled: true, NodeIDs: []string{one.ID}},
		Nodes: []ProxyNodeEdit{{ProxyNode: one, Password: "private-marker"}, {ProxyNode: two}}}, actor)
	require.NoError(t, err)
	require.Equal(t, ProxyScanRouteView{Enabled: true, NodeIDs: []string{one.ID}, Phases: model.ProxyScanPhases}, saved.ScanRoute)

	// An omitted route keeps the current selection.
	req := ProxyConfigRequest{Revision: &saved.Revision, Nodes: []ProxyNodeEdit{{ProxyNode: one}, {ProxyNode: two}}}
	kept, err := SaveProxyConfig(ctx, service, req, actor)
	require.NoError(t, err)
	require.Equal(t, saved.ScanRoute, kept.ScanRoute)

	// A disabled member, or one whose password this API cannot decrypt, is rejected.
	req.Revision = &kept.Revision
	req.ScanRoute = &ProxyScanRouteEdit{Enabled: true, NodeIDs: []string{one.ID, two.ID}}
	_, err = SaveProxyConfig(ctx, service, req, actor)
	require.ErrorIs(t, err, ErrProxyInvalid)
	req.ScanRoute.NodeIDs = []string{one.ID}
	service.Config.Redis.Pass = "different-redis-fixture"
	_, err = SaveProxyConfig(ctx, service, req, actor)
	require.ErrorIs(t, err, ErrProxyInvalid)
	service.Config.Redis.Pass = "shared-redis-fixture"

	// Rejected attempts are audited without advancing the revision.
	stale := ProxyConfigRequest{Revision: &saved.Revision, Nodes: []ProxyNodeEdit{{ProxyNode: one}, {ProxyNode: two}}}
	_, err = SaveProxyConfig(ctx, service, stale, actor)
	require.ErrorIs(t, err, ErrProxyConflict)
	page, err := GetProxyHistory(ctx, db, ProxyHistoryRequest{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Equal(t, 5, page.Total)
	outcomes := []string{}
	for _, event := range page.List {
		outcomes = append(outcomes, event.Outcome)
	}
	require.Equal(t, []string{"conflict", "invalid", "invalid", "success", "success"}, outcomes)
	first := page.List[4]
	require.Equal(t, "Taylor", first.ActorName)
	require.Equal(t, "192.0.2.10", first.IP)
	require.Equal(t, int64(1), first.Revision)
	changes, err := json.Marshal(first.Changes)
	require.NoError(t, err)
	require.JSONEq(t, fmt.Sprintf(`[
		{"target":"scan","name":"","action":"update","fields":{"enabled":[false,true],"nodes":[[],["Office"]]}},
		{"target":"node:%s","name":"Office","action":"add","fields":{"name":[null,"Office"],"protocol":[null,"socks5h"],
			"host":[null,"proxy.example"],"port":[null,1080],"username":[null,"team"],"enabled":[null,true],"remark":[null,""],"password":[null,"set"]}},
		{"target":"node:%s","name":"Branch","action":"add","fields":{"name":[null,"Branch"],"protocol":[null,"http"],
			"host":[null,"branch.example"],"port":[null,8080],"username":[null,""],"enabled":[null,false],"remark":[null,""],"password":[null,null]}}
	]`, one.ID, two.ID), string(changes))
	body, err := json.Marshal(page)
	require.NoError(t, err)
	require.NotContains(t, string(body), "private-marker")

	// The history is bounded and stays out of per-task loads.
	for range model.ProxyHistoryCap + 5 {
		require.NoError(t, model.AppendProxyHistory(ctx, db, model.ProxyHistoryEvent{Outcome: "success"}))
	}
	page, err = GetProxyHistory(ctx, db, ProxyHistoryRequest{Page: 1, PageSize: 50})
	require.NoError(t, err)
	require.Equal(t, model.ProxyHistoryCap, page.Total)
	require.Len(t, page.List, 50)
	stored, err := model.LoadProxyConfig(ctx, db)
	require.NoError(t, err)
	require.Empty(t, stored.History)
	require.Equal(t, &model.ProxyScanRoute{Enabled: true, NodeIDs: []string{one.ID}}, stored.ScanRoute)

	// Documents written before the scan route existed keep loading as not enabled.
	_, err = db.Collection("proxy_config").UpdateOne(ctx, bson.M{}, bson.M{
		"$unset": bson.M{"scan_route": "", "history": ""}, "$set": bson.M{"notify_node_id": one.ID},
	})
	require.NoError(t, err)
	stored, err = model.LoadProxyConfig(ctx, db)
	require.NoError(t, err)
	require.Nil(t, stored.ScanRoute)
	require.Equal(t, ProxyScanRouteView{NodeIDs: []string{}, Phases: model.ProxyScanPhases}, proxySnapshot(stored).ScanRoute)
	page, err = GetProxyHistory(ctx, db, ProxyHistoryRequest{Page: 1, PageSize: 50})
	require.NoError(t, err)
	require.Equal(t, ProxyHistoryPage{List: []model.ProxyHistoryEvent{}}, page)
}

// 省略 phases 沿用当前阶段；未知阶段被拒绝并留痕；阶段变动作为字段差异写入变更历史。
func TestProxyScanPhasesMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	t.Setenv("CSCAN_PROXY_KEY", "")
	service := &svc.ServiceContext{MongoDB: db}
	service.Config.Redis.Pass = "shared-redis-fixture"
	actor := ProxyActor{ID: primitive.NewObjectID().Hex(), Name: "Taylor", IP: "192.0.2.10"}
	node := model.ProxyNode{ID: primitive.NewObjectID().Hex(), Name: "Office", Enabled: true, Protocol: "http", Host: "proxy.example", Port: 8080}
	empty, err := GetProxyConfig(ctx, db)
	require.NoError(t, err)
	// 尚未保存过阶段的文档按全部阶段返回。
	require.Equal(t, model.ProxyScanPhases, empty.ScanRoute.Phases)
	legacy, err := model.SaveProxyConfig(ctx, db, model.ProxyConfig{Revision: empty.Revision, Nodes: []model.ProxyNode{node},
		ScanRoute: &model.ProxyScanRoute{Enabled: true, NodeIDs: []string{node.ID}}}, nil)
	require.NoError(t, err)

	req := ProxyConfigRequest{Revision: &legacy.Revision, Nodes: []ProxyNodeEdit{{ProxyNode: node}},
		ScanRoute: &ProxyScanRouteEdit{Enabled: true, NodeIDs: []string{node.ID}, Phases: []string{"poc", "typo"}}}
	_, err = SaveProxyConfig(ctx, service, req, actor)
	require.ErrorIs(t, err, ErrProxyInvalid)

	req.ScanRoute.Phases = []string{"fingerprint", "poc"}
	narrowed, err := SaveProxyConfig(ctx, service, req, actor)
	require.NoError(t, err)
	require.Equal(t, ProxyScanRouteView{Enabled: true, NodeIDs: []string{node.ID}, Phases: []string{"fingerprint", "poc"}}, narrowed.ScanRoute)
	stored, err := model.LoadProxyConfig(ctx, db)
	require.NoError(t, err)
	require.Equal(t, []string{"fingerprint", "poc"}, stored.ScanRoute.Phases)

	// 不认识 phases 的客户端（例如旧版前端）保存节点时保持已选阶段。
	edited := node
	edited.Remark = "kept"
	req = ProxyConfigRequest{Revision: &narrowed.Revision, Nodes: []ProxyNodeEdit{{ProxyNode: edited}},
		ScanRoute: &ProxyScanRouteEdit{Enabled: true, NodeIDs: []string{node.ID}}}
	kept, err := SaveProxyConfig(ctx, service, req, actor)
	require.NoError(t, err)
	require.Equal(t, narrowed.ScanRoute, kept.ScanRoute)

	page, err := GetProxyHistory(ctx, db, ProxyHistoryRequest{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Equal(t, 3, page.Total)
	outcomes := []string{}
	for _, event := range page.List {
		outcomes = append(outcomes, event.Outcome)
	}
	require.Equal(t, []string{"success", "success", "invalid"}, outcomes)
	require.Len(t, page.List[0].Changes, 1)
	require.Equal(t, "node:"+node.ID, page.List[0].Changes[0].Target)
	changes, err := json.Marshal(page.List[1].Changes)
	require.NoError(t, err)
	require.JSONEq(t, `[
		{"target":"scan","name":"","action":"update","fields":{"enabled":[true,true],"nodes":[["Office"],["Office"]],
			"phases":[["domainscan","portscan","portidentify","fingerprint","brutescan","dirscan","jsfinder","poc"],["fingerprint","poc"]]}}
	]`, string(changes))
}
