package logic

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Opt in with a disposable loopback database. HTTP handlers never listen on a
// socket. Only account and menu models in this test's random database are used.
func TestConsoleAccountMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().SetDirect(true).
		SetHosts([]string{"127.0.0.1:" + port}).SetServerSelectionTimeout(3*time.Second))
	require.NoError(t, err)
	db := client.Database("console_accounts_" + primitive.NewObjectID().Hex())
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		dropErr := db.Drop(cleanup)
		closeErr := client.Disconnect(cleanup)
		require.NoError(t, dropErr)
		require.NoError(t, closeErr)
	}()
	service := &svc.ServiceContext{
		MongoClient: client, MongoDB: db, UserModel: model.NewUserModel(db),
		UserTokenModel: model.NewUserTokenModel(db), RoleModel: model.NewRoleModel(db),
	}
	service.Config.Auth.AccessSecret = primitive.NewObjectID().Hex()
	actor, subject, other := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
	_, err = db.Collection(model.UserCollection).InsertMany(ctx, []any{
		bson.M{"_id": actor, "username": "owner", "role": model.RoleSuperadmin, "status": model.StatusEnable},
		bson.M{"_id": subject, "username": "subject", "role": "delegated", "status": model.StatusEnable,
			"password": "private fixture", "email": "test@example.invalid", "scan_config": "private fixture"},
		bson.M{"_id": other, "username": "legacy", "status": model.StatusEnable},
	})
	require.NoError(t, err)
	_, err = db.Collection(model.RoleCollection).InsertMany(ctx, []any{
		bson.M{"name": "delegated", "is_superadmin": true, "menu_paths": bson.A{"/dashboard", "/user", "/settings-mcp"}},
		bson.M{"name": model.RoleUser, "is_superadmin": true, "menu_paths": bson.A{"/dashboard", "/user", "/settings-role"}},
	})
	require.NoError(t, err)
	admin := context.WithValue(ctx, middleware.UserIdKey, actor.Hex())
	admin = context.WithValue(admin, middleware.RoleKey, model.RoleSuperadmin)
	auth := middleware.NewAuthMiddleware(service.Config.Auth.AccessSecret).WithSessionLookup(service.UserModel.FindSessionByID)
	issue := func(id primitive.ObjectID) string {
		t.Helper()
		user, err := service.UserModel.FindSessionByID(ctx, id)
		require.NoError(t, err)
		require.NotNil(t, user)
		require.Empty(t, user.Password)
		require.Empty(t, user.Email)
		require.Empty(t, user.ScanConfig)
		token, err := NewLoginLogic(ctx, service).generateToken(user, time.Now().Unix(), 600)
		require.NoError(t, err)
		return token
	}
	authenticatedProfile := func(token string) *UserProfileLogic {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/user/token/list", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		var profile *UserProfileLogic
		auth.Handle(func(_ http.ResponseWriter, r *http.Request) {
			profile = NewUserProfileLogic(r.Context(), service)
		})(httptest.NewRecorder(), req)
		require.NotNil(t, profile)
		return profile
	}
	createToken := func(profile *UserProfileLogic) *model.UserToken {
		t.Helper()
		created, err := profile.UserTokenCreate(&types.UserTokenCreateReq{Name: "fixture", Scopes: []string{"user:read"}})
		require.NoError(t, err)
		require.Zero(t, created.Code)
		saved, err := service.UserTokenModel.FindByHash(ctx, model.HashPAT(created.Token))
		require.NoError(t, err)
		require.NotNil(t, saved)
		return saved
	}
	tokenRevoked := func(profile *UserProfileLogic, token *model.UserToken) {
		t.Helper()
		owner, err := service.UserModel.FindSessionByID(ctx, subject)
		require.NoError(t, err)
		require.False(t, token.MatchesOwner(owner))
		list, err := profile.UserTokenList()
		require.NoError(t, err)
		require.Zero(t, list.Code)
		found := false
		for _, item := range list.List {
			if item.Id == token.Id.Hex() {
				found = true
				require.Equal(t, "revoked", item.Status)
			}
		}
		require.True(t, found)
		change, err := profile.UserTokenSetStatus(&types.UserTokenSetStatusReq{Id: token.Id.Hex(), Status: model.StatusEnable})
		require.NoError(t, err)
		require.Equal(t, 403, change.Code)
	}
	check := func(token string, want int, paths ...string) {
		t.Helper()
		for _, path := range paths {
			registered := "/api/v1/" + path
			called := false
			handler := auth.Handle(middleware.ConsoleAccess(http.MethodPost, registered, service.ConsoleRole, false,
				func(w http.ResponseWriter, _ *http.Request) {
					called = true
					w.WriteHeader(http.StatusNoContent)
				}))
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, registered, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			response := httptest.NewRecorder()
			handler(response, req)
			require.Equal(t, want, response.Code, path)
			require.Equal(t, want == http.StatusNoContent, called, path)
		}
	}
	menus := func(role string, wantAdmin bool, want ...string) {
		t.Helper()
		result, err := NewRoleSyncMenusLogic(context.WithValue(ctx, middleware.RoleKey, role), service).SyncMenus()
		require.NoError(t, err)
		require.Zero(t, result.Code)
		require.Equal(t, wantAdmin, result.IsAdmin)
		require.ElementsMatch(t, want, result.MenuPaths)
	}
	otherSession, original := issue(other), issue(subject)
	t.Run("console menu and session matrix", func(t *testing.T) {
		const inventory = "/asset-management/space-search"
		for _, fixture := range []struct {
			role                            string
			menus                           []string
			inventory, config, write, admin int
		}{
			{"empty", []string{}, 403, 403, 403, 403},
			{"limited", []string{"/space-engine/online-search"}, 403, 204, 403, 403},
			{"reader", []string{inventory, "/space-engine/api-config", "/settings-notify", "/ai-config"}, 204, 204, 403, 403},
			{model.RoleAdmin, model.MenuPathList(), 204, 204, 204, 204},
		} {
			_, err := db.Collection(model.RoleCollection).InsertOne(ctx, model.Role{Name: fixture.role, MenuPaths: fixture.menus})
			require.NoError(t, err)
			id := primitive.NewObjectID()
			password := "Original1" + primitive.NewObjectID().Hex()
			hash, err := model.HashPassword(password)
			require.NoError(t, err)
			_, err = db.Collection(model.UserCollection).InsertOne(ctx, model.User{
				Id: id, Username: fixture.role, Role: fixture.role, Status: model.StatusEnable, Password: hash,
			})
			require.NoError(t, err)
			token := issue(id)
			check(token, fixture.inventory, "asset/list", "asset/history")
			check(token, fixture.config, "onlineapi/config/list")
			check(token, fixture.write, "asset/batchDelete", "vul/clear/review", "onlineapi/config/save")
			check(token, fixture.admin, "notify/config/list", "notify/config/save", "ai/config/get", "ai/config/save", "mcp/config/get")
			if fixture.role == model.RoleAdmin {
				res, err := authenticatedProfile(token).UserPasswordChange(&types.UserPasswordChangeReq{
					OldPassword: password, NewPassword: "Changed2" + primitive.NewObjectID().Hex(),
				})
				require.NoError(t, err)
				require.Zero(t, res.Code)
				check(token, 401, "mcp/config/get", "notify/config/save", "user/profile/get")
				check(issue(id), 204, "mcp/config/get", "notify/config/save")
				check(otherSession, 204, "user/profile/get")
			}
		}
	})
	menus("delegated", true, "/dashboard", "/user")
	menus(model.RoleUser, false, "/dashboard")
	menus("missing", false)
	menus(model.RoleSuperadmin, true, model.MenuPathList()...)
	check(otherSession, 403, "user/list", "user/update")
	check(original, 204, "user/list", "user/update")

	// An edit on another API instance must take effect on the next request.
	enabled := false
	edit := types.RoleUpdateReq{Name: "delegated", Revision: "initial", IsSuperadmin: &enabled}
	result, err := NewRoleUpdateLogic(admin, service).Update(&edit)
	require.NoError(t, err)
	require.Zero(t, result.Code)
	enabled = true
	result, err = NewRoleUpdateLogic(admin, service).Update(&edit)
	require.NoError(t, err)
	require.Equal(t, 409, result.Code)
	menus("delegated", false, "/dashboard")
	check(original, 403, "user/list", "user/update")
	check(original, 204, "dashboard/summary")

	update := func(role, status string) {
		t.Helper()
		res, err := NewUserUpdateLogic(admin, service).UserUpdate(&types.UserUpdateReq{
			Id: subject.Hex(), Username: "subject", Role: role, Status: status,
		})
		require.NoError(t, err)
		require.Zero(t, res.Code)
	}
	revoked := func(token string) {
		t.Helper()
		check(token, 401, "user/profile/get", "user/profile/update")
		check(otherSession, 204, "user/profile/get", "dashboard/summary")
	}
	initialProfile := authenticatedProfile(original)
	legacyToken := createToken(initialProfile)
	require.Zero(t, legacyToken.SessionVersion)
	update(model.RoleUser, model.StatusEnable)
	revoked(original)
	update("delegated", model.StatusEnable)
	revoked(original)
	current := issue(subject)
	check(current, 204, "user/profile/get")
	profile := authenticatedProfile(current)
	tokenRevoked(profile, legacyToken)
	afterRole := createToken(profile)
	require.Positive(t, afterRole.SessionVersion)
	// An issuance already in progress at rotation must not inherit the new version.
	tokenRevoked(profile, createToken(initialProfile))
	update("delegated", model.StatusDisable)
	revoked(current)
	update("delegated", model.StatusEnable)
	revoked(current)

	current = issue(subject)
	profile = authenticatedProfile(current)
	tokenRevoked(profile, afterRole)
	pat := createToken(profile)
	count, err := service.UserTokenModel.CountByUserId(ctx, subject, pat.SessionVersion)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	result, err = NewUserResetPasswordLogic(admin, service).UserResetPassword(&types.UserResetPasswordReq{
		Id: subject.Hex(), NewPassword: "Fixture1" + primitive.NewObjectID().Hex(),
	})
	require.NoError(t, err)
	require.Zero(t, result.Code)
	revoked(current)
	saved, err := service.UserTokenModel.FindByIdAndUserId(ctx, pat.Id, subject)
	require.NoError(t, err)
	require.NotNil(t, saved)
	require.Equal(t, model.StatusDisable, saved.Status)

	current = issue(subject)
	tokenRevoked(authenticatedProfile(current), pat)
	result, err = NewUserDeleteLogic(admin, service).UserDelete(&types.UserDeleteReq{Id: subject.Hex()})
	require.NoError(t, err)
	require.Zero(t, result.Code)
	revoked(current)
}

