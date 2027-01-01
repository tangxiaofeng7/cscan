package logic

import (
	"context"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRoleAssignmentOrderingMongo(t *testing.T) {
	ctx := t.Context()
	db := testdb.Open(t)
	writer, remover := model.NewRoleModel(db), model.NewRoleModel(db)
	t.Run("an equivalent named index is retained", func(t *testing.T) {
		index := mongo.IndexModel{
			Keys:    bson.D{{Key: "name", Value: 1}},
			Options: options.Index().SetUnique(true).SetName("legacy_role_name"),
		}
		_, err := db.Collection(model.RoleCollection).Indexes().CreateOne(ctx, index)
		require.NoError(t, err)
		require.NoError(t, writer.EnsureUniqueName(ctx))
	})
	create := func(t *testing.T, name string) *model.Role {
		t.Helper()
		require.NoError(t, writer.Insert(ctx, &model.Role{Name: name}))
		row, err := writer.FindByName(ctx, name)
		require.NoError(t, err)
		require.NotNil(t, row)
		return row
	}
	t.Run("a completed assignment invalidates an earlier zero count", func(t *testing.T) {
		role := create(t, "during")
		n, err := remover.CountUsersByRole(ctx, role.Name)
		require.NoError(t, err)
		require.Zero(t, n)
		userID := primitive.NewObjectID()
		var during *model.Role
		err = writeAssignedAccount(ctx, writer, role, userID, func() error {
			require.ErrorIs(t, remover.Delete(ctx, role), mongo.ErrNoDocuments)
			during, err = remover.FindByName(ctx, role.Name)
			require.NoError(t, err)
			require.NotNil(t, during)
			_, err := db.Collection(model.UserCollection).InsertOne(ctx, bson.M{"_id": userID, "role": role.Name})
			return err
		})
		require.NoError(t, err)
		require.ErrorIs(t, remover.Delete(ctx, role), mongo.ErrNoDocuments)
		require.ErrorIs(t, remover.Delete(ctx, during), mongo.ErrNoDocuments)
		n, err = remover.CountUsersByRole(ctx, role.Name)
		require.NoError(t, err)
		require.EqualValues(t, 1, n)
	})
	t.Run("deletion and replacement win before reservation", func(t *testing.T) {
		role := create(t, "before")
		require.NoError(t, remover.Delete(ctx, role))
		replacement := create(t, role.Name)
		require.NotEqual(t, role.Id, replacement.Id)
		err := writeAssignedAccount(ctx, writer, role, primitive.NewObjectID(), func() error {
			t.Fatal("a new role must not inherit a previous authorization")
			return nil
		})
		require.ErrorIs(t, err, mongo.ErrNoDocuments)
		require.NoError(t, remover.Delete(ctx, replacement))
	})
	t.Run("each completion releases only its own assignment", func(t *testing.T) {
		role := create(t, "parallel")
		id, err := writer.ReserveAssignment(ctx, role, primitive.NewObjectID())
		require.NoError(t, err)
		err = writeAssignedAccount(ctx, writer, role, primitive.NewObjectID(), func() error { return mongo.ErrNoDocuments })
		require.ErrorIs(t, err, mongo.ErrNoDocuments)
		row, err := remover.FindByName(ctx, role.Name)
		require.NoError(t, err)
		require.NotEmpty(t, row.AssignmentRevision)
		require.ErrorIs(t, remover.Delete(ctx, row), mongo.ErrNoDocuments)
		require.NoError(t, writer.FinishAssignment(ctx, role, id))
		require.ErrorIs(t, writer.FinishAssignment(ctx, role, id), mongo.ErrNoDocuments)
		row, err = remover.FindByName(ctx, role.Name)
		require.NoError(t, err)
		require.NoError(t, remover.Delete(ctx, row))
	})
	t.Run("uncertain write prevents deletion", func(t *testing.T) {
		role := create(t, "interrupted")
		err := writeAssignedAccount(ctx, writer, role, primitive.NewObjectID(), func() error { return context.DeadlineExceeded })
		require.ErrorIs(t, err, context.DeadlineExceeded)
		row, err := remover.FindByName(ctx, role.Name)
		require.NoError(t, err)
		require.ErrorIs(t, remover.Delete(ctx, row), mongo.ErrNoDocuments)
	})
}

func TestManagementGrantBoundaries(t *testing.T) {
	manager := &model.Role{Name: "delegate", IsSuperadmin: true, MenuPaths: []string{"/user", "/settings-role", "/dashboard"}}
	admin := &model.Role{Name: model.RoleAdmin, IsSuperadmin: true, MenuPaths: manager.MenuPaths}
	recovery := &model.Role{Name: model.RoleSuperadmin}
	for _, tc := range []struct {
		target           model.Role
		delegated, admin bool
	}{
		{model.Role{Name: model.RoleUser, MenuPaths: []string{"/dashboard"}}, true, true},
		{model.Role{Name: "restricted", MenuPaths: []string{"/report"}}, false, false},
		{model.Role{Name: "another", IsSuperadmin: true, MenuPaths: []string{"/dashboard"}}, false, true},
		{model.Role{Name: "another", IsSuperadmin: true, MenuPaths: []string{"/worker"}}, false, false},
		{*admin, false, true}, {*recovery, false, false},
	} {
		require.Equal(t, tc.delegated, withinManagementGrant(manager, &tc.target))
		require.Equal(t, tc.admin, withinManagementGrant(admin, &tc.target))
		require.True(t, withinManagementGrant(recovery, &tc.target))
	}
}

func TestManagementGrantWrites(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	actor, id := primitive.NewObjectID(), primitive.NewObjectID()
	ctx := context.WithValue(mt.Context(), middleware.UserIdKey, actor.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, "delegate")
	role := func(name string, admin bool, paths ...string) bson.D {
		return mtest.CreateCursorResponse(0, "test.role", mtest.FirstBatch, bson.D{
			{Key: "_id", Value: primitive.NewObjectID()}, {Key: "name", Value: name},
			{Key: "is_superadmin", Value: admin}, {Key: "menu_paths", Value: paths},
		})
	}
	user := func(name string) bson.D {
		return mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch, bson.D{
			{Key: "_id", Value: id}, {Key: "username", Value: "sample"}, {Key: "role", Value: name},
			{Key: "status", Value: "pending"},
		})
	}
	manager := role("delegate", true, "/user", "/settings-role", "/dashboard")
	admin := role(model.RoleAdmin, true, "/dashboard")
	ordinary := role("ordinary", false, "/dashboard")
	wider := role("wider", false, "/report")
	type operation func(*svc.ServiceContext) (*types.BaseResp, error)
	type verifyWrite func(*mtest.T, bson.Raw)
	run := func(name string, code int, op operation, verify verifyWrite, replies ...bson.D) {
		mt.Run(name, func(mt *mtest.T) {
			s := &svc.ServiceContext{RoleModel: model.NewRoleModel(mt.DB), UserModel: model.NewUserModel(mt.DB)}
			mt.AddMockResponses(replies...)
			result, err := op(s)
			require.NoError(mt, err)
			require.NotNil(mt, result)
			require.Equal(mt, code, result.Code)
			events := mt.GetAllStartedEvents()
			if verify != nil {
				require.NotEmpty(mt, events)
				last := events[len(events)-1]
				require.Equal(mt, "update", last.CommandName)
				verify(mt, last.Command)
				events = events[:len(events)-1]
			}
			for _, event := range events {
				require.Equal(mt, "find", event.CommandName, "unexpected write")
			}
		})
	}
	check := func(name string, code int, op operation, reads ...bson.D) {
		run(name, code, op, nil, reads...)
	}
	create := func(s *svc.ServiceContext) (*types.BaseResp, error) {
		return NewUserCreateLogic(ctx, s).UserCreate(&types.UserCreateReq{
			Username: "sample", Role: model.RoleAdmin, Status: model.StatusEnable,
		})
	}
	check("create admin", 403, create, manager, admin)
	check("revoked manager menu", 403, create, role("delegate", true, "/dashboard"))
	check("grant lookup failed", 503, create, mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "fixture"}))
	edit := func(next string) operation {
		return func(s *svc.ServiceContext) (*types.BaseResp, error) {
			return NewUserUpdateLogic(ctx, s).UserUpdate(&types.UserUpdateReq{
				Id: id.Hex(), Username: "sample", Role: next, Status: model.StatusEnable,
			})
		}
	}
	check("downgrading a protected account", 403, edit("ordinary"), user("admin"), manager, admin)
	check("granting admin", 403, edit("admin"), user("ordinary"), manager, ordinary, admin)
	check("granting a wider role", 403, edit("wider"), user("ordinary"), manager, ordinary, wider)
	check("delete admin", 403, func(s *svc.ServiceContext) (*types.BaseResp, error) {
		return NewUserDeleteLogic(ctx, s).UserDelete(&types.UserDeleteReq{Id: id.Hex()})
	}, user("admin"), manager, admin)
	check("reset admin password", 403, func(s *svc.ServiceContext) (*types.BaseResp, error) {
		return NewUserResetPasswordLogic(ctx, s).UserResetPassword(&types.UserResetPasswordReq{
			Id: id.Hex(), NewPassword: "Sample123" + primitive.NewObjectID().Hex(),
		})
	}, user("admin"), manager, admin)
	approve := func(s *svc.ServiceContext) (*types.BaseResp, error) {
		return NewUserApproveLogic(ctx, s).Approve(&types.UserApproveReq{Id: id.Hex(), Status: model.StatusEnable})
	}
	check("approve protected account", 403, approve, user("admin"), manager, admin)
	run("approve ordinary account", 0, approve, func(mt *mtest.T, cmd bson.Raw) {
		require.Equal(mt, "user", cmd.Lookup("update").StringValue())
		write := cmd.Lookup("updates", "0").Document()
		require.Equal(mt, id, write.Lookup("q", "_id").ObjectID())
		require.Equal(mt, "pending", write.Lookup("q", "status").StringValue())
		require.Equal(mt, "ordinary", write.Lookup("q", "role").StringValue())
		require.Equal(mt, "enable", write.Lookup("u", "$set", "status").StringValue())
		require.Zero(mt, write.Lookup("u", "$set", "role").Type)
		require.EqualValues(mt, 1, write.Lookup("u", "$inc", "session_version").AsInt64())
	}, user("ordinary"), manager, ordinary, mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}))
	check("create role beyond manager", 403, func(s *svc.ServiceContext) (*types.BaseResp, error) {
		return NewRoleCreateLogic(ctx, s).Create(&types.RoleCreateReq{Name: "newrole", DisplayName: "New", MenuPaths: []string{"/report"}})
	}, mtest.CreateCursorResponse(0, "test.role", mtest.FirstBatch), manager)
	change := func(paths []string, elevated bool) operation {
		return func(s *svc.ServiceContext) (*types.BaseResp, error) {
			return NewRoleUpdateLogic(ctx, s).Update(&types.RoleUpdateReq{
				Name: "ordinary", Revision: "initial", MenuPaths: paths, IsSuperadmin: &elevated,
			})
		}
	}
	check("promote role to administrator", 403, change(nil, true), ordinary, manager)
	check("grant extra menu", 403, change([]string{"/report"}, false), ordinary, manager)
	run("edit ordinary role", 0, change([]string{"/dashboard"}, false), func(mt *mtest.T, cmd bson.Raw) {
		require.Equal(mt, "role", cmd.Lookup("update").StringValue())
		write := cmd.Lookup("updates", "0").Document()
		require.Equal(mt, "ordinary", write.Lookup("q", "name").StringValue())
		require.Equal(mt, bson.TypeNull, write.Lookup("q", "revision", "$in", "0").Type)
		require.Empty(mt, write.Lookup("q", "revision", "$in", "1").StringValue())
		set := write.Lookup("u", "$set").Document()
		require.NotEmpty(mt, set.Lookup("revision").StringValue())
		require.False(mt, set.Lookup("is_superadmin").Boolean())
		var menus []string
		require.NoError(mt, set.Lookup("menu_paths").Unmarshal(&menus))
		require.Equal(mt, []string{"/dashboard"}, menus)
	}, role("ordinary", false), manager, mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}))
	check("delete broader role", 403, func(s *svc.ServiceContext) (*types.BaseResp, error) {
		return NewRoleDeleteLogic(ctx, s).Delete(&types.RoleReq{Name: "wider", Revision: "initial"})
	}, wider, manager)
}
