package handler

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"cscan/api/internal/logic"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// 通过注册路由只修改停用记录的备注，验证隐藏字段不会被占位符覆盖或复制到审计中。
func TestProxyMaskedEditPrivacyMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	owner, admin := a.account(t, "proxy-owner", model.RoleSuperadmin)
	_, other := a.account(t, "proxy-other", model.RoleUser)
	const marker = "fixture-private-stored"
	doc := model.ProxyNode{
		ID: primitive.NewObjectID().Hex(), Name: "token=" + marker, Username: "password=" + marker,
		Host: "record.invalid", Protocol: "http", Port: 8080, Remark: "original",
	}
	coll := a.s.MongoDB.Collection("proxy_config")
	id := primitive.ObjectID{11: 1}
	_, err := coll.InsertOne(ctx, bson.M{
		"_id": id, "revision": int64(3), "nodes": []model.ProxyNode{doc}, "scan_route": nil,
	})
	require.NoError(t, err)
	var reply struct{ Data logic.ProxyConfigSnapshot }
	a.post(t, admin, "proxy/config/get", struct{}{}, 0, &reply)
	require.Len(t, reply.Data.Nodes, 1)
	view := reply.Data.Nodes[0].ProxyNode
	require.False(t, bytes.Contains([]byte(view.Name+view.Username), []byte(marker)))
	edit := view
	edit.Remark = "updated"
	save := func(token string, rev int64, row model.ProxyNode, status, code int) {
		t.Helper()
		body := bson.M{"revision": rev, "nodes": []model.ProxyNode{row}}
		var raw json.RawMessage
		a.check(t, token, http.MethodPost, "/api/v1/proxy/config/save", body, status, code, &raw)
		require.False(t, bytes.Contains(raw, []byte(marker)))
		if code == 0 {
			require.NoError(t, json.Unmarshal(raw, &reply))
			require.EqualValues(t, 4, reply.Data.Revision)
			require.Len(t, reply.Data.Nodes, 1)
			require.Equal(t, edit, reply.Data.Nodes[0].ProxyNode)
		}
		t.Logf("POST /api/v1/proxy/config/save http=%d business=%d", status, code)
	}
	save("", 3, edit, 401, 401)
	save(other, 3, edit, 403, 403)
	save(admin, 3, edit, 200, 0)
	save(admin, 3, view, 409, 409)
	forged := edit
	forged.Username = "[redacted] " + primitive.NewObjectID().Hex()
	save(admin, 4, forged, 400, 400)
	forged.Username = "token=" + marker
	save(admin, 4, forged, 400, 400)
	var stored model.ProxyConfig
	require.NoError(t, coll.FindOne(ctx, bson.M{"_id": id}).Decode(&stored))
	require.EqualValues(t, 4, stored.Revision)
	require.Nil(t, stored.ScanRoute)
	require.Len(t, stored.Nodes, 1)
	row := stored.Nodes[0]
	require.True(t, row.Name == doc.Name && row.Username == doc.Username && !row.Enabled)
	require.Equal(t, edit.Remark, row.Remark)
	require.Len(t, stored.History, 4)
	history, err := json.Marshal(stored.History)
	require.NoError(t, err)
	require.False(t, bytes.Contains(history, []byte(marker)))
	for i, outcome := range []string{"success", "conflict", "invalid", "invalid"} {
		require.Equal(t, outcome, stored.History[i].Outcome)
		require.Equal(t, owner.Id.Hex(), stored.History[i].ActorID)
	}
	require.Len(t, stored.History[0].Changes, 1)
	require.Equal(t, map[string][]any{"remark": {"original", "updated"}}, stored.History[0].Changes[0].Fields)
}

