package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestDisplayAdminRoutesMongo(t *testing.T) {
	a := newManagementAPI(t)
	require.NoError(t, a.s.RoleModel.Insert(t.Context(), &model.Role{
		Name: model.RoleAdmin, IsSuperadmin: true, MenuPaths: []string{"/settings-branding", "/registration-config"},
	}))
	require.NoError(t, a.s.RoleModel.Insert(t.Context(), &model.Role{Name: model.RoleUser, MenuPaths: []string{"/dashboard"}}))
	_, admin := a.account(t, "display-admin", model.RoleAdmin)
	_, member := a.account(t, "display-reader", model.RoleUser)
	denied := func(t *testing.T, path string, body any) {
		t.Helper()
		a.check(t, "", http.MethodPost, "/api/v1/"+path, body, 401, 401, nil)
		a.check(t, member, http.MethodPost, "/api/v1/"+path, body, 403, 403, nil)
	}

	t.Run("branding is public but edits require the current revision and permission", func(t *testing.T) {
		read := func() types.BrandingConfigResp {
			t.Helper()
			var reply types.BrandingConfigResp
			a.post(t, "", "branding/config/get", struct{}{}, 0, &reply)
			return reply
		}
		before := read()
		require.Equal(t, "absent", before.Revision)
		require.Equal(t, &types.BrandingConfig{Title: "CSCAN"}, before.Config)
		const logo = "data:image/svg+xml,%3Csvg%20xmlns%3D%22http%3A%2F%2Fwww.w3.org%2F2000%2Fsvg%22%2F%3E"
		request := types.BrandingConfigSaveReq{Revision: before.Revision, Title: "  示例控制台  ", LogoData: logo}
		denied(t, "branding/config/save", request)
		require.Equal(t, before, read())

		var saved types.BrandingConfigResp
		a.post(t, admin, "branding/config/save", request, 0, &saved)
		require.Regexp(t, `^[0-9a-f]{24}$`, saved.Revision)
		require.NotNil(t, saved.Config)
		require.Equal(t, "示例控制台", saved.Config.Title)
		require.Equal(t, logo, saved.Config.LogoData)
		require.NotEmpty(t, saved.Config.UpdateTime)
		current := read()
		require.Equal(t, saved.Revision, current.Revision)
		require.Equal(t, saved.Config, current.Config)

		request.Title = "Old edit"
		a.post(t, admin, "branding/config/save", request, 409, nil)
		request.Revision = saved.Revision
		request.Title = strings.Repeat("字", 33)
		a.post(t, admin, "branding/config/save", request, 400, nil)
		request.Title, request.LogoData = "New title", "data:image/png;base64,not-an-image"
		a.post(t, admin, "branding/config/save", request, 400, nil)
		require.Equal(t, current, read())

		request.LogoData = ""
		a.post(t, admin, "branding/config/save", request, 0, nil)
		updated := read()
		require.NotEmpty(t, updated.Revision)
		require.NotEqual(t, saved.Revision, updated.Revision)
		require.NotNil(t, updated.Config)
		require.Empty(t, updated.Config.LogoData)
		require.Equal(t, request.Title, updated.Config.Title)
	})

	t.Run("shared theme round trips through the login page read", func(t *testing.T) {
		read := func() *types.ThemeConfig {
			t.Helper()
			var reply types.ThemeConfigResp
			a.post(t, "", "theme/config/get", struct{}{}, 0, &reply)
			require.NotNil(t, reply.Config)
			return reply.Config
		}
		initial := read()
		require.Equal(t, &types.ThemeConfig{Theme: "system"}, initial)
		request := types.ThemeConfigSaveReq{Theme: "dark", ThemeStyle: `fantastic:{"dark":{"color":"indigo"},"sync":false}`}
		denied(t, "theme/config/save", request)
		require.Equal(t, initial, read())
		var saved types.ThemeConfigResp
		a.post(t, admin, "theme/config/save", request, 0, &saved)
		require.NotNil(t, saved.Config)
		require.Equal(t, request.Theme, saved.Config.Theme)
		require.Equal(t, request.ThemeStyle, saved.Config.ThemeStyle)
		require.NotEmpty(t, saved.Config.UpdateTime)
		require.Equal(t, saved.Config, read())

		a.post(t, admin, "theme/config/save", types.ThemeConfigSaveReq{Theme: "invalid", ThemeStyle: "classic"}, 400, nil)
		a.post(t, admin, "theme/config/save", types.ThemeConfigSaveReq{Theme: "light", ThemeStyle: "fantastic:[]"}, 400, nil)
		a.check(t, admin, http.MethodPost, "/api/v1/theme/config/save", bson.M{"theme": 12}, 400, 400, nil)
		require.Equal(t, saved.Config, read())

		a.post(t, admin, "theme/config/save", types.ThemeConfigSaveReq{Theme: "light", ThemeStyle: "classic"}, 0, nil)
		updated := read()
		require.Equal(t, "light", updated.Theme)
		require.Equal(t, "classic", updated.ThemeStyle)

		// Older clients can change just the mode, without submitting a palette.
		a.post(t, admin, "theme/config/save", bson.M{"theme": "dark"}, 0, nil)
		modeOnly := read()
		require.Equal(t, "dark", modeOnly.Theme)
		require.Empty(t, modeOnly.ThemeStyle)
	})

	t.Run("only the public registration switch follows policy changes", func(t *testing.T) {
		read := func() types.RegistrationConfigResp {
			t.Helper()
			var reply types.RegistrationConfigResp
			a.post(t, admin, "registration/config/get", struct{}{}, 0, &reply)
			return reply
		}
		status := func(enabled bool) {
			t.Helper()
			var public map[string]any
			a.post(t, "", "system/status", struct{}{}, 0, &public)
			require.Equal(t, map[string]any{
				"code": float64(0), "msg": "success", "hasUsers": true, "isFirstDeploy": false, "registerEnabled": enabled,
			}, public)
		}
		before := read()
		require.Equal(t, "absent", before.Revision)
		require.False(t, before.Configured)
		require.Equal(t, &types.RegistrationConfig{RequireApproval: true}, before.Config)
		request := types.RegistrationConfigSaveReq{Revision: before.Revision, Enabled: true, RequireApproval: true}
		denied(t, "registration/config/get", struct{}{})
		denied(t, "registration/config/save", request)
		require.Equal(t, before, read())
		status(false)

		var saved types.RegistrationConfigResp
		a.post(t, admin, "registration/config/save", request, 0, &saved)
		require.True(t, saved.Configured)
		require.Regexp(t, `^[0-9a-f]{24}$`, saved.Revision)
		require.NotNil(t, saved.Config)
		require.True(t, saved.Config.Enabled)
		require.True(t, saved.Config.RequireApproval)
		require.NotEmpty(t, saved.Config.UpdateTime)
		current := read()
		require.True(t, current.Configured)
		require.Equal(t, saved.Revision, current.Revision)
		require.Equal(t, saved.Config, current.Config)
		status(true)

		request.Enabled = false
		a.post(t, admin, "registration/config/save", request, 409, nil)
		a.post(t, admin, "registration/config/save", bson.M{
			"revision": saved.Revision, "enabled": []bool{false}, "requireApproval": false,
		}, 400, nil)
		require.Equal(t, current, read())
		status(true)
		request.Revision = saved.Revision
		a.post(t, admin, "registration/config/save", request, 0, nil)
		updated := read()
		require.NotEmpty(t, updated.Revision)
		require.NotEqual(t, saved.Revision, updated.Revision)
		require.NotNil(t, updated.Config)
		require.False(t, updated.Config.Enabled)
		require.True(t, updated.Config.RequireApproval)
		status(false)
	})
}

