package logic

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

func managementFixtureContext(t *testing.T) context.Context {
	t.Helper()
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, primitive.NewObjectID().Hex())
	return context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
}

func accountFixture(t *testing.T) *svc.ServiceContext {
	t.Helper()
	s := newTestSvcCtxDB(t)
	s.Config.Auth.AccessSecret = "test-only"
	s.Config.Auth.AccessExpire = 300
	require.NoError(t, model.EnsureUserIndexes(t.Context(), s.MongoDB))
	s.UserModel = model.NewUserModel(s.MongoDB)
	s.UserTokenModel = model.NewUserTokenModel(s.MongoDB)
	return s
}

func TestProfileOptionalFields(t *testing.T) {
	s := accountFixture(t)
	u := &model.User{Username: "member", Role: model.RoleUser, Status: model.StatusEnable, Password: "Example123",
		Email: "member@example.invalid", Phone: "123", Avatar: "/static/avatars/original.png"}
	require.NoError(t, s.UserModel.Insert(t.Context(), u))
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, u.Id.Hex())
	update := func(body string) *model.User {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		var req types.UserProfileUpdateReq
		require.NoError(t, httpx.Parse(r, &req))
		result, err := NewUserProfileLogic(ctx, s).UserProfileUpdate(&req)
		require.NoError(t, err)
		require.Zero(t, result.Code)
		got, err := s.UserModel.FindById(ctx, u.Id.Hex())
		require.NoError(t, err)
		return got
	}
	got := update(`{"username":"new"}`)
	require.Equal(t, "new", got.Username)
	require.Equal(t, u.Email, got.Email)
	require.Equal(t, u.Phone, got.Phone)
	require.Equal(t, u.Avatar, got.Avatar)
	got = update(`{"email":"","avatar":""}`)
	require.Empty(t, got.Email)
	require.Empty(t, got.Avatar)
	require.Equal(t, u.Phone, got.Phone)
}

func TestConcurrentTokenQuota(t *testing.T) {
	s := accountFixture(t)
	u := &model.User{Username: "member", Role: model.RoleUser, Status: model.StatusEnable, Password: "Example123"}
	require.NoError(t, s.UserModel.Insert(t.Context(), u))
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, u.Id.Hex())
	// 升级前的有效记录也应占用额度。
	for i := range model.MaxTokensPerUser - 1 {
		_, err := s.UserTokenModel.Collection().InsertOne(ctx, bson.M{
			"user_id": u.Id, "status": model.StatusEnable, "token_hash": fmt.Sprint("existing-", i),
		})
		require.NoError(t, err)
	}
	other := &svc.ServiceContext{MongoDB: s.MongoDB, UserModel: s.UserModel, UserTokenModel: model.NewUserTokenModel(s.MongoDB)}
	clients := []*svc.ServiceContext{s, other}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			<-start
			got, err := NewUserProfileLogic(ctx, clients[i%2]).UserTokenCreate(&types.UserTokenCreateReq{Name: fmt.Sprint("new-", i)})
			if err != nil || (got.Code != 0 && got.Code != 400 && got.Code != 409) {
				t.Errorf("unexpected create failure: %v", err)
			}
		})
	}
	close(start)
	wg.Wait()
	count, err := s.UserTokenModel.CountByUserId(ctx, u.Id, 0)
	require.NoError(t, err)
	require.EqualValues(t, model.MaxTokensPerUser, count)
}

