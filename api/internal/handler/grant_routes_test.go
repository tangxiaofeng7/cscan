package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/golang-jwt/jwt/v4"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Exercise go-zero routing (including the dynamic MCP path), the real
// middleware and JSON contracts without starting Redis or a Worker.
func grantHTTP(t *testing.T, s *svc.ServiceContext, owner *model.User) (http.HandlerFunc, string) {
	t.Helper()
	s.Config.Auth.AccessSecret = primitive.NewObjectID().Hex()
	// The health route reads Redis options at registration. It is never called.
	s.RedisClient = redis.NewClient(&redis.Options{Addr: "127.0.0.1:0"})
	t.Cleanup(func() { _ = s.RedisClient.Close() })
	session, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"userId": owner.Id.Hex(), "username": owner.Username, "role": owner.Role,
		"sessionVersion": owner.SessionVersion, "exp": time.Now().Add(time.Minute).Unix(),
	}).SignedString([]byte(s.Config.Auth.AccessSecret))
	require.NoError(t, err)
	var cfg rest.RestConf
	require.NoError(t, conf.FillDefault(&cfg))
	cfg.Name = "grant-test"
	cfg.DevServer.Enabled = false
	// Only silence this fixture's HTTP access logs. Changing the global log
	// level also hides the ordinary requests checked by TestHTTPAccessLogPrivacy.
	cfg.Middlewares.Log = false
	server, err := NewHTTPServer(cfg)
	require.NoError(t, err)
	t.Cleanup(registerHTTPRoutes(server, s, nil))
	router, err := rest.NewServerless(server)
	require.NoError(t, err)
	return router.Serve, session
}

func TestGrantHTTPRoutesMongo(t *testing.T) {
	s, _, owner, orgs := grantFixture(t)
	serve, session := grantHTTP(t, s, owner)
	post := func(path, credential string, body, result any) {
		t.Helper()
		data, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/"+path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+credential)
		w := httptest.NewRecorder()
		serve(w, req)
		require.Equal(t, 200, w.Code, path)
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), result))
	}
	var catalog types.UserTokenScopeListResp
	post("user/token/scopes", session, struct{}{}, &catalog)
	require.Equal(t, model.MaxGrantOrgs, catalog.OrgLimit)
	names := make(map[string]string)
	for _, item := range catalog.List {
		names[item.Value] = item.Label
	}
	require.Equal(t, "查看资产", names["asset:read"])
	require.Equal(t, "生成定期报告", names["report:create"])
	require.Equal(t, "同步角色菜单", names["role:create"])
	require.Equal(t, "启用或停用组织", names["organization:update"])
	require.Equal(t, "移除组织", names["organization:delete"])
	grant := map[string]any{
		"kind": "api", "name": "Directory", "expiresType": "permanent",
		"scopes": []string{"organization:read"}, "orgIds": orgs[:2],
	}
	for _, path := range []string{"user/token/preview", "user/token/issue"} {
		var denied types.BaseResp
		post(path, session, grant, &denied)
		require.NotZero(t, denied.Code)
	}
	grant["resourceMode"] = "organizations"
	var preview logic.TokenPreview
	post("user/token/preview", session, grant, &preview)
	require.Zero(t, preview.Code)
	require.Equal(t, []string{"POST /api/v1/organization/list"}, preview.Routes)
	var missing, stale types.BaseResp
	post("user/token/issue", session, grant, &missing)
	require.NotZero(t, missing.Code)
	grant["reviewedRoutes"] = []string{"POST /api/v1/task/list"}
	post("user/token/issue", session, grant, &stale)
	require.Equal(t, 409, stale.Code)
	grant["reviewedRoutes"] = preview.Routes
	var key types.UserTokenCreateResp
	post("user/token/issue", session, grant, &key)
	require.Zero(t, key.Code)
	require.NotEmpty(t, key.Token)
	var rows struct {
		Total int `json:"total"`
	}
	post("organization/list", key.Token, map[string]int{"page": 1, "pageSize": 100}, &rows)
	require.Equal(t, 2, rows.Total)

	var cfg configResponse
	post("mcp/config/get", session, struct{}{}, &cfg)
	require.True(t, cfg.SupportsServices)
	var draft logic.MCPServiceResult
	post("mcp/service/change", session, map[string]any{
		"revision": 0, "operation": "save", "draft": model.MCPServiceSpec{
			Name: "Project list", OrgIDs: orgs[:2], AllowedTools: []string{"list_projects"},
		},
	}, &draft)
	require.Zero(t, draft.Code, draft.Msg)
	require.NotNil(t, draft.Service)
	require.NotNil(t, draft.Service.History)
	id := draft.Service.ID.Hex()
	var published logic.MCPServiceResult
	post("mcp/service/change", session, map[string]any{
		"revision": draft.Service.Revision, "operation": "publish", "id": id,
	}, &published)
	require.Zero(t, published.Code, published.Msg)
	var listing logic.MCPServiceList
	post("mcp/services", session, map[string]int{"page": 1, "pageSize": 10}, &listing)
	require.Len(t, listing.List, 1)
	require.NotNil(t, listing.List[0].History)
	require.True(t, listing.List[0].Active())
	var client types.UserTokenCreateResp
	post("mcp/client/create", session, logic.MCPClientCreate{
		ServiceID: id, MCPOrgIDs: orgs[:2], Name: "Reporting", ExpiresType: "permanent",
	}, &client)
	require.Zero(t, client.Code, client.Msg)
	require.Equal(t, id, client.ServiceID)
	for _, tc := range []struct {
		path, token string
		want        int
	}{
		{model.MCPEndpoint(id), client.Token, 200},
		{model.MCPEndpoint(id), key.Token, 401},
		{model.MCPEndpoint(""), client.Token, 401},
	} {
		req := httptest.NewRequest(http.MethodPost, "http://localhost"+tc.path, bytes.NewBufferString(
			`{"jsonrpc":"2.0","method":"tools/list","params":{},"id":1}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-06-18")
		req.Header.Set("X-API-Key", tc.token)
		w := httptest.NewRecorder()
		serve(w, req)
		require.Equal(t, tc.want, w.Code)
		if tc.want == 200 {
			require.Contains(t, w.Body.String(), "list_projects")
		}
	}
}
