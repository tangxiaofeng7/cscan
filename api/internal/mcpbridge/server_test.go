package mcpbridge

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestMCPPolicyPerHTTPRequest(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("fresh policy and sanitized audit", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateSuccessResponse()) // token index, if not already ensured
		s := service{db: mt.DB, tokens: model.NewUserTokenModel(mt.DB), users: model.NewUserModel(mt.DB)}
		mt.ClearMockResponses()
		limiter := middleware.NewTokenRateLimiter(100, time.Minute)
		defer limiter.Stop()
		handler := s.handler(s.server(), limiter)
		actor, token, org := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
		const ip = "192.0.2.17"
		key := model.PATPrefix + strings.Repeat("x", 43)
		cursor := func(name string, row bson.M) bson.D {
			raw, err := bson.Marshal(row)
			require.NoError(mt, err)
			var doc bson.D
			require.NoError(mt, bson.Unmarshal(raw, &doc))
			return mtest.CreateCursorResponse(0, "test."+name, mtest.FirstBatch, doc)
		}
		request := func(method, params string, enabled bool, tools []string, extra ...bson.D) *httptest.ResponseRecorder {
			mt.ClearEvents()
			mt.AddMockResponses(
				cursor("user_tokens", bson.M{"_id": token, "user_id": actor, "name": "测试客户端", "status": model.StatusEnable,
					"mcp_grant": model.LegacyMCPGrant(model.MCPConfig{AllowedTools: model.LegacyMCPTools()}, nil, []string{org.Hex()}),
					"scopes":    []string{model.MCPScope}, "mcp_org_ids": []string{org.Hex()}, "last_used_at": time.Now(), "last_used_ip": ip}),
				cursor("user", bson.M{"_id": actor, "role": "superadmin", "status": model.StatusEnable}),
				cursor("organization", bson.M{"_id": org, "name": "测试组织"}),
				cursor("mcp_config", bson.M{"revision": 1, "enabled": enabled, "allowed_tools": tools}),
			)
			mt.AddMockResponses(extra...)
			payload := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + params + `}`
			r := httptest.NewRequest("POST", "http://localhost/api/mcp", strings.NewReader(payload))
			r.RemoteAddr = ip + ":45678"
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			r.Header.Set("MCP-Protocol-Version", "2025-06-18")
			r.Header.Set("X-API-Key", key)
			r.Header.Set("X-Forwarded-For", "198.51.100.3")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			return w
		}
		checkAudit := func(action, outcome string, orgs ...string) {
			events := mt.GetAllStartedEvents()
			last := events[len(events)-1]
			require.Equal(mt, "insert", last.CommandName)
			require.Equal(mt, "mcp_audit", last.Command.Lookup("insert").StringValue())
			doc := last.Command.Lookup("documents", "0").Document()
			require.NotContains(mt, doc.String(), key)
			require.NotContains(mt, doc.String(), "private-argument")
			var audit model.MCPAudit
			require.NoError(mt, bson.Unmarshal(doc, &audit))
			require.Equal(mt, action, audit.Action)
			require.Equal(mt, outcome, audit.Outcome)
			require.Equal(mt, actor.Hex(), audit.ActorId)
			require.Equal(mt, token.Hex(), audit.TokenId)
			require.Equal(mt, "测试客户端", audit.ClientName)
			require.Equal(mt, ip, audit.IP)
			require.ElementsMatch(mt, orgs, audit.OrgIDs)
		}

		w := request("tools/list", "{}", true, model.MCPTools())
		require.Equal(mt, 200, w.Code)
		require.Contains(mt, w.Result().Header.Get("Cache-Control"), "no-store")
		var catalog struct {
			Result struct{ Tools []struct{ Name string } }
		}
		require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &catalog))
		var names []string
		for _, tool := range catalog.Result.Tools {
			names = append(names, tool.Name)
		}
		expected := model.LegacyMCPTools()
		if !InventoryTransportAvailable() {
			expected = expected[:7]
		}
		require.ElementsMatch(mt, expected, names)
		w = request("tools/call", `{"name":"list_projects","arguments":{}}`, true, []string{"list_projects"}, mtest.CreateSuccessResponse())
		require.Contains(mt, w.Result().Header.Get("Cache-Control"), "no-store")
		require.Contains(mt, w.Body.String(), `"value":"`+org.Hex()+`"`)
		require.Contains(mt, w.Body.String(), `"label":"cscan"`)
		checkAudit("list_projects", "success", org.Hex())
		w = request("tools/call", `{"name":"get_asset_detail","arguments":{"asset_type":"asset","id":"private-argument"}}`, true, []string{"list_assets"}, mtest.CreateSuccessResponse())
		require.Contains(mt, w.Body.String(), `"isError":true`)
		checkAudit("get_asset_detail", "denied")

		one := []string{"list_projects_data"}
		w = request("tools/list", "{}", true, one)
		require.Equal(mt, 200, w.Code)
		require.Contains(mt, w.Body.String(), `"name":"list_projects_data"`)
		require.NotContains(mt, w.Body.String(), `"name":"list_assets"`)
		w = request("tools/list", "{}", true, []string{})
		require.Contains(mt, w.Body.String(), `"tools":[]`)
		const projects = `{"name":"list_projects_data","arguments":{}}`
		w = request("tools/call", projects, true, []string{}, mtest.CreateSuccessResponse())
		require.Contains(mt, w.Body.String(), `"isError":true`)
		checkAudit("list_projects_data", "denied")
		w = request("tools/call", projects, true, one, cursor("asset", bson.M{"_id": org.Hex(), "n": 2}), mtest.CreateSuccessResponse())
		require.Contains(mt, w.Body.String(), `"AssetCount":2`)
		checkAudit("list_projects_data", "success", org.Hex())
		w = request("tools/call", `{"name":"private-argument","arguments":{}}`, true, one, mtest.CreateSuccessResponse())
		require.Contains(mt, w.Body.String(), `"isError":true`)
		checkAudit("unknown", "denied")
		w = request("tools/call", `{"name":"list_projects_data","arguments":{"bad":"private-argument"}}`, true, one, mtest.CreateSuccessResponse())
		require.Contains(mt, w.Body.String(), `"isError":true`)
		checkAudit("list_projects_data", "denied")
		w = request("tools/call", projects, false, one, mtest.CreateSuccessResponse())
		require.Equal(mt, 403, w.Code)
		checkAudit("auth", "denied", org.Hex())
		w = request("tools/call", projects, true, []string{"*"}, mtest.CreateSuccessResponse())
		require.Equal(mt, 503, w.Code)
		checkAudit("auth", "error", org.Hex())

		// An unknown PAT must not contribute a client name, user or token ID.
		mt.ClearEvents()
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.user_tokens", mtest.FirstBatch), mtest.CreateSuccessResponse())
		r := httptest.NewRequest("POST", "http://localhost/api/mcp", nil)
		r.Header.Set("X-API-Key", key)
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		require.Equal(mt, 401, w.Code)
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 2)
		doc := events[1].Command.Lookup("documents", "0").Document()
		require.NotContains(mt, doc.String(), key)
		require.Equal(mt, "auth", doc.Lookup("action").StringValue())
		require.Equal(mt, "denied", doc.Lookup("outcome").StringValue())
		for _, field := range []string{"actor_id", "token_id", "client_name"} {
			require.Empty(mt, doc.Lookup(field).StringValue())
		}
	})
}

