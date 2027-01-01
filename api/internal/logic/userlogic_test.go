package logic

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

// TestUserCreateReq_PasswordValidation 测试密码强度验证逻辑
func TestUserCreateReq_PasswordValidation(t *testing.T) {
	testCases := []struct {
		name     string
		password string
		wantErr  bool
	}{
		{"强密码", "StrongPass123!", false},
		{"包含大小写和数字", "Abcd1234", false},
		{"太短", "123", true},
		{"纯数字", "12345678", true},
		{"纯小写字母", "abcdefgh", true},
		{"空密码", "", true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := model.ValidatePasswordStrength(tc.password)
			if (err != nil) != tc.wantErr {
				t.Errorf("ValidatePasswordStrength(%q) error = %v, wantErr %v", tc.password, err, tc.wantErr)
			}
		})
	}
}

// TestNormalizePage 测试分页参数规范化及显式不分页哨兵。
func TestNormalizePage(t *testing.T) {
	testCases := []struct {
		name             string
		page, pageSize   int
		expectedPage     int
		expectedPageSize int
	}{
		{"正常分页", 2, 20, 2, 20},
		{"零页码表示不分页", 0, 20, 0, 0},
		{"零页大小表示不分页", 1, 0, 0, 0},
		{"双零表示不分页", 0, 0, 0, 0},
		{"负页码应规范化", -1, 20, 1, 20},
		{"负页大小应规范化", 1, -1, 1, 20},
		{"超大页大小应限制", 1, 200, 1, 100},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			page, pageSize := model.NormalizePage(tc.page, tc.pageSize)
			if page != tc.expectedPage {
				t.Errorf("期望 page=%d，实际 %d", tc.expectedPage, page)
			}
			if pageSize != tc.expectedPageSize {
				t.Errorf("期望 pageSize=%d，实际 %d", tc.expectedPageSize, pageSize)
			}
		})
	}
}

// TestUserModel_IsAdmin 测试 admin 判断逻辑
func TestUserModel_IsAdmin(t *testing.T) {
	testCases := []struct {
		name     string
		user     *model.User
		expected bool
	}{
		{"superadmin用户", &model.User{Username: "admin", Role: "superadmin"}, true},
		{"admin角色用户", &model.User{Username: "user1", Role: "admin"}, true},
		{"普通用户", &model.User{Username: "user1", Role: "user"}, false},
		{"nil用户", nil, false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := tc.user.IsSuperadmin()
			if result != tc.expected {
				t.Errorf("IsSuperadmin() = %v, 期望 %v", result, tc.expected)
			}
		})
	}
}