func TestBlankConsoleUsernameMongo(t *testing.T) {
	s := accountFixture(t)
	ctx := managementFixtureContext(t)
	const blank = "\ufeff\u3000\t"
	t.Run("register", func(t *testing.T) {
		_, err := NewUserRegisterLogic(ctx, s).Register(&types.RegisterReq{Username: blank, Password: "Example123"})
		require.Error(t, err)
	})
	t.Run("create", func(t *testing.T) {
		resp, err := NewUserCreateLogic(ctx, s).UserCreate(&types.UserCreateReq{
			Username: blank + "\ufeff", Password: "Example123", Status: model.StatusEnable,
		})
		require.NoError(t, err)
		require.Equal(t, 400, resp.Code)
	})
	user := &model.User{Username: "member", Role: model.RoleUser, Status: model.StatusEnable, Password: "Example123"}
	require.NoError(t, s.UserModel.Insert(ctx, user))
	t.Run("update", func(t *testing.T) {
		resp, err := NewUserUpdateLogic(ctx, s).UserUpdate(&types.UserUpdateReq{
			Id: user.Id.Hex(), Username: blank + "\ufeff\ufeff", Status: user.Status,
		})
		require.NoError(t, err)
		require.Equal(t, 400, resp.Code)
	})
	t.Run("profile", func(t *testing.T) {
		self := context.WithValue(ctx, middleware.UserIdKey, user.Id.Hex())
		resp, err := NewUserProfileLogic(self, s).UserProfileUpdate(&types.UserProfileUpdateReq{Username: "\ufeff\ufeff"})
		require.NoError(t, err)
		require.Equal(t, 400, resp.Code)
	})
	total, err := s.MongoDB.Collection(model.UserCollection).CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	stored, err := s.UserModel.FindById(ctx, user.Id.Hex())
	require.NoError(t, err)
	require.NotNil(t, stored)
	require.Equal(t, user.Username, stored.Username)
}

func TestFirstRegistrationIsUnique(t *testing.T) {
	s := accountFixture(t)
	ctx := t.Context()
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			<-start
			_, _ = NewUserRegisterLogic(ctx, s).Register(&types.RegisterReq{
				Username: fmt.Sprintf("owner%d", i), Password: "Example123",
			})
		})
	}
	close(start)
	wg.Wait()
	users, err := s.UserModel.Find(ctx, bson.M{}, 1, 10)
	require.NoError(t, err)
	require.Equal(t, 1, len(users))
	require.Equal(t, model.RoleSuperadmin, users[0].Role)
	require.Equal(t, model.StatusEnable, users[0].Status)
}

func TestConcurrentMemberRegistration(t *testing.T) {
	ctx := t.Context()
	s := newTestSvcCtxDB(t)
	s.UserModel = model.NewUserModel(s.MongoDB)
	register := NewUserRegisterLogic(ctx, s)
	_, err := register.Register(&types.RegisterReq{Username: "owner", Password: "Example123"})
	require.NoError(t, err)
	saved, err := NewRegistrationConfigSaveLogic(ctx, s).Save(&types.RegistrationConfigSaveReq{
		Enabled: true, RequireApproval: true, Revision: settingAbsent,
	})
	require.NoError(t, err)
	require.Zero(t, saved.Code)
	start := make(chan struct{})
	results := make(chan error, 4)
	request := &types.RegisterReq{Username: " applicant ", Password: "Example123"}
	for range cap(results) {
		go func() {
			<-start
			_, err := register.Register(request)
			results <- err
		}()
	}
	close(start)
	success := 0
	for range cap(results) {
		if err := <-results; err == nil {
			success++
		} else {
			require.Equal(t, xerr.NewParamError("用户名已存在"), err)
		}
	}
	require.Equal(t, 1, success)
	n, err := s.UserModel.Count(ctx, bson.M{"username": "applicant", "status": "pending"})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	_, err = register.Register(request)
	require.Equal(t, xerr.NewParamError("用户名已存在"), err)
}

func TestCompletedSetupCannotReopen(t *testing.T) {
	s := accountFixture(t)
	_, err := s.MongoDB.Collection("system_config").InsertOne(t.Context(), bson.M{"key": firstDeployCompletedKey, "value": true})
	require.NoError(t, err)
	resp, err := NewUserRegisterLogic(t.Context(), s).Register(&types.RegisterReq{Username: "new-owner", Password: "Example123"})
	require.Error(t, err)
	require.Nil(t, resp)
}

