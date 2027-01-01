package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/handler/ai"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestCredentialFormIntegrityMongo(t *testing.T) {
	a := newManagementAPI(t)
	a.s.Config.AIConfigKey = "configuration form fixture"
	ctx := t.Context()
	_, admin := a.account(t, "config-form-admin", model.RoleSuperadmin)
	coll := a.s.MongoDB.Collection("api_config")
	const save = "/api/v1/onlineapi/config/save"
	for _, tc := range []struct{ name, query, fields string }{
		{"duplicate", "", `"key":"first","key":"replacement"`},
		{"escaped", "", `"secret":"first","\u0073ecret":"replacement"`},
		{"case variant", "", `"key":"first","Key":"replacement"`},
		{"second value", "", `"key":"replacement"} {"ignored":true`},
		{"key mask", "", `"key":"abcd****wxyz"`},
		{"secret mask", "", `"secret":"****"`},
		{"padded mask", "", `"key":" abcd****wxyz "`},
		{"blank key", "", `"key":"  "`},
		{"blank secret", "", `"secret":"\t"`},
		{"query", "?id=other", `"key":"replacement"`},
		{"empty query", "?", `"key":"replacement"`},
		{"wrong id", "", `"configId":"other","key":"replacement"`},
		{"wrong case", "", `"Key":"replacement","version":"edited"`},
		{"text list", "", `"queries":"[]","key":"replacement"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := primitive.NewObjectID()
			doc := bson.M{"_id": id, "platform": id.Hex(), "key": "abcd_original_wxyz", "secret": "short", "status": model.StatusDisable}
			_, err := coll.InsertOne(ctx, doc)
			require.NoError(t, err)
			read := func() bson.Raw {
				t.Helper()
				raw, err := coll.FindOne(ctx, bson.M{"_id": id}).Raw()
				require.NoError(t, err)
				return raw
			}
			before := read()
			body := `{"platform":"` + id.Hex() + `","id":"` + id.Hex() + `","revision":"initial",` + tc.fields + `}`
			req := httptest.NewRequestWithContext(ctx, http.MethodPost, save+tc.query, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+admin)
			w := httptest.NewRecorder()
			a.app.Serve(w, req)
			require.Equal(t, http.StatusOK, w.Code)
			require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
			require.NotContains(t, w.Body.String(), "replacement")
			require.True(t, bytes.Equal(before, read()), "invalid form changed credentials or revision")
			var resp types.APIConfigSaveResp
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			require.Equal(t, 400, resp.Code)
			require.Empty(t, resp.Revision)

			a.post(t, admin, "onlineapi/config/save", types.APIConfigSaveReq{
				Platform: id.Hex(), Id: id.Hex(), Revision: "initial", Version: "edited",
			}, 0, nil)
			updated := read()
			require.Equal(t, "edited", updated.Lookup("version").StringValue())
			require.True(t, updated.Lookup("status").Equal(before.Lookup("status")))
			require.Empty(t, updated.Lookup("key").StringValue())
			require.Empty(t, updated.Lookup("secret").StringValue())
			require.True(t, updated.Lookup("sealed_credentials", "has_key").Boolean())
			require.True(t, updated.Lookup("sealed_credentials", "has_secret").Boolean())
		})
	}
	t.Run("new record with placeholder", func(t *testing.T) {
		platform := primitive.NewObjectID().Hex()
		a.post(t, admin, "onlineapi/config/save", types.APIConfigSaveReq{
			Platform: platform, Key: "****", Status: model.StatusDisable,
		}, 400, nil)
		n, err := coll.CountDocuments(ctx, bson.M{"platform": platform})
		require.NoError(t, err)
		require.Zero(t, n)
	})
}

func TestAIConfigAmbiguousClear(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for name, fields := range map[string]string{
		"duplicate":    `"clearApiKey":false,"clearApiKey":true`,
		"case variant": `"ClearApiKey":false,"clearApiKey":true`,
		"escaped":      `"clearApiKey":false,"clear\u0041piKey":true`,
		"second value": `"clearApiKey":true} {"ignored":true`,
	} {
		mt.Run(name, func(mt *mtest.T) {
			mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.api_config", mtest.FirstBatch,
				bson.D{{Key: "_id", Value: primitive.NewObjectID()}, {Key: "secret", Value: "private-fixture"}}),
				mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}))
			body := `{"protocol":"openai","baseUrl":"https://fixture.invalid","model":"fixture",` + fields + `}`
			r := httptest.NewRequest(http.MethodPost, "/api/v1/ai/config/save", strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			ai.AIConfigSaveHandler(&svc.ServiceContext{MongoDB: mt.DB})(w, r)
			require.Equal(mt, http.StatusOK, w.Code)
			var resp types.BaseResp
			require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &resp))
			require.NotContains(mt, w.Body.String(), "private-fixture")
			require.Equal(mt, 400, resp.Code)
			require.Equal(mt, "AI 配置参数格式错误", resp.Msg)
			require.Empty(mt, mt.GetAllStartedEvents())
		})
	}
}

func TestPlatformCredentialStorageMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	_, admin := a.account(t, "storage-admin", model.RoleSuperadmin)
	coll := a.s.MongoDB.Collection("api_config")
	const (
		save   = "onlineapi/config/save"
		master = "persistent synthetic settings key"
		key    = "private-sample-platform-key"
		secret = "private-sample-platform-secret"
	)
	rejected := func(t *testing.T, req types.APIConfigSaveReq) {
		t.Helper()
		var raw json.RawMessage
		a.post(t, admin, save, req, 503, &raw)
		require.JSONEq(t, `{"code":503,"reason":"CREDENTIAL_STORAGE_UNAVAILABLE","msg":"无法保护或读取凭据，未保存。请联系管理员核对服务端加密密钥。"}`, string(raw))
		for _, private := range []string{master, key, secret} {
			require.False(t, bytes.Contains(raw, []byte(private)))
		}
	}
	t.Run("no persistent key", func(t *testing.T) {
		a.s.Config.AIConfigKey = ""
		req := types.APIConfigSaveReq{Platform: "offline", Key: key, Status: model.StatusDisable}
		rejected(t, req)
		n, err := coll.CountDocuments(ctx, bson.M{"platform": req.Platform})
		require.NoError(t, err)
		require.Zero(t, n)
	})
	t.Run("disable a legacy row with its displayed default version", func(t *testing.T) {
		a.s.Config.AIConfigKey = ""
		id := primitive.NewObjectID()
		_, err := coll.InsertOne(ctx, bson.M{
			"_id": id, "platform": "fofa", "status": model.StatusEnable, "key": key, "secret": secret,
		})
		require.NoError(t, err)
		req := types.APIConfigSaveReq{
			Id: id.Hex(), Platform: "fofa", Revision: "initial", Status: model.StatusDisable, Version: "v5",
		}
		rejected(t, req)
		req.Version = "v1"
		a.post(t, admin, save, req, 0, nil)
		row, err := coll.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		require.Equal(t, model.StatusDisable, row.Lookup("status").StringValue())
		require.Zero(t, row.Lookup("version").Type)
		require.True(t, row.Lookup("key").StringValue() == key && row.Lookup("secret").StringValue() == secret)
	})
	for _, action := range []string{"create", "legacy edit"} {
		t.Run(action, func(t *testing.T) {
			a.s.Config.AIConfigKey = master
			platform := primitive.NewObjectID().Hex()
			filter := bson.M{"platform": platform}
			read := func() bson.Raw {
				t.Helper()
				raw, err := coll.FindOne(ctx, filter).Raw()
				require.NoError(t, err)
				return raw
			}
			req := types.APIConfigSaveReq{Platform: platform, Key: key, Secret: secret, Status: model.StatusDisable}
			if action == "legacy edit" {
				id := primitive.NewObjectID()
				_, err := coll.InsertOne(ctx, bson.M{
					"_id": id, "platform": platform, "key": key, "secret": secret, "status": model.StatusDisable,
				})
				require.NoError(t, err)
				req.Id, req.Revision, req.Key, req.Secret = id.Hex(), "initial", "", ""
			}
			var saved types.APIConfigSaveResp
			a.post(t, admin, save, req, 0, &saved)
			require.NotEmpty(t, saved.Revision)
			before := read()
			for _, value := range []string{key, secret, master} {
				require.False(t, bytes.Contains(before, []byte(value)), "plaintext found in stored configuration")
			}
			require.NotZero(t, before.Lookup("sealed_credentials").Type)
			id := before.Lookup("_id").ObjectID().Hex()
			if req.Id != "" {
				require.Equal(t, req.Id, id)
			}
			// A read-only console must not need a decryption key to display presence.
			a.s.Config.AIConfigKey = ""
			var list types.APIConfigListResp
			a.post(t, admin, "onlineapi/config/list", struct{}{}, 0, &list)
			found := false
			for _, item := range list.List {
				if item.Id == id {
					found = true
					require.Equal(t, "****", item.Key)
					require.Equal(t, "****", item.Secret)
					require.Equal(t, saved.Revision, item.Revision)
				}
			}
			require.True(t, found)
			require.True(t, bytes.Equal(before, read()))
			change := types.APIConfigSaveReq{Id: id, Revision: saved.Revision, Platform: platform, Key: "replacement"}
			for _, unavailable := range []string{"", "different storage key"} {
				a.s.Config.AIConfigKey = unavailable
				rejected(t, change)
				require.True(t, bytes.Equal(before, read()))
			}
			change.Key, change.Status = "", model.StatusEnable
			rejected(t, change)
			require.True(t, bytes.Equal(before, read()))
			change.Status = model.StatusDisable
			a.post(t, admin, save, change, 0, &saved)
			require.NotEqual(t, change.Revision, saved.Revision)
			require.True(t, before.Lookup("sealed_credentials").Equal(read().Lookup("sealed_credentials")))
		})
	}
}
