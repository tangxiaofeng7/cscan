package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/handler/user"
	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestPersonalTokenScopeCatalog(t *testing.T) {
	ctx := context.WithValue(t.Context(), middleware.RoleKey, model.RoleSuperadmin)
	l := logic.NewUserProfileLogic(ctx, &svc.ServiceContext{})
	result, err := l.UserTokenScopeList()
	require.NoError(t, err)
	require.Zero(t, result.Code)
	var flat []string
	for _, group := range result.Groups {
		require.NotEqual(t, "mcp", group.Value)
		require.NotEmpty(t, group.Routes)
		if group.Value == "readonly" {
			require.Equal(t, []string{"read"}, group.Actions)
		}
		for _, action := range group.Actions {
			scope := group.Value + ":" + action
			require.True(t, middleware.ValidScope(scope))
			flat = append(flat, scope)
		}
		for _, route := range group.Routes {
			require.Subset(t, group.Actions, route.Actions)
			require.NotContains(t, route.Path, "/mcp/")
			require.NotContains(t, route.Path, "/user/token/create")
		}
	}
	require.Len(t, result.List, len(flat))
	for i, item := range result.List {
		require.Equal(t, flat[i], item.Value)
	}
	for _, scopes := range [][]string{{"*", "asset:read"}, {"readonly:update"}, {"user:"}} {
		ctx := context.WithValue(ctx, middleware.UserIdKey, primitive.NewObjectID().Hex())
		res, err := logic.NewUserProfileLogic(ctx, &svc.ServiceContext{}).UserTokenCreate(&types.UserTokenCreateReq{Name: "invalid", Scopes: scopes})
		require.NoError(t, err)
		require.Equal(t, 400, res.Code)
	}
}

func TestPersonalTokenAndMCPCenterMongo(t *testing.T) {
	db := testdb.Open(t)
	s := &svc.ServiceContext{
		MongoDB: db, UserModel: model.NewUserModel(db), UserTokenModel: model.NewUserTokenModel(db),
		OrganizationModel: model.NewOrganizationModel(db), RoleModel: model.NewRoleModel(db),
	}
	owner := model.User{Id: primitive.NewObjectID(), Username: "operator", Role: model.RoleSuperadmin, Status: model.StatusEnable}
	org := primitive.NewObjectID()
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, owner.Id.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, owner.Role)
	_, err := db.Collection(model.UserCollection).InsertOne(ctx, owner)
	require.NoError(t, err)
	_, err = db.Collection("organization").InsertOne(ctx, bson.M{"_id": org, "name": "Test org", "status": model.StatusEnable})
	require.NoError(t, err)
	post := func(path string, handler http.HandlerFunc, payload any, status int, target any) {
		t.Helper()
		data, err := json.Marshal(payload)
		require.NoError(t, err)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/"+path, strings.NewReader(string(data)))
		req.Header.Set("Authorization", "Bearer fixture")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		middleware.ConsoleAccess(http.MethodPost, req.URL.Path, s.ConsoleRole, strings.HasPrefix(path, "mcp/"), handler)(w, req)
		require.Equal(t, status, w.Code, path)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		if target != nil {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), target))
		}
		if strings.HasSuffix(path, "list") || path == "mcp/clients" {
			require.False(t, strings.Contains(w.Body.String(), `"token":`))
			require.False(t, strings.Contains(w.Body.String(), "token_hash"))
		}
	}
	var pat, key types.UserTokenCreateResp
	post("user/token/create", user.UserTokenCreateHandler(s),
		bson.M{"kind": "api", "name": "personal", "scopes": []string{"user:read"}, "expiresType": "permanent", "expiresAt": 0}, 200, &pat)
	require.Zero(t, pat.Code)
	require.NotEmpty(t, pat.Token)
	issue := mcpAdmin(s, logic.CreateMCPClient)
	params := bson.M{"name": "client", "mcpOrgIds": []string{org.Hex()}}
	post("mcp/client/create", issue, params, 200, &key)
	require.Equal(t, 400, key.Code)
	params["expiresAt"] = time.Now().Add(time.Hour).Unix()
	params["scopes"] = []string{"*"}
	post("mcp/client/create", issue, params, 400, nil)
	delete(params, "scopes")
	post("mcp/client/create", issue, params, 200, &key)
	require.Zero(t, key.Code)
	require.NotEmpty(t, key.Token)
	require.Equal(t, []string{model.MCPScope}, key.Scopes)
	require.Equal(t, params["expiresAt"], key.ExpiresAt)

	var personal, legacy types.UserTokenListResp
	post("user/token/list", user.UserTokenListHandler(s), bson.M{"kind": "api"}, 200, &personal)
	require.Zero(t, personal.Code)
	require.Equal(t, model.MaxTokensPerUser, personal.Limit)
	require.Equal(t, 2, personal.Used)
	require.Len(t, personal.List, 1)
	require.Equal(t, pat.Id, personal.List[0].Id)
	require.Empty(t, personal.List[0].MCPOrgIDs)
	post("user/token/list", user.UserTokenListHandler(s), bson.M{}, 200, &legacy)
	require.Len(t, legacy.List, 2)
	var clients logic.MCPClientsResponse
	post("mcp/clients", mcpAdmin(s, logic.ListMCPClients), bson.M{}, 200, &clients)
	require.Zero(t, clients.Code)
	require.EqualValues(t, personal.Used, clients.Used)
	require.Equal(t, personal.Limit, clients.Limit)
	require.Len(t, clients.List, 1)
	require.Equal(t, key.Id, clients.List[0].ID)
	require.Equal(t, []string{org.Hex()}, clients.List[0].MCPOrgIDs)
	require.True(t, clients.List[0].CanEdit)
	var empty logic.MCPClientsResponse
	post("mcp/clients", mcpAdmin(s, logic.ListMCPClients), bson.M{"keyword": "unmatched"}, 200, &empty)
	require.Zero(t, empty.Code)
	require.Empty(t, empty.List)
	require.EqualValues(t, 2, empty.Used)
	var result types.BaseResp
	post("user/token/setStatus", user.UserTokenSetStatusHandler(s),
		bson.M{"kind": "api", "id": key.Id, "status": "disable"}, 200, &result)
	require.Equal(t, 404, result.Code)
	post("mcp/client/status", mcpAdmin(s, logic.SetMCPStatus),
		bson.M{"id": key.Id, "status": "disable", "revision": clients.List[0].Revision}, 200, &result)
	require.Zero(t, result.Code)
	post("user/token/list", user.UserTokenListHandler(s), bson.M{"kind": "api"}, 200, &personal)
	require.Equal(t, 1, personal.Used)
	require.Equal(t, model.StatusEnable, personal.List[0].Status)
	var audit mcpRows[map[string]any]
	post("mcp/audit/list", mcpAdmin(s, listMCPAudit), bson.M{"page": 1, "pageSize": 10, "tokenId": key.Id}, 200, &audit)
	require.EqualValues(t, 2, audit.Total)
	for _, item := range audit.List {
		require.Equal(t, "success", item["outcome"])
		require.Equal(t, key.Id, item["tokenId"])
	}
}

