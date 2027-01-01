package user

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRejectedAPIScopePrivacy(t *testing.T) {
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, primitive.NewObjectID().Hex())
	service := &svc.ServiceContext{}
	for _, route := range []struct {
		action string
		handle http.HandlerFunc
	}{
		{"create", UserTokenCreateHandler(service)},
		{"preview", UserTokenGrantHandler(service, true)},
		{"issue", UserTokenGrantHandler(service, false)},
	} {
		t.Run(route.action, func(t *testing.T) {
			for _, scope := range []string{"token=private-fixture", "invalid\nprivate-fixture", "private-fixture:read"} {
				req := bson.M{"name": "review", "scopes": []string{"user:read", scope}, "expiresAt": 0}
				if route.action != "create" {
					req["kind"], req["resourceMode"], req["expiresType"] = "api", "account", "permanent"
				}
				body, err := json.Marshal(req)
				require.NoError(t, err)
				r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/user/token/"+route.action, bytes.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				route.handle(w, r)
				require.Equal(t, http.StatusOK, w.Code)
				require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
				require.False(t, strings.Contains(w.Body.String(), "private-fixture"), "rejected scope reflected in response")
				var reply struct {
					Code           *int
					Msg, Id, Token string
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
				require.NotNil(t, reply.Code)
				require.Equal(t, 400, *reply.Code)
				require.NotEmpty(t, reply.Msg)
				require.Equal(t, -1, strings.IndexFunc(reply.Msg, unicode.IsControl))
				require.Empty(t, reply.Id)
				require.Empty(t, reply.Token)
			}
		})
	}
}