// 仅查询预置的旧文档和本地缓存。所有节点都禁用，不提交配置或触发检测。
func TestProxyReadPrivacyMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	owner, admin := a.account(t, "proxy-owner", model.RoleSuperadmin)
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{
		Name: "limited-admin", IsSuperadmin: true, MenuPaths: []string{"/dashboard"},
	}))
	_, limited := a.account(t, "proxy-limited", "limited-admin")
	pat, err := model.GeneratePAT()
	require.NoError(t, err)
	require.NoError(t, a.s.UserTokenModel.Insert(ctx, &model.UserToken{
		UserId: owner.Id, SessionVersion: owner.SessionVersion, Name: "legacy wildcard",
		TokenHash: model.HashPAT(pat), Scopes: []string{"*"},
	}))

	const private = "private-proxy-fixture"
	const secret = "token=" + private
	ciphertext := []byte(private + "-ciphertext")
	at := time.Date(2025, 7, 1, 12, 0, 0, 0, time.UTC)
	node := func(name, remark string) model.ProxyNode {
		return model.ProxyNode{
			ID: primitive.NewObjectID().Hex(), Name: name, Remark: remark,
			Protocol: "http", Host: "record.invalid", Port: 8080,
		}
	}
	office := node("Office", "Shared desk")
	office.Username, office.Ciphertext, office.PasswordVersion = "team", ciphertext, 1
	legacy := node("Legacy", "old note "+secret)
	stale := node("Stale", "")
	history := model.ProxyHistoryEvent{
		At: at, ActorID: owner.Id.Hex(), ActorName: owner.Username, IP: "192.0.2.1",
		Outcome: model.ProxyOutcomeSuccess, Revision: 4,
		Changes: []model.ProxyChange{
			{Target: "node:" + office.ID, Action: "update", Name: office.Name, Fields: map[string][]any{
				"host": {"old.invalid", office.Host}, "password": {nil, private},
				"managementURL": {nil, "https://record.invalid/?" + secret},
				"username":      {"legacy", secret},
				"remark":        {nil, bson.M{"token": private}},
			}},
			{Target: "scan", Action: "update", Fields: map[string][]any{
				"nodes": {[]string{"Legacy"}, []string{"Office"}},
			}},
		},
	}
	coll := a.s.MongoDB.Collection("proxy_config")
	id := primitive.ObjectID{11: 1}
	_, err = coll.InsertOne(ctx, bson.M{
		"_id": id, "revision": int64(4), "scan_route": nil, "catalog": private,
		"nodes": []model.ProxyNode{office, legacy, stale}, "history": []model.ProxyHistoryEvent{history},
	})
	require.NoError(t, err)
	raw := func() bson.Raw {
		t.Helper()
		doc, err := coll.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		return doc
	}
	before := raw()

	good := logic.ProxyStatus{
		NodeID: office.ID, OK: true, LatencyMS: 15, ExitIP: "203.0.113.7", Region: "us", CheckedAt: at,
		Domestic: model.ProxyCheckLink{OK: true, LatencyMS: 25, ExitIP: "192.0.2.7", Region: "cn"},
		Overseas: model.ProxyCheckLink{OK: true, LatencyMS: 15, ExitIP: "203.0.113.7", Region: "us"},
	}
	diagnostic := logic.ProxyStatus{
		NodeID: legacy.ID, CheckedAt: at, Error: "Authorization: Bearer " + private,
		Domestic: model.ProxyCheckLink{Error: "record.invalid/?" + secret, Region: secret},
		Overseas: model.ProxyCheckLink{Error: "internal diagnostic " + private, ExitIP: secret},
	}
	// 用不匹配的节点 ID 表示过期的归属关系，避免依赖真实时间和过期等待。
	mismatch := good
	mismatch.NodeID = primitive.NewObjectID().Hex()
	cache := map[string][]byte{}
	for nodeID, row := range map[string]logic.ProxyStatus{office.ID: good, legacy.ID: diagnostic, stale.ID: mismatch} {
		key := "cscan:proxy:status:" + nodeID
		data, err := json.Marshal(row)
		require.NoError(t, err)
		require.NoError(t, a.s.RedisClient.Set(ctx, key, data, 0).Err())
		cache[key] = data
	}

	read := func(t *testing.T, path string, body any, out any) {
		t.Helper()
		for _, tc := range []struct {
			token        string
			status, code int
		}{{"", 401, 401}, {limited, 403, 403}, {pat, 403, 403}, {admin, 200, 0}} {
			var reply json.RawMessage
			// check 同时验证注册路由的 HTTP 状态、业务码和 Cache-Control: no-store。
			a.check(t, tc.token, http.MethodPost, "/api/v1/proxy/"+path, body, tc.status, tc.code, &reply)
			for _, marker := range []string{private, base64.StdEncoding.EncodeToString(ciphertext), mismatch.NodeID} {
				require.False(t, bytes.Contains(reply, []byte(marker)), "private or stale record in %s", path)
			}
			if tc.code != 0 {
				require.False(t, bytes.Contains(reply, []byte(office.ID)))
				t.Logf("POST /api/v1/proxy/%s http=%d business=%d", path, tc.status, tc.code)
				continue
			}
			var envelope struct{ Data json.RawMessage }
			require.NoError(t, json.Unmarshal(reply, &envelope))
			require.NoError(t, json.Unmarshal(envelope.Data, out))
		}
	}
	t.Run("config", func(t *testing.T) {
		var snapshot struct {
			Revision int64
			Nodes    []map[string]any
		}
		read(t, "config/get", struct{}{}, &snapshot)
		require.EqualValues(t, 4, snapshot.Revision)
		require.Len(t, snapshot.Nodes, 3)
		for _, row := range snapshot.Nodes {
			for _, field := range []string{"password", "ciphertext", "password_version", "passwordVersion"} {
				require.NotContains(t, row, field)
			}
		}
		require.Equal(t, office.ID, snapshot.Nodes[0]["id"])
		require.Equal(t, office.Name, snapshot.Nodes[0]["name"])
		require.Equal(t, office.Username, snapshot.Nodes[0]["username"])
		require.Equal(t, office.Remark, snapshot.Nodes[0]["remark"])
		require.Equal(t, true, snapshot.Nodes[0]["hasPassword"])
		require.Equal(t, false, snapshot.Nodes[1]["hasPassword"])
		t.Log("POST /api/v1/proxy/config/get http=200 business=0")
	})
	t.Run("history", func(t *testing.T) {
		var page logic.ProxyHistoryPage
		read(t, "config/history", logic.ProxyHistoryRequest{Page: 1, PageSize: 10}, &page)
		require.Equal(t, 1, page.Total)
		require.Len(t, page.List, 1)
		event := page.List[0]
		require.Equal(t, history.ActorName, event.ActorName)
		require.Equal(t, history.Revision, event.Revision)
		require.Len(t, event.Changes, 2)
		fields := event.Changes[0].Fields
		require.NotContains(t, fields, "managementURL")
		require.Equal(t, []any{"old.invalid", office.Host}, fields["host"])
		require.Equal(t, []any{nil, "set"}, fields["password"])
		require.Equal(t, []any{[]any{"Legacy"}, []any{"Office"}}, event.Changes[1].Fields["nodes"])
		t.Log("POST /api/v1/proxy/config/history http=200 business=0")
	})
	t.Run("status", func(t *testing.T) {
		var page logic.ProxyStatusPage
		read(t, "status/get", struct{}{}, &page)
		require.Contains(t, page.List, good)
		for _, row := range page.List {
			require.Contains(t, []string{office.ID, legacy.ID}, row.NodeID)
		}
		t.Log("POST /api/v1/proxy/status/get http=200 business=0")
	})
	t.Run("logs", func(t *testing.T) {
		logs := a.s.MongoDB.Collection("proxy_request_log")
		_, err := logs.InsertOne(ctx, bson.M{"_id": "checks", "items": []model.ProxyCheckRecord{{
			At: at, NodeID: office.ID, NodeName: office.Name, Error: secret,
			Domestic: diagnostic.Domestic, Overseas: diagnostic.Overseas,
		}}})
		require.NoError(t, err)
		rawLog := func() bson.Raw {
			t.Helper()
			row, err := logs.FindOne(ctx, bson.M{"_id": "checks"}).Raw()
			require.NoError(t, err)
			return row
		}
		original := rawLog()
		var page model.ProxyChecks
		read(t, "pool/request-logs", bson.M{"kind": "checks"}, &page)
		require.Len(t, page.Items, 1)
		item := page.Items[0]
		require.Equal(t, office.ID, item.NodeID)
		require.Equal(t, office.Name, item.NodeName)
		require.False(t, item.OK)
		require.NotEmpty(t, item.Error)
		require.NotEmpty(t, item.Domestic.Error)
		require.NotEmpty(t, item.Overseas.Error)
		require.True(t, bytes.Equal(original, rawLog()))
		t.Log("POST /api/v1/proxy/pool/request-logs http=200 business=0")
	})
	require.True(t, bytes.Equal(before, raw()), "read changed the stored proxy configuration or history")
	for key, data := range cache {
		after, err := a.s.RedisClient.Get(ctx, key).Bytes()
		require.NoError(t, err)
		require.True(t, bytes.Equal(data, after), "read changed a cached record")
	}
}