func TestMCPRevokedSession(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("role restored but version changed", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s := service{db: mt.DB, tokens: model.NewUserTokenModel(mt.DB), users: model.NewUserModel(mt.DB)}
		mt.ClearMockResponses()
		mt.ClearEvents()
		id := primitive.NewObjectID()
		org := primitive.NewObjectID().Hex()
		mt.AddMockResponses(
			mtest.CreateCursorResponse(0, "test.user_tokens", mtest.FirstBatch, bson.D{
				{Key: "_id", Value: primitive.NewObjectID()}, {Key: "user_id", Value: id},
				{Key: "status", Value: model.StatusEnable}, {Key: "scopes", Value: bson.A{model.MCPScope}},
				{Key: "mcp_org_ids", Value: bson.A{org}}, {Key: "session_version", Value: int64(1)},
				{Key: "mcp_grant", Value: model.LegacyMCPGrant(model.MCPConfig{AllowedTools: model.LegacyMCPTools()}, nil, []string{org})},
			}),
			mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch, bson.D{
				{Key: "_id", Value: id}, {Key: "status", Value: model.StatusEnable},
				{Key: "role", Value: model.RoleAdmin}, {Key: "session_version", Value: int64(3)},
			}),
		)
		_, err := s.authorize(mt.Context(), []string{model.PATPrefix + strings.Repeat("x", 43)}, "192.0.2.10", "/api/mcp")
		require.ErrorIs(mt, err, denied)
		require.Len(mt, mt.GetAllStartedEvents(), 2)
	})
}

