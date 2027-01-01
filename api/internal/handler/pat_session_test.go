package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/api/internal/handler/user"
	"cscan/api/internal/logic"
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

func TestPATSessionLookup(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name           string
		token, account int64
		want           int
	}{
		{"legacy", 0, 0, 204}, {"current", 3, 3, 204},
		{"old account version", 3, 4, 401}, {"legacy after rotation", 0, 1, 401},
		{"inconsistent version", 4, 3, 401}, {"invalid version", -1, -1, 401},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			mt.AddMockResponses(mtest.CreateSuccessResponse())
			s := &svc.ServiceContext{UserModel: model.NewUserModel(mt.DB), UserTokenModel: model.NewUserTokenModel(mt.DB)}
			mt.ClearMockResponses()
			mt.ClearEvents()
			id := primitive.NewObjectID()
			token := bson.D{
				{Key: "_id", Value: primitive.NewObjectID()}, {Key: "user_id", Value: id},
				{Key: "status", Value: model.StatusEnable}, {Key: "scopes", Value: bson.A{"user:read"}},
			}
			account := bson.D{{Key: "_id", Value: id}, {Key: "status", Value: model.StatusEnable}}
			if tc.token != 0 {
				token = append(token, bson.E{Key: "session_version", Value: tc.token})
			}
			if tc.account != 0 {
				account = append(account, bson.E{Key: "session_version", Value: tc.account})
			}
			mt.AddMockResponses(
				mtest.CreateCursorResponse(0, "test.user_tokens", mtest.FirstBatch, token),
				mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch, account),
			)
			auth := middleware.NewAuthMiddleware("test-only").WithPAT(lookupPersonalToken(s), nil, s.UserModel)
			const path = "/api/v1/user/profile/get"
			called := false
			handler := auth.Handle(middleware.ConsoleAccess(http.MethodPost, path, s.ConsoleRole, false,
				func(w http.ResponseWriter, r *http.Request) {
					called = true
					require.Equal(mt, model.RoleUser, middleware.GetRole(r.Context()))
					w.WriteHeader(http.StatusNoContent)
				}))
			request := httptest.NewRequest(http.MethodPost, path, nil)
			request.Header.Set("Authorization", "Bearer cscan_pat_synthetic")
			w := httptest.NewRecorder()
			handler(w, request)
			require.Equal(mt, tc.want, w.Code)
			require.Equal(mt, tc.want == 204, called)
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, 2)
			projection := events[1].Command.Lookup("projection").Document()
			require.EqualValues(mt, 1, projection.Lookup("session_version").AsInt64())
			require.NotContains(mt, projection.String(), "password")
		})
	}
}

// Continue past the permission check into the profile handler. The account
// and the personal token can both change between these two reads.
func TestPATProfileRead(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name                    string
		version, profileVersion int64
		revoked                 bool
		want                    int
	}{
		{"legacy", 0, 0, false, 0},
		{"current", 3, 3, false, 0},
		{"changed legacy account", 0, 1, false, 401},
		{"changed account", 3, 4, false, 401},
		{"revoked after authorization", 3, 3, true, 401},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			mt.AddMockResponses(mtest.CreateSuccessResponse())
			service := &svc.ServiceContext{UserModel: model.NewUserModel(mt.DB), UserTokenModel: model.NewUserTokenModel(mt.DB)}
			mt.ClearMockResponses()
			mt.ClearEvents()
			id := primitive.NewObjectID()
			token := bson.D{
				{Key: "_id", Value: primitive.NewObjectID()}, {Key: "user_id", Value: id},
				{Key: "status", Value: model.StatusEnable}, {Key: "scopes", Value: bson.A{"user:read"}},
			}
			account := bson.D{{Key: "_id", Value: id}, {Key: "status", Value: model.StatusEnable}}
			profile := bson.D{{Key: "_id", Value: id}, {Key: "status", Value: model.StatusEnable},
				{Key: "username", Value: "member"}, {Key: "email", Value: "member@example.invalid"}}
			if tc.version != 0 {
				token = append(token, bson.E{Key: "session_version", Value: tc.version})
				account = append(account, bson.E{Key: "session_version", Value: tc.version})
			}
			if tc.profileVersion != 0 {
				profile = append(profile, bson.E{Key: "session_version", Value: tc.profileVersion})
			}
			confirmed := mtest.CreateCursorResponse(0, "test.user_tokens", mtest.FirstBatch, token)
			if tc.revoked {
				confirmed = mtest.CreateCursorResponse(0, "test.user_tokens", mtest.FirstBatch)
			}
			mt.AddMockResponses(
				mtest.CreateCursorResponse(0, "test.user_tokens", mtest.FirstBatch, token),
				mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch, account),
				mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch, profile), confirmed,
			)
			auth := middleware.NewAuthMiddleware("test-only").WithPAT(lookupPersonalToken(service), nil, service.UserModel)
			const path = "/api/v1/user/profile/get"
			handler := auth.Handle(middleware.ConsoleAccess(http.MethodPost, path, service.ConsoleRole, false,
				user.UserProfileGetHandler(service)))
			req := httptest.NewRequest(http.MethodPost, path, nil)
			req.Header.Set("Authorization", "Bearer cscan_pat_synthetic")
			w := httptest.NewRecorder()
			handler(w, req)
			require.Equal(mt, http.StatusOK, w.Code)
			var got types.UserProfileGetResp
			require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &got))
			require.Equal(mt, tc.want, got.Code)
			if tc.want == 0 {
				require.Equal(mt, id.Hex(), got.Id)
				require.Equal(mt, "member@example.invalid", got.Email)
			} else {
				require.Empty(mt, got.Id)
				require.Empty(mt, got.Username)
				require.Empty(mt, got.Email)
			}
			require.Len(mt, mt.GetAllStartedEvents(), 4)
		})
	}
}

