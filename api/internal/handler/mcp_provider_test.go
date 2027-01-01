package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/handler/user"
	"cscan/api/internal/logic"
	"cscan/api/internal/mcpbridge"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestMCPProviderTokensMongo(t *testing.T) {
	db := testdb.Open(t)
	s := &svc.ServiceContext{
		MongoDB: db, UserModel: model.NewUserModel(db), UserTokenModel: model.NewUserTokenModel(db),
		RoleModel: model.NewRoleModel(db), OrganizationModel: model.NewOrganizationModel(db),
	}
	s.Config.MCPPublicURL = "https://example.org/api/mcp"
	ctx := t.Context()
	owner := model.User{Id: primitive.NewObjectID(), Role: model.RoleSuperadmin, Username: "issuer", Status: model.StatusEnable}
	_, err := db.Collection(model.UserCollection).InsertOne(ctx, owner)
	require.NoError(t, err)
	other := model.User{Id: primitive.NewObjectID(), Role: model.RoleSuperadmin, Username: "emergency", Status: model.StatusEnable}
	_, err = db.Collection(model.UserCollection).InsertOne(ctx, other)
	require.NoError(t, err)
	first, second, third := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
	for _, org := range []primitive.ObjectID{first, second, third} {
		_, err := db.Collection("organization").InsertOne(ctx, bson.M{"_id": org, "name": org.Hex(), "status": model.StatusEnable})
		require.NoError(t, err)
	}
	actor := owner
	post := func(path string, h http.HandlerFunc, body bson.M, want int) bson.M {
		t.Helper()
		data, err := json.Marshal(body)
		require.NoError(t, err)
		c := context.WithValue(ctx, middleware.UserIdKey, actor.Id.Hex())
		c = context.WithValue(c, middleware.RoleKey, actor.Role)
		req := httptest.NewRequestWithContext(c, http.MethodPost, "/api/v1/"+path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer fixture")
		w := httptest.NewRecorder()
		middleware.ConsoleAccess(http.MethodPost, req.URL.Path, s.ConsoleRole, strings.HasPrefix(path, "mcp/"), h)(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		var out bson.M
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		require.EqualValues(t, want, out["code"], path)
		if path != "user/token/issue" {
			require.NotContains(t, out, "token")
			require.NotContains(t, w.Body.String(), "token_hash")
		}
		return out
	}
	config := post("mcp/config/get", mcpAdmin(s, getMCPConfig), bson.M{}, 0)
	require.Equal(t, s.Config.MCPPublicURL, config["publicEndpoint"])
	require.Len(t, config["toolGroups"], len(model.MCPToolGroups()))
	require.Len(t, config["tools"], len(model.MCPTools()))
	require.Len(t, config["config"].(map[string]any)["allowedTools"], len(model.LegacyMCPTools()))
	require.True(t, config["provider"].(bool))
	grant := bson.M{"kind": "mcp", "name": "ARTEX", "expiresType": "custom", "expiresAt": time.Now().Add(time.Hour).Unix(),
		"orgIds": []string{first.Hex(), second.Hex()}, "mcpTools": []string{"list_projects"}}
	preview, issue := user.UserTokenGrantHandler(s, true), user.UserTokenGrantHandler(s, false)
	for field, invalid := range map[string]any{
		"mcpTools": []string{"*"}, "orgIds": []string{first.Hex(), first.Hex()}, "mcpOrgIds": []string{third.Hex()},
		"scopes": []string{"*"}, "resourceMode": "account", "reviewedRoutes": []string{"POST /api/v1/asset/list"},
		"reviewedRevision": 0, "name": "example " + model.MCPKeyPrefix, "expiresAt": time.Now().Add(-time.Minute).Unix(),
	} {
		bad := maps.Clone(grant)
		bad[field] = invalid
		post("user/token/preview", preview, bad, 400)
	}
	post("user/token/issue", issue, grant, 400)
	p := post("user/token/preview", preview, grant, 0)
	require.Len(t, p["organizations"], 2)
	require.Equal(t, []any{"list_projects"}, p["mcpTools"])
	grant["reviewedRevision"] = p["revision"]
	cfg, err := model.SaveMCPConfig(ctx, db, model.MCPConfig{Enabled: true, AllowedTools: model.MCPTools()}, owner.Id.Hex())
	require.NoError(t, err)
	post("user/token/issue", issue, grant, 409)
	platform := maps.Clone(grant)
	delete(platform, "reviewedRevision")
	platform["mcpTools"] = []string{"get_policy_status", "list_projects"}
	post("user/token/preview", preview, platform, 400)
	platform["platformSummary"] = true
	platformReview := post("user/token/preview", preview, platform, 0)
	require.Equal(t, true, platformReview["platformSummary"])
	platform["reviewedRevision"] = platformReview["revision"]
	delete(platform, "platformSummary")
	post("user/token/issue", issue, platform, 400)
	platform["mcpTools"] = []string{"list_projects"}
	platform["platformSummary"] = true
	post("user/token/issue", issue, platform, 400)
	grant["reviewedRevision"] = cfg.Revision
	key := post("user/token/issue", issue, grant, 0)
	require.True(t, strings.HasPrefix(key["token"].(string), model.MCPKeyPrefix))
	require.Equal(t, "mcp", key["kind"])
	list, status := user.UserTokenListHandler(s), user.UserTokenSetStatusHandler(s)
	mine := post("user/token/list", list, bson.M{"kind": "mcp"}, 0)
	require.Len(t, mine["list"], 1)
	require.EqualValues(t, 1, mine["used"])
	require.Empty(t, post("user/token/list", list, bson.M{"kind": "api"}, 0)["list"])
	require.Empty(t, post("mcp/clients", mcpAdmin(s, logic.ListMCPClients), bson.M{}, 0)["list"])
	scope := post("mcp/scope/list", mcpAdmin(s, listMCPScopes), bson.M{"page": 1, "pageSize": 10}, 0)
	require.Empty(t, scope["list"])
	require.EqualValues(t, 0, scope["total"])
	post("mcp/client/scope", mcpAdmin(s, logic.UpdateMCPScope), bson.M{"id": key["id"], "revision": 0, "mcpOrgIds": []string{third.Hex()}}, 404)
	post("user/token/setStatus", status, bson.M{"kind": "api", "id": key["id"], "status": "disable"}, 404)
	handler, stopMCP := mcpbridge.New(s)
	t.Cleanup(stopMCP)
	call := func(path, payload string, expected int) string {
		t.Helper()
		r := httptest.NewRequest("POST", path, strings.NewReader(payload))
		r.Header.Set("X-API-Key", key["token"].(string))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-06-18")
		w := httptest.NewRecorder()
		handler(w, r)
		require.Equal(t, expected, w.Code)
		return w.Body.String()
	}
	const discover = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	const projects = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_projects","arguments":{}}}`
	call("/api/mcp/"+primitive.NewObjectID().Hex(), discover, 401)
	names := call("/api/mcp", discover, 200)
	require.Contains(t, names, "list_projects")
	require.NotContains(t, names, "list_tasks")
	data := call("/api/mcp", projects, 200)
	require.Contains(t, data, first.Hex())
	require.Contains(t, data, second.Hex())
	require.NotContains(t, data, third.Hex())
	require.Contains(t, call("/api/mcp", strings.Replace(projects, "list_projects", "list_tasks", 1), 200), `"isError":true`)
	cfg.AllowedTools = []string{"list_tasks"}
	_, err = model.SaveMCPConfig(ctx, db, cfg, owner.Id.Hex())
	require.NoError(t, err)
	require.Contains(t, call("/api/mcp", discover, 200), `"tools":[]`)
	require.Contains(t, call("/api/mcp", projects, 200), `"isError":true`)
	actor = other
	require.Empty(t, post("user/token/list", list, bson.M{"kind": "mcp"}, 0)["list"])
	require.Len(t, post("user/token/list", list, bson.M{"kind": "mcp", "allOwners": true}, 0)["list"], 1)
	change := bson.M{"kind": "mcp", "id": key["id"], "status": "disable", "revision": 0}
	post("user/token/setStatus", status, change, 0)
	call("/api/mcp", discover, 401)
	change["status"], change["revision"] = "enable", 1
	post("user/token/setStatus", status, change, 403)
	actor = owner
	change["revision"] = 0
	post("user/token/setStatus", status, change, 409)
	change["revision"] = 1
	post("user/token/setStatus", status, change, 0)
	require.Contains(t, call("/api/mcp", discover, 200), `"tools":[]`)
	now := time.Now()
	id, err := primitive.ObjectIDFromHex(key["id"].(string))
	require.NoError(t, err)
	pat, err := s.UserTokenModel.FindByIdAndUserId(ctx, id, owner.Id)
	require.NoError(t, err)
	require.False(t, pat.Expired(now))
	require.Equal(t, []string{model.MCPScope}, pat.Scopes)
	require.Equal(t, []string{"list_projects"}, pat.MCPGrant.Tools)
	require.Empty(t, pat.MCPServiceID)
	require.Nil(t, pat.APIGrant)
	var event model.MCPAudit
	require.NoError(t, db.Collection("mcp_audit").FindOne(ctx, bson.M{"action": "list_tasks"}).Decode(&event))
	require.Equal(t, "grant", event.Reason)
	require.Equal(t, "denied", event.Outcome)
	require.NotEmpty(t, event.TokenId)

	tokens := s.UserTokenModel.Collection()
	_, err = tokens.UpdateByID(ctx, id, bson.M{"$set": bson.M{"expires_at": now.Add(-time.Minute)}})
	require.NoError(t, err)
	call("/api/mcp", discover, 401)
	_, err = tokens.UpdateByID(ctx, id, bson.M{"$unset": bson.M{"mcp_grant": "", "expires_at": ""}})
	require.NoError(t, err)
	require.NoError(t, model.FreezeLegacyMCPGrants(ctx, db))
	call("/api/mcp", discover, 401)
	require.Empty(t, post("mcp/clients", mcpAdmin(s, logic.ListMCPClients), bson.M{}, 0)["list"])
	require.Empty(t, post("user/token/list", list, bson.M{"kind": "api"}, 0)["list"])
	unverified := post("user/token/list", list, bson.M{"kind": "mcp"}, 0)["list"].([]any)[0].(map[string]any)
	require.Equal(t, true, unverified["unverified"])
	require.NotContains(t, unverified, "legacy")
	require.NotContains(t, unverified, "mcpTools")
}

// Use the URL returned to the console over TLS and the same go-zero routes
// a remote consumer uses. No forwarded host may change the key destination.
func TestMCPLegacyRootHTTPSMongo(t *testing.T) {
	s, ctx, owner, orgs := grantFixture(t)
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	s.Config.MCPPublicURL = "https://" + server.Listener.Addr().String() + "/api/mcp"
	serve, session := grantHTTP(t, s, owner)
	server.Config.Handler = serve
	server.StartTLS()
	client := server.Client()
	client.Timeout = 5 * time.Second

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+"/api/v1/mcp/config/get", strings.NewReader("{}"))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Host", "untrusted.invalid")
	req.Header.Set("Authorization", "Bearer "+session)
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var config configResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&config))
	require.Zero(t, config.Code)
	require.Equal(t, server.URL+"/api/mcp", config.PublicEndpoint)

	plain, err := model.GeneratePAT()
	require.NoError(t, err)
	legacy := model.UserToken{
		Id: primitive.NewObjectID(), UserId: owner.Id, Name: "Before upgrade", Status: model.StatusEnable,
		TokenHash: model.HashPAT(plain), Prefix: model.PATPrefixOf(plain),
		Scopes: []string{model.MCPScope}, MCPOrgIDs: orgs[:1],
	}
	tokens := s.MongoDB.Collection("user_tokens")
	_, err = tokens.InsertOne(ctx, legacy)
	require.NoError(t, err)
	cfg, err := model.SaveMCPConfig(ctx, s.MongoDB, model.MCPConfig{
		Enabled: true, AllowedTools: []string{"list_projects"},
	}, owner.Id.Hex())
	require.NoError(t, err)
	call := func(payload string, expected int) string {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, config.PublicEndpoint, strings.NewReader(payload))
		require.NoError(t, err)
		r.Header.Set("X-API-Key", plain)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-06-18")
		response, err := client.Do(r)
		require.NoError(t, err)
		defer response.Body.Close()
		require.NotNil(t, response.TLS)
		require.Equal(t, expected, response.StatusCode)
		require.Contains(t, response.Header.Get("Cache-Control"), "no-store")
		body, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		return string(body)
	}
	const discover = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	const projects = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_projects","arguments":{}}}`
	call(discover, http.StatusUnauthorized)
	require.NoError(t, model.FreezeLegacyMCPGrants(ctx, s.MongoDB))
	require.Contains(t, call(discover, http.StatusOK), "list_projects")

	// Later changes to the live policy or the old scope field cannot grant
	// additional tools or organizations, even across a second startup.
	cfg.AllowedTools = model.MCPTools()
	_, err = model.SaveMCPConfig(ctx, s.MongoDB, cfg, owner.Id.Hex())
	require.NoError(t, err)
	_, err = tokens.UpdateByID(ctx, legacy.Id, bson.M{"$set": bson.M{"mcp_org_ids": orgs}})
	require.NoError(t, err)
	require.NoError(t, model.FreezeLegacyMCPGrants(ctx, s.MongoDB))
	require.NotContains(t, call(discover, http.StatusOK), "list_tasks")
	require.Contains(t, call(strings.Replace(projects, "list_projects", "list_tasks", 1), http.StatusOK), `"isError":true`)
	result := call(projects, http.StatusOK)
	require.Contains(t, result, orgs[0])
	require.NotContains(t, result, orgs[1])
	require.NotContains(t, result, orgs[2])

	// Even if the snapshot field itself is lost, do not treat this record as
	// a pre-upgrade credential and reissue today's expanded policy.
	_, err = tokens.UpdateByID(ctx, legacy.Id, bson.M{"$unset": bson.M{"mcp_grant": ""}})
	require.NoError(t, err)
	require.NoError(t, model.FreezeLegacyMCPGrants(ctx, s.MongoDB))
	call(discover, http.StatusUnauthorized)
	profile := logic.NewUserProfileLogic(ctx, s)
	list, err := profile.MCPTokenList(logic.MCPClientsRequest{}, false)
	require.NoError(t, err)
	require.Len(t, list.List, 1)
	require.True(t, list.List[0].Unverified)
	require.Empty(t, list.List[0].MCPTools)
	rev := list.List[0].Revision
	change := &types.UserTokenSetStatusReq{Kind: "mcp", Id: legacy.Id.Hex(), Revision: &rev, Status: model.StatusDisable}
	disabled, err := profile.UserTokenSetStatus(change)
	require.NoError(t, err)
	require.Zero(t, disabled.Code)
	rev++
	change.Status = model.StatusEnable
	enabled, err := profile.UserTokenSetStatus(change)
	require.NoError(t, err)
	require.Equal(t, 403, enabled.Code)
}