func userLogicFixture(mt *mtest.T) (context.Context, *svc.ServiceContext) {
	ctx := context.WithValue(mt.Context(), middleware.UserIdKey, primitive.NewObjectID().Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
	return ctx, &svc.ServiceContext{UserModel: model.NewUserModel(mt.DB), RoleModel: model.NewRoleModel(mt.DB)}
}

func userLogicRows(mt *mtest.T, rows ...bson.D) bson.D {
	return mtest.CreateCursorResponse(0, mt.DB.Name()+"."+model.UserCollection, mtest.FirstBatch, rows...)
}

func requireUserCommands(mt *mtest.T, want ...string) {
	mt.Helper()
	var got []string
	for _, event := range mt.GetAllStartedEvents() {
		got = append(got, event.CommandName)
	}
	require.Equal(mt, want, got)
}

func TestUserListLogicProjection(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("legacy role and explicit role", func(mt *mtest.T) {
		ctx, service := userLogicFixture(mt)
		legacy, admin := primitive.NewObjectID(), primitive.NewObjectID()
		mt.AddMockResponses(
			userLogicRows(mt, bson.D{{Key: "n", Value: int64(4)}}),
			userLogicRows(mt, bson.D{
				{Key: "_id", Value: legacy}, {Key: "username", Value: "legacy"},
				{Key: "status", Value: model.StatusEnable}, {Key: "avatar", Value: "/static/avatars/test.png"},
				{Key: "password", Value: "private-fixture"},
			}, bson.D{
				{Key: "_id", Value: admin}, {Key: "username", Value: "manager"},
				{Key: "role", Value: model.RoleAdmin}, {Key: "status", Value: model.StatusDisable},
			}),
		)
		resp, err := NewUserListLogic(ctx, service).UserList(&types.UserListReq{Page: 2, PageSize: 2})
		require.NoError(mt, err)
		require.Equal(mt, 0, resp.Code)
		require.Equal(mt, 4, resp.Total)
		require.Len(mt, resp.List, 2)
		require.NotEqual(mt, resp.List[0].Revision, resp.List[1].Revision)
		for i := range resp.List {
			require.Regexp(mt, "^[0-9a-f]{64}$", resp.List[i].Revision)
		}
		require.Equal(mt, []types.UserInfo{
			{Id: legacy.Hex(), Username: "legacy", Role: model.RoleUser, Status: model.StatusEnable, Avatar: "/static/avatars/test.png", Revision: resp.List[0].Revision},
			{Id: admin.Hex(), Username: "manager", Role: model.RoleAdmin, Status: model.StatusDisable, Revision: resp.List[1].Revision},
		}, resp.List)
		data, err := json.Marshal(resp)
		require.NoError(mt, err)
		require.NotContains(mt, string(data), "private-fixture")
		requireUserCommands(mt, "aggregate", "find")
		find := mt.GetAllStartedEvents()[1].Command
		require.Equal(mt, int64(2), find.Lookup("skip").AsInt64())
		require.Equal(mt, int64(2), find.Lookup("limit").AsInt64())
	})
	mt.Run("ordinary role cannot list users", func(mt *mtest.T) {
		ctx, service := userLogicFixture(mt)
		ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleUser)
		mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+"."+model.RoleCollection, mtest.FirstBatch,
			bson.D{{Key: "name", Value: model.RoleUser}}))
		resp, err := NewUserListLogic(ctx, service).UserList(&types.UserListReq{})
		require.NoError(mt, err)
		require.Equal(mt, 403, resp.Code)
		require.Empty(mt, resp.List)
		requireUserCommands(mt, "find")
		require.Equal(mt, model.RoleCollection, mt.GetAllStartedEvents()[0].Command.Lookup("find").StringValue())
	})
}

func TestUserCreateLogicValidationAndDefaults(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name, requested, stored string
	}{
		{"default role", "", model.RoleUser},
		{"explicit administrator", model.RoleAdmin, model.RoleAdmin},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, service := userLogicFixture(mt)
			mt.AddMockResponses(userLogicRows(mt), mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}))
			req := &types.UserCreateReq{Username: "  sample  ", Password: "FixturePass123!", Status: model.StatusEnable, Role: tc.requested}
			resp, err := NewUserCreateLogic(ctx, service).UserCreate(req)
			require.NoError(mt, err)
			require.Equal(mt, 0, resp.Code)
			requireUserCommands(mt, "find", "insert")
			doc := mt.GetAllStartedEvents()[1].Command.Lookup("documents", "0").Document()
			require.Equal(mt, "sample", doc.Lookup("username").StringValue())
			require.Equal(mt, tc.stored, doc.Lookup("role").StringValue())
			require.Equal(mt, model.StatusEnable, doc.Lookup("status").StringValue())
			require.True(mt, model.CheckPassword(req.Password, doc.Lookup("password").StringValue()))
		})
	}
	mt.Run("invalid password stops before storage", func(mt *mtest.T) {
		ctx, service := userLogicFixture(mt)
		resp, err := NewUserCreateLogic(ctx, service).UserCreate(&types.UserCreateReq{
			Username: "sample", Password: "short", Status: model.StatusEnable,
		})
		require.NoError(mt, err)
		require.Equal(mt, 400, resp.Code)
		requireUserCommands(mt)
	})
	mt.Run("duplicate username does not insert", func(mt *mtest.T) {
		ctx, service := userLogicFixture(mt)
		mt.AddMockResponses(userLogicRows(mt, bson.D{{Key: "_id", Value: primitive.NewObjectID()}}))
		resp, err := NewUserCreateLogic(ctx, service).UserCreate(&types.UserCreateReq{
			Username: "sample", Password: "FixturePass123!", Status: model.StatusEnable,
		})
		require.NoError(mt, err)
		require.Equal(mt, 400, resp.Code)
		requireUserCommands(mt, "find")
	})
}