func TestPersonalTokenCurrentRoleMongo(t *testing.T) {
	db := testdb.Open(t)
	s := &svc.ServiceContext{MongoDB: db, UserTokenModel: model.NewUserTokenModel(db), RoleModel: model.NewRoleModel(db)}
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, primitive.NewObjectID().Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleUser)
	role := &model.Role{Name: model.RoleUser, MenuPaths: []string{"/dashboard"}}
	require.NoError(t, s.RoleModel.Insert(ctx, role))
	profile := logic.NewUserProfileLogic(ctx, s)
	catalog, err := profile.UserTokenScopeList()
	require.NoError(t, err)
	require.Zero(t, catalog.Code)
	var fields []string
	for _, item := range catalog.List {
		fields = append(fields, item.Value)
	}
	require.Contains(t, fields, "dashboard:read")
	require.NotContains(t, fields, "readonly:read")
	_, err = db.Collection(model.RoleCollection).UpdateOne(ctx, bson.M{"name": role.Name}, bson.M{"$set": bson.M{"menu_paths": bson.A{}}})
	require.NoError(t, err)
	for _, test := range []struct {
		scopes []string
		code   int
	}{
		{nil, 400}, {[]string{model.MCPScope}, 400}, {[]string{"dashboard:read"}, 403},
		{[]string{"user:read", "dashboard:read"}, 403}, {[]string{"user:update"}, 403},
		{[]string{"user:read"}, 0}, {[]string{"user:read", "user:update"}, 0}, {[]string{"*"}, 0},
	} {
		result, err := profile.UserTokenCreate(&types.UserTokenCreateReq{
			Kind: "api", Name: "review", Scopes: test.scopes, ExpiresType: "permanent",
		})
		require.NoError(t, err)
		require.Equal(t, test.code, result.Code, test.scopes)
		require.Equal(t, test.code == 0, result.Token != "")
	}
}
