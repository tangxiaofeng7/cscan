package logic

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestScanCenterMenuContract(t *testing.T) {
	data, err := os.ReadFile("../../../web/src/tests/fixtures/scanCenterMenus.json")
	require.NoError(t, err)
	var menu struct {
		Rows        [][]string `json:"rows"`
		RecordPages []string   `json:"recordPages"`
	}
	require.NoError(t, json.Unmarshal(data, &menu))
	require.Equal(t, [][]string{
		{model.MenuTask, model.MenuTaskCreate},
		{model.MenuCronTask, model.MenuCronTaskCreate},
		{model.MenuScanTemplate},
	}, menu.Rows)
	pathsInRows := slices.Concat(menu.Rows...)
	options, err := NewRoleMenuOptionsLogic(t.Context(), nil).Options()
	require.NoError(t, err)
	require.Equal(t, 0, options.Code)
	for _, paths := range [][]string{options.MenuPaths, model.DefaultUserMenuPaths()} {
		var entries []string
		for _, path := range paths {
			if slices.Contains(pathsInRows, path) {
				entries = append(entries, path)
			}
		}
		require.Equal(t, pathsInRows, entries)
		require.Subset(t, paths, menu.RecordPages)
		require.Contains(t, paths, "/report")
	}

	// 菜单选项和实际授权不同。只读角色、仅新建角色都不能随菜单分组扩大权限。
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, path := range slices.Concat(pathsInRows, menu.RecordPages, []string{"/report"}) {
		mt.Run(path, func(mt *mtest.T) {
			ctx := context.WithValue(mt.Context(), middleware.RoleKey, "custom")
			s := &svc.ServiceContext{RoleModel: model.NewRoleModel(mt.DB)}
			row := bson.D{{Key: "name", Value: "custom"}, {Key: "menu_paths", Value: bson.A{path}}}
			reply := mtest.CreateCursorResponse(0, "test.role", mtest.FirstBatch, row)
			mt.AddMockResponses(reply, reply)
			res, err := NewRoleSyncMenusLogic(ctx, s).SyncMenus()
			require.NoError(mt, err)
			require.Equal(mt, options.MenuPaths, res.AllPaths)
			require.Equal(mt, []string{path}, res.MenuPaths)
			require.False(mt, res.IsAdmin)
		})
	}
}

func TestRoleEditValidation(t *testing.T) {
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, primitive.NewObjectID().Hex())
	for _, id := range []string{"not-an-id", primitive.NilObjectID.Hex()} {
		result, err := NewUserDeleteLogic(ctx, nil).UserDelete(&types.UserDeleteReq{Id: id})
		require.NoError(t, err)
		require.Equal(t, 400, result.Code)
		result, err = NewUserUpdateLogic(ctx, nil).UserUpdate(&types.UserUpdateReq{Id: id, Username: "sample", Status: model.StatusEnable})
		require.NoError(t, err)
		require.Equal(t, 400, result.Code)
	}
	for _, label := range []string{"　 ", strings.Repeat("组", 65)} {
		result, err := NewRoleCreateLogic(ctx, nil).Create(&types.RoleCreateReq{Name: "sample", DisplayName: label})
		require.NoError(t, err)
		require.Equal(t, 400, result.Code)
	}
	require.True(t, validRoleLabel(strings.Repeat("组", 64)))
	for _, name := range []string{model.RoleAdmin, model.RoleSuperadmin, model.RoleUser} {
		result, err := NewRoleCreateLogic(ctx, nil).Create(&types.RoleCreateReq{Name: name, DisplayName: "sample"})
		require.NoError(t, err)
		require.Equal(t, 400, result.Code)
	}
	paths := []string{"/dashboard", "/dashboard", "/worker", "/worker-logs", "/settings-notify", "/user", "/settings-mcp", "/other"}
	require.Equal(t, []string{"/dashboard"}, model.AssignableMenuPaths("custom", false, paths))
	require.Equal(t, []string{"/dashboard", "/worker", "/worker-logs", "/settings-notify", "/user"}, model.AssignableMenuPaths("custom", true, paths))
	require.Contains(t, model.AssignableMenuPaths(model.RoleAdmin, true, paths), "/settings-mcp")
	require.NotContains(t, model.DefaultUserMenuPaths(), "/worker")
}