func TestAccountProtectionConcurrentEdits(t *testing.T) {
	s := accountFixture(t)
	ctx := t.Context()
	owner := &model.User{Username: "owner", Role: model.RoleSuperadmin, Status: model.StatusEnable, Password: "Example123"}
	require.NoError(t, s.UserModel.Insert(ctx, owner))
	admin := &model.User{Username: "operator", Role: model.RoleAdmin, Status: model.StatusEnable, Password: "Example123"}
	require.NoError(t, s.UserModel.Insert(ctx, admin))
	ctx = context.WithValue(ctx, middleware.UserIdKey, admin.Id.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, admin.Role)
	update, err := NewUserUpdateLogic(ctx, s).UserUpdate(&types.UserUpdateReq{Id: owner.Id.Hex(), Username: owner.Username})
	require.NoError(t, err)
	require.NotZero(t, update.Code)
	reset, err := NewUserResetPasswordLogic(ctx, s).UserResetPassword(&types.UserResetPasswordReq{Id: owner.Id.Hex(), NewPassword: "Another123"})
	require.NoError(t, err)
	require.NotZero(t, reset.Code)
	for _, id := range []string{owner.Id.Hex(), admin.Id.Hex()} {
		resp, err := NewUserDeleteLogic(ctx, s).UserDelete(&types.UserDeleteReq{Id: id})
		require.NoError(t, err)
		require.NotZero(t, resp.Code)
	}
	got, err := s.UserModel.FindByObjectId(ctx, owner.Id)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, model.StatusEnable, got.Status)
	require.Equal(t, owner.Password, got.Password)
}

func TestProtectedRoleCannotBeAssignedToInactiveAccount(t *testing.T) {
	s := accountFixture(t)
	ctx := managementFixtureContext(t)
	create := NewUserCreateLogic(ctx, s)
	result, err := create.UserCreate(&types.UserCreateReq{
		Username: "locked", Role: model.RoleAdmin, Status: model.StatusDisable, Password: "Example123",
	})
	require.NoError(t, err)
	require.Equal(t, 400, result.Code)
	got, err := s.UserModel.FindByUsername(ctx, "locked")
	require.NoError(t, err)
	require.Nil(t, got)

	edit := NewUserUpdateLogic(ctx, s)
	for _, status := range []string{model.StatusDisable, "pending", model.StatusEnable} {
		u := &model.User{Username: "member-" + status, Role: model.RoleUser, Status: status, Password: "Example123"}
		require.NoError(t, s.UserModel.Insert(ctx, u))
		req := types.UserUpdateReq{Id: u.Id.Hex(), Username: u.Username, Role: model.RoleAdmin, Status: status}
		if status == model.StatusEnable {
			req.Status = model.StatusDisable
		}
		rejected, err := edit.UserUpdate(&req)
		require.NoError(t, err)
		require.Equal(t, 400, rejected.Code)
		stored, err := s.UserModel.FindByObjectId(ctx, u.Id)
		require.NoError(t, err)
		require.Equal(t, model.RoleUser, stored.Role)
		require.Equal(t, status, stored.Status)
		if status == model.StatusEnable {
			req.Status = model.StatusEnable
			accepted, err := edit.UserUpdate(&req)
			require.NoError(t, err)
			require.Zero(t, accepted.Code)
		}
	}
}

func TestUserListPaginationAndRoleFilter(t *testing.T) {
	s := accountFixture(t)
	ctx := context.WithValue(t.Context(), middleware.RoleKey, model.RoleAdmin)
	docs := make([]any, 105)
	for i := range docs {
		docs[i] = bson.M{"username": fmt.Sprintf("fixture%03d", i), "role": model.RoleUser, "create_time": time.Unix(int64(i), 0)}
	}
	docs[0] = bson.M{"username": "oldest", "role": "operator", "create_time": time.Unix(0, 0)}
	docs[1] = bson.M{"username": "legacy", "create_time": time.Unix(1, 0)}
	_, err := s.MongoDB.Collection(model.UserCollection).InsertMany(ctx, docs)
	require.NoError(t, err)
	l := NewUserListLogic(ctx, s)
	page, err := l.UserList(&types.UserListReq{Page: 11, PageSize: 10})
	require.NoError(t, err)
	require.Equal(t, 105, page.Total)
	require.Len(t, page.List, 5)
	require.Equal(t, "oldest", page.List[4].Username)
	for _, filter := range []types.UserListReq{{Role: "operator"}, {Role: model.RoleUser, Search: "LEGaCY"}} {
		result, err := l.UserList(&filter)
		require.NoError(t, err)
		require.Equal(t, 1, result.Total)
		require.Len(t, result.List, 1)
		require.Equal(t, filter.Role, result.List[0].Role)
	}
}

