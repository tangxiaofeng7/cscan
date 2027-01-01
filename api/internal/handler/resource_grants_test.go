package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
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
	"cscan/pkg/cache"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func grantFixture(t *testing.T) (*svc.ServiceContext, context.Context, *model.User, []string) {
	t.Helper()
	db := testdb.Open(t)
	s := &svc.ServiceContext{
		MongoDB: db, UserModel: model.NewUserModel(db), UserTokenModel: model.NewUserTokenModel(db),
		OrganizationModel: model.NewOrganizationModel(db), RoleModel: model.NewRoleModel(db),
		QueryCache: cache.NewLocalCache(time.Minute),
	}
	t.Cleanup(s.QueryCache.Stop)
	owner := &model.User{Id: primitive.NewObjectID(), Username: "operator", Role: model.RoleSuperadmin, Status: model.StatusEnable}
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, owner.Id.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, owner.Role)
	_, err := db.Collection(model.UserCollection).InsertOne(ctx, owner)
	require.NoError(t, err)
	var orgs []string
	for _, name := range []string{"One", "Two", "Three"} {
		id := primitive.NewObjectID()
		orgs = append(orgs, id.Hex())
		_, err = db.Collection("organization").InsertOne(ctx, bson.M{"_id": id, "name": name, "status": model.StatusEnable})
		require.NoError(t, err)
	}
	return s, ctx, owner, orgs
}