func TestUserUpdateLogicAdminProtection(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name, storedRole, role, status string
		code                           int
	}{
		{"disable administrator", model.RoleAdmin, model.RoleAdmin, model.StatusDisable, 400},
		{"demote administrator", model.RoleAdmin, model.RoleUser, model.StatusEnable, 400},
		{"disable superadmin", model.RoleSuperadmin, model.RoleSuperadmin, model.StatusDisable, 400},
		{"demote superadmin", model.RoleSuperadmin, model.RoleUser, model.StatusEnable, 400},
		{"avatar only", model.RoleSuperadmin, model.RoleSuperadmin, model.StatusEnable, 0},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, service := userLogicFixture(mt)
			id := primitive.NewObjectID()
			mt.AddMockResponses(userLogicRows(mt, bson.D{
				{Key: "_id", Value: id}, {Key: "username", Value: "manager"},
				{Key: "role", Value: tc.storedRole}, {Key: "status", Value: model.StatusEnable},
			}), mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}))
			req := &types.UserUpdateReq{
				Id: id.Hex(), Username: "manager", Role: tc.role, Status: tc.status, Avatar: new("/static/avatars/new.png"),
			}
			resp, err := NewUserUpdateLogic(ctx, service).UserUpdate(req)
			require.NoError(mt, err)
			require.Equal(mt, tc.code, resp.Code)
			if tc.code != 0 {
				requireUserCommands(mt, "find")
				return
			}
			requireUserCommands(mt, "find", "update")
			doc := mt.GetAllStartedEvents()[1].Command.Lookup("updates", "0").Document()
			require.Equal(mt, id, doc.Lookup("q", "_id").ObjectID())
			require.Equal(mt, *req.Avatar, doc.Lookup("u", "$set", "avatar").StringValue())
			require.Zero(mt, doc.Lookup("u", "$set", "role").Type)
			require.Zero(mt, doc.Lookup("u", "$inc").Type)
		})
	}
}

func TestUserDeleteLogicProtectionAndErrors(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("missing caller", func(mt *mtest.T) {
		_, service := userLogicFixture(mt)
		resp, err := NewUserDeleteLogic(mt.Context(), service).UserDelete(&types.UserDeleteReq{Id: primitive.NewObjectID().Hex()})
		require.NoError(mt, err)
		require.Equal(mt, 401, resp.Code)
		requireUserCommands(mt)
	})
	for _, tc := range []struct {
		name, username string
		deleteReply    bson.D
		code           int
	}{
		{"reserved account name", "admin", nil, 400},
		{"missing account", "", nil, 404},
		{"ordinary account", "sample", mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}), 0},
		{"concurrent account change", "sample", mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0}), 409},
		{"storage error", "sample", mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "fixture"}), 500},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, service := userLogicFixture(mt)
			id := primitive.NewObjectID()
			var docs []bson.D
			if tc.username != "" {
				docs = append(docs, bson.D{
					{Key: "_id", Value: id}, {Key: "username", Value: tc.username},
					{Key: "role", Value: model.RoleUser}, {Key: "status", Value: model.StatusEnable},
					{Key: "session_version", Value: int64(7)},
				})
			}
			mt.AddMockResponses(userLogicRows(mt, docs...))
			if tc.deleteReply != nil {
				mt.AddMockResponses(tc.deleteReply)
			}
			resp, err := NewUserDeleteLogic(ctx, service).UserDelete(&types.UserDeleteReq{Id: id.Hex()})
			require.NoError(mt, err)
			require.Equal(mt, tc.code, resp.Code)
			if tc.deleteReply == nil {
				requireUserCommands(mt, "find")
				return
			}
			requireUserCommands(mt, "find", "delete")
			filter := mt.GetAllStartedEvents()[1].Command.Lookup("deletes", "0", "q").Document()
			require.Equal(mt, id, filter.Lookup("_id").ObjectID())
			require.Equal(mt, int64(7), filter.Lookup("session_version").AsInt64())
		})
	}
}

