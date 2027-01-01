package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestAdminRequestBoundaryMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "manager", model.RoleSuperadmin)
	for i, kind := range []string{"duplicate field", "trailing value"} {
		suffix := strconv.Itoa(i)
		check := func(t *testing.T, path, collection string, filter bson.M, valid any, extra string) {
			t.Helper()
			records := a.s.MongoDB.Collection(collection)
			before, err := records.FindOne(t.Context(), filter).Raw()
			require.NoError(t, err)
			body, err := json.Marshal(valid)
			require.NoError(t, err)
			// Send the bytes unchanged. Marshaling again would reject a second
			// JSON value before the registered handler ever saw the request.
			if kind == "duplicate field" {
				body = append([]byte("{"+extra+","), body[1:]...)
			} else {
				body = append(body, []byte(" {}")...)
			}
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/"+path, bytes.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer "+admin)
			w := httptest.NewRecorder()
			a.app.Serve(w, r)
			assert.Equal(t, http.StatusOK, w.Code)
			assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
			var reply types.BaseResp
			assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
			assert.Equal(t, 400, reply.Code)
			after, err := records.FindOne(t.Context(), filter).Raw()
			require.NoError(t, err, "request removed a record")
			require.True(t, bytes.Equal(before, after), "request changed a record")
			// A well-formed request with those same field values must still work.
			a.post(t, admin, path, valid, 0, nil)
		}

		t.Run("user/approve/"+kind, func(t *testing.T) {
			name := "applicant" + suffix
			a.post(t, admin, "user/create", types.UserCreateReq{
				Username: name, Status: "pending", Password: primitive.NewObjectID().Hex() + "Aa1",
			}, 0, nil)
			user, err := a.s.UserModel.FindByUsername(t.Context(), name)
			require.NoError(t, err)
			require.NotNil(t, user)
			check(t, "user/approve", model.UserCollection, bson.M{"_id": user.Id},
				types.UserApproveReq{Id: user.Id.Hex(), Status: model.StatusEnable}, `"status":"disable"`)
		})

		t.Run("role/delete/"+kind, func(t *testing.T) {
			name := "reviewer" + suffix
			a.post(t, admin, "role/create", types.RoleCreateReq{
				Name: name, DisplayName: name, MenuPaths: []string{"/dashboard"},
			}, 0, nil)
			var role types.RoleInfo
			a.post(t, admin, "role/detail", types.RoleReq{Name: name}, 0, &role)
			require.NotEmpty(t, role.Revision)
			check(t, "role/delete", model.RoleCollection, bson.M{"name": name},
				types.RoleReq{Name: name, Revision: role.Revision}, `"revision":"outdated"`)
		})

		t.Run("organization/delete/"+kind, func(t *testing.T) {
			name := "Department" + suffix
			a.post(t, admin, "organization/create", types.OrganizationSaveReq{Name: name, Status: model.StatusEnable}, 0, nil)
			var directory types.OrganizationListResp
			a.post(t, admin, "organization/list", types.PageReq{Keyword: name}, 0, &directory)
			require.Len(t, directory.List, 1)
			org := directory.List[0]
			require.NotEmpty(t, org.Revision)
			check(t, "organization/delete", "organization", bson.M{"name": name},
				types.OrganizationDeleteReq{Id: org.Id, Revision: org.Revision, ConfirmName: name}, `"confirmName":"Other"`)
		})
	}
}

func TestAdminListWritesMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "manager", model.RoleSuperadmin)
	t.Run("role", func(t *testing.T) {
		role := types.RoleCreateReq{Name: "reader", DisplayName: "Reader", MenuPaths: []string{"/dashboard"}}
		a.post(t, admin, "role/create", role, 0, nil)
		read := func() types.RoleInfo {
			t.Helper()
			var info types.RoleInfo
			a.post(t, admin, "role/detail", types.RoleReq{Name: role.Name}, 0, &info)
			return info
		}
		before := read()
		require.Equal(t, role.MenuPaths, before.MenuPaths)
		edit := map[string]any{"name": role.Name, "revision": before.Revision, "menuPaths": "null"}
		t.Run("reject string", func(t *testing.T) { a.post(t, admin, "role/update", edit, 400, nil) })
		require.Equal(t, before, read())
		edit["menuPaths"] = []string{}
		a.post(t, admin, "role/update", edit, 0, nil)
		require.Empty(t, read().MenuPaths)
	})
	t.Run("organization", func(t *testing.T) {
		org := types.OrganizationSaveReq{Name: "Registry", BusinessApps: []string{"Directory"}, Status: model.StatusEnable}
		a.post(t, admin, "organization/create", org, 0, nil)
		read := func() types.Organization {
			t.Helper()
			var list types.OrganizationListResp
			a.post(t, admin, "organization/list", types.PageReq{Keyword: org.Name}, 0, &list)
			require.Len(t, list.List, 1)
			return list.List[0]
		}
		before := read()
		require.Equal(t, &org.BusinessApps, before.BusinessApps)
		edit := map[string]any{"name": org.Name, "id": before.Id, "revision": before.Revision, "businessApps": "null"}
		t.Run("reject string", func(t *testing.T) { a.post(t, admin, "organization/save", edit, 400, nil) })
		require.Equal(t, before, read())
		edit["businessApps"] = []string{}
		a.post(t, admin, "organization/save", edit, 0, nil)
		require.Equal(t, &[]string{}, read().BusinessApps)
	})
}

func TestAdminOptionalFieldsMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "manager", model.RoleSuperadmin)
	for _, kind := range []string{"omitted", "null", "empty"} {
		// Use maps so omission, JSON null and an explicit empty string reach
		// the handler as distinct requests, independent of Go struct tags.
		optional := func(body map[string]any, key, initial string) string {
			switch kind {
			case "null":
				body[key] = nil
			case "empty":
				body[key] = ""
				return ""
			}
			return initial
		}

		t.Run("user/update/avatar/"+kind, func(t *testing.T) {
			const avatar = "/static/avatars/original.png"
			name := "member-" + kind
			a.post(t, admin, "user/create", map[string]any{
				"username": name, "password": primitive.NewObjectID().Hex() + "Aa1",
				"status": model.StatusEnable, "avatar": avatar,
			}, 0, nil)
			before, err := a.s.UserModel.FindByUsername(t.Context(), name)
			require.NoError(t, err)
			require.NotNil(t, before)
			require.Equal(t, avatar, before.Avatar)
			change := map[string]any{"id": before.Id.Hex(), "username": name + "-edited", "status": model.StatusEnable}
			want := optional(change, "avatar", avatar)
			a.post(t, admin, "user/update", change, 0, nil)
			after, err := a.s.UserModel.FindByObjectId(t.Context(), before.Id)
			require.NoError(t, err)
			require.NotNil(t, after)
			require.Equal(t, name+"-edited", after.Username)
			require.Equal(t, want, after.Avatar)
		})

		t.Run("organization/save/description/"+kind, func(t *testing.T) {
			const description = "Existing description"
			name := "Department-" + kind
			a.post(t, admin, "organization/create", map[string]any{
				"name": name, "description": description, "status": model.StatusEnable,
			}, 0, nil)
			var directory types.OrganizationListResp
			a.post(t, admin, "organization/list", map[string]any{"keyword": name}, 0, &directory)
			require.Len(t, directory.List, 1)
			before := directory.List[0]
			require.Equal(t, description, before.Description)
			require.NotEmpty(t, before.Revision)
			change := map[string]any{"id": before.Id, "revision": before.Revision, "name": name + "-edited"}
			want := optional(change, "description", description)
			a.post(t, admin, "organization/save", change, 0, nil)
			after, err := a.s.OrganizationModel.FindById(t.Context(), before.Id)
			require.NoError(t, err)
			require.NotNil(t, after)
			require.Equal(t, name+"-edited", after.Name)
			require.NotEqual(t, before.Revision, after.EditRevision())
			require.Equal(t, want, after.Description)
		})
	}
}