func TestPersonalSettingsRequireCurrentSessionMongo(t *testing.T) {
	s := accountFixture(t)
	const original = `{"view":"compact"}`
	for _, state := range []string{"revoked", "disabled", "deleted"} {
		t.Run(state, func(t *testing.T) {
			id := primitive.NewObjectID()
			ctx := context.WithValue(t.Context(), middleware.UserIdKey, id.Hex())
			accounts := s.MongoDB.Collection(model.UserCollection)
			// A legacy account has no session_version. The authenticated
			// request keeps that initial revision throughout both operations.
			_, err := accounts.InsertOne(ctx, bson.M{"_id": id, "username": state, "status": model.StatusEnable})
			require.NoError(t, err)
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", nil)
			prefs := NewScanConfigLogic(ctx, s)
			saved, err := prefs.SaveScanConfig(req, &types.SaveScanConfigReq{Config: original})
			require.NoError(t, err)
			require.Zero(t, saved.Code)
			got, err := prefs.GetScanConfig(req)
			require.NoError(t, err)
			require.Zero(t, got.Code)
			require.Equal(t, original, got.Config)

			filter := bson.M{"_id": id}
			switch state {
			case "revoked":
				_, err = accounts.UpdateOne(ctx, filter, bson.M{"$inc": bson.M{"session_version": 1}})
			case "disabled":
				_, err = accounts.UpdateOne(ctx, filter, bson.M{"$set": bson.M{"status": model.StatusDisable}})
			case "deleted":
				_, err = accounts.DeleteOne(ctx, filter)
			}
			require.NoError(t, err)
			got, err = prefs.GetScanConfig(req)
			require.NoError(t, err)
			require.Equal(t, 401, got.Code)
			require.Empty(t, got.Config)
			saved, err = prefs.SaveScanConfig(req, &types.SaveScanConfigReq{Config: "{}"})
			require.NoError(t, err)
			require.Equal(t, 409, saved.Code)
			onboarding := NewUserOnboardingLogic(ctx, s)
			status, err := onboarding.UserOnboardingStatus()
			require.NoError(t, err)
			require.Equal(t, 401, status.Code)
			marked, err := onboarding.UserOnboardingComplete()
			require.NoError(t, err)
			require.Equal(t, 409, marked.Code)
			row, err := s.UserModel.FindByObjectId(ctx, id)
			require.NoError(t, err)
			if state == "deleted" {
				require.Nil(t, row)
			} else {
				require.NotNil(t, row)
				require.Equal(t, original, row.ScanConfig)
				require.False(t, row.OnboardingDone)
			}
		})
	}
}

func TestPasswordChangeInvalidatesPersonalTokens(t *testing.T) {
	s := accountFixture(t)
	user := &model.User{Username: "member", Role: model.RoleUser, Status: model.StatusEnable, Password: "Example123"}
	require.NoError(t, s.UserModel.Insert(t.Context(), user))
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, user.Id.Hex())
	l := NewUserProfileLogic(ctx, s)
	expired := time.Now().Add(-time.Hour)
	require.NoError(t, s.UserTokenModel.Insert(ctx, &model.UserToken{UserId: user.Id, TokenHash: "expired", ExpiresAt: &expired}))
	count, err := s.UserTokenModel.CountByUserId(ctx, user.Id, 0)
	require.NoError(t, err)
	require.Zero(t, count)
	pat, err := l.UserTokenCreate(&types.UserTokenCreateReq{Name: "example"})
	require.NoError(t, err)
	require.Zero(t, pat.Code)
	apiCtx := context.WithValue(ctx, middleware.TokenIdKey, pat.Id)
	denied, err := NewUserProfileLogic(apiCtx, s).UserTokenCreate(&types.UserTokenCreateReq{Name: "child"})
	require.NoError(t, err)
	require.Equal(t, 403, denied.Code)
	resp, err := l.UserPasswordChange(&types.UserPasswordChangeReq{OldPassword: "Example123", NewPassword: "Changed123"})
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	stale, err := s.UserTokenModel.FindByHash(ctx, model.HashPAT(pat.Token))
	require.NoError(t, err)
	require.Equal(t, model.StatusDisable, stale.Status)
	require.Error(t, s.UserModel.UpdatePassword(ctx, user, "Stale123"))
	signedIn, err := NewLoginLogic(ctx, s).Login(&types.LoginReq{Username: user.Username, Password: "Changed123"})
	require.NoError(t, err)
	require.Zero(t, signedIn.Code)
	r := httptest.NewRequest(http.MethodPost, "/api/v1/user/token/create", nil)
	r.Header.Set("Authorization", "Bearer "+signedIn.Token)
	w := httptest.NewRecorder()
	auth := middleware.NewAuthMiddleware(s.Config.Auth.AccessSecret).WithSessionLookup(s.UserModel.FindSessionByID)
	auth.Handle(func(w http.ResponseWriter, r *http.Request) {
		self := NewUserProfileLogic(r.Context(), s)
		reactivate, err := self.UserTokenSetStatus(&types.UserTokenSetStatusReq{Id: pat.Id, Status: model.StatusEnable})
		require.NoError(t, err)
		require.Equal(t, 403, reactivate.Code)
		next, err := self.UserTokenCreate(&types.UserTokenCreateReq{Name: "new"})
		require.NoError(t, err)
		require.Zero(t, next.Code)
		row, err := s.UserTokenModel.FindByHash(ctx, model.HashPAT(next.Token))
		require.NoError(t, err)
		require.Equal(t, int64(1), row.SessionVersion)
		w.WriteHeader(http.StatusCreated)
	})(w, r)
	require.Equal(t, http.StatusCreated, w.Code)
}

