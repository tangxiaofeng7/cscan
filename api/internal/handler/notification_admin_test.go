package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

const notificationFixturePassword = "inert-fixture-password"

func postNotificationAdmin(t *testing.T, a managementAPI, token, path string, input any, code int, out any) {
	t.Helper()
	var raw json.RawMessage
	a.post(t, token, "notify/"+path, input, 0, &raw)
	require.False(t, bytes.Contains(raw, []byte(notificationFixturePassword)), "response disclosed the stored password")
	var reply struct{ Data json.RawMessage }
	require.NoError(t, json.Unmarshal(raw, &reply))
	var result struct{ Code *int }
	require.NoError(t, json.Unmarshal(reply.Data, &result))
	require.NotNil(t, result.Code)
	require.Equal(t, code, *result.Code, path)
	t.Logf("POST /api/v1/notify/%s http=200 business=%d", path, *result.Code)
	if out != nil {
		require.NoError(t, json.Unmarshal(reply.Data, out))
	}
}

func TestNotificationCreateReceiptMongo(t *testing.T) {
	a := newManagementAPI(t)
	a.s.NotifyConfigModel = model.NewNotifyConfigStore(a.s.MongoDB, "fixture-notice-store")
	_, admin := a.account(t, "receipt-owner", model.RoleSuperadmin)
	type receipt struct {
		Id       string `json:"id"`
		Revision string `json:"revision"`
	}
	create := func(provider string, code int) receipt {
		t.Helper()
		var reply receipt
		postNotificationAdmin(t, a, admin, "config/save", types.NotifyConfigSaveReq{
			Name: "Same name", Provider: provider, Status: model.StatusDisable,
			Config: `{"password":"` + notificationFixturePassword + `"}`,
		}, code, &reply)
		if code != 0 {
			require.Empty(t, reply)
			return reply
		}
		require.NotEmpty(t, reply.Id)
		require.NotEmpty(t, reply.Revision)
		stored, err := a.s.NotifyConfigModel.FindById(t.Context(), reply.Id)
		require.NoError(t, err)
		require.NotNil(t, stored)
		require.Equal(t, provider, stored.Provider)
		require.Equal(t, reply.Revision, stored.EditRevision())
		return reply
	}
	first := create("smtp", 0)
	create("smtp", 409)
	second := create("webhook", 0)
	require.NotEqual(t, first.Id, second.Id)
	postNotificationAdmin(t, a, admin, "config/delete", first, 0, nil)
	recreated := create("smtp", 0)
	require.Equal(t, first.Id, recreated.Id)
	require.NotEqual(t, first.Revision, recreated.Revision)
	postNotificationAdmin(t, a, admin, "config/delete", first, 409, nil)
}

func TestNotificationAdminRoutesMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	a.s.NotifyConfigModel = model.NewNotifyConfigStore(a.s.MongoDB, "fixture-notice-store")
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: model.RoleUser, MenuPaths: []string{"/dashboard"}}))
	_, admin := a.account(t, "notification-admin", model.RoleSuperadmin)
	_, member := a.account(t, "notification-member", model.RoleUser)
	post := func(path string, input any, code int, out any) {
		t.Helper()
		postNotificationAdmin(t, a, admin, path, input, code, out)
	}
	list := func() []types.NotifyConfig {
		t.Helper()
		var result types.NotifyConfigListResp
		post("config/list", struct{}{}, 0, &result)
		return result.List
	}
	var providers types.NotifyProviderListResp
	post("providers", struct{}{}, 0, &providers)
	seen := map[string]bool{}
	passwordField := false
	for _, provider := range providers.List {
		require.NotEmpty(t, provider.Id)
		require.False(t, seen[provider.Id], "duplicate provider %q", provider.Id)
		seen[provider.Id] = true
		if provider.Id == "smtp" {
			for _, field := range provider.ConfigFields {
				if field.Name == "password" {
					passwordField = field.Type == "password" && field.Required
				}
			}
		}
	}
	require.True(t, passwordField)
	require.Empty(t, list())

	// These records are disabled and have no server or recipients.
	create := types.NotifyConfigSaveReq{
		Name: "Draft", Provider: "smtp", Status: model.StatusDisable,
		Config: `{"subject":"Notice","password":"` + notificationFixturePassword + `"}`,
	}
	post("config/save", create, 0, nil)
	post("config/save", create, 409, nil)
	rows := list()
	require.Len(t, rows, 1)
	first := rows[0]
	require.NotEmpty(t, first.Id)
	require.NotEmpty(t, first.Revision)
	require.Equal(t, model.StatusDisable, first.Status)
	require.Equal(t, []string{"password"}, first.ConfiguredSecrets)
	require.JSONEq(t, `{"subject":"Notice"}`, first.Config)
	edit := types.NotifyConfigSaveReq{
		Id: first.Id, Revision: first.Revision, Provider: "smtp", Status: model.StatusDisable,
		Name: "Renamed", KeepConfig: true, Config: "{}",
	}
	remove := types.NotifyConfigDeleteReq{Id: first.Id, Revision: first.Revision}
	for path, input := range map[string]any{
		"providers": struct{}{}, "config/list": struct{}{}, "config/save": edit, "config/delete": remove,
	} {
		a.check(t, member, http.MethodPost, "/api/v1/notify/"+path, input, 403, 403, nil)
	}
	post("config/save", edit, 0, nil)
	edit.Name = "Outdated edit"
	post("config/save", edit, 409, nil)
	post("config/delete", remove, 409, nil)
	rows = list()
	require.Len(t, rows, 1)
	require.Equal(t, "Renamed", rows[0].Name)
	require.NotEqual(t, first.Revision, rows[0].Revision)
	stored, err := a.s.NotifyConfigModel.FindById(ctx, first.Id)
	require.NoError(t, err)
	require.NotNil(t, stored)
	var config map[string]string
	require.NoError(t, json.Unmarshal([]byte(stored.Config), &config))
	require.True(t, config["password"] == notificationFixturePassword, "rename lost the stored password")
	edit.Revision, edit.Name, edit.KeepConfig = rows[0].Revision, rows[0].Name, false
	edit.ClearSecrets = []string{"password"}
	post("config/save", edit, 0, nil)
	rows = list()
	require.Len(t, rows, 1)
	require.Empty(t, rows[0].ConfiguredSecrets)
	stored, err = a.s.NotifyConfigModel.FindById(ctx, first.Id)
	require.NoError(t, err)
	require.NotNil(t, stored)
	require.False(t, bytes.Contains([]byte(stored.Config), []byte(notificationFixturePassword)))
	require.JSONEq(t, `{"subject":"Notice"}`, stored.Config)
	remove.Revision = rows[0].Revision
	post("config/delete", remove, 0, nil)
	require.Empty(t, list())
}

func TestNotificationFilterAdminMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "filter-admin", model.RoleSuperadmin)
	_, member := a.account(t, "filter-member", model.RoleUser)
	read := func() *types.HighRiskFilterConfig {
		t.Helper()
		var response types.HighRiskFilterConfigResp
		postNotificationAdmin(t, a, admin, "highrisk/config/get", struct{}{}, 0, &response)
		require.NotNil(t, response.Config)
		return response.Config
	}
	initial := read()
	require.Nil(t, initial.FixedNotify)
	require.False(t, initial.Enabled)
	input := types.HighRiskFilterConfigSaveReq{HighRiskPorts: []int{443}, FixedNotify: new(false)}
	a.check(t, member, http.MethodPost, "/api/v1/notify/highrisk/config/save", input, 403, 403, nil)
	require.Equal(t, initial, read())
	var saved types.HighRiskFilterConfigResp
	postNotificationAdmin(t, a, admin, "highrisk/config/save", input, 0, &saved)
	require.NotNil(t, saved.Config)
	require.NotEmpty(t, saved.Config.UpdateTime)
	require.Equal(t, new(false), saved.Config.FixedNotify)
	require.Equal(t, input.HighRiskPorts, saved.Config.HighRiskPorts)
	require.Equal(t, saved.Config, read())

	// A duplicate flag must be rejected by the parser; the separate numeric
	// validation below returns its business error inside the data envelope.
	a.post(t, admin, "notify/highrisk/config/save", json.RawMessage(`{"enabled":true,"Enabled":false}`), 400, nil)
	input.HighRiskPorts = []int{443, 443}
	postNotificationAdmin(t, a, admin, "highrisk/config/save", input, 400, nil)
	require.Equal(t, saved.Config, read())
}

