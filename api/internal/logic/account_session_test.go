package logic

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/response"

	"github.com/golang-jwt/jwt/v4"
	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestAccountStoreFailure(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("unavailable", func(mt *mtest.T) {
		store := model.NewUserModel(mt.DB)
		outage := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private-storage-detail"})
		mt.AddMockResponses(outage, outage)
		account, ok, err := store.VerifyPassword(mt.Context(), "fixture", "")
		require.Error(mt, err)
		require.False(mt, ok)
		require.Nil(mt, account)

		service := &svc.ServiceContext{UserModel: store}
		reply, err := NewLoginLogic(mt.Context(), service).Login(&types.LoginReq{Username: "fixture"})
		require.ErrorIs(mt, err, ErrAuthServiceUnavailable)
		require.NotContains(mt, err.Error(), "private-storage-detail")
		require.Nil(mt, reply)
		require.Len(mt, mt.GetAllStartedEvents(), 2)
	})
	mt.Run("missing", func(mt *mtest.T) {
		ns := mt.DB.Name() + "." + model.UserCollection
		mt.AddMockResponses(mtest.CreateCursorResponse(0, ns, mtest.FirstBatch))
		service := &svc.ServiceContext{UserModel: model.NewUserModel(mt.DB)}
		reply, err := NewLoginLogic(mt.Context(), service).Login(&types.LoginReq{Username: "fixture"})
		require.NoError(mt, err)
		require.Equal(mt, http.StatusUnauthorized, reply.Code)
	})
}

// Exercise the login issuer and the middleware together, without a server.
func TestSessionRevocation(t *testing.T) {
	service := &svc.ServiceContext{}
	service.Config.Auth.AccessSecret = "session-unit-fixture"
	issuer := NewLoginLogic(t.Context(), service)
	owner := model.User{Id: primitive.NewObjectID(), Username: "initial", Role: model.RoleAdmin, Status: model.StatusEnable, SessionVersion: 3}
	other := model.User{Id: primitive.NewObjectID(), Username: "other", Status: model.StatusEnable}
	now := time.Now().Unix()
	token, err := issuer.generateToken(&owner, now, 600)
	require.NoError(t, err)
	current := owner
	current.Username = "current"
	accounts := map[primitive.ObjectID]*model.User{owner.Id: &current, other.Id: &other}
	var readErr error
	auth := middleware.NewAuthMiddleware(service.Config.Auth.AccessSecret)
	handler := auth.Handle(func(w http.ResponseWriter, r *http.Request) {
		id, err := primitive.ObjectIDFromHex(middleware.GetUserId(r.Context()))
		require.NoError(t, err)
		account := accounts[id]
		require.NotNil(t, account)
		require.Equal(t, account.Username, middleware.GetUsername(r.Context()))
		require.Equal(t, account.EffectiveRole(), middleware.GetRole(r.Context()))
		w.WriteHeader(http.StatusNoContent)
	})
	check := func(value string, want int) {
		t.Helper()
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			req := httptest.NewRequest(method, "/", nil)
			req.Header.Set("Authorization", "Bearer "+value)
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			require.Equal(t, want, res.Code)
		}
	}
	check(token, http.StatusServiceUnavailable)
	auth.WithSessionLookup(func(ctx context.Context, id primitive.ObjectID) (*model.User, error) {
		_, hasDeadline := ctx.Deadline()
		require.True(t, hasDeadline)
		return accounts[id], readErr
	})
	check(token, http.StatusNoContent)
	readErr = context.DeadlineExceeded
	check(token, http.StatusServiceUnavailable)
	readErr = nil
	current.Status = model.StatusDisable
	check(token, http.StatusUnauthorized)
	current.Status = "pending"
	check(token, http.StatusUnauthorized)
	current.Status = model.StatusEnable
	current.Role = model.RoleUser
	check(token, http.StatusUnauthorized)
	current.Role = owner.Role
	current.SessionVersion++
	check(token, http.StatusUnauthorized)
	renewed, err := issuer.generateToken(&current, now, 600)
	require.NoError(t, err)
	check(renewed, http.StatusNoContent)
	delete(accounts, owner.Id)
	check(renewed, http.StatusUnauthorized)

	// An unchanged pre-upgrade account remains usable until its first revocation.
	legacy, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"userId": other.Id.Hex(), "role": model.RoleUser, "iat": now, "exp": now + 600,
	}).SignedString([]byte(service.Config.Auth.AccessSecret))
	require.NoError(t, err)
	check(legacy, http.StatusNoContent)
	other.SessionVersion++
	check(legacy, http.StatusUnauthorized)
}

