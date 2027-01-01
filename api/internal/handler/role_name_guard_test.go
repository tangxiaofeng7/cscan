package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRoleRequestSelectionMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "role-manager", model.RoleSuperadmin)
	role := types.RoleCreateReq{
		Name: "reviewer", DisplayName: "Reviewer", Description: "private-label", MenuPaths: []string{"/dashboard"},
	}
	a.post(t, admin, "role/create", role, 0, nil)
	var before types.RoleInfo
	a.post(t, admin, "role/detail", bson.M{"name": role.Name}, 0, &before)
	require.Equal(t, role.Name, before.Name)
	require.Equal(t, role.Description, before.Description)
	require.Equal(t, role.MenuPaths, before.MenuPaths)
	require.NotEmpty(t, before.Revision)

	const detail = `{"name":"reviewer"}`
	const create = `{"name":"other","displayName":"Other","menuPaths":[]}`
	for _, tc := range []struct{ action, name, query, body string }{
		{"detail", "query", "?name=other", detail},
		{"detail", "empty query", "?", detail},
		{"detail", "foreign selector", "", `{"name":"reviewer","id":"other"}`},
		{"detail", "duplicate", "", `{"name":"other","name":"reviewer"}`},
		{"detail", "case alias", "", `{"Name":"other","name":"reviewer"}`},
		{"detail", "escaped duplicate", "", `{"n\u0061me":"other","name":"reviewer"}`},
		{"detail", "two revisions", "", `{"name":"reviewer","revision":"x","revision":"y"}`},
		{"detail", "trailing value", "", detail + " {}"},
		{"create", "query", "?name=reviewer", create},
		{"create", "empty query", "?", create},
		{"create", "edit selector", "", `{"revision":"initial",` + create[1:]},
		{"create", "foreign selector", "", `{"id":"reviewer",` + create[1:]},
	} {
		t.Run(tc.action+"/"+tc.name, func(t *testing.T) {
			body := tc.body
			if tc.action == "create" {
				body = strings.Replace(body, "other", strings.ReplaceAll(tc.name, " ", "_"), 1)
			}
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/role/"+tc.action+tc.query, strings.NewReader(body))
			r.ContentLength = -1
			r.Header.Set("Content-Type", "application/json; charset=utf-8")
			r.Header.Set("Authorization", "Bearer "+admin)
			w := httptest.NewRecorder()
			a.app.Serve(w, r)
			require.Equal(t, http.StatusOK, w.Code)
			require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
			var reply types.BaseResp
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
			require.Equal(t, 400, reply.Code)
			require.Equal(t, "角色参数格式错误", reply.Msg)
			require.False(t, bytes.Contains(w.Body.Bytes(), []byte(role.Description)))
			count, err := a.s.MongoDB.Collection(model.RoleCollection).CountDocuments(t.Context(), bson.M{})
			require.NoError(t, err)
			require.EqualValues(t, 1, count)
		})
	}

	// Existing clients may also send the revision alongside the name.
	var after types.RoleInfo
	a.post(t, admin, "role/detail", types.RoleReq{Name: role.Name, Revision: before.Revision}, 0, &after)
	require.Equal(t, before, after)
	a.post(t, admin, "role/detail", types.RoleReq{Name: "missing"}, 404, nil)
	t.Run("chunked detail", func(t *testing.T) {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/role/detail", strings.NewReader(detail))
		r.ContentLength = -1
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+admin)
		w := httptest.NewRecorder()
		a.app.Serve(w, r)
		require.Equal(t, http.StatusOK, w.Code)
		var info types.RoleInfo
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &info))
		require.Equal(t, before, info)
	})
}

func TestRoleNameConflictMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "role-manager", model.RoleSuperadmin)
	roles := a.s.MongoDB.Collection(model.RoleCollection)
	// Subtest contexts are canceled before their cleanup checks.
	ctx := t.Context()
	snapshot := func(t *testing.T, name string) []bson.Raw {
		t.Helper()
		cursor, err := roles.Find(ctx, bson.M{"name": name}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var rows []bson.Raw
		require.NoError(t, cursor.All(ctx, &rows))
		return rows
	}
	conflict := func(t *testing.T, name string) {
		t.Helper()
		// Pre-index roles have neither a unique name nor an edit revision.
		_, err := roles.InsertMany(t.Context(), []any{
			bson.M{"name": name, "display_name": "private-manager", "is_superadmin": true, "menu_paths": bson.A{"/settings-role"}},
			bson.M{"name": name, "display_name": "private-reader", "is_superadmin": false, "menu_paths": bson.A{"/dashboard"}},
		})
		require.NoError(t, err)
		before := snapshot(t, name)
		require.Len(t, before, 2)
		t.Cleanup(func() {
			after := snapshot(t, name)
			require.Len(t, after, len(before))
			for i := range before {
				require.True(t, bytes.Equal(before[i], after[i]), "changed a conflicting role")
			}
		})
	}

	t.Run("lookup", func(t *testing.T) {
		conflict(t, "legacy")
		found, err := a.s.RoleModel.FindByName(t.Context(), "legacy")
		require.Error(t, err)
		require.Nil(t, found)
	})
	for _, action := range []string{"detail", "update", "delete"} {
		t.Run(action, func(t *testing.T) {
			name := "legacy_" + action
			conflict(t, name)
			req := bson.M{"name": name, "revision": "initial"}
			if action == "update" {
				req["displayName"] = "Changed"
			}
			var raw json.RawMessage
			a.post(t, admin, "role/"+action, req, 500, &raw)
			require.False(t, bytes.Contains(raw, []byte("private-")))
		})
	}

	t.Run("authorization", func(t *testing.T) {
		const name = "legacy_grants"
		_, session := a.account(t, "legacy-member", name)
		conflict(t, name)
		a.check(t, session, http.MethodPost, "/api/v1/role/list", struct{}{}, 503, 503, nil)
		var menus types.RoleMenusResp
		a.post(t, session, "role/menus/sync", struct{}{}, 0, &menus)
		require.False(t, menus.IsAdmin)
		require.Empty(t, menus.MenuPaths)
	})
	t.Run("assignment", func(t *testing.T) {
		const name = "legacy_target"
		conflict(t, name)
		req := types.UserCreateReq{
			Username: "new-member", Status: model.StatusEnable, Role: name, Password: primitive.NewObjectID().Hex() + "Aa1",
		}
		a.post(t, admin, "user/create", req, 503, nil)
		count, err := a.s.RoleModel.CountUsersByRole(t.Context(), name)
		require.NoError(t, err)
		require.Zero(t, count)
	})
	t.Run("built-in initialization", func(t *testing.T) {
		conflict(t, model.RoleAdmin)
		require.Error(t, a.s.RoleModel.EnsureBuiltInRoles(t.Context()))
	})
}