func TestNotificationChannelFilterMongo(t *testing.T) {
	a := newManagementAPI(t)
	a.s.NotifyConfigModel = model.NewNotifyConfigStore(a.s.MongoDB, "fixture-notice-store")
	_, admin := a.account(t, "channel-filter-admin", model.RoleSuperadmin)
	channel := types.NotifyConfigSaveReq{
		Name: "Local", Provider: "smtp", Status: model.StatusDisable, Config: "{}",
		HighRiskFilter: &types.HighRiskFilter{
			HighRiskFingerprints: []string{}, HighRiskPorts: []int{443},
			HighRiskPocSeverities: []string{"high"}, FixedNotify: new(false),
		},
	}
	for _, invalid := range []any{"[443]", []any{nil}, []any{443.5}, []string{"invalid"}, []int{0}, []int{65536}, []any{443, "443"}} {
		channel.HighRiskFilter.HighRiskPorts = invalid
		a.post(t, admin, "notify/config/save", channel, 400, nil)
	}
	for i, ports := range []any{[]int{443}, []string{"443"}} {
		channel.HighRiskFilter.HighRiskPorts = ports
		postNotificationAdmin(t, a, admin, "config/save", channel, 0, nil)
		var result types.NotifyConfigListResp
		postNotificationAdmin(t, a, admin, "config/list", struct{}{}, 0, &result)
		require.Len(t, result.List, 1)
		saved := result.List[0]
		require.NotNil(t, saved.HighRiskFilter)
		require.Equal(t, []any{float64(443)}, saved.HighRiskFilter.HighRiskPorts, "variant %d", i)
		require.Equal(t, new(false), saved.HighRiskFilter.FixedNotify)
		require.Nil(t, saved.HighRiskFilter.NewRiskNotify)
		channel.Id, channel.Revision = saved.Id, saved.Revision
	}
}

func TestNotificationAdminInvalidTestForm(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "test-form", model.RoleSuperadmin)
	// No usable destination or credentials are included.
	a.post(t, admin, "notify/config/test", json.RawMessage(`{"provider":"inert","provider":"inert","config":""}`), 400, nil)
	postNotificationAdmin(t, a, admin, "config/test", types.NotifyConfigTestReq{
		Provider: "inert", Config: `{"subject":"one","subject":"two"}`,
	}, 400, nil)
}

func TestNotificationTestReceiptMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	a.s.NotifyConfigModel = model.NewNotifyConfigStore(a.s.MongoDB, "fixture-notice-store")
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: model.RoleUser, MenuPaths: []string{"/dashboard"}}))
	_, admin := a.account(t, "receipt-admin", model.RoleSuperadmin)
	_, viewer := a.account(t, "receipt-viewer", model.RoleUser)
	received := make(chan bool, 4)
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case received <- r.Method == http.MethodPost && r.Header.Get("X-Fixture") == notificationFixturePassword:
		default:
			t.Error("unexpected duplicate delivery")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer local.Close()
	config, err := json.Marshal(bson.M{"url": local.URL, "headers": bson.M{"X-Fixture": notificationFixturePassword}})
	require.NoError(t, err)
	channel := &model.NotifyConfig{Name: "Loopback", Provider: "webhook", Status: model.StatusDisable, Config: string(config)}
	require.NoError(t, a.s.NotifyConfigModel.Insert(ctx, channel))
	records := a.s.MongoDB.Collection("notify_config")
	filter := bson.M{"_id": channel.Id}
	before, err := records.FindOne(ctx, filter).Raw()
	require.NoError(t, err)
	input := types.NotifyConfigTestReq{Id: channel.Id.Hex(), Provider: channel.Provider, Revision: "stale", Config: "{}"}
	postNotificationAdmin(t, a, admin, "config/test", input, 409, nil)
	input.Revision = channel.EditRevision()
	a.check(t, viewer, http.MethodPost, "/api/v1/notify/config/test", input, 403, 403, nil)
	require.Empty(t, received)
	postNotificationAdmin(t, a, admin, "config/test", input, 0, nil)
	require.Len(t, received, 1)
	require.True(t, <-received)
	after, err := records.FindOne(ctx, filter).Raw()
	require.NoError(t, err)
	require.True(t, bytes.Equal(before, after), "testing the saved channel must not persist a change")
}