func TestAccountProtection(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	actor := primitive.NewObjectID()
	target := primitive.NewObjectID()
	for _, tc := range []struct {
		name, actorRole, targetRole string
		id                          primitive.ObjectID
		others                      int
		code                        int
	}{
		{"self", model.RoleAdmin, model.RoleAdmin, actor, -1, 400},
		{"protected root", model.RoleAdmin, model.RoleSuperadmin, target, -1, 403},
		{"last root", model.RoleSuperadmin, model.RoleSuperadmin, target, 0, 400},
		{"last administrator", model.RoleAdmin, model.RoleAdmin, target, 0, 400},
		{"another administrator remains", model.RoleSuperadmin, model.RoleAdmin, target, 1, 0},
		{"normal removal", model.RoleAdmin, model.RoleUser, target, -1, 0},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx := context.WithValue(mt.Context(), middleware.UserIdKey, actor.Hex())
			ctx = context.WithValue(ctx, middleware.RoleKey, tc.actorRole)
			s := &svc.ServiceContext{UserModel: model.NewUserModel(mt.DB), RoleModel: model.NewRoleModel(mt.DB)}
			ns := mt.DB.Name() + "." + model.UserCollection
			mt.AddMockResponses(mtest.CreateCursorResponse(0, ns, mtest.FirstBatch, bson.D{
				{Key: "_id", Value: tc.id}, {Key: "username", Value: "fixture"},
				{Key: "status", Value: model.StatusEnable}, {Key: "role", Value: tc.targetRole},
			}))
			if tc.actorRole == model.RoleAdmin && tc.id != actor {
				for _, name := range []string{tc.actorRole, tc.targetRole} {
					if name == model.RoleSuperadmin {
						continue
					}
					mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.role", mtest.FirstBatch, bson.D{
						{Key: "name", Value: name}, {Key: "menu_paths", Value: model.MenuPathList()},
					}))
				}
			}
			if tc.others >= 0 {
				ok := mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1})
				mt.AddMockResponses(ok, mtest.CreateCursorResponse(0, ns, mtest.FirstBatch, bson.D{{Key: "n", Value: tc.others}}))
				if tc.others == 0 {
					mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0}), ok)
				}
			}
			if tc.code == 0 {
				mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}))
			}
			resp, err := NewUserDeleteLogic(ctx, s).UserDelete(&types.UserDeleteReq{Id: tc.id.Hex()})
			require.NoError(mt, err)
			require.Equal(mt, tc.code, resp.Code)
			for _, event := range mt.GetAllStartedEvents() {
				if tc.code != 0 {
					require.NotEqual(mt, "delete", event.CommandName)
				}
				if event.CommandName == "aggregate" {
					filter := event.Command.Lookup("pipeline", "0", "$match")
					require.Equal(mt, model.StatusEnable, filter.Document().Lookup("status").StringValue())
					require.Equal(mt, tc.id, filter.Document().Lookup("_id", "$ne").ObjectID())
					require.Equal(mt, bson.TypeNull, filter.Document().Lookup("admin_removal").Type)
				}
			}
		})
	}
}

func TestAccountBoundaries(t *testing.T) {
	service := &svc.ServiceContext{}
	ctx := t.Context()
	for _, request := range []types.UserCreateReq{
		{Username: "  ", Status: model.StatusEnable},
		{Username: "fixture", Status: "unrecognized"},
		{Username: "fixture", Status: model.StatusEnable, Role: model.RoleSuperadmin},
	} {
		resp, err := NewUserCreateLogic(ctx, service).UserCreate(&request)
		require.NoError(t, err)
		require.Equal(t, 400, resp.Code)
	}
	require.Equal(t, 400, accountChangeDenied(ctx, service, nil, model.RoleSuperadmin).Code)
	_, err := NewUserRegisterLogic(ctx, service).Register(&types.RegisterReq{Username: "  "})
	require.Error(t, err)
	_, err = NewUserApproveLogic(ctx, service).Approve(&types.UserApproveReq{Id: primitive.NewObjectID().Hex(), Status: "invalid"})
	require.Error(t, err)
	email, phone := "  name@example.invalid  ", " +1 (234) 567-8900 "
	req := &types.UserProfileUpdateReq{Username: " demo ", Email: &email, Phone: &phone}
	require.NoError(t, normalizeProfile(req))
	require.Equal(t, "demo", req.Username)
	require.Equal(t, "name@example.invalid", *req.Email)
	require.Equal(t, "+1 (234) 567-8900", *req.Phone)
	for _, address := range []string{"invalid", strings.Repeat("a", 251) + "@demo.invalid"} {
		require.Error(t, normalizeProfile(&types.UserProfileUpdateReq{Email: &address}))
	}
	for _, number := range []string{"abc", "123456", "1234567890123456", "1234567" + strings.Repeat("-", 28)} {
		require.Error(t, normalizeProfile(&types.UserProfileUpdateReq{Phone: &number}))
	}
	clear := "  "
	req = &types.UserProfileUpdateReq{Phone: &clear}
	require.NoError(t, normalizeProfile(req))
	require.Empty(t, *req.Phone)
	require.Nil(t, req.Email)
	require.True(t, validAvatar("/static/avatars/example-1.webp"))
	require.False(t, validAvatar("/static/avatars/example.txt"))
	require.False(t, validAvatar("/other/example.png"))
}

func TestAccountLogPrivacy(t *testing.T) {
	var logs bytes.Buffer
	original := logx.Reset()
	defer logx.SetWriter(original)
	logx.SetWriter(logx.NewWriter(&logs))
	const marker = "synthetic-private-account-data"
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("failed login and role lookup", func(mt *mtest.T) {
		s := &svc.ServiceContext{UserModel: model.NewUserModel(mt.DB), RoleModel: model.NewRoleModel(mt.DB)}
		failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: marker})
		mt.AddMockResponses(failure, failure)
		_, err := NewLoginLogic(mt.Context(), s).Login(&types.LoginReq{Username: marker, Password: marker})
		require.ErrorIs(mt, err, ErrAuthServiceUnavailable)
		_, err = NewRoleListLogic(mt.Context(), s).List()
		require.Error(mt, err)
		recorder := httptest.NewRecorder()
		response.Error(recorder, err)
		require.NotContains(mt, recorder.Body.String(), marker)
	})
	require.Contains(t, logs.String(), "login verify failed")
	require.Contains(t, logs.String(), "查询角色列表失败")
	require.Contains(t, logs.String(), "internal error")
	require.NotContains(t, logs.String(), marker)
}