func TestUserProfileRequiresIdentity(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("anonymous read and update", func(mt *mtest.T) {
		_, service := userLogicFixture(mt)
		profile := NewUserProfileLogic(mt.Context(), service)
		read, err := profile.UserProfileGet()
		require.NoError(mt, err)
		require.Equal(mt, 401, read.Code)
		require.Empty(mt, read.Id)
		write, err := profile.UserProfileUpdate(&types.UserProfileUpdateReq{Username: "member"})
		require.NoError(mt, err)
		require.Equal(mt, 401, write.Code)
		requireUserCommands(mt)
	})
}

func TestUserProfileGetProjection(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name, storedRole, expectedRole string
		lastLogin                      int64
	}{
		{"legacy profile", "", "user", 0},
		{"named role", "reviewer", "reviewer", 1700000123},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, service := userLogicFixture(mt)
			id := primitive.NewObjectID()
			ctx = context.WithValue(ctx, middleware.UserIdKey, id.Hex())
			ctx = context.WithValue(ctx, middleware.RoleKey, tc.expectedRole)
			row := bson.D{
				{Key: "_id", Value: id}, {Key: "username", Value: "sample"}, {Key: "status", Value: "enable"},
				{Key: "email", Value: "member@example.invalid"}, {Key: "phone", Value: "+1 202 555 0100"},
				{Key: "avatar", Value: "/static/avatars/member.png"}, {Key: "create_time", Value: time.Unix(1700000000, 123000000)},
				{Key: "password", Value: "private-fixture"},
			}
			if tc.storedRole != "" {
				ctx = context.WithValue(ctx, middleware.ContextKey("sessionVersion"), int64(8))
				row = append(row, bson.E{Key: "session_version", Value: int64(8)})
				row = append(row, bson.E{Key: "role", Value: tc.storedRole}, bson.E{Key: "last_login_time", Value: time.Unix(tc.lastLogin, 0)})
			}
			mt.AddMockResponses(userLogicRows(mt, row))
			resp, err := NewUserProfileLogic(ctx, service).UserProfileGet()
			require.NoError(mt, err)
			requireUserCommands(mt, "find")
			command := mt.GetAllStartedEvents()[0].Command
			require.Equal(mt, id, command.Lookup("filter", "_id").ObjectID())
			assertProfileProjection(mt, command, "_id", "username", "role", "status", "session_version",
				"email", "phone", "avatar", "create_time", "last_login_time")
			require.Equal(mt, &types.UserProfileGetResp{
				Code: 0, Msg: "success", Id: id.Hex(), Username: "sample", Role: tc.expectedRole, Status: "enable",
				Email: "member@example.invalid", Phone: "+1 202 555 0100", Avatar: "/static/avatars/member.png",
				CreateTime: 1700000000, LastLoginTime: tc.lastLogin,
			}, resp)
			raw, err := json.Marshal(resp)
			require.NoError(mt, err)
			require.NotContains(mt, string(raw), "private-fixture")
			require.NotContains(mt, string(raw), "sessionVersion")
			if tc.lastLogin == 0 {
				require.NotContains(mt, string(raw), "lastLoginTime")
			}
		})
	}
}

