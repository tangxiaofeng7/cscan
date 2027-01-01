package handler

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestMCPPublicEndpoint(t *testing.T) {
	for _, invalid := range []string{"", "/api/mcp", "http://example.org/api/mcp", "https://example.org/api/mcp/old",
		"https://user:pass@example.org/api/mcp", "https://example.org/api/mcp?key=secret",
		"https://example.org/api/mcp#key", "https://example.org/api%2fmcp", "https:///api/mcp"} {
		require.Empty(t, publicMCPEndpoint(invalid))
	}
	require.Equal(t, "https://example.org:8443/api/mcp", publicMCPEndpoint("https://example.org:8443/api/mcp"))
}

func TestMCPAdminRejectsBeforeLookup(t *testing.T) {
	for _, tc := range []struct {
		role, token, query string
		headers            int
	}{
		{"", "", "", 1}, {model.RoleUser, "", "", 1}, {"custom", "", "", 1},
		{model.RoleAdmin, "pat", "", 1}, {model.RoleSuperadmin, "pat", "", 1},
		{model.RoleSuperadmin, "", "?id=1", 1}, {model.RoleAdmin, "", "", 0}, {model.RoleSuperadmin, "", "", 2},
	} {
		ctx := context.WithValue(t.Context(), middleware.RoleKey, tc.role)
		ctx = context.WithValue(ctx, middleware.TokenIdKey, tc.token)
		req := httptest.NewRequestWithContext(ctx, "POST", "/api/v1/mcp/config/get"+tc.query, strings.NewReader("{}"))
		for range tc.headers {
			req.Header.Add("Authorization", "Bearer test")
		}
		w := httptest.NewRecorder()
		mcpAdmin(nil, getMCPConfig)(w, req)
		require.Equal(t, 403, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	}
}

func TestMCPAdminLiveRoleAndStrictJSON(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("no stale role, disabled principal or missing menu", func(mt *mtest.T) {
		s := &svc.ServiceContext{UserModel: model.NewUserModel(mt.DB), RoleModel: model.NewRoleModel(mt.DB)}
		userID := primitive.NewObjectID()
		request := func(claim, actual, status, body string) int {
			ctx := context.WithValue(mt.Context(), middleware.UserIdKey, userID.Hex())
			ctx = context.WithValue(ctx, middleware.RoleKey, claim)
			req := httptest.NewRequestWithContext(ctx, "POST", "/api/v1/mcp/config/get", strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer test")
			mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch, bson.D{
				{Key: "_id", Value: userID}, {Key: "role", Value: actual}, {Key: "status", Value: status},
			}))
			if claim == model.RoleAdmin && actual == claim {
				mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.role", mtest.FirstBatch,
					bson.D{{Key: "name", Value: actual}, {Key: "menu_paths", Value: []string{"/another-menu"}}}))
			}
			w := httptest.NewRecorder()
			mcpAdmin(s, getMCPConfig)(w, req)
			return w.Code
		}
		require.Equal(mt, 403, request(model.RoleSuperadmin, model.RoleAdmin, model.StatusEnable, "{}"))
		require.Equal(mt, 403, request(model.RoleSuperadmin, model.RoleSuperadmin, model.StatusDisable, "{}"))
		require.Equal(mt, 403, request(model.RoleAdmin, model.RoleAdmin, model.StatusEnable, "{}"))
		for _, body := range []string{"", "null", `{"extra":1}`, "{} {}", strings.Repeat(" ", 32<<10) + "{}"} {
			require.Equal(mt, 400, request(model.RoleSuperadmin, model.RoleSuperadmin, model.StatusEnable, body))
		}
	})
}

func TestMCPAdminConfigValidation(t *testing.T) {
	enabled, revision := false, int64(0)
	admin := &model.User{Id: primitive.NewObjectID(), Role: model.RoleAdmin}
	owner := &model.User{Id: primitive.NewObjectID(), Role: model.RoleSuperadmin}
	require.False(t, configView(model.MCPConfig{}, admin).CanConfigure)
	require.True(t, configView(model.MCPConfig{}, owner).CanConfigure)
	for _, tc := range []struct {
		user *model.User
		in   configChange
		code int
	}{
		{admin, configChange{Enabled: &enabled, AllowedTools: []string{}, Revision: &revision}, 403},
		{owner, configChange{AllowedTools: []string{}, Revision: &revision}, 400},
		{owner, configChange{Enabled: &enabled, Revision: &revision}, 400},
		{owner, configChange{Enabled: &enabled, AllowedTools: []string{}}, 400},
		{owner, configChange{Enabled: &enabled, AllowedTools: []string{"*"}, Revision: &revision}, 400},
	} {
		out, err := saveMCPConfig(t.Context(), &svc.ServiceContext{}, tc.user, tc.in)
		require.NoError(t, err)
		require.EqualValues(t, tc.code, out.Code)
		require.Nil(t, out.Config)
	}
}

func TestMCPAdminAuditFilter(t *testing.T) {
	user := &model.User{Id: primitive.NewObjectID(), Role: model.RoleAdmin}
	page := mcpPage{Page: 1, Size: 100}
	token := primitive.NewObjectID().Hex()
	q := auditQuery{mcpPage: page, Token: token, Action: "list_tasks", Outcome: "denied", Start: 5, End: 8}
	want := bson.M{"actor_id": user.Id.Hex(), "token_id": token, "action": "list_tasks", "outcome": "denied",
		"at": bson.M{"$gte": int64(5), "$lte": int64(8)}}
	f, ok := q.filter(user)
	require.True(t, ok)
	require.Equal(t, want, f)
	user.Role = model.RoleSuperadmin
	delete(want, "actor_id")
	f, ok = q.filter(user)
	require.True(t, ok)
	require.Equal(t, want, f)
	for _, invalid := range []auditQuery{
		{}, {mcpPage: mcpPage{Page: 100001, Size: 1}}, {mcpPage: mcpPage{Page: 1, Size: 101}},
		{mcpPage: page, Start: -1}, {mcpPage: page, End: -1}, {mcpPage: page, Start: 4, End: 3},
		{mcpPage: page, Token: primitive.NilObjectID.Hex()}, {mcpPage: page, Token: "ABCDEF0123456789ABCDEF01"},
		{mcpPage: page, Token: "*"}, {mcpPage: page, Action: "bad"}, {mcpPage: page, Outcome: "ok"},
	} {
		f, ok := invalid.filter(user)
		require.False(t, ok)
		require.Nil(t, f)
	}
	for _, keyword := range []string{"x\x00y", strings.Repeat("x", 257)} {
		out, err := listMCPScopes(t.Context(), nil, user, scopeQuery{mcpPage: page, Keyword: keyword})
		require.NoError(t, err)
		require.EqualValues(t, 400, out.Code)
	}
}