func TestRoleEditRevision(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	id := primitive.NewObjectID()
	doc := bson.D{
		{Key: "_id", Value: id}, {Key: "name", Value: "auditor"}, {Key: "is_superadmin", Value: true},
		{Key: "menu_paths", Value: bson.A{"/dashboard", "/worker", "/user"}},
	}
	rows := func(docs ...bson.D) bson.D {
		return mtest.CreateCursorResponse(0, "test.role", mtest.FirstBatch, docs...)
	}
	mt.Run("not found and malformed role keys", func(mt *mtest.T) {
		ctx := mt.Context()
		s := &svc.ServiceContext{RoleModel: model.NewRoleModel(mt.DB)}
		read := NewRoleDetailLogic(ctx, s)
		_, err := read.Detail(&types.RoleReq{Name: "bad key"})
		var problem *xerr.CodeError
		require.ErrorAs(mt, err, &problem)
		require.Equal(mt, 400, problem.Code)
		mt.AddMockResponses(rows())
		_, err = read.Detail(&types.RoleReq{Name: "auditor"})
		require.ErrorAs(mt, err, &problem)
		require.Equal(mt, 404, problem.Code)
	})
	mt.Run("reject stale and missing revisions without writing", func(mt *mtest.T) {
		ctx := mt.Context()
		s := &svc.ServiceContext{RoleModel: model.NewRoleModel(mt.DB)}
		mt.AddMockResponses(rows(doc), rows(doc), rows(doc))
		for _, revision := range []string{"", primitive.NewObjectID().Hex()} {
			res, err := NewRoleUpdateLogic(ctx, s).Update(&types.RoleUpdateReq{Name: "auditor", Revision: revision})
			require.NoError(mt, err)
			require.Equal(mt, 409, res.Code)
		}
		res, err := NewRoleDeleteLogic(ctx, s).Delete(&types.RoleReq{Name: "auditor"})
		require.NoError(mt, err)
		require.Equal(mt, 409, res.Code)
		for _, event := range mt.GetAllStartedEvents() {
			require.Equal(mt, "find", event.CommandName)
		}
	})
	mt.Run("built-in role flag is immutable", func(mt *mtest.T) {
		s := &svc.ServiceContext{RoleModel: model.NewRoleModel(mt.DB)}
		mt.AddMockResponses(rows(bson.D{{Key: "name", Value: model.RoleUser}, {Key: "is_built_in", Value: true}}))
		enabled := true
		res, err := NewRoleUpdateLogic(mt.Context(), s).Update(&types.RoleUpdateReq{Name: model.RoleUser, Revision: "initial", IsSuperadmin: &enabled})
		require.NoError(mt, err)
		require.Equal(mt, 400, res.Code)
		require.Len(mt, mt.GetAllStartedEvents(), 1)
	})
	for _, matched := range []int{0, 1} {
		mt.Run(map[int]string{0: "intervening write", 1: "atomic demotion"}[matched], func(mt *mtest.T) {
			s := &svc.ServiceContext{RoleModel: model.NewRoleModel(mt.DB)}
			mt.AddMockResponses(rows(doc), mtest.CreateSuccessResponse(bson.E{Key: "n", Value: matched}))
			disabled := false
			label := " 复核 "
			ctx := context.WithValue(mt.Context(), middleware.UserIdKey, primitive.NewObjectID().Hex())
			ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
			res, err := NewRoleUpdateLogic(ctx, s).Update(&types.RoleUpdateReq{Name: "auditor", Revision: "initial", IsSuperadmin: &disabled, DisplayName: &label})
			require.NoError(mt, err)
			require.Equal(mt, map[int]int{0: 409, 1: 0}[matched], res.Code)
			write := mt.GetAllStartedEvents()[1].Command.Lookup("updates", "0").Document()
			require.Equal(mt, id, write.Lookup("q", "_id").ObjectID())
			require.Equal(mt, bson.TypeNull, write.Lookup("q", "revision", "$in", "0").Type)
			set := write.Lookup("u", "$set").Document()
			require.Len(mt, set.Lookup("revision").StringValue(), 24)
			require.Equal(mt, "复核", set.Lookup("display_name").StringValue())
			require.False(mt, set.Lookup("is_superadmin").Boolean())
			var paths []string
			require.NoError(mt, set.Lookup("menu_paths").Unmarshal(&paths))
			require.Equal(mt, []string{"/dashboard"}, paths)
		})
	}
}