// Mock cursors do not apply projections. Check the actual database command
// as well as the independent response contract.
func assertProfileProjection(mt *mtest.T, cmd bson.Raw, fields ...string) {
	mt.Helper()
	value := cmd.Lookup("projection")
	require.Equal(mt, bson.TypeEmbeddedDocument, value.Type)
	var got bson.M
	require.NoError(mt, bson.Unmarshal(value.Document(), &got))
	want := make(bson.M, len(fields))
	for _, field := range fields {
		want[field] = int32(1)
	}
	require.Equal(mt, want, got)
}

func TestUserProfileGetSession(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	id, other := primitive.NewObjectID(), primitive.NewObjectID()
	mt.Run("invalid identity", func(mt *mtest.T) {
		ctx, service := userLogicFixture(mt)
		for _, uid := range []string{"invalid", primitive.NilObjectID.Hex()} {
			ctx = context.WithValue(ctx, middleware.UserIdKey, uid)
			got, err := NewUserProfileLogic(ctx, service).UserProfileGet()
			require.NoError(mt, err)
			require.Equal(mt, 401, got.Code)
			require.Empty(mt, got.Id)
		}
		requireUserCommands(mt)
	})
	for _, tc := range []struct {
		name         string
		owner        primitive.ObjectID
		status, role string
		version      int64
	}{
		{"version changed", id, model.StatusEnable, model.RoleUser, 8},
		{"disabled", id, model.StatusDisable, model.RoleUser, 7},
		{"pending", id, "pending", model.RoleUser, 7},
		{"role changed", id, model.StatusEnable, "reviewer", 7},
		{"identity changed", other, model.StatusEnable, model.RoleUser, 7},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, service := userLogicFixture(mt)
			ctx = context.WithValue(ctx, middleware.UserIdKey, id.Hex())
			ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleUser)
			ctx = context.WithValue(ctx, middleware.ContextKey("sessionVersion"), int64(7))
			mt.AddMockResponses(userLogicRows(mt, bson.D{
				{Key: "_id", Value: tc.owner}, {Key: "status", Value: tc.status}, {Key: "role", Value: tc.role},
				{Key: "session_version", Value: tc.version}, {Key: "email", Value: "sample@example.invalid"},
			}))
			got, err := NewUserProfileLogic(ctx, service).UserProfileGet()
			require.NoError(mt, err)
			require.Equal(mt, 401, got.Code)
			require.Equal(mt, &types.UserProfileGetResp{Code: 401, Msg: "登录已失效，请重新登录"}, got)
			requireUserCommands(mt, "find")
		})
	}
	for _, tc := range []struct {
		name  string
		reply bson.D
		code  int
	}{
		{"missing user", mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch), 404},
		{"read error", mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 123, Message: "sample data"}), 500},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, service := userLogicFixture(mt)
			mt.AddMockResponses(tc.reply)
			got, err := NewUserProfileLogic(ctx, service).UserProfileGet()
			require.NoError(mt, err)
			require.Equal(mt, tc.code, got.Code)
			require.Empty(mt, got.Id)
			require.NotContains(mt, got.Msg, "sample data")
			requireUserCommands(mt, "find")
		})
	}
}

