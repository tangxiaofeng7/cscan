package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/logic"
	"cscan/internal/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestMCPAdminReadOnlyFormsMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	for _, name := range []string{model.RoleAdmin, "delegated"} {
		require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{
			Name: name, IsSuperadmin: true, MenuPaths: []string{"/settings-mcp"},
		}))
	}
	admin, session := a.account(t, "reviewer", model.RoleAdmin)
	root, owner := a.account(t, "approver", model.RoleSuperadmin)
	_, delegated := a.account(t, "delegate", "delegated")
	_, member := a.account(t, "member", model.RoleUser)
	for _, actor := range []*model.User{root, admin} {
		_, err := a.s.MongoDB.Collection(model.UserCollection).UpdateByID(ctx, actor.Id, bson.M{"$set": bson.M{
			"email": "private-mail@example.invalid", "phone": "private-phone", "avatar": "private-avatar",
		}})
		require.NoError(t, err)
		model.RecordMCPAudit(ctx, a.s.MongoDB, model.MCPAudit{Action: "config", ActorId: actor.Id.Hex(), Outcome: "denied"})
	}
	for _, path := range []string{"config/get", "config/save", "services", "service/change", "clients",
		"client/create", "client/scope", "client/status", "scope/list", "audit/list"} {
		for _, denied := range []string{member, delegated} {
			a.check(t, denied, http.MethodPost, "/api/v1/mcp/"+path, struct{}{}, 403, 403, nil)
		}
	}

	page := bson.M{"page": 1, "pageSize": 10}
	// The fixture has three organizations but no credentials. Directory entries
	// must never appear as grants, even for the superadministrator.
	for _, viewer := range []string{session, owner} {
		for _, path := range []string{"mcp/scope/list", "mcp/clients", "mcp/services"} {
			var rows map[string]any
			a.post(t, viewer, path, page, 0, &rows)
			require.EqualValues(t, 0, rows["total"], path)
			require.Equal(t, []any{}, rows["list"], path)
		}
	}
	a.post(t, session, "mcp/scope/list", bson.M{"page": 1, "pageSize": 101}, 400, nil)
	a.post(t, session, "mcp/audit/list", bson.M{"page": 1, "pageSize": 10, "start": 5, "end": 4}, 400, nil)
	a.check(t, session, http.MethodPost, "/api/v1/mcp/audit/list",
		bson.M{"page": 1, "pageSize": 10, "actorId": root.Id.Hex()}, 400, 400, nil)
	a.check(t, session, http.MethodPost, "/api/v1/mcp/scope/list?keyword=One", page, 403, 403, nil)
	audit := func(token string, total int) map[string]string {
		t.Helper()
		var raw json.RawMessage
		a.post(t, token, "mcp/audit/list", page, 0, &raw)
		require.False(t, jsonContainsMCPProfileData(raw), "audit response contains private account data")
		var rows mcpRows[auditRow]
		require.NoError(t, json.Unmarshal(raw, &rows))
		require.EqualValues(t, total, rows.Total)
		require.Len(t, rows.List, total)
		names := map[string]string{}
		for _, entry := range rows.List {
			require.Equal(t, "denied", entry.Outcome)
			names[entry.ActorId] = entry.Actor
		}
		return names
	}
	require.Equal(t, map[string]string{admin.Id.Hex(): admin.Username}, audit(session, 1))
	require.Equal(t, map[string]string{admin.Id.Hex(): admin.Username, root.Id.Hex(): root.Username}, audit(owner, 2))
	for name, expected := range map[string]int64{
		"mcp_audit": 2, "mcp_config": 0, "user_tokens": 0, model.MCPServices: 0, "organization": 3,
	} {
		count, err := a.s.MongoDB.Collection(name).CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.Equal(t, expected, count, name)
	}
}

func jsonContainsMCPProfileData(raw json.RawMessage) bool {
	return bytes.Contains(raw, []byte("private-")) || bytes.Contains(raw, []byte(`"password"`)) ||
		bytes.Contains(raw, []byte(`"token_hash"`))
}

func TestMCPAdminConfigApprovalMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	role := &model.Role{Id: primitive.NewObjectID(), Name: model.RoleAdmin, MenuPaths: []string{"/settings-mcp"}}
	require.NoError(t, a.s.RoleModel.Insert(ctx, role))
	_, admin := a.account(t, "reviewer", model.RoleAdmin)
	root, owner := a.account(t, "approver", model.RoleSuperadmin)
	change := bson.M{"enabled": false, "allowedTools": []string{}, "revision": 0}
	a.post(t, admin, "mcp/config/save", change, 403, nil)
	a.post(t, owner, "mcp/config/save", bson.M{"enabled": false, "allowedTools": []string{}}, 400, nil)
	var saved configResponse
	a.post(t, owner, "mcp/config/save", change, 0, &saved)
	require.True(t, saved.CanConfigure)
	require.NotNil(t, saved.Config)
	require.False(t, saved.Config.Enabled)
	require.EqualValues(t, 1, saved.Config.Revision)
	require.Equal(t, root.Id.Hex(), saved.Config.UpdatedBy)
	require.Equal(t, []string{}, saved.Config.AllowedTools)
	require.Equal(t, []string{}, saved.GrantableTools)
	a.post(t, owner, "mcp/config/save", change, 409, nil)
	var view configResponse
	a.post(t, admin, "mcp/config/get", struct{}{}, 0, &view)
	require.False(t, view.CanConfigure)
	require.Equal(t, saved.Config, view.Config)
	require.Equal(t, []string{}, view.GrantableTools)
	require.NoError(t, a.s.RoleModel.Update(ctx, role, bson.M{"menu_paths": []string{}}))
	a.check(t, admin, http.MethodPost, "/api/v1/mcp/config/get", struct{}{}, 403, 403, nil)
	a.check(t, admin, http.MethodPost, "/api/v1/mcp/scope/list", bson.M{"page": 1, "pageSize": 10}, 403, 403, nil)
	cfg, err := model.LoadMCPConfig(ctx, a.s.MongoDB)
	require.NoError(t, err)
	require.Equal(t, *saved.Config, cfg)
	n, err := a.s.MongoDB.Collection("mcp_audit").CountDocuments(ctx, bson.M{"action": "config", "outcome": "success"})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
}

func TestAdminNestedForm(t *testing.T) {
	read := func(body string) (logic.MCPServiceChange, bool) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		r.ContentLength = -1
		var input logic.MCPServiceChange
		ok := readAdminForm(httptest.NewRecorder(), r, &input)
		return input, ok
	}
	const valid = `{"revision":9007199254740993,"draft":{"name":"Local","orgIds":[]}}`
	exact := valid + strings.Repeat(" ", (32<<10)-len(valid))
	parsed, ok := read(exact)
	require.True(t, ok)
	require.Equal(t, new(int64(9007199254740993)), parsed.Revision)
	require.NotNil(t, parsed.Draft)
	require.Equal(t, []string{}, parsed.Draft.OrgIDs)
	for _, invalid := range []string{
		exact + " ", valid + " {}", `{"draft":{"name":"one","Name":"two"}}`,
		`{"draft":{"orgIds":[],"org\u0049ds":[]}}`, `{"draft":{"unknown":true}}`,
		`{"draft":{"orgIds":[null]}}`, `{"draft":{"AllowedTools":[null]}}`,
		`{"revision":9223372036854775808}`,
	} {
		_, ok := read(invalid)
		require.False(t, ok)
	}
}

func TestMCPAdminAmbiguousConfigMongo(t *testing.T) {
	// Keep duplicate keys on the wire. Each final value by itself would be
	// accepted and disable the default configuration in this disposable DB.
	for _, tc := range []struct{ name, body string }{
		{"enabled", `{"enabled":true,"enabled":false,"allowedTools":[],"revision":0}`},
		{"enabled_case", `{"enabled":true,"Enabled":false,"allowedTools":[],"revision":0}`},
		{"revision", `{"enabled":false,"allowedTools":[],"revision":9,"revision":0}`},
		{"revision_case", `{"enabled":false,"allowedTools":[],"revision":9,"REVISION":0}`},
		{"tools", `{"enabled":false,"allowedTools":null,"allowedTools":[],"revision":0}`},
		{"tools_case", `{"enabled":false,"allowedTools":null,"AllowedTools":[],"revision":0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newManagementAPI(t)
			_, owner := a.account(t, "approver", model.RoleSuperadmin)
			ctx := t.Context()
			before, err := model.LoadMCPConfig(ctx, a.s.MongoDB)
			require.NoError(t, err)
			// Also verify storage if the transport assertion fails.
			defer func() {
				after, err := model.LoadMCPConfig(ctx, a.s.MongoDB)
				require.NoError(t, err)
				assert.Equal(t, before.Enabled, after.Enabled)
				assert.Equal(t, before.Revision, after.Revision)
				assert.Equal(t, before.AllowedTools, after.AllowedTools)
				n, err := a.s.MongoDB.Collection("mcp_audit").CountDocuments(ctx, bson.M{"action": "config", "outcome": "success"})
				require.NoError(t, err)
				assert.Zero(t, n)
			}()
			a.check(t, owner, http.MethodPost, "/api/v1/mcp/config/save", json.RawMessage(tc.body), 400, 400, nil)
		})
	}
}