// The account update and the token status cleanup are separate writes. Insert
// a new session's token through another client exactly between these writes.
func TestAccountTokenRotationMongo(t *testing.T) {
	for _, action := range []string{"profile", "reset"} {
		t.Run(action, func(t *testing.T) {
			ctx, db := disposableReportDatabase(t)
			users := model.NewUserModel(db)
			owner, other := primitive.NewObjectID(), primitive.NewObjectID()
			before := int64(0)
			if action == "reset" {
				before = 3
			}
			password := "Fixture1" + primitive.NewObjectID().Hex()
			hash, err := model.HashPassword(password)
			require.NoError(t, err)
			_, err = db.Collection(model.UserCollection).InsertOne(ctx, model.User{
				Id: owner, Username: "fixture", Role: model.RoleUser, Status: model.StatusEnable,
				Password: hash, SessionVersion: before,
			})
			require.NoError(t, err)
			store := model.NewUserTokenModel(db)
			insert := func(user primitive.ObjectID, version int64) *model.UserToken {
				token := &model.UserToken{UserId: user, SessionVersion: version, TokenHash: primitive.NewObjectID().Hex()}
				require.NoError(t, store.Insert(ctx, token))
				return token
			}
			legacy := insert(owner, 0)
			_, err = store.Collection().UpdateByID(ctx, legacy.Id, bson.M{"$unset": bson.M{"session_version": 1}})
			require.NoError(t, err)
			old := insert(owner, before)
			unrelated := insert(other, before)
			var fresh *model.UserToken
			monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
				if e.CommandName == "update" && e.DatabaseName == db.Name() && e.Command.Lookup("update").StringValue() == "user_tokens" && fresh == nil {
					account, err := users.FindSessionByID(ctx, owner)
					require.NoError(t, err)
					require.NotNil(t, account)
					require.Equal(t, before+1, account.SessionVersion)
					fresh = insert(owner, account.SessionVersion)
				}
			}}
			client, err := mongo.Connect(ctx, options.Client().SetDirect(true).SetMonitor(monitor).
				SetHosts([]string{"127.0.0.1:" + testdb.Port(t)}).SetServerSelectionTimeout(3*time.Second))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, client.Disconnect(ctx)) })
			service := &svc.ServiceContext{UserModel: users, UserTokenModel: model.NewUserTokenModel(client.Database(db.Name()))}
			session := context.WithValue(ctx, middleware.UserIdKey, owner.Hex())
			session = context.WithValue(session, middleware.ContextKey("sessionVersion"), before)
			next := "Changed2" + primitive.NewObjectID().Hex()
			if action == "profile" {
				result, err := NewUserProfileLogic(session, service).UserPasswordChange(&types.UserPasswordChangeReq{
					OldPassword: password, NewPassword: next,
				})
				require.NoError(t, err)
				require.Zero(t, result.Code)
				require.True(t, result.MustReLogin)
			} else {
				result, err := NewUserResetPasswordLogic(session, service).UserResetPassword(&types.UserResetPasswordReq{
					Id: owner.Hex(), OldPassword: password, NewPassword: next,
				})
				require.NoError(t, err)
				require.Zero(t, result.Code)
			}
			require.NotNil(t, fresh)
			for token, want := range map[*model.UserToken]string{
				legacy: model.StatusDisable, old: model.StatusDisable, unrelated: model.StatusEnable, fresh: model.StatusEnable,
			} {
				saved, err := store.FindByIdAndUserId(ctx, token.Id, token.UserId)
				require.NoError(t, err)
				require.NotNil(t, saved)
				require.Equal(t, want, saved.Status, "token version %d", token.SessionVersion)
			}
		})
	}
}

func TestAccountAdminGuardMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	users := db.Collection(model.UserCollection)
	makeUser := func(role string) model.User {
		id := primitive.NewObjectID()
		return model.User{Id: id, Username: "fixture-" + id.Hex(), Role: role, Status: model.StatusEnable}
	}
	first := makeUser(model.RoleSuperadmin)
	second := makeUser(model.RoleSuperadmin)
	regular := makeUser(model.RoleAdmin)
	_, err := users.InsertMany(ctx, []any{first, second, regular})
	require.NoError(t, err)

	// Two independent clients must both mark their own candidate before either
	// checks the other. A process-local mutex cannot provide this guarantee.
	ready := make(chan struct{}, 2)
	proceed := make(chan struct{})
	monitor := &event.CommandMonitor{Started: func(ctx context.Context, e *event.CommandStartedEvent) {
		if e.CommandName == "aggregate" && e.DatabaseName == db.Name() {
			select {
			case ready <- struct{}{}:
			case <-ctx.Done():
				return
			}
			select {
			case <-proceed:
			case <-ctx.Done():
			}
		}
	}}
	outcome := make(chan error, 2)
	for _, target := range []*model.User{&first, &second} {
		c, err := mongo.Connect(ctx, options.Client().SetDirect(true).SetMonitor(monitor).
			SetHosts([]string{"127.0.0.1:" + testdb.Port(t)}).SetServerSelectionTimeout(3*time.Second))
		require.NoError(t, err)
		t.Cleanup(func() { _ = c.Disconnect(context.Background()) })
		store := model.NewUserModel(c.Database(db.Name()))
		go func() { outcome <- store.DeleteAccount(ctx, target) }()
	}
	for range 2 {
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			close(proceed)
			t.Fatal("concurrent administrator checks did not reach the database")
		}
	}
	close(proceed)
	for range 2 {
		err := <-outcome
		if err != nil {
			require.ErrorIs(t, err, model.ErrLastAdministrator)
		}
	}
	n, err := users.CountDocuments(ctx, bson.M{"role": model.RoleSuperadmin})
	require.NoError(t, err)
	require.Positive(t, n)
	n, err = users.CountDocuments(ctx, bson.M{"admin_removal": bson.M{"$exists": true}})
	require.NoError(t, err)
	require.Zero(t, n)

	store := model.NewUserModel(db)
	var survivor model.User
	require.NoError(t, users.FindOne(ctx, bson.M{"role": model.RoleSuperadmin}).Decode(&survivor))
	if err := store.DeleteAccount(ctx, &survivor); err == nil {
		require.NoError(t, users.FindOne(ctx, bson.M{"role": model.RoleSuperadmin}).Decode(&survivor))
	} else {
		require.ErrorIs(t, err, model.ErrLastAdministrator)
	}
	require.ErrorIs(t, store.DeleteAccount(ctx, &survivor), model.ErrLastAdministrator)
	// An interrupted removal cannot permanently prevent legitimate changes.
	old := primitive.NewObjectIDFromTimestamp(time.Now().Add(-10 * time.Minute))
	_, err = users.UpdateByID(ctx, survivor.Id, bson.M{"$set": bson.M{"admin_removal": old}})
	require.NoError(t, err)
	require.NoError(t, store.DeleteAccount(ctx, &regular))
	n, err = users.CountDocuments(ctx, bson.M{"_id": survivor.Id, "admin_removal": nil})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
}