func TestUserProfileGetPersonalToken(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	id, token := primitive.NewObjectID(), primitive.NewObjectID()
	reply := func(version int64, status string, expired bool) bson.D {
		row := bson.D{{Key: "_id", Value: token}, {Key: "user_id", Value: id}, {Key: "status", Value: status}}
		if version != 0 {
			row = append(row, bson.E{Key: "session_version", Value: version})
		}
		if expired {
			row = append(row, bson.E{Key: "expires_at", Value: time.Unix(1, 0)})
		}
		return mtest.CreateCursorResponse(0, "test.user_tokens", mtest.FirstBatch, row)
	}
	other := primitive.NewObjectID()
	mismatch := func(returnedID, owner primitive.ObjectID) bson.D {
		return mtest.CreateCursorResponse(0, "test.user_tokens", mtest.FirstBatch, bson.D{
			{Key: "_id", Value: returnedID}, {Key: "user_id", Value: owner}, {Key: "status", Value: model.StatusEnable},
			{Key: "session_version", Value: int64(8)},
		})
	}
	for _, tc := range []struct {
		name    string
		version int64
		token   bson.D
		want    int
	}{
		{"legacy", 0, reply(0, model.StatusEnable, false), 0},
		{"current nonzero", 8, reply(8, model.StatusEnable, false), 0},
		{"owner version changed", 8, reply(7, model.StatusEnable, false), 401},
		{"owner changed", 8, mismatch(token, other), 401},
		{"token changed", 8, mismatch(other, id), 401},
		{"disabled", 8, reply(8, model.StatusDisable, false), 401},
		{"expired", 8, reply(8, model.StatusEnable, true), 401},
		{"missing", 8, mtest.CreateCursorResponse(0, "test.user_tokens", mtest.FirstBatch), 401},
		{"read error", 8, mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 123, Message: "sample data"}), 500},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, service := userLogicFixture(mt)
			mt.AddMockResponses(mtest.CreateSuccessResponse())
			service.UserTokenModel = model.NewUserTokenModel(mt.DB)
			mt.ClearMockResponses()
			mt.ClearEvents()
			ctx = context.WithValue(ctx, middleware.UserIdKey, id.Hex())
			ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleUser)
			// PAT authentication sets a token ID but no browser session version.
			ctx = context.WithValue(ctx, middleware.TokenIdKey, token.Hex())
			row := bson.D{{Key: "_id", Value: id}, {Key: "status", Value: model.StatusEnable},
				{Key: "username", Value: "member"}, {Key: "email", Value: "sample@example.invalid"}}
			if tc.version != 0 {
				row = append(row, bson.E{Key: "session_version", Value: tc.version})
			}
			mt.AddMockResponses(userLogicRows(mt, row), tc.token)
			got, err := NewUserProfileLogic(ctx, service).UserProfileGet()
			require.NoError(mt, err)
			require.Equal(mt, tc.want, got.Code)
			if tc.want == 0 {
				require.Equal(mt, id.Hex(), got.Id)
				require.Equal(mt, "member", got.Username)
				require.Equal(mt, "sample@example.invalid", got.Email)
			} else {
				require.Empty(mt, got.Id)
				require.Empty(mt, got.Username)
				require.Empty(mt, got.Email)
				require.NotContains(mt, got.Msg, "sample data")
			}
			requireUserCommands(mt, "find", "find")
			cmd := mt.GetAllStartedEvents()[1].Command
			require.Equal(mt, "user_tokens", cmd.Lookup("find").StringValue())
			require.Equal(mt, token, cmd.Lookup("filter", "_id").ObjectID())
			require.Equal(mt, id, cmd.Lookup("filter", "user_id").ObjectID())
			assertProfileProjection(mt, cmd, "_id", "user_id", "status", "session_version", "expires_at")
		})
	}
}

