package handler

import (
	"net/http"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

func TestRoleAssignmentIntegrityMongo(t *testing.T) {
	role := types.RoleCreateReq{Name: "reviewer", DisplayName: "Reviewer", MenuPaths: []string{"/dashboard"}}
	for _, status := range []string{model.StatusEnable, model.StatusDisable} {
		t.Run("orphaned account blocks reuse/"+status, func(t *testing.T) {
			a := newManagementAPI(t)
			_, admin := a.account(t, "manager", model.RoleSuperadmin)
			legacy, session := a.account(t, "legacy", role.Name)
			if status == model.StatusDisable {
				require.NoError(t, a.s.UserModel.UpdateAccount(t.Context(), legacy, bson.M{"status": status}))
			}
			a.post(t, admin, "role/create", role, 409, nil)
			a.post(t, admin, "role/detail", types.RoleReq{Name: role.Name}, 404, nil)
			if status == model.StatusDisable {
				a.check(t, session, http.MethodPost, "/api/v1/role/menus/sync", struct{}{}, 401, 401, nil)
				return
			}
			var menus types.RoleMenusResp
			a.post(t, session, "role/menus/sync", struct{}{}, 0, &menus)
			require.Empty(t, menus.MenuPaths)
			require.False(t, menus.IsAdmin)
			a.check(t, session, http.MethodPost, "/api/v1/dashboard/summary", struct{}{}, 403, 403, nil)
		})
	}

	t.Run("creation and reassignment advance the assignment revision", func(t *testing.T) {
		a := newManagementAPI(t)
		ctx := t.Context()
		_, admin := a.account(t, "manager", model.RoleSuperadmin)
		a.post(t, admin, "role/create", role, 0, nil)
		var original types.RoleInfo
		a.post(t, admin, "role/detail", types.RoleReq{Name: role.Name}, 0, &original)
		remove := types.RoleReq{Name: role.Name, Revision: original.Revision}
		readAssignment := func() model.Role {
			t.Helper()
			var doc struct {
				model.Role `bson:",inline"`
				Pending    []bson.M `bson:"pending_assignments"`
			}
			require.NoError(t, a.s.MongoDB.Collection(model.RoleCollection).FindOne(ctx, bson.M{"name": role.Name}).Decode(&doc))
			// Membership changes must not invalidate the role editor's revision.
			require.Equal(t, original.Revision, doc.Revision)
			require.Empty(t, doc.Pending)
			return doc.Role
		}
		// Model a deletion paused after the zero-user count. The HTTP write
		// below completes and releases its reservation before deletion resumes.
		initial := readAssignment()
		users, err := a.s.RoleModel.CountUsersByRole(ctx, role.Name)
		require.NoError(t, err)
		require.Zero(t, users)
		create := types.UserCreateReq{
			Username: "first", Password: primitive.NewObjectID().Hex() + "Aa1",
			Status: model.StatusEnable, Role: role.Name,
		}
		a.post(t, admin, "user/create", create, 0, nil)
		first, err := a.s.UserModel.FindByUsername(ctx, create.Username)
		require.NoError(t, err)
		require.NotNil(t, first)
		require.Equal(t, role.Name, first.Role)
		afterCreate := readAssignment()
		require.NotEmpty(t, afterCreate.AssignmentRevision)
		require.NotEqual(t, initial.AssignmentRevision, afterCreate.AssignmentRevision)
		require.ErrorIs(t, a.s.RoleModel.Delete(ctx, &initial), mongo.ErrNoDocuments)
		a.post(t, admin, "role/delete", remove, 400, nil)

		assign := func(account *model.User, name string) {
			t.Helper()
			req := types.UserUpdateReq{Id: account.Id.Hex(), Username: account.Username, Status: model.StatusEnable, Role: name}
			a.post(t, admin, "user/update", req, 0, nil)
			current, err := a.s.UserModel.FindById(ctx, req.Id)
			require.NoError(t, err)
			require.NotNil(t, current)
			require.Equal(t, name, current.Role)
		}
		second, oldSession := a.account(t, "second", model.RoleUser)
		assign(second, role.Name)
		afterUpdate := readAssignment()
		require.NotEmpty(t, afterUpdate.AssignmentRevision)
		require.NotEqual(t, afterCreate.AssignmentRevision, afterUpdate.AssignmentRevision)
		a.check(t, oldSession, http.MethodPost, "/api/v1/role/menus/sync", struct{}{}, 401, 401, nil)
		assign(first, model.RoleUser)
		a.post(t, admin, "role/delete", remove, 400, nil)
		assign(second, model.RoleUser)
		a.post(t, admin, "role/delete", remove, 0, nil)
		a.post(t, admin, "role/detail", remove, 404, nil)
		a.post(t, admin, "role/create", role, 0, nil)
		var replacement types.RoleInfo
		a.post(t, admin, "role/detail", types.RoleReq{Name: role.Name}, 0, &replacement)
		require.NotEqual(t, original.Id, replacement.Id)
		require.NotEqual(t, original.Revision, replacement.Revision)
		a.post(t, admin, "role/delete", remove, 409, nil)
	})

	for _, tc := range []struct {
		name       string
		raw, menus []string
	}{
		{"legacy", []string{"/dashboard", "/legacy", "/dashboard"}, []string{"/dashboard"}},
		{"empty", []string{}, []string{}},
		{"missing", nil, []string{}},
	} {
		t.Run("retain original menus/"+tc.name, func(t *testing.T) {
			a := newManagementAPI(t)
			ctx := t.Context()
			_, admin := a.account(t, "manager", model.RoleSuperadmin)
			user, _ := a.account(t, "member", model.RoleUser)
			require.NoError(t, a.s.UserModel.UpdateAccount(ctx, user, bson.M{"status": model.StatusDisable}))
			doc := bson.M{"name": role.Name, "display_name": "$reviewer"}
			if tc.raw != nil {
				doc["menu_paths"] = tc.raw
			}
			_, err := a.s.MongoDB.Collection(model.RoleCollection).InsertOne(ctx, doc)
			require.NoError(t, err)
			req := types.UserUpdateReq{Id: user.Id.Hex(), Username: user.Username, Status: model.StatusDisable, Role: role.Name}
			a.post(t, admin, "user/update", req, 0, nil)
			account, err := a.s.UserModel.FindById(ctx, req.Id)
			require.NoError(t, err)
			require.NotNil(t, account)
			require.Equal(t, role.Name, account.Role)
			require.Equal(t, model.StatusDisable, account.Status)
			require.Equal(t, tc.menus, a.s.MenuPathsForRole(ctx, role.Name))
			stored, err := a.s.RoleModel.FindByName(ctx, role.Name)
			require.NoError(t, err)
			require.NotNil(t, stored)
			require.Equal(t, tc.raw, stored.MenuPaths)
			require.NotEmpty(t, stored.AssignmentRevision)
		})
	}

	t.Run("reservation alone prevents deletion", func(t *testing.T) {
		a := newManagementAPI(t)
		ctx := t.Context()
		_, admin := a.account(t, "manager", model.RoleSuperadmin)
		roles := a.s.MongoDB.Collection(model.RoleCollection)
		pending := bson.M{"id": primitive.NewObjectID(), "user_id": primitive.NewObjectID()}
		_, err := roles.InsertOne(ctx, bson.M{"name": role.Name, "pending_assignments": bson.A{pending}})
		require.NoError(t, err)
		used, err := a.s.RoleModel.CountUsersByRole(ctx, role.Name)
		require.NoError(t, err)
		require.Zero(t, used)
		a.post(t, admin, "role/delete", types.RoleReq{Name: role.Name, Revision: "initial"}, 409, nil)
		count, err := roles.CountDocuments(ctx, bson.M{"name": role.Name, "pending_assignments": bson.M{"$elemMatch": pending}})
		require.NoError(t, err)
		require.EqualValues(t, 1, count)
	})

	t.Run("duplicate legacy names prevent unique index creation", func(t *testing.T) {
		a := newManagementAPI(t)
		ctx := t.Context()
		_, admin := a.account(t, "manager", model.RoleSuperadmin)
		roles := a.s.MongoDB.Collection(model.RoleCollection)
		// This fresh fixture has no role index. Leave both legacy rows intact.
		_, err := roles.InsertMany(ctx, []any{bson.M{"name": "legacy"}, bson.M{"name": "legacy"}})
		require.NoError(t, err)
		a.post(t, admin, "role/create", role, 503, nil)
		count, err := roles.CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.EqualValues(t, 2, count)
		a.post(t, admin, "role/detail", types.RoleReq{Name: role.Name}, 404, nil)
	})
}
