package handler

import (
	"net/http"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestAccountAdminLifecycleMongo(t *testing.T) {
	a := newManagementAPI(t)
	manager, admin := a.account(t, "manager", model.RoleSuperadmin)
	_, member := a.account(t, "member", model.RoleUser)
	a.post(t, admin, "user/delete", types.UserDeleteReq{Id: manager.Id.Hex()}, 400, nil)

	for _, decision := range []string{model.StatusEnable, model.StatusDisable} {
		t.Run("pending to "+decision, func(t *testing.T) {
			name := "applicant-" + decision
			read := func() []types.UserInfo {
				t.Helper()
				var result types.UserListResp
				a.post(t, admin, "user/list", types.UserListReq{Search: name, Page: 1, PageSize: 10}, 0, &result)
				require.Len(t, result.List, result.Total)
				return result.List
			}
			create := types.UserCreateReq{
				Username: " " + name + " ", Status: "pending", Password: primitive.NewObjectID().Hex() + "Aa1",
			}
			a.check(t, member, http.MethodPost, "/api/v1/user/create", create, 403, 403, nil)
			require.Empty(t, read())
			a.post(t, admin, "user/create", create, 0, nil)
			create.Username = name
			a.post(t, admin, "user/create", create, 400, nil)
			rows := read()
			require.Len(t, rows, 1)
			id := rows[0].Id
			require.NotEmpty(t, id)
			require.Regexp(t, "^[0-9a-f]{64}$", rows[0].Revision)
			expected := types.UserInfo{Id: id, Username: name, Role: model.RoleUser, Status: "pending", Revision: rows[0].Revision}
			require.Equal(t, expected, rows[0])

			approve := types.UserApproveReq{Id: id, Status: decision}
			a.check(t, member, http.MethodPost, "/api/v1/user/approve", approve, 403, 403, nil)
			a.post(t, admin, "user/approve", types.UserApproveReq{Id: id, Status: "pending"}, 400, nil)
			a.post(t, admin, "user/approve", types.UserApproveReq{Id: "invalid", Status: decision}, 400, nil)
			require.Equal(t, rows, read())
			a.post(t, admin, "user/approve", approve, 0, nil)
			expected.Status = decision
			updated := read()
			require.Len(t, updated, 1)
			require.Regexp(t, "^[0-9a-f]{64}$", updated[0].Revision)
			require.NotEqual(t, expected.Revision, updated[0].Revision)
			expected.Revision = updated[0].Revision
			require.Equal(t, []types.UserInfo{expected}, updated)
			a.post(t, admin, "user/approve", approve, 400, nil)
			change := types.UserUpdateReq{Id: id, Username: " member ", Status: decision}
			a.post(t, admin, "user/update", change, 400, nil)
			remove := types.UserDeleteReq{Id: id}
			a.check(t, member, http.MethodPost, "/api/v1/user/delete", remove, 403, 403, nil)
			require.Equal(t, []types.UserInfo{expected}, read())
			a.post(t, admin, "user/delete", remove, 0, nil)
			require.Empty(t, read())
			a.post(t, admin, "user/approve", approve, 404, nil)
			a.post(t, admin, "user/update", change, 404, nil)
			a.post(t, admin, "user/delete", remove, 404, nil)
		})
	}
}

func TestAccountAdminDirectoryMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "manager", model.RoleSuperadmin)
	_, member := a.account(t, "member", model.RoleUser)
	// Legacy records can lack an explicit role. Equal creation dates also
	// exercise stable ordering when moving between pages.
	first, second := primitive.ObjectID{11: 1}, primitive.ObjectID{11: 2}
	_, err := a.s.MongoDB.Collection(model.UserCollection).InsertMany(t.Context(), []any{
		bson.M{"_id": first, "username": "Clerk.[1]", "status": model.StatusEnable,
			"email": "private@example.invalid", "phone": "private", "scan_config": "private", "session_version": 7},
		bson.M{"_id": second, "username": "clerk.[2]", "status": model.StatusDisable, "role": ""},
		bson.M{"username": "clerk.[3]", "role": "reviewer", "status": model.StatusEnable},
		bson.M{"username": "clerkA1", "role": model.RoleUser, "status": model.StatusEnable},
	})
	require.NoError(t, err)
	query := types.UserListReq{Page: 1, PageSize: 1, Search: "clerk.[", Role: model.RoleUser}
	a.check(t, member, http.MethodPost, "/api/v1/user/list", query, 403, 403, nil)
	a.post(t, admin, "user/list", bson.M{"search": []string{"invalid"}}, 400, nil)
	// Decode the wire fields, since UserInfo alone would hide extra private data.
	for i, want := range []map[string]any{
		{"id": second.Hex(), "username": "clerk.[2]", "role": model.RoleUser, "status": model.StatusDisable, "avatar": ""},
		{"id": first.Hex(), "username": "Clerk.[1]", "role": model.RoleUser, "status": model.StatusEnable, "avatar": ""},
	} {
		query.Page = i + 1
		var reply struct {
			Total int
			List  []map[string]any
		}
		a.post(t, admin, "user/list", query, 0, &reply)
		require.Equal(t, 2, reply.Total)
		require.Len(t, reply.List, 1)
		require.IsType(t, "", reply.List[0]["revision"])
		require.Regexp(t, "^[0-9a-f]{64}$", reply.List[0]["revision"])
		want["revision"] = reply.List[0]["revision"]
		require.Equal(t, []map[string]any{want}, reply.List)
	}
	query.Page = 3
	var last types.UserListResp
	a.post(t, admin, "user/list", query, 0, &last)
	require.Equal(t, 2, last.Total)
	require.Equal(t, []types.UserInfo{}, last.List)
}

func TestAccountAdminMenusMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "manager", model.RoleSuperadmin)
	var options types.RoleMenusResp
	a.post(t, admin, "role/menus/options", struct{}{}, 0, &options)
	require.Contains(t, options.MenuPaths, "/user")
	require.Contains(t, options.MenuPaths, "/settings-role")
	require.ElementsMatch(t, model.MenuPathList(), options.MenuPaths)

	for _, role := range []model.Role{
		{Name: "directory-admin", IsSuperadmin: true, MenuPaths: []string{"/user"}},
		{Name: "roles-admin", IsSuperadmin: true, MenuPaths: []string{"/settings-role"}},
		{Name: model.RoleUser, IsSuperadmin: true, MenuPaths: []string{"/user", "/settings-role"}},
	} {
		t.Run(role.Name, func(t *testing.T) {
			require.NoError(t, a.s.RoleModel.Insert(t.Context(), &role))
			_, key := a.account(t, role.Name+"-account", role.Name)
			if role.Name == "directory-admin" {
				a.post(t, key, "user/list", struct{}{}, 0, nil)
			} else {
				a.check(t, key, http.MethodPost, "/api/v1/user/list", struct{}{}, 403, 403, nil)
			}
			if role.Name == "roles-admin" {
				var menus types.RoleMenusResp
				a.post(t, key, "role/menus/options", struct{}{}, 0, &menus)
				require.ElementsMatch(t, options.MenuPaths, menus.MenuPaths)
			} else {
				a.check(t, key, http.MethodPost, "/api/v1/role/menus/options", struct{}{}, 403, 403, nil)
			}
		})
	}
}

func TestAccountAdminSessionRevocationMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "manager", model.RoleSuperadmin)
	_, member := a.account(t, "member", model.RoleUser)
	for _, action := range []string{"disable and re-enable", "admin reset", "delete"} {
		t.Run(action, func(t *testing.T) {
			u, session := a.account(t, "temporary-"+action, model.RoleUser)
			rename := types.UserUpdateReq{Id: u.Id.Hex(), Username: u.Username + "-edited", Status: model.StatusEnable}
			a.check(t, member, http.MethodPost, "/api/v1/user/update", rename, 403, 403, nil)
			var profile types.UserProfileGetResp
			a.post(t, session, "user/profile/get", struct{}{}, 0, &profile)
			require.Equal(t, u.Username, profile.Username)
			a.post(t, admin, "user/update", rename, 0, nil)
			a.post(t, session, "user/profile/get", struct{}{}, 0, &profile)
			require.Equal(t, rename.Username, profile.Username)

			revoked := func() {
				t.Helper()
				a.check(t, session, http.MethodPost, "/api/v1/user/profile/get", struct{}{}, 401, 401, nil)
			}
			switch action {
			case "disable and re-enable":
				for _, status := range []string{model.StatusDisable, model.StatusEnable} {
					rename.Status = status
					a.post(t, admin, "user/update", rename, 0, nil)
					revoked()
				}
			case "admin reset":
				reset := types.UserResetPasswordReq{Id: u.Id.Hex(), NewPassword: primitive.NewObjectID().Hex() + "Aa1"}
				a.check(t, member, http.MethodPost, "/api/v1/user/resetPassword", reset, 403, 403, nil)
				a.post(t, session, "user/profile/get", struct{}{}, 0, nil)
				a.post(t, admin, "user/resetPassword", reset, 0, nil)
				revoked()
				current, err := a.s.UserModel.FindSessionByID(t.Context(), u.Id)
				require.NoError(t, err)
				require.NotNil(t, current)
				require.Equal(t, u.SessionVersion+1, current.SessionVersion)
			case "delete":
				a.post(t, admin, "user/delete", types.UserDeleteReq{Id: u.Id.Hex()}, 0, nil)
				revoked()
			}
		})
	}
}
