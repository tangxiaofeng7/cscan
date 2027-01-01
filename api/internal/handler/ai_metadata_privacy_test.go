package handler

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRegisteredAIMetadataPrivacyMongo(t *testing.T) {
	a := newManagementAPI(t)
	a.s.Config.AIConfigKey = "fixture-master"
	_, admin := a.account(t, "metadata-editor", model.RoleSuperadmin)
	const base = "https://settings.invalid/v1"
	const secret = "synthetic-private-value"
	const save = "/api/v1/ai/config/save"
	const get = "/api/v1/ai/config/get"
	coll := a.s.MongoDB.Collection("api_config")
	filter := bson.M{"platform": "ai"}
	snapshot := func(t *testing.T) bson.Raw {
		t.Helper()
		data, err := coll.FindOne(t.Context(), filter).Raw()
		require.NoError(t, err)
		return data
	}
	form := bson.M{"protocol": "anthropic", "baseUrl": base, "model": "visible", "apiKey": secret}
	var created types.APIConfigSaveResp
	a.check(t, admin, http.MethodPost, save, form, 200, 0, &created)
	require.NotEmpty(t, created.Revision)
	t.Logf("POST %s http=200 business=%d", save, created.Code)
	before := snapshot(t)
	require.False(t, bytes.Contains(before, []byte(secret)))
	form["id"], form["revision"] = before.Lookup("_id").ObjectID().Hex(), created.Revision
	delete(form, "apiKey")
	t.Run("readback and permissions", func(t *testing.T) {
		role := model.Role{Name: "metadata-reader", MenuPaths: []string{"/ai-config"}}
		require.NoError(t, a.s.RoleModel.Insert(t.Context(), &role))
		_, reader := a.account(t, "metadata-reader", role.Name)
		for status, token := range map[int]string{401: "", 403: reader} {
			for path, input := range map[string]bson.M{get: {}, save: form} {
				var raw json.RawMessage
				a.check(t, token, http.MethodPost, path, input, status, status, &raw)
				for _, private := range []string{base, secret, created.Revision} {
					require.False(t, bytes.Contains(raw, []byte(private)))
				}
				require.True(t, bytes.Equal(before, snapshot(t)))
				t.Logf("POST %s http=%d business=%d", path, status, status)
			}
		}
		var view types.AIConfigGetResp
		a.check(t, admin, http.MethodPost, get, bson.M{}, 200, 0, &view)
		require.NotNil(t, view.Data)
		require.Equal(t, form["id"], view.Data.Id)
		require.Equal(t, created.Revision, view.Data.Revision)
		require.True(t, view.Data.HasApiKey)
		require.Empty(t, view.Data.ApiKey)
		require.Equal(t, base, view.Data.BaseUrl)
		require.Equal(t, form["model"], view.Data.Model)
		require.Equal(t, form["protocol"], view.Data.Protocol)
		require.True(t, bytes.Equal(before, snapshot(t)))
		t.Logf("POST %s http=200 business=%d", get, view.Code)
	})
	t.Run("unavailable master", func(t *testing.T) {
		a.s.Config.AIConfigKey = ""
		t.Cleanup(func() { a.s.Config.AIConfigKey = "fixture-master" })
		var view types.AIConfigGetResp
		a.check(t, admin, http.MethodPost, get, bson.M{}, 200, 0, &view)
		require.NotNil(t, view.Data)
		require.Equal(t, form["id"], view.Data.Id)
		require.Equal(t, created.Revision, view.Data.Revision)
		require.Equal(t, "anthropic", view.Data.Protocol)
		require.True(t, view.Data.HasApiKey)
		require.Empty(t, view.Data.BaseUrl)
		require.Empty(t, view.Data.Model)
		require.Empty(t, view.Data.ApiKey)
		require.True(t, bytes.Equal(before, snapshot(t)))
		t.Logf("POST %s http=200 business=0", get)
	})
	for _, tc := range []struct {
		label, query, key string
		value             any
	}{
		{"query", "?clearApiKey=true", "model", "changed"},
		{"unknown", "", "api_key", secret},
		{"alias", "", "ApiKey", secret},
		{"nullable clear", "", "clearApiKey", nil},
		{"nullable replacement", "", "apiKey", nil},
		{"diagnostic mask", "", "apiKey", " [redacted] private "},
		{"mixed case mask", "", "apiKey", "[REDACTED]"},
		{"angle mask", "", "apiKey", "<redacted>"},
		{"control in key", "", "apiKey", "first\nsecond"},
		{"key in model", "", "model", secret},
		{"partial mask", "", "model", "abcd****wxyz"},
		{"nested key", "", "model", "synthetic%252Dprivate-value"},
		{"excessive encoding", "", "model", "name%25252Ddemo"},
		{"invalid encoding", "", "model", "%zz"},
		{"token in model", "", "model", "token=other-fixture"},
		{"encoded credential in path", "", "baseUrl", base + "/apiKey%3Dother-fixture"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			input := maps.Clone(form)
			input[tc.key] = tc.value
			var raw json.RawMessage
			a.check(t, admin, http.MethodPost, save+tc.query, input, 200, 400, &raw)
			require.False(t, bytes.Contains(raw, []byte(secret)))
			require.False(t, bytes.Contains(raw, []byte("other-fixture")))
			require.True(t, bytes.Equal(before, snapshot(t)))
			t.Logf("POST %s http=200 business=400", save)
		})
	}
	for _, mixed := range []bool{false, true} {
		label := "sealed"
		if mixed {
			label = "mixed"
			_, err := coll.UpdateOne(t.Context(), filter, bson.M{"$set": bson.M{"secret": secret}})
			require.NoError(t, err)
		}
		old := snapshot(t)
		for action, value := range map[string]any{"apiKey": "replacement", "clearApiKey": true} {
			t.Run(label+" old key on "+action, func(t *testing.T) {
				input := maps.Clone(form)
				input["model"], input[action] = secret, value
				var raw json.RawMessage
				a.check(t, admin, http.MethodPost, save, input, 200, 400, &raw)
				require.False(t, bytes.Contains(raw, []byte(secret)))
				require.True(t, bytes.Equal(old, snapshot(t)))
				t.Logf("POST %s http=200 business=400", save)
			})
		}
	}
	// 旧版把协议、服务地址和模型合存在同一字段。不安全的旧值不能再次出现在页面。
	for _, tc := range []struct{ label, key string }{
		{"protocol", secret + "|" + base + "|visible"},
		{"service", "openai|" + base + "/token%3D" + secret + "|visible"},
		{"model", "openai|" + base + "|password=" + secret},
		{"raw key", "openai|" + base + "|" + secret},
		{"ambiguous", "openai|" + base + "|" + secret + "|extra"},
	} {
		t.Run("legacy "+tc.label, func(t *testing.T) {
			id := primitive.NewObjectID()
			_, err := coll.ReplaceOne(t.Context(), filter, bson.M{
				"_id": before.Lookup("_id").ObjectID(), "platform": "ai", "status": model.StatusEnable,
				"revision": id.Hex(), "secret": secret, "key": tc.key,
			})
			require.NoError(t, err)
			old := snapshot(t)
			var raw json.RawMessage
			a.check(t, admin, http.MethodPost, get, bson.M{}, 200, 0, &raw)
			require.False(t, bytes.Contains(raw, []byte(secret)))
			var view types.AIConfigGetResp
			require.NoError(t, json.Unmarshal(raw, &view))
			require.NotNil(t, view.Data)
			require.True(t, view.Data.HasApiKey)
			require.Empty(t, view.Data.ApiKey)
			require.Equal(t, id.Hex(), view.Data.Revision)
			require.Equal(t, form["id"], view.Data.Id)
			require.True(t, bytes.Equal(old, snapshot(t)))
			t.Logf("POST %s http=200 business=0", get)
		})
	}
}
