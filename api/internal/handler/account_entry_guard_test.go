package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestAccountEntryGuardMongo(t *testing.T) {
	emptyDeployment := func(t *testing.T) managementAPI {
		t.Helper()
		a := newManagementAPI(t)
		users := a.s.MongoDB.Collection(model.UserCollection)
		// Remove only the fixture operator to exercise the real first-account path.
		deleted, err := users.DeleteOne(t.Context(), bson.M{"username": "operator", "role": model.RoleSuperadmin})
		require.NoError(t, err)
		require.EqualValues(t, 1, deleted.DeletedCount)
		count, err := users.CountDocuments(t.Context(), bson.M{})
		require.NoError(t, err)
		require.Zero(t, count)
		return a
	}

	form := types.RegisterReq{Username: "first@example.invalid", Password: primitive.NewObjectID().Hex() + "Aa1"}
	raw, err := json.Marshal(form)
	require.NoError(t, err)
	body := string(raw)
	extra := func(field string) string { return "{" + field + "," + body[1:] }
	const media = "application/json; charset=utf-8"
	cases := []struct{ name, query, contentType, body string }{
		{"query", "?username=other", media, body},
		{"empty query", "?", media, body},
		{"extra field", "", media, extra(`"role":"user"`)},
		{"duplicate username", "", media, extra(`"username":"other"`)},
		{"escaped duplicate", "", media, extra(`"pass\u0077ord":"other"`)},
		{"case alias", "", media, extra(`"Username":"other"`)},
		{"second object", "", media, body + " {}"},
		{"missing password", "", media, `{"username":"other"}`},
		{"missing username", "", media, `{"password":"other"}`},
		{"null", "", media, `{"username":"other","password":null}`},
		{"wrong type", "", media, `{"username":true,"password":"other"}`},
		{"wrong media", "", "text/plain", body},
		{"missing media", "", "", body},
	}
	reject := func(t *testing.T, a managementAPI, action, message string, unchanged func(*testing.T)) {
		t.Helper()
		for _, tc := range cases {
			if !t.Run(tc.name, func(t *testing.T) {
				r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/"+action+tc.query, strings.NewReader(tc.body))
				if tc.contentType != "" {
					r.Header.Set("Content-Type", tc.contentType)
				}
				w := httptest.NewRecorder()
				a.app.Serve(w, r)
				unchanged(t)
				require.Equal(t, http.StatusOK, w.Code)
				require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
				var reply map[string]any
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
				require.True(t, len(reply) == 2 && reply["code"] == float64(400) && reply["msg"] == message,
					"expected only the public format error")
			}) {
				// A failed assertion can leave this deployment in a different state.
				return
			}
		}
	}

	t.Run("register", func(t *testing.T) {
		a := emptyDeployment(t)
		reject(t, a, "register", "注册参数格式错误", func(t *testing.T) {
			count, err := a.s.UserModel.Count(t.Context(), bson.M{})
			require.NoError(t, err)
			require.Zero(t, count, "invalid registration created an account")
		})
	})

	t.Run("login", func(t *testing.T) {
		a := emptyDeployment(t)
		var registered types.RegisterResp
		a.post(t, "", "register", form, 0, &registered)
		require.Equal(t, model.StatusEnable, registered.Status)
		snapshot := func(t *testing.T) bson.Raw {
			t.Helper()
			users := a.s.MongoDB.Collection(model.UserCollection)
			raw, err := users.FindOne(t.Context(), bson.M{"username": form.Username}).Raw()
			require.NoError(t, err)
			return raw
		}
		before := snapshot(t)
		var owner model.User
		require.NoError(t, bson.Unmarshal(before, &owner))
		require.True(t, owner.FirstDeploy)
		require.Equal(t, model.RoleSuperadmin, owner.Role)
		require.Nil(t, owner.LastLoginTime)
		reject(t, a, "login", "登录参数格式错误", func(t *testing.T) {
			require.True(t, bytes.Equal(before, snapshot(t)), "invalid login changed the account")
		})

		var session types.LoginResp
		a.post(t, "", "login", types.LoginReq(form), 0, &session)
		require.Equal(t, owner.Id.Hex(), session.UserId)
		require.Equal(t, model.RoleSuperadmin, session.Role)
		require.True(t, session.IsAdmin)
		require.ElementsMatch(t, model.MenuPathList(), session.MenuPaths)
		require.NoError(t, bson.Unmarshal(snapshot(t), &owner))
		require.NotNil(t, owner.LastLoginTime)
		var profile types.UserProfileGetResp
		a.post(t, session.Token, "user/profile/get", struct{}{}, 0, &profile)
		require.Equal(t, session.UserId, profile.Id)
	})
}