func TestRegistrationTimestampPrivacyMongo(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{"credential", "token=private-fixture"},
		{"control", "2026-01-01\nprivate-fixture"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newManagementAPI(t)
			_, admin := a.account(t, "registration-editor", model.RoleSuperadmin)
			coll := a.s.MongoDB.Collection("system_config")
			input := bson.M{"enabled": false, "requireApproval": true, "updateTime": tc.value}
			res, err := coll.InsertOne(t.Context(), bson.M{"key": "registration_config", "config": input})
			require.NoError(t, err)
			readStored := func() bson.Raw {
				t.Helper()
				raw, err := coll.FindOne(t.Context(), bson.M{"_id": res.InsertedID}).Raw()
				require.NoError(t, err)
				return raw
			}
			before := readStored()
			var raw json.RawMessage
			a.post(t, admin, "registration/config/get", struct{}{}, 0, &raw)
			require.False(t, strings.Contains(string(raw), "private-fixture"), "response exposed a private timestamp")
			var current types.RegistrationConfigResp
			require.NoError(t, json.Unmarshal(raw, &current))
			require.True(t, current.Configured)
			require.Equal(t, "legacy", current.Revision)
			require.Equal(t, &types.RegistrationConfig{RequireApproval: true}, current.Config)
			var status map[string]any
			a.post(t, "", "system/status", struct{}{}, 0, &status)
			require.Equal(t, false, status["registerEnabled"])
			require.Equal(t, false, status["isFirstDeploy"])
			require.Equal(t, before, readStored())

			var saved types.RegistrationConfigResp
			request := types.RegistrationConfigSaveReq{RequireApproval: true, Revision: current.Revision}
			a.post(t, admin, "registration/config/save", request, 0, &saved)
			require.NotNil(t, saved.Config)
			require.NotEmpty(t, saved.Config.UpdateTime)
			require.NotContains(t, saved.Config.UpdateTime, "private-fixture")
			require.Equal(t, saved.Config.UpdateTime, readStored().Lookup("config", "updateTime").StringValue())
		})
	}
}

func TestDisplayWriteSelectionMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "display-selection", model.RoleSuperadmin)
	for _, tc := range []struct {
		view   string
		body   bson.M
		status int
	}{
		{"branding", bson.M{"title": "Console", "logoData": "", "revision": "absent"}, 200},
		{"theme", bson.M{"theme": "dark", "themeStyle": "classic"}, 400},
		{"registration", bson.M{"enabled": false, "requireApproval": true, "revision": "absent"}, 200},
	} {
		t.Run(tc.view, func(t *testing.T) {
			path := "/api/v1/" + tc.view + "/config/save"
			coll := a.s.MongoDB.Collection("system_config")
			key := bson.M{"key": tc.view + "_config"}
			for _, query := range []string{"?revision=legacy", "?", "?id=%", "?theme=light"} {
				t.Run(query, func(t *testing.T) {
					a.check(t, admin, http.MethodPost, path+query, tc.body, tc.status, 400, nil)
					n, err := coll.CountDocuments(t.Context(), key)
					require.NoError(t, err)
					require.Zero(t, n)
				})
			}
			a.check(t, admin, http.MethodPost, path, tc.body, 200, 0, nil)
			n, err := coll.CountDocuments(t.Context(), key)
			require.NoError(t, err)
			require.EqualValues(t, 1, n)
		})
	}
}

func TestDisplayAdminRequestBoundaryMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "display-editor", model.RoleSuperadmin)
	type badInput struct{ name, body string }
	for _, tc := range []struct {
		name    string
		status  int
		message string
		cases   []badInput
	}{
		{"branding", http.StatusOK, "品牌配置参数格式错误", []badInput{
			{"trailing JSON", `{"title":"New title","logoData":"","revision":"absent"} {}`},
			{"duplicate revision", `{"title":"New title","logoData":"","revision":"legacy","revision":"absent"}`},
			{"escaped duplicate title", `{"title":"Old","\u0074itle":"New","logoData":"","revision":"absent"}`},
			{"numeric title", `{"title":17,"logoData":"","revision":"absent"}`},
			{"null logo", `{"title":"New title","logoData":null,"revision":"absent"}`},
		}},
		{"theme", http.StatusBadRequest, "主题配置参数格式错误", []badInput{
			{"trailing JSON", `{"theme":"light","themeStyle":"classic"} {}`},
			{"duplicate mode", `{"theme":"dark","theme":"light","themeStyle":"classic"}`},
			{"escaped duplicate style", `{"theme":"light","themeStyle":"classic","theme\u0053tyle":"console"}`},
			{"boolean style", `{"theme":"light","themeStyle":true}`},
			{"null style", `{"theme":"light","themeStyle":null}`},
		}},
		{"registration", http.StatusOK, "注册配置参数格式错误", []badInput{
			{"trailing JSON", `{"enabled":true,"requireApproval":true,"revision":"absent"} {}`},
			{"duplicate switch", `{"enabled":false,"enabled":true,"requireApproval":true,"revision":"absent"}`},
			{"escaped duplicate approval", `{"enabled":true,"requireApproval":true,"require\u0041pproval":false,"revision":"absent"}`},
			{"string switch", `{"enabled":"true","requireApproval":false,"revision":"absent"}`},
			{"null approval", `{"enabled":true,"requireApproval":null,"revision":"absent"}`},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := func(t *testing.T) map[string]any {
				t.Helper()
				var reply map[string]any
				a.post(t, admin, tc.name+"/config/get", struct{}{}, 0, &reply)
				return reply
			}
			for _, input := range append(tc.cases, badInput{"null body", "null"}, badInput{"scalar body", "false"}) {
				t.Run(input.name, func(t *testing.T) {
					before := read(t)
					body := input.body
					if revision, ok := before["revision"].(string); ok {
						body = strings.ReplaceAll(body, "absent", revision)
					}
					r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/"+tc.name+"/config/save", strings.NewReader(body))
					r.Header.Set("Content-Type", "application/json")
					r.Header.Set("Authorization", "Bearer "+admin)
					w := httptest.NewRecorder()
					a.app.Serve(w, r)
					var result types.BaseResp
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
					if w.Code != tc.status || result.Code != 400 || result.Msg != tc.message {
						t.Errorf("unexpected input error: HTTP %d, code %d, message %q", w.Code, result.Code, result.Msg)
					}
					require.Equal(t, before, read(t))
				})
			}
		})
	}
}

func TestDisplayConfigTransportMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "display-transport", model.RoleSuperadmin)
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"branding", `{"title":"Title","logoData":"","revision":"absent"}`, http.StatusOK},
		{"registration", `{"enabled":true,"requireApproval":false,"revision":"absent"}`, http.StatusOK},
		{"theme", `{"theme":"light"}`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before, after map[string]any
			a.post(t, admin, tc.name+"/config/get", struct{}{}, 0, &before)
			request := func(media, body string, status, code int) {
				t.Helper()
				r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/"+tc.name+"/config/save", strings.NewReader(body))
				r.ContentLength = -1
				if media != "" {
					r.Header.Set("Content-Type", media)
				}
				r.Header.Set("Authorization", "Bearer "+admin)
				w := httptest.NewRecorder()
				a.app.Serve(w, r)
				require.Equal(t, status, w.Code)
				require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
				var reply types.BaseResp
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
				require.Equal(t, code, reply.Code)
			}
			if tc.name != "theme" {
				request("", tc.body, tc.status, 400)
			}
			request("text/plain", tc.body, tc.status, 400)
			request("application/json", strings.TrimSuffix(tc.body, "}")+`,"extra":true}`, tc.status, 400)
			request("application/json", tc.body+strings.Repeat(" ", (8<<20)-len(tc.body)+1), tc.status, 400)
			a.post(t, admin, tc.name+"/config/get", struct{}{}, 0, &after)
			require.Equal(t, before, after)
			request("application/json; charset=utf-8", " "+tc.body+"\n", http.StatusOK, 0)
		})
	}
}

func TestDisplayPublicReadFailuresMongo(t *testing.T) {
	a := newManagementAPI(t)
	settings := a.s.MongoDB.Collection("system_config")
	for _, tc := range []struct{ path, key string }{
		{"branding/config/get", "branding_config"},
		{"theme/config/get", "theme_config"},
		{"system/status", "registration_config"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			// A malformed stored value must not be mistaken for a first visit.
			inserted, err := settings.InsertOne(t.Context(), bson.M{"key": tc.key, "config": "private fixture"})
			require.NoError(t, err)
			var reply map[string]any
			a.post(t, "", tc.path, struct{}{}, 500, &reply)
			require.NotContains(t, reply, "config")
			require.NotContains(t, reply, "revision")
			require.NotContains(t, reply["msg"], "private fixture")
			if tc.path == "system/status" {
				require.NotEqual(t, true, reply["isFirstDeploy"])
				require.NotEqual(t, true, reply["registerEnabled"])
			}
			_, err = settings.DeleteOne(t.Context(), bson.M{"_id": inserted.InsertedID})
			require.NoError(t, err)
			a.post(t, "", tc.path, struct{}{}, 0, nil)
		})
	}
}