func TestApprovalIsAtomic(t *testing.T) {
	s := accountFixture(t)
	ctx := t.Context()
	id := primitive.NewObjectID()
	_, err := s.MongoDB.Collection(model.UserCollection).InsertOne(ctx, bson.M{"_id": id, "username": "review", "status": "pending"})
	require.NoError(t, err)
	results := make(chan bool, 2)
	for _, decision := range []string{model.StatusEnable, model.StatusDisable} {
		go func() {
			err := s.UserModel.UpdateAccount(ctx, &model.User{Id: id, Status: "pending"}, bson.M{"status": decision})
			if err != nil && err != mongo.ErrNoDocuments {
				t.Errorf("review: %v", err)
			}
			results <- err == nil
		}()
	}
	require.NotEqual(t, <-results, <-results)
}

func TestApprovalRejectsInvalidDecisions(t *testing.T) {
	s := accountFixture(t)
	ctx := managementFixtureContext(t)
	user := &model.User{Username: "pending", Status: "pending", Password: "Example123"}
	require.NoError(t, s.UserModel.Insert(ctx, user))
	approve := NewUserApproveLogic(ctx, s)
	_, err := approve.Approve(&types.UserApproveReq{Id: user.Id.Hex(), Status: "invalid"})
	require.Error(t, err)
	_, err = approve.Approve(&types.UserApproveReq{Id: user.Id.Hex(), Status: model.StatusDisable})
	require.NoError(t, err)
	_, err = approve.Approve(&types.UserApproveReq{Id: user.Id.Hex(), Status: model.StatusEnable})
	require.Error(t, err)
	got, err := s.UserModel.FindByObjectId(ctx, user.Id)
	require.NoError(t, err)
	require.Equal(t, model.StatusDisable, got.Status)
}

func TestRoleEditClearsExplicitEmptyValues(t *testing.T) {
	s := accountFixture(t)
	s.RoleModel = model.NewRoleModel(s.MongoDB)
	ctx := managementFixtureContext(t)
	require.NoError(t, s.RoleModel.Insert(ctx, &model.Role{Name: "operator", DisplayName: "运维", Description: "old", MenuPaths: []string{"/dashboard"}}))
	update := func(body string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/role/update", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		var req types.RoleUpdateReq
		require.NoError(t, httpx.Parse(r, &req))
		current, err := s.RoleModel.FindByName(ctx, req.Name)
		require.NoError(t, err)
		req.Revision = current.EditRevision()
		resp, err := NewRoleUpdateLogic(ctx, s).Update(&req)
		require.NoError(t, err)
		require.Zero(t, resp.Code)
	}
	update(`{"name":"operator","displayName":"运维组"}`)
	role, err := s.RoleModel.FindByName(ctx, "operator")
	require.NoError(t, err)
	require.Equal(t, "old", role.Description)
	require.Len(t, role.MenuPaths, 1)
	update(`{"name":"operator","description":"","menuPaths":[]}`)
	role, err = s.RoleModel.FindByName(ctx, "operator")
	require.NoError(t, err)
	require.Empty(t, role.Description)
	require.Empty(t, role.MenuPaths)
	require.Equal(t, "运维组", role.DisplayName)
}