func TestNotificationAdminRequestBoundaryMongo(t *testing.T) {
	a := newManagementAPI(t)
	a.s.NotifyConfigModel = model.NewNotifyConfigStore(a.s.MongoDB, "fixture-notice-store")
	_, admin := a.account(t, "notification-admin", model.RoleSuperadmin)
	records := a.s.MongoDB.Collection("notify_config")
	const (
		headersObject = `{"headers":{"X-Test":"edited"}}`
		headersText   = `{"headers":"{\"X-Test\":\"edited\"}"}`
	)
	for _, tc := range []struct{ action, kind, validConfig, invalidConfig string }{
		{"save", "trailing JSON", "{}", ""},
		{"save", "duplicate id", "{}", ""},
		{"save", "duplicate revision", "{}", ""},
		{"save", "duplicate config field", `{"subject":"Edited"}`, `{"subject":"Other","\u0073ubject":"Edited"}`},
		{"save", "escaped header key", headersObject, `{"headers":{"X-Test":"other","X-\u0054est":"edited"}}`},
		{"save", "case folded header", headersObject, `{"headers":{"x-test":"other","X-Test":"edited"}}`},
		{"save", "escaped text header key", headersText, `{"headers":"{\"X-Test\":\"other\",\"X-\\u0054est\":\"edited\"}"}`},
		{"save", "case folded text header", headersText, `{"headers":"{\"x-test\":\"other\",\"X-Test\":\"edited\"}"}`},
		{"delete", "trailing JSON", "", ""},
		{"delete", "duplicate id", "", ""},
		{"delete", "duplicate revision", "", ""},
	} {
		t.Run(tc.action+"/"+tc.kind, func(t *testing.T) {
			ctx := t.Context()
			doc := &model.NotifyConfig{Name: "Draft", Provider: "smtp", Config: "{}", Status: model.StatusDisable}
			if tc.validConfig == headersObject || tc.validConfig == headersText {
				doc.Provider = "webhook" // No URL and no delivery calls.
			}
			require.NoError(t, a.s.NotifyConfigModel.Insert(ctx, doc))
			filter := bson.M{"_id": doc.Id}
			before, err := records.FindOne(ctx, filter).Raw()
			require.NoError(t, err)
			edit := types.NotifyConfigSaveReq{
				Id: doc.Id.Hex(), Revision: doc.EditRevision(), Provider: doc.Provider, Status: model.StatusDisable,
				Name: "Edited", Config: tc.validConfig,
			}
			var valid any = edit
			if tc.action == "delete" {
				valid = types.NotifyConfigDeleteReq{Id: doc.Id.Hex(), Revision: doc.EditRevision()}
			}
			body, err := json.Marshal(valid)
			require.NoError(t, err)
			switch tc.kind {
			case "trailing JSON":
				body = append(body, " {}"...)
			case "duplicate id":
				body = append([]byte(`{"\u0069d":"other",`), body[1:]...)
			case "duplicate revision":
				body = append([]byte(`{"revision":"other",`), body[1:]...)
			default:
				require.NotEmpty(t, tc.invalidConfig)
				edit.Config = tc.invalidConfig
				body, err = json.Marshal(edit)
				require.NoError(t, err)
			}
			path := "config/" + tc.action
			r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/notify/"+path, bytes.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer "+admin)
			w := httptest.NewRecorder()
			a.app.Serve(w, r)
			assert.Equal(t, http.StatusOK, w.Code)
			assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
			var reply struct {
				Code int
				Data types.BaseResp
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
			if reply.Code == 0 {
				assert.Equal(t, 400, reply.Data.Code)
			} else {
				assert.Equal(t, 400, reply.Code)
			}
			after, err := records.FindOne(ctx, filter).Raw()
			require.NoError(t, err, "request removed the channel")
			require.True(t, bytes.Equal(before, after), "request changed the channel")
			postNotificationAdmin(t, a, admin, path, valid, 0, nil)
			stored, err := a.s.NotifyConfigModel.FindById(ctx, doc.Id.Hex())
			require.NoError(t, err)
			if tc.action == "delete" {
				require.Nil(t, stored)
			} else {
				require.NotNil(t, stored)
				require.Equal(t, edit.Name, stored.Name)
				require.Equal(t, model.StatusDisable, stored.Status)
			}
		})
	}
}