func TestTokenOrganizationResourcesMongo(t *testing.T) {
	s, ctx, _, orgs := grantFixture(t)
	profile := logic.NewUserProfileLogic(ctx, s)
	request := types.UserTokenCreateReq{
		Kind: "api", Name: "reporting", ResourceMode: "organizations", OrgIDs: orgs[:2],
		Scopes: []string{"task:read", "organization:read", "asset:read", "readonly:read"}, ExpiresType: "permanent",
	}
	for _, invalid := range [][]string{nil, {}, {orgs[0], orgs[0]}, {"*"}, {primitive.NewObjectID().Hex()}} {
		req := request
		req.OrgIDs = invalid
		created, err := profile.UserTokenCreate(&req)
		require.NoError(t, err)
		require.Equal(t, 400, created.Code)
	}
	for _, invalid := range [][]string{{"*"}, {"user:read"}, {"asset:read", "asset:update"}, {model.MCPScope}} {
		req := request
		req.Scopes = invalid
		created, err := profile.UserTokenCreate(&req)
		require.NoError(t, err)
		require.NotZero(t, created.Code)
	}
	grantRoute := func(path string, preview bool, target any) {
		data, err := json.Marshal(request)
		require.NoError(t, err)
		req := httptest.NewRequestWithContext(ctx, "POST", path, strings.NewReader(string(data)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		middleware.ConsoleAccess("POST", path, s.ConsoleRole, false, user.UserTokenGrantHandler(s, preview))(w, req)
		require.Equal(t, 200, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), target))
	}
	var preview logic.TokenPreview
	grantRoute("/api/v1/user/token/preview", true, &preview)
	require.Zero(t, preview.Code)
	require.Len(t, preview.Organizations, 2)
	require.Len(t, preview.Routes, 7)
	require.NotContains(t, preview.Routes, "GET /api/open/v1/certs")
	count, err := s.UserTokenModel.Collection().CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.Zero(t, count)
	var issued types.UserTokenCreateResp
	request.ReviewedRoutes = preview.Routes
	grantRoute("/api/v1/user/token/issue", false, &issued)
	require.Zero(t, issued.Code)
	require.NotEmpty(t, issued.Token)
	require.Equal(t, orgs[:2], issued.OrgIDs)
	rows, err := profile.PersonalAPITokens()
	require.NoError(t, err)
	require.Len(t, rows.List, 1)
	require.Equal(t, "Two", rows.OrgNames[orgs[1]])
	require.Equal(t, preview.Routes, rows.List[0].Routes)
	require.Equal(t, "organizations", rows.List[0].ResourceMode)

	var ids []string
	for _, org := range append(slices.Clone(orgs), "") {
		id := primitive.NewObjectID()
		ids = append(ids, id.Hex())
		for _, coll := range []string{"asset", "maintask"} {
			_, err := s.MongoDB.Collection(coll).InsertOne(ctx, bson.M{
				"_id": id, "org_id": org, "name": org, "tags": []string{org},
				"task_id": id.Hex(), "authority": id.Hex(), "host": id.Hex(), "port": 443,
			})
			require.NoError(t, err)
		}
	}
	auth := middleware.NewAuthMiddleware("test").WithPAT(lookupPersonalToken(s), nil, s.UserModel)
	check := func(key string, want int, verify func(context.Context)) {
		t.Helper()
		method, path, _ := strings.Cut(key, " ")
		request := httptest.NewRequest(method, strings.Replace(path, ":id", ids[0], 1), nil)
		request.Header.Set("Authorization", "Bearer "+issued.Token)
		rec := httptest.NewRecorder()
		next := func(w http.ResponseWriter, r *http.Request) {
			require.NotNil(t, verify)
			verify(r.Context())
			w.WriteHeader(204)
		}
		auth.Handle(middleware.ConsoleAccess(method, path, s.ConsoleRole, false, next))(rec, request)
		require.Equal(t, want, rec.Code, key)
	}
	check("POST /api/v1/organization/list", 204, func(c context.Context) {
		resp, err := logic.NewOrganizationListLogic(c, s).OrganizationList(&types.PageReq{Page: 1, PageSize: 10})
		require.NoError(t, err)
		require.Equal(t, 2, resp.Total)
	})
	check("POST /api/v1/task/list", 204, func(c context.Context) {
		l := logic.NewMainTaskListLogic(c, s)
		resp, err := l.MainTaskList(&types.MainTaskListReq{})
		require.NoError(t, err)
		require.Equal(t, 2, resp.Total)
		require.ElementsMatch(t, orgs[:2], resp.AvailableTags)
		resp, err = l.MainTaskList(&types.MainTaskListReq{OrgId: orgs[2]})
		require.NoError(t, err)
		require.Empty(t, resp.List)
		require.Empty(t, resp.AvailableTags)
	})
	check("POST /api/v1/asset/list", 204, func(c context.Context) {
		l := logic.NewAssetListLogic(c, s)
		resp, err := l.AssetList(&types.AssetListReq{})
		require.NoError(t, err)
		require.EqualValues(t, 2, resp.Total)
		resp, err = l.AssetList(&types.AssetListReq{OrgId: orgs[2], SortByRisk: true})
		require.NoError(t, err)
		require.Empty(t, resp.List)
	})
	check("GET /api/open/v1/assets", 204, func(c context.Context) {
		res, err := logic.NewOpenAssetsLogic(c, s).Assets(&types.OpenAssetsReq{})
		require.NoError(t, err)
		require.EqualValues(t, 2, res.Data.Total)
	})
	check("POST /api/v1/task/detail", 204, func(c context.Context) {
		for i, id := range ids {
			got, err := logic.NewMainTaskDetailLogic(c, s).MainTaskDetail(&types.MainTaskDetailReq{Id: id})
			require.NoError(t, err)
			require.Equal(t, i < 2, got.Code == 0)
		}
	})
	check("POST /api/v1/asset/detail", 204, func(c context.Context) {
		for i, id := range ids {
			got, err := logic.NewAssetDetailLogic(c, s).AssetDetail(&types.AssetDetailReq{Id: id})
			require.NoError(t, err)
			require.Equal(t, i < 2, got.Code == 0)
		}
	})
	check("GET /api/open/v1/assets/:id", 204, func(c context.Context) {
		for i, id := range ids {
			_, err := logic.NewOpenAssetDetailLogic(c, s).AssetDetail(&types.OpenAssetDetailReq{Id: id})
			require.Equal(t, i < 2, err == nil)
		}
	})
	for _, key := range []string{"POST /api/v1/asset/stat", "POST /api/v1/task/logs", "GET /api/open/v1/certs", "GET /api/open/v1/vulns"} {
		check(key, 403, nil)
	}
	for i, raw := range orgs[:2] {
		id, _ := primitive.ObjectIDFromHex(raw)
		_, err := s.MongoDB.Collection("organization").UpdateByID(ctx, id, bson.M{"$set": bson.M{"status": model.StatusDisable}})
		require.NoError(t, err)
		if i == 0 {
			check("POST /api/v1/organization/list", 204, func(c context.Context) {
				require.Equal(t, orgs[1:2], middleware.TokenGrant(c).OrgIDs)
			})
		}
	}
	check("POST /api/v1/task/list", 403, nil)
	again, err := profile.UserTokenCreate(&request)
	require.NoError(t, err)
	require.Equal(t, 400, again.Code)
}

