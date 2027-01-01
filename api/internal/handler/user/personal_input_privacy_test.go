package user

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestPersonalEmptyRequestBoundary(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	id := primitive.NewObjectID()
	account := bson.D{
		{Key: "_id", Value: id}, {Key: "role", Value: model.RoleSuperadmin},
		{Key: "status", Value: model.StatusEnable}, {Key: "onboarding_done", Value: true},
	}
	read := mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch, account)
	write := mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1})
	for _, route := range []struct {
		path    string
		handler func(*svc.ServiceContext) http.HandlerFunc
		mock    bson.D
	}{
		{"profile/get", UserProfileGetHandler, read},
		{"onboarding/status", UserOnboardingStatusHandler, read},
		{"onboarding/complete", UserOnboardingCompleteHandler, write},
		{"token/scopes", UserTokenScopeListHandler, nil},
	} {
		mt.Run(route.path, func(mt *mtest.T) {
			ctx := context.WithValue(mt.Context(), middleware.UserIdKey, id.Hex())
			ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
			handle := route.handler(&svc.ServiceContext{UserModel: model.NewUserModel(mt.DB)})
			post := func(query, body, media string, code int) {
				mt.Helper()
				r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/user/"+route.path+query, strings.NewReader(body))
				if media != "" {
					r.Header.Set("Content-Type", media)
				}
				r.ContentLength = -1
				w := httptest.NewRecorder()
				handle(w, r)
				require.Equal(mt, http.StatusOK, w.Code)
				require.False(mt, strings.Contains(w.Body.String(), "private-fixture"))
				var reply struct {
					Code *int
					Msg  string
				}
				require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &reply))
				require.NotNil(mt, reply.Code)
				require.Equal(mt, code, *reply.Code)
				require.NotEmpty(mt, reply.Msg)
			}
			// Both the web client (no body) and existing JSON clients are valid.
			for _, tc := range []struct{ body, media string }{
				{"", ""}, {"{}", "application/json"}, {" { }\n", "application/json; charset=utf-8"},
			} {
				if route.mock != nil {
					mt.AddMockResponses(route.mock)
				}
				post("", tc.body, tc.media, 0)
			}
			mt.ClearEvents()
			for _, query := range []string{"?", "?userId=private-fixture", "?id=%"} {
				post(query, "", "", 400)
			}
			post("", "{}", "text/plain", 400)
			post("", "{}"+strings.Repeat(" ", 64<<10), "application/json", 400)
			for _, body := range []string{`{"id":"private-fixture"}`, `{"done":false}`, "null", "[]", "{", "{} {}"} {
				post("", body, "application/json", 400)
			}
			require.Empty(mt, mt.GetAllStartedEvents(), "rejected input reached the account store")
		})
	}
}
