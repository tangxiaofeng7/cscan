package handler

import (
	"bytes"
	"encoding/json"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// No server or recipients are configured. The test action is only requested
// with a stale revision or an unreadable record, before any delivery is possible.
func TestNotificationStorageMongo(t *testing.T) {
	const (
		master      = "synthetic-notification-store"
		wrong       = "unrelated-notification-store"
		replacement = "inert-replacement-password"
		subject     = "synthetic-original-subject"
	)
	a := newManagementAPI(t)
	_, admin := a.account(t, "notify-storage-admin", model.RoleSuperadmin)
	db := a.s.MongoDB
	coll := db.Collection("notify_config")
	markers := []string{notificationFixturePassword, master, wrong, replacement}
	checkPrivate := func(t *testing.T, raw []byte) {
		t.Helper()
		for _, marker := range markers {
			require.False(t, bytes.Contains(raw, []byte(marker)), "unexpected plaintext credential")
		}
	}
	post := func(t *testing.T, operation string, input any, code int) json.RawMessage {
		t.Helper()
		var data json.RawMessage
		postNotificationAdmin(t, a, admin, "config/"+operation, input, code, &data)
		checkPrivate(t, data)
		for _, field := range []string{"sealed_config", "sealedConfig"} {
			require.False(t, bytes.Contains(data, []byte(field)), "storage field exposed in response")
		}
		if code == 503 {
			var result struct{ Reason, Msg string }
			require.NoError(t, json.Unmarshal(data, &result))
			require.Equal(t, "CREDENTIAL_STORAGE_UNAVAILABLE", result.Reason)
			if operation == "test" {
				require.Regexp(t, "未测试|未发送", result.Msg)
			} else {
				require.Regexp(t, "未保存|未写入", result.Msg)
			}
		}
		return data
	}
	count := func(t *testing.T, expected int64) {
		t.Helper()
		n, err := coll.CountDocuments(t.Context(), bson.M{})
		require.NoError(t, err)
		require.Equal(t, expected, n)
	}
	raw := func(t *testing.T) bson.Raw {
		t.Helper()
		count(t, 1)
		doc, err := coll.FindOne(t.Context(), bson.M{"provider": "smtp"}).Raw()
		require.NoError(t, err)
		return doc
	}
	list := func(t *testing.T, unavailable bool) types.NotifyConfig {
		t.Helper()
		before := raw(t)
		data := post(t, "list", struct{}{}, 0)
		var result struct{ List []json.RawMessage }
		require.NoError(t, json.Unmarshal(data, &result))
		require.Len(t, result.List, 1)
		var fields map[string]json.RawMessage
		var row types.NotifyConfig
		require.NoError(t, json.Unmarshal(result.List[0], &fields))
		require.NoError(t, json.Unmarshal(result.List[0], &row))
		require.Equal(t, before.Lookup("_id").ObjectID().Hex(), row.Id)
		require.NotEmpty(t, row.Revision)
		require.Equal(t, "smtp", row.Provider)
		if unavailable {
			require.Equal(t, "true", string(fields["credentialsUnavailable"]))
			require.Equal(t, "{}", row.Config)
			require.JSONEq(t, "[]", string(fields["configuredSecrets"]))
			require.False(t, bytes.Contains(data, []byte(subject)), "unreadable configuration was exposed")
		} else {
			_, present := fields["credentialsUnavailable"]
			require.False(t, present, "availability flag must be omitted for readable rows")
			require.Equal(t, []string{"password"}, row.ConfiguredSecrets)
			require.JSONEq(t, `{"subject":"`+subject+`"}`, row.Config)
		}
		require.True(t, bytes.Equal(before, raw(t)), "listing rewrote the stored record")
		return row
	}
	refuse := func(t *testing.T, operation string, input any, code int) {
		t.Helper()
		before := raw(t)
		post(t, operation, input, code)
		require.True(t, bytes.Equal(before, raw(t)), "refusal changed the record or its revision")
	}

	create := types.NotifyConfigSaveReq{
		Name: "Synthetic channel", Provider: "smtp", Status: model.StatusEnable,
		MessageTemplate: "Fixture notice", WebURL: "https://display.invalid",
		Config: `{"subject":"` + subject + `","password":"` + notificationFixturePassword + `"}`,
	}
	a.s.NotifyConfigModel = model.NewNotifyConfigModel(db)
	post(t, "save", create, 503)
	count(t, 0)
	a.s.NotifyConfigModel = model.NewNotifyConfigStore(db, master)
	post(t, "save", create, 0)
	original := raw(t)
	checkPrivate(t, original)
	require.False(t, bytes.Contains(original, []byte(subject)), "stored configuration remained in plaintext")
	subtype, sealed, ok := original.Lookup("sealed_config").BinaryOK()
	require.True(t, ok && subtype == 0 && len(sealed) > 0, "expected encrypted configuration")
	marker, ok := original.Lookup("config").StringValueOK()
	require.True(t, ok && marker != "", "expected a non-secret storage marker")
	readable := list(t, false)
	require.Equal(t, model.StatusEnable, readable.Status)
	require.Equal(t, create.Name, readable.Name)
	require.Equal(t, create.MessageTemplate, readable.MessageTemplate)
	require.Equal(t, create.WebURL, readable.WebURL)

	stop := types.NotifyConfigSaveReq{
		Id: readable.Id, Revision: readable.Revision, Name: readable.Name, Provider: readable.Provider,
		MessageTemplate: readable.MessageTemplate, WebURL: readable.WebURL, Status: model.StatusDisable,
		KeepConfig: true, Config: "{}",
	}
	remove := types.NotifyConfigDeleteReq{Id: stop.Id, Revision: stop.Revision}
	test := types.NotifyConfigTestReq{Id: stop.Id, Revision: stop.Revision, Provider: stop.Provider, Config: "{}"}
	a.s.NotifyConfigModel = model.NewNotifyConfigModel(db)
	require.Equal(t, stop.Revision, list(t, true).Revision)
	a.s.NotifyConfigModel = model.NewNotifyConfigStore(db, wrong)
	locked := list(t, true)
	require.Equal(t, stop.Revision, locked.Revision)
	require.Equal(t, model.StatusEnable, locked.Status)
	require.Equal(t, stop.Name, locked.Name)
	require.Equal(t, stop.MessageTemplate, locked.MessageTemplate)
	require.Equal(t, stop.WebURL, locked.WebURL)
	mismatched := stop
	mismatched.Provider = "inert"
	refuse(t, "save", mismatched, 409)
	refuse(t, "test", test, 503)
	for _, tc := range []struct {
		name string
		edit func(*types.NotifyConfigSaveReq)
	}{
		{"clear", func(r *types.NotifyConfigSaveReq) {
			r.KeepConfig = false
			r.ClearSecrets = []string{"password"}
		}},
		{"replace", func(r *types.NotifyConfigSaveReq) {
			r.KeepConfig = false
			r.Config = `{"password":"` + replacement + `"}`
		}},
		{"rename", func(r *types.NotifyConfigSaveReq) { r.Name = "Changed" }},
		{"template", func(r *types.NotifyConfigSaveReq) { r.MessageTemplate = "Changed" }},
		{"web address", func(r *types.NotifyConfigSaveReq) { r.WebURL = "https://other.invalid" }},
		{"hidden edit", func(r *types.NotifyConfigSaveReq) { r.Config = `{"subject":"Changed"}` }},
		{"without preservation", func(r *types.NotifyConfigSaveReq) { r.KeepConfig = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			change := stop
			tc.edit(&change)
			refuse(t, "save", change, 503)
		})
	}

	require.True(t, bytes.Equal(original, raw(t)), "locked record changed before the explicit disable")
	post(t, "save", stop, 0)
	disabled := raw(t)
	require.Equal(t, model.StatusDisable, disabled.Lookup("status").StringValue())
	for _, field := range []string{"_id", "provider", "name", "message_template", "web_url", "sealed_config", "config"} {
		require.True(t, original.Lookup(field).Equal(disabled.Lookup(field)), "disable changed %s", field)
	}
	latest := list(t, true)
	require.Equal(t, model.StatusDisable, latest.Status)
	require.NotEqual(t, stop.Revision, latest.Revision)
	// A stale revision must be rejected before attempting to open the record.
	refuse(t, "save", stop, 409)
	refuse(t, "test", test, 409)
	refuse(t, "delete", remove, 409)
	enable := stop
	enable.Revision, enable.Status = latest.Revision, model.StatusEnable
	refuse(t, "save", enable, 503)
	a.s.NotifyConfigModel = model.NewNotifyConfigStore(db, master)
	recovered := list(t, false)
	require.Equal(t, latest.Revision, recovered.Revision)
	require.Equal(t, model.StatusDisable, recovered.Status)
	require.True(t, bytes.Equal(disabled, raw(t)))
	a.s.NotifyConfigModel = model.NewNotifyConfigStore(db, wrong)
	remove.Revision = latest.Revision
	post(t, "delete", remove, 0)
	count(t, 0)
}