// Check only the management read models against a disposable loopback database.
// No live service or client requests are used.
func TestPATSessionMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().SetDirect(true).
		SetHosts([]string{"127.0.0.1:" + port}).SetServerSelectionTimeout(3*time.Second))
	require.NoError(t, err)
	db := client.Database("pat_versions_" + primitive.NewObjectID().Hex())
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		dropErr := db.Drop(cleanup)
		closeErr := client.Disconnect(cleanup)
		require.NoError(t, dropErr)
		require.NoError(t, closeErr)
	}()
	s := &svc.ServiceContext{MongoDB: db, UserModel: model.NewUserModel(db), UserTokenModel: model.NewUserTokenModel(db)}
	actor := &model.User{Id: primitive.NewObjectID(), Role: model.RoleSuperadmin, Username: "owner", Status: model.StatusEnable}
	other := &model.User{Id: primitive.NewObjectID(), Role: model.RoleAdmin, Username: "other", Status: model.StatusEnable, SessionVersion: 2}
	_, err = db.Collection(model.UserCollection).InsertMany(ctx, []any{actor, other})
	require.NoError(t, err)
	org := primitive.NewObjectID()
	_, err = db.Collection("organization").InsertOne(ctx, bson.M{"_id": org, "name": "fixture", "status": model.StatusEnable})
	require.NoError(t, err)
	for _, row := range []struct {
		name    string
		owner   primitive.ObjectID
		version int64
	}{
		{"legacy", actor.Id, 0}, {"current", other.Id, 2}, {"revoked", other.Id, 1},
		{"deleted owner", primitive.NewObjectID(), 0},
	} {
		require.NoError(t, s.UserTokenModel.Insert(ctx, &model.UserToken{
			UserId: row.owner, Name: row.name, SessionVersion: row.version, TokenHash: primitive.NewObjectID().Hex(),
			Scopes: []string{model.MCPScope}, MCPOrgIDs: []string{org.Hex()},
		}))
	}
	// The server freezes pre-upgrade keys before mounting management routes.
	require.NoError(t, model.FreezeLegacyMCPGrants(ctx, db))
	ctx = context.WithValue(ctx, middleware.UserIdKey, actor.Id.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, actor.Role)
	check := func(otherActive bool, count int64) {
		t.Helper()
		rows, err := logic.ListMCPClients(ctx, s, actor, logic.MCPClientsRequest{Page: 1, PageSize: 10})
		require.NoError(t, err)
		require.Zero(t, rows.Code)
		require.Len(t, rows.List, 4)
		for _, row := range rows.List {
			active := row.Name == "legacy" || (row.Name == "current" && otherActive)
			require.Equal(t, active, row.Status == model.StatusEnable, row.Name)
			require.Equal(t, row.Name == "legacy", row.CanEdit, row.Name)
		}
		totals, err := listMCPScopes(ctx, s, actor, scopeQuery{mcpPage: mcpPage{Page: 1, Size: 10}})
		require.NoError(t, err)
		require.Zero(t, totals.Code)
		require.Len(t, totals.List, 1)
		require.EqualValues(t, 4, totals.List[0].Clients)
		require.Equal(t, count, totals.List[0].Active)
	}
	check(true, 2)
	require.NoError(t, s.UserModel.UpdateAccount(ctx, other, bson.M{"status": model.StatusDisable}))
	check(false, 1)
}