func TestRoleConcurrentEditsOfLegacyRecord(t *testing.T) {
	s := accountFixture(t)
	s.RoleModel = model.NewRoleModel(s.MongoDB)
	ctx := managementFixtureContext(t)
	id := primitive.NewObjectID()
	_, err := s.MongoDB.Collection(model.RoleCollection).InsertOne(ctx, bson.M{
		"_id": id, "name": "review", "menu_paths": []string{"/legacy", "/dashboard"},
	})
	require.NoError(t, err)
	const writers = 12
	start := make(chan struct{})
	codes := make(chan int, writers)
	for i := range writers {
		go func() {
			<-start
			resp, err := NewRoleUpdateLogic(ctx, s).Update(&types.RoleUpdateReq{
				Name: "review", Revision: "initial", DisplayName: new(fmt.Sprintf("editor-%d", i)),
				MenuPaths: []string{"/legacy", "/dashboard", "/dashboard"},
			})
			if err != nil || resp == nil {
				codes <- -1
				return
			}
			codes <- resp.Code
		}()
	}
	close(start)
	counts := make(map[int]int)
	for range writers {
		counts[<-codes]++
	}
	require.Equal(t, map[int]int{0: 1, 409: writers - 1}, counts)
	current, err := s.RoleModel.FindByName(ctx, "review")
	require.NoError(t, err)
	require.NotNil(t, current)
	require.NotEmpty(t, current.Revision)
	require.NotEqual(t, "initial", current.Revision)
	require.Equal(t, []string{"/dashboard"}, current.MenuPaths)
}

func TestUserStatusAndRoleTransitions(t *testing.T) {
	s := accountFixture(t)
	s.RoleModel = model.NewRoleModel(s.MongoDB)
	ctx := t.Context()
	operator := &model.User{Username: "operator", Role: model.RoleSuperadmin, Password: "Example123", Status: model.StatusEnable}
	require.NoError(t, s.UserModel.Insert(ctx, operator))
	adminCtx := context.WithValue(ctx, middleware.UserIdKey, operator.Id.Hex())
	adminCtx = context.WithValue(adminCtx, middleware.RoleKey, operator.Role)
	update := NewUserUpdateLogic(adminCtx, s)
	for _, req := range []types.UserUpdateReq{
		{Id: operator.Id.Hex(), Username: operator.Username, Status: model.StatusDisable},
		{Id: operator.Id.Hex(), Username: operator.Username, Status: model.StatusEnable, Role: model.RoleUser},
		{Id: "bad", Username: "invalid", Status: model.StatusDisable},
	} {
		resp, err := update.UserUpdate(&req)
		require.NoError(t, err)
		require.Equal(t, 400, resp.Code)
	}
	member := &model.User{Username: "member", Role: model.RoleUser, Password: "Example123", Status: model.StatusEnable}
	require.NoError(t, s.UserModel.Insert(ctx, member))
	old := &model.UserToken{UserId: member.Id, TokenHash: "original"}
	require.NoError(t, s.UserTokenModel.Insert(ctx, old))
	for _, status := range []string{model.StatusDisable, model.StatusEnable} {
		resp, err := update.UserUpdate(&types.UserUpdateReq{Id: member.Id.Hex(), Username: member.Username, Status: status})
		require.NoError(t, err)
		require.Zero(t, resp.Code)
	}
	current, err := s.UserModel.FindByObjectId(ctx, member.Id)
	require.NoError(t, err)
	require.Greater(t, current.SessionVersion, old.SessionVersion)
	require.False(t, old.MatchesOwner(current))
	count, err := s.UserTokenModel.CountByUserId(ctx, member.Id, current.SessionVersion)
	require.NoError(t, err)
	require.Zero(t, count)
}