func TestGrantRoleChangeMongo(t *testing.T) {
	s, ctx, owner, orgs := grantFixture(t)
	owner.Role = model.RoleAdmin
	_, err := s.MongoDB.Collection(model.UserCollection).UpdateByID(ctx, owner.Id, bson.M{"$set": bson.M{"role": owner.Role}})
	require.NoError(t, err)
	ctx = context.WithValue(ctx, middleware.RoleKey, owner.Role)
	role := &model.Role{Name: owner.Role, IsSuperadmin: true, MenuPaths: []string{"/organization", "/report", "/settings-mcp"}}
	require.NoError(t, s.RoleModel.Insert(ctx, role))
	setMenus := func(paths ...string) {
		t.Helper()
		_, err := s.MongoDB.Collection(model.RoleCollection).UpdateOne(ctx, bson.M{"name": role.Name},
			bson.M{"$set": bson.M{"menu_paths": paths}})
		require.NoError(t, err)
	}
	profile := logic.NewUserProfileLogic(ctx, s)
	req := types.UserTokenCreateReq{
		Kind: "api", Name: "Report", ExpiresType: "permanent", Scopes: []string{"task:read"},
		ResourceMode: "organizations", OrgIDs: orgs[:2],
	}
	preview, err := profile.PreviewToken(&req)
	require.NoError(t, err)
	require.Zero(t, preview.Code)
	require.Equal(t, []string{"POST /api/v1/task/detail"}, preview.Routes)
	req.ReviewedRoutes = preview.Routes
	setMenus("/organization", "/task", "/settings-mcp")
	rejected, err := profile.UserTokenCreate(&req)
	require.NoError(t, err)
	require.Equal(t, 409, rejected.Code)
	require.Empty(t, rejected.Token)
	setMenus(role.MenuPaths...)
	key, err := profile.UserTokenCreate(&req)
	require.NoError(t, err)
	require.Zero(t, key.Code)
	auth := middleware.NewAuthMiddleware("test").WithPAT(lookupPersonalToken(s), nil, s.UserModel)
	check := func(path string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", path, nil)
		r.Header.Set("Authorization", "Bearer "+key.Token)
		w := httptest.NewRecorder()
		auth.Handle(middleware.ConsoleAccess("POST", path, s.ConsoleRole, false, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(204)
		}))(w, r)
		require.Equal(t, want, w.Code)
	}
	setMenus("/organization", "/task")
	check("/api/v1/task/detail", 204)
	check("/api/v1/task/list", 403)
	setMenus("/organization")
	check("/api/v1/task/detail", 403)
}

