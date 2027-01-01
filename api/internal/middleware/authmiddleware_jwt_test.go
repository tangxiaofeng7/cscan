package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/golang-jwt/jwt/v4"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Identity getters expect strings. A malformed claim must never put a map,
// number or slice in the request context, even when the JWT is correctly signed.
func TestJWTIdentityTypes(t *testing.T) {
	const secret = "identity-unit-test"
	uid := primitive.NewObjectID()
	valid := map[ContextKey]string{UserIdKey: uid.Hex(), UsernameKey: "test-user", RoleKey: "user"}
	for _, tc := range []struct {
		key ContextKey
		bad any
	}{
		{"", nil},
		{UserIdKey, 42},
		{UsernameKey, map[string]string{"name": "test-user"}},
		{RoleKey, []string{"user"}},
	} {
		label := string(tc.key)
		if label == "" {
			label = "valid"
		}
		t.Run(label, func(t *testing.T) {
			claims := jwt.MapClaims{"exp": time.Now().Add(time.Hour).Unix()}
			for k, v := range valid {
				claims[string(k)] = v
			}
			if tc.key != "" {
				claims[string(tc.key)] = tc.bad
			}
			token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			called := false
			auth := NewAuthMiddleware(secret).WithSessionLookup(func(_ context.Context, id primitive.ObjectID) (*model.User, error) {
				if id != uid {
					t.Fatal("unexpected session lookup")
				}
				return &model.User{Id: uid, Username: valid[UsernameKey], Role: valid[RoleKey], Status: model.StatusEnable}, nil
			})
			auth.Handle(func(w http.ResponseWriter, r *http.Request) {
				called = true
				for key, want := range valid {
					got := r.Context().Value(key)
					if got != want {
						t.Errorf("unexpected %s claim: %v", key, got)
					}
				}
			}).ServeHTTP(rec, req)
			// Username always comes from the current account. Only the other two fields identify the session.
			if tc.key == "" || tc.key == UsernameKey {
				if !called || rec.Code != http.StatusOK {
					t.Fatalf("unexpected authentication response %d", rec.Code)
				}
			} else if called || rec.Code != http.StatusUnauthorized {
				t.Fatalf("accepted a malformed %s", tc.key)
			}
		})
	}
}