func TestUserProfileUpdateFields(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	id := primitive.NewObjectID()
	empty := mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch)
	taken := mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch, bson.D{{Key: "_id", Value: primitive.NewObjectID()}})
	account := func(role string) bson.D {
		return mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch, bson.D{
			{Key: "_id", Value: id}, {Key: "username", Value: "member"}, {Key: "role", Value: role},
			{Key: "status", Value: model.StatusEnable}, {Key: "email", Value: "old@example.invalid"}, {Key: "phone", Value: "12345678"},
			{Key: "avatar", Value: "/static/avatars/old.png"},
		})
	}
	ok := mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1})
	ordinary := account("user")
	for _, tc := range []struct {
		name, body string
		code       int
		replies    []bson.D
		commands   []string
		set        bson.M
	}{
		{"only email", `{"email":" member@example.invalid "}`, 0, []bson.D{ordinary, ok},
			[]string{"find", "update"}, bson.M{"email": "member@example.invalid"}},
		{"normalize phone", `{"phone":" +1 (202) 555-0100 "}`, 0, []bson.D{ordinary, ok},
			[]string{"find", "update"}, bson.M{"phone": "+1 (202) 555-0100"}},
		{"explicit clear", `{"email":" ","phone":"","avatar":""}`, 0, []bson.D{ordinary, ok},
			[]string{"find", "update"}, bson.M{"email": "", "phone": "", "avatar": ""}},
		{"rename", `{"username":" revised "}`, 0, []bson.D{ordinary, empty, ok},
			[]string{"find", "find", "update"}, bson.M{"username": "revised"}},
		{"invalid email", `{"email":"wrong"}`, 400, nil, nil, nil},
		{"invalid phone", `{"phone":"123"}`, 400, nil, nil, nil},
		{"invalid avatar", `{"avatar":"/other/member.png"}`, 400, []bson.D{ordinary}, []string{"find"}, nil},
		{"protected name", `{"username":"changed"}`, 400, []bson.D{account("admin")}, []string{"find"}, nil},
		{"name already taken", `{"username":"revised"}`, 400, []bson.D{ordinary, taken}, []string{"find", "find"}, nil},
		{"missing account", `{"phone":""}`, 404, []bson.D{empty}, []string{"find"}, nil},
		{"account gone before write", `{"phone":""}`, 409,
			[]bson.D{ordinary, mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0})}, []string{"find", "update"}, bson.M{"phone": ""}},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, service := userLogicFixture(mt)
			ctx = context.WithValue(ctx, middleware.UserIdKey, id.Hex())
			ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleUser)
			r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			var req types.UserProfileUpdateReq
			require.NoError(mt, httpx.Parse(r, &req))
			mt.AddMockResponses(tc.replies...)
			resp, err := NewUserProfileLogic(ctx, service).UserProfileUpdate(&req)
			require.NoError(mt, err)
			require.Equal(mt, tc.code, resp.Code)
			requireUserCommands(mt, tc.commands...)
			events := mt.GetAllStartedEvents()
			if len(events) > 0 {
				require.Equal(mt, id, events[0].Command.Lookup("filter", "_id").ObjectID())
			}
			if len(events) > 1 && events[1].CommandName == "find" {
				filter := events[1].Command.Lookup("filter").Document()
				require.Equal(mt, id, filter.Lookup("_id", "$ne").ObjectID())
				require.Equal(mt, "revised", filter.Lookup("$or", "0", "username").StringValue())
				require.Equal(mt, "revised", filter.Lookup("$or", "1", "$expr", "$eq", "1", "$literal").StringValue())
			}
			if tc.set == nil {
				return
			}
			write := events[len(events)-1].Command.Lookup("updates", "0").Document()
			require.Equal(mt, id, write.Lookup("q", "_id").ObjectID())
			require.Equal(mt, bson.TypeString, write.Lookup("q", "status").Type)
			require.Equal(mt, "enable", write.Lookup("q", "status").StringValue())
			var versions bson.M
			require.NoError(mt, bson.Unmarshal(write.Lookup("q", "session_version").Document(), &versions))
			require.Equal(mt, bson.M{"$in": bson.A{int64(0), nil}}, versions)
			var update bson.M
			require.NoError(mt, bson.Unmarshal(write.Lookup("u").Document(), &update))
			set := update["$set"].(bson.M)
			require.IsType(mt, primitive.DateTime(0), set["update_time"])
			delete(set, "update_time")
			if req.Username != "" || req.Avatar != nil {
				require.Regexp(mt, "^[0-9a-f]{24}$", set["account_revision"])
				delete(set, "account_revision")
			}
			require.Equal(mt, bson.M{"$set": tc.set}, update)
		})
	}
}