func TestMCPServiceOwnersMongo(t *testing.T) {
	s, rootCtx, root, orgs := grantFixture(t)
	user := &model.User{Id: primitive.NewObjectID(), Username: "publisher", Role: model.RoleAdmin, Status: model.StatusEnable}
	ctx := context.WithValue(rootCtx, middleware.UserIdKey, user.Id.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, user.Role)
	_, err := s.MongoDB.Collection(model.UserCollection).InsertOne(ctx, user)
	require.NoError(t, err)
	require.NoError(t, s.RoleModel.Insert(ctx, &model.Role{Name: user.Role, IsSuperadmin: true, MenuPaths: []string{"/settings-mcp"}}))
	create := func(ctx context.Context, actor *model.User) *model.MCPService {
		t.Helper()
		req := logic.MCPServiceChange{Operation: "save", Revision: new(int64), Draft: &model.MCPServiceSpec{
			Name: "Summary", OrgIDs: orgs[:2], AllowedTools: model.LegacyMCPTools(),
		}}
		draft, err := logic.ChangeMCPService(ctx, s, actor, req)
		require.NoError(t, err)
		require.NotNil(t, draft.Service)
		published, err := logic.ChangeMCPService(ctx, s, actor, logic.MCPServiceChange{
			Operation: "publish", ID: draft.Service.ID.Hex(), Revision: &draft.Service.Revision,
		})
		require.NoError(t, err)
		require.Zero(t, published.Code)
		require.True(t, published.Service.Active())
		// Another writer read the same draft before the first publication.
		stale, err := draft.Service.Next("save", req.Draft, 0, actor.Id.Hex(), time.Now())
		require.NoError(t, err)
		require.ErrorIs(t, model.WriteMCPService(ctx, s.MongoDB, stale), model.ErrMCPConflict)
		return published.Service
	}
	other, own := create(rootCtx, root), create(ctx, user)
	query := logic.MCPServiceQuery{Page: 1, PageSize: 10, Active: true}
	visible, err := logic.ListMCPServices(ctx, s, user, query)
	require.NoError(t, err)
	require.Len(t, visible.List, 1)
	require.Equal(t, own.ID, visible.List[0].ID)
	all, err := logic.ListMCPServices(rootCtx, s, root, query)
	require.NoError(t, err)
	require.Len(t, all.List, 2)
	denied, err := logic.ChangeMCPService(ctx, s, user, logic.MCPServiceChange{
		ID: other.ID.Hex(), Operation: "pause", Revision: &other.Revision,
	})
	require.NoError(t, err)
	require.Equal(t, 404, denied.Code)
	binding := logic.MCPClientCreate{ServiceID: other.ID.Hex(), Name: "Overview", MCPOrgIDs: orgs[:1], ExpiresType: "permanent"}
	rejected, err := logic.CreateMCPClient(ctx, s, user, binding)
	require.NoError(t, err)
	require.Equal(t, 400, rejected.Code)
	binding.ServiceID = own.ID.Hex()
	issued, err := logic.CreateMCPClient(ctx, s, user, binding)
	require.NoError(t, err)
	require.Zero(t, issued.Code)
	serve, stopMCP := mcpbridge.New(s)
	t.Cleanup(stopMCP)
	read := func(status int) string {
		t.Helper()
		req := httptest.NewRequest("POST", "http://localhost"+model.MCPEndpoint(binding.ServiceID),
			strings.NewReader(`{"jsonrpc":"2.0","id":5,"method":"tools/list","params":{}}`))
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("MCP-Protocol-Version", "2025-06-18")
		req.Header.Set("X-API-Key", issued.Token)
		w := httptest.NewRecorder()
		serve(w, req)
		require.Equal(t, status, w.Code)
		return w.Body.String()
	}
	tools := read(200)
	require.Contains(t, tools, "list_projects")
	require.Equal(t, mcpbridge.InventoryTransportAvailable(), strings.Contains(tools, "list_assets"))
	require.Equal(t, mcpbridge.InventoryTransportAvailable(), strings.Contains(tools, "get_asset_detail"))
	_, err = s.MongoDB.Collection(model.RoleCollection).UpdateOne(ctx, bson.M{"name": user.Role}, bson.M{"$set": bson.M{"menu_paths": bson.A{}}})
	require.NoError(t, err)
	read(401)
}