func TestGrantValidation(t *testing.T) {
	now := time.Now()
	id := primitive.NewObjectID().Hex()
	for _, bad := range [][]string{nil, {""}, {"*"}, {"not-an-id"}, {primitive.NilObjectID.Hex()}, {id, id}, make([]string, model.MaxMCPOrgs+1)} {
		_, err := model.MCPOrganizations(bad)
		require.Error(t, err)
	}
	_, err := model.MCPOrganizations([]string{id})
	require.NoError(t, err)
	pat := &model.UserToken{Status: model.StatusEnable, Scopes: []string{model.MCPScope}}
	require.True(t, validPAT(pat, now))
	require.False(t, validPAT(nil, now))
	pat.ExpiresAt = &now
	require.False(t, validPAT(pat, now))
	pat.ExpiresAt = nil
	pat.Status = model.StatusDisable
	require.False(t, validPAT(pat, now))
	pat.Status = model.StatusEnable
	for _, scopes := range [][]string{nil, {"*"}, {"readonly:read"}, {model.MCPScope, "*"}} {
		pat.Scopes = scopes
		require.False(t, validPAT(pat, now))
	}
}

func TestRequestGate(t *testing.T) {
	s := service{}
	limiter := middleware.NewTokenRateLimiter(1, time.Minute)
	defer limiter.Stop()
	h := s.handler(s.server(), limiter)
	for _, tc := range []struct {
		method, suffix, origin string
		status                 int
	}{
		{"GET", "", "", 405}, {"POST", "", "", 401}, {"POST", "?token=invalid", "", 403}, {"POST", "", "null", 403}, {"POST", "", "", 429},
	} {
		r := httptest.NewRequest(tc.method, "http://localhost/api/mcp"+tc.suffix, nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		r.Header.Add("X-API-Key", "bad")
		r.Header.Add("X-API-Key", "other")
		w := httptest.NewRecorder()
		h(w, r)
		require.Equal(t, tc.status, w.Code)
		require.Empty(t, r.Header.Get("X-API-Key"))
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	}
}

func TestSummaryDistinguishesOmittedAndEmptyTask(t *testing.T) {
	var q inventoryQuery
	require.NoError(t, json.Unmarshal([]byte(`{"id":"org"}`), &q))
	require.Empty(t, q.TaskID)
	for _, invalid := range []string{`null`, `""`, `false`, `0`, `[]`, `{}`} {
		require.Error(t, json.Unmarshal([]byte(`{"id":"org","taskId":`+invalid+`}`), &q))
	}
	task := primitive.NewObjectID().Hex()
	require.NoError(t, json.Unmarshal([]byte(`{"id":"org","taskId":"`+task+`"}`), &q))
	require.Equal(t, optionalID(task), q.TaskID)
}

func TestSummaryRejectsUnknownScopeBeforeReadingAssets(t *testing.T) {
	org := model.Organization{Id: primitive.NewObjectID()}
	ctx := context.WithValue(t.Context(), identityKey{}, identity{organizations: []model.Organization{org}})
	s := &service{}
	for _, bad := range []optionalID{" ", "*", "a [cscan:]", "000000000000000000000000", "ABCDEF0123456789ABCDEF01"} {
		out, ids, err := s.summary(ctx, inventoryQuery{ID: org.Id.Hex(), TaskID: bad})
		require.ErrorIs(t, err, denied)
		require.Equal(t, []string{org.Id.Hex()}, ids)
		require.Zero(t, out)
	}
	_, ids, err := s.summary(ctx, inventoryQuery{ID: primitive.NewObjectID().Hex()})
	require.ErrorIs(t, err, denied)
	require.Empty(t, ids)
}

func TestPaginationAndIsolation(t *testing.T) {
	for _, p := range []page{{Size: 501}, {Index: 10001}, {Size: -1}, {Index: -1}, {Search: strings.Repeat("x", 257)}} {
		_, err := p.bounds()
		require.Error(t, err)
	}
	p := page{}
	n, err := p.bounds()
	require.NoError(t, err)
	require.Equal(t, 0, n)
	require.Equal(t, 20, p.Size, "default page size for ScopeSentry list tools")
	org := model.Organization{Id: primitive.NewObjectID(), Name: "same"}
	other := primitive.NewObjectID().Hex()
	require.NotEqual(t, label(org.Name, org.Id.Hex()), label(org.Name, other))
	ctx := context.WithValue(context.Background(), identityKey{}, identity{organizations: []model.Organization{org}})
	s := service{}
	_, _, err = s.project(ctx, byID{ID: other})
	require.ErrorIs(t, err, denied)
	for _, in := range []page{{Search: ".*"}, {Index: 2}} {
		out, _, err := s.projects(ctx, in)
		require.NoError(t, err)
		require.Equal(t, []projectRow{}, out.Result["All"])
	}
}