func TestSelfWriteSession(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	id := primitive.NewObjectID()
	fixture := func(mt *mtest.T) (context.Context, *svc.ServiceContext) {
		ctx, s := userLogicFixture(mt)
		ctx = context.WithValue(ctx, middleware.UserIdKey, id.Hex())
		ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleUser)
		return context.WithValue(ctx, middleware.ContextKey("sessionVersion"), int64(7)), s
	}
	current := func(status string, version int64) bson.D {
		return bson.D{{Key: "_id", Value: id}, {Key: "username", Value: "member"}, {Key: "role", Value: model.RoleUser}, {Key: "status", Value: status}, {Key: "session_version", Value: version}}
	}
	for _, tc := range []struct {
		name, status string
		version      int64
	}{
		{"version changed", model.StatusEnable, 8}, {"disabled", model.StatusDisable, 7}, {"pending", "pending", 7},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, s := fixture(mt)
			row := userLogicRows(mt, current(tc.status, tc.version))
			mt.AddMockResponses(row, row, row)
			profile := NewUserProfileLogic(ctx, s)
			res, err := profile.UserProfileUpdate(&types.UserProfileUpdateReq{})
			require.NoError(mt, err)
			require.Equal(mt, 409, res.Code)
			change, err := profile.UserPasswordChange(&types.UserPasswordChangeReq{OldPassword: "fixture", NewPassword: "NewSecret1"})
			require.NoError(mt, err)
			require.Equal(mt, 409, change.Code)
			reset, err := NewUserResetPasswordLogic(ctx, s).UserResetPassword(&types.UserResetPasswordReq{OldPassword: "fixture", NewPassword: "NewSecret1"})
			require.NoError(mt, err)
			require.Equal(mt, 409, reset.Code)
			requireUserCommands(mt, "find", "find", "find")
		})
	}
	mt.Run("current and concurrent changes", func(mt *mtest.T) {
		ctx, s := fixture(mt)
		profile := NewUserProfileLogic(ctx, s)
		for _, n := range []int32{1, 0} {
			mt.AddMockResponses(userLogicRows(mt, current(model.StatusEnable, 7)), mtest.CreateSuccessResponse(bson.E{Key: "n", Value: n}))
			res, err := profile.UserProfileUpdate(&types.UserProfileUpdateReq{})
			require.NoError(mt, err)
			require.Equal(mt, map[int32]int{1: 0, 0: 409}[n], res.Code)
		}
		requireUserCommands(mt, "find", "update", "find", "update")
		for _, index := range []int{1, 3} {
			q := mt.GetAllStartedEvents()[index].Command.Lookup("updates", "0", "q").Document()
			require.Equal(mt, id, q.Lookup("_id").ObjectID())
			require.Equal(mt, bson.TypeString, q.Lookup("status").Type)
			require.Equal(mt, "enable", q.Lookup("status").StringValue())
			require.Equal(mt, int64(7), q.Lookup("session_version").Int64())
		}
	})
	for _, tc := range []struct {
		name    string
		pat     bool
		matched int32
		code    int
	}{
		{"browser onboarding", false, 1, 0}, {"onboarding no match", false, 0, 409},
		{"authorized token", true, 1, 0}, {"token no match", true, 0, 409},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, s := fixture(mt)
			if tc.pat {
				ctx = context.WithValue(ctx, middleware.TokenIdKey, primitive.NewObjectID().Hex())
			}
			mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: tc.matched}))
			res, err := NewUserOnboardingLogic(ctx, s).UserOnboardingComplete()
			require.NoError(mt, err)
			require.Equal(mt, tc.code, res.Code)
			requireUserCommands(mt, "update")
			q := mt.GetAllStartedEvents()[0].Command.Lookup("updates", "0", "q").Document()
			require.Equal(mt, id, q.Lookup("_id").ObjectID())
			require.Equal(mt, bson.TypeString, q.Lookup("status").Type)
			require.Equal(mt, "enable", q.Lookup("status").StringValue())
			require.Equal(mt, int64(7), q.Lookup("session_version").Int64())
		})
	}
}