func TestMCPServicePublishingMongo(t *testing.T) {
	s, ctx, owner, orgs := grantFixture(t)
	require.NoError(t, model.EnsureMCPIndexes(ctx, s.MongoDB))
	var doc model.MCPService
	change := func(operation string, draft *model.MCPServiceSpec, version int64) {
		t.Helper()
		req := logic.MCPServiceChange{Operation: operation, Revision: &doc.Revision, Draft: draft, Version: version}
		if !doc.ID.IsZero() {
			req.ID = doc.ID.Hex()
		}
		result, err := logic.ChangeMCPService(ctx, s, owner, req)
		require.NoError(t, err)
		require.Zero(t, result.Code, result.Msg)
		doc = *result.Service
	}
	change("save", &model.MCPServiceSpec{Name: "Overview", OrgIDs: orgs[:2], AllowedTools: []string{"list_projects"}}, 0)
	id := doc.ID.Hex()
	stale := doc.Revision
	require.False(t, doc.Active())
	client := logic.MCPClientCreate{ServiceID: id, Name: "Reports", MCPOrgIDs: orgs[:2], ExpiresType: "permanent"}
	rejected, err := logic.CreateMCPClient(ctx, s, owner, client)
	require.NoError(t, err)
	require.Equal(t, 400, rejected.Code)
	change("publish", nil, 0)
	result, err := logic.ChangeMCPService(ctx, s, owner, logic.MCPServiceChange{Operation: "pause", ID: id, Revision: &stale})
	require.NoError(t, err)
	require.Equal(t, 409, result.Code)
	mismatch := client
	mismatch.MCPOrgIDs = orgs
	rejected, err = logic.CreateMCPClient(ctx, s, owner, mismatch)
	require.NoError(t, err)
	require.Equal(t, 400, rejected.Code)
	key, err := logic.CreateMCPClient(ctx, s, owner, client)
	require.NoError(t, err)
	require.Zero(t, key.Code)
	require.Equal(t, id, key.ServiceID)
	checkScopes := func(active ...string) {
		t.Helper()
		scopes, err := listMCPScopes(ctx, s, owner, scopeQuery{mcpPage: mcpPage{Page: 1, Size: 10}})
		require.NoError(t, err)
		require.Len(t, scopes.List, 2)
		for _, row := range scopes.List {
			require.EqualValues(t, 1, row.Clients)
			require.Equal(t, slices.Contains(active, row.ID), row.Active == 1, row.ID)
		}
	}
	checkScopes(orgs[0], orgs[1])
	read, stopMCP := mcpbridge.New(s)
	t.Cleanup(stopMCP)
	call := func(path, method, params string, want int) string {
		t.Helper()
		payload := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + params + `}`
		r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("MCP-Protocol-Version", "2025-06-18")
		r.Header.Set("X-API-Key", key.Token)
		w := httptest.NewRecorder()
		read(w, r)
		require.Equal(t, want, w.Code)
		require.False(t, strings.Contains(w.Body.String(), key.Token))
		return w.Body.String()
	}
	path := model.MCPEndpoint(id)
	const params = `{"name":"list_projects","arguments":{}}`
	call("/api/mcp", "tools/list", "{}", 401)
	call(model.MCPEndpoint(primitive.NewObjectID().Hex()), "tools/list", "{}", 401)
	tools := call(path, "tools/list", "{}", 200)
	require.Contains(t, tools, "list_projects")
	require.NotContains(t, tools, "list_tasks")
	require.Contains(t, call(path, "tools/call", `{"name":"list_tasks","arguments":{}}`, 200), `"isError":true`)
	change("save", &model.MCPServiceSpec{Name: "Restricted", OrgIDs: orgs[1:], AllowedTools: []string{"list_projects", "list_tasks"}}, 0)
	before := call(path, "tools/call", params, 200)
	require.Contains(t, before, orgs[0])
	require.Contains(t, before, orgs[1])
	require.NotContains(t, before, orgs[2])
	change("publish", nil, 0)
	after := call(path, "tools/call", params, 200)
	require.NotContains(t, call(path, "tools/list", "{}", 200), "list_tasks")
	require.Contains(t, call(path, "tools/call", `{"name":"list_tasks","arguments":{}}`, 200), `"isError":true`)
	require.NotContains(t, after, orgs[0])
	require.Contains(t, after, orgs[1])
	require.NotContains(t, after, orgs[2])
	services, err := logic.ListMCPServices(ctx, s, owner, logic.MCPServiceQuery{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, services.List, 1)
	require.EqualValues(t, 1, services.List[0].Clients)
	require.Equal(t, "Two", services.OrgNames[orgs[1]])
	clients, err := logic.ListMCPClients(ctx, s, owner, logic.MCPClientsRequest{ServiceID: id})
	require.NoError(t, err)
	require.Len(t, clients.List, 1)
	require.Equal(t, "Restricted", clients.List[0].ServiceName)
	for _, org := range clients.List[0].Organizations {
		require.Equal(t, org.ID == orgs[0], org.OutsideService)
	}
	checkScopes(orgs[1])
	change("pause", nil, 0)
	checkScopes()
	call(path, "tools/list", "{}", 403)
	change("rollback", nil, 1)
	require.EqualValues(t, 3, doc.Live.Version)
	require.False(t, doc.Enabled)
	change("resume", nil, 0)
	checkScopes(orgs[0], orgs[1])
	require.Contains(t, call(path, "tools/call", params, 200), orgs[0])
	_, err = model.SaveMCPConfig(ctx, s.MongoDB, model.MCPConfig{Enabled: true, AllowedTools: []string{"list_tasks"}}, owner.Id.Hex())
	require.NoError(t, err)
	require.Contains(t, call(path, "tools/list", "{}", 200), `"tools":[]`)
	require.Contains(t, call(path, "tools/call", params, 200), `"isError":true`)
	audit, err := listMCPAudit(ctx, s, owner, auditQuery{mcpPage: mcpPage{Page: 1, Size: 100}, Service: id})
	require.NoError(t, err)
	require.Greater(t, audit.Total, int64(8))
	for _, row := range audit.List {
		require.Equal(t, id, row.ServiceID)
	}
}
