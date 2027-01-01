package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/golang-jwt/jwt/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestSessionSigningMethodPolicy(t *testing.T) {
	user := model.User{Id: primitive.NewObjectID(), Role: model.RoleUser, Status: model.StatusEnable}
	claims := sessionClaims{
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
		UserID:           user.Id.Hex(), Role: user.Role,
	}
	for _, tc := range []struct {
		method jwt.SigningMethod
		status int
	}{
		{jwt.SigningMethodHS256, http.StatusNoContent},
		{jwt.SigningMethodHS512, http.StatusUnauthorized},
	} {
		t.Run(tc.method.Alg(), func(t *testing.T) {
			lookup := false
			auth := NewAuthMiddleware("session fixture").WithSessionLookup(func(context.Context, primitive.ObjectID) (*model.User, error) {
				lookup = true
				return &user, nil
			})
			token, err := jwt.NewWithClaims(tc.method, claims).SignedString([]byte(auth.AccessSecret))
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			auth.Handle(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})(w, req)
			require.Equal(t, tc.status, w.Code)
			require.Equal(t, tc.status == http.StatusNoContent, lookup)
		})
	}
}

func TestSessionIdentityTypes(t *testing.T) {
	user := model.User{Id: primitive.NewObjectID(), Username: "current", Role: model.RoleUser, Status: model.StatusEnable}
	for _, tc := range []struct {
		field  string
		value  any
		status int
	}{
		{"userId", 42, http.StatusUnauthorized},
		{"role", []string{user.Role}, http.StatusUnauthorized},
		// 用户名只取当前账号记录，旧令牌附带的同名字段不能进入上下文。
		{"username", map[string]string{"name": "untrusted"}, http.StatusNoContent},
	} {
		t.Run(tc.field, func(t *testing.T) {
			claims := jwt.MapClaims{
				"userId": user.Id.Hex(), "role": user.Role, "exp": time.Now().Add(time.Hour).Unix(),
			}
			claims[tc.field] = tc.value
			var lookedUp, reached bool
			auth := NewAuthMiddleware("session fixture").WithSessionLookup(func(_ context.Context, id primitive.ObjectID) (*model.User, error) {
				lookedUp = true
				require.Equal(t, user.Id, id)
				return &user, nil
			})
			token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(auth.AccessSecret))
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			auth.Handle(func(w http.ResponseWriter, r *http.Request) {
				reached = true
				require.Equal(t, user.Id.Hex(), GetUserId(r.Context()))
				require.Equal(t, user.Role, GetRole(r.Context()))
				require.Equal(t, user.Username, GetUsername(r.Context()))
				w.WriteHeader(http.StatusNoContent)
			})(w, req)
			require.Equal(t, tc.status, w.Code)
			require.Equal(t, tc.status == http.StatusNoContent, lookedUp)
			require.Equal(t, tc.status == http.StatusNoContent, reached)
		})
	}
}
