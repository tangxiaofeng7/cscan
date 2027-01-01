package logic

import (
	"bytes"
	"encoding/json"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestAIConfigSecretEdits(t *testing.T) {
	old := &model.APIConfig{Key: "openai|https://local.invalid/v1|model", Secret: "fixture-old"}
	input := types.AIConfigSaveReq{Protocol: "openai", BaseUrl: "https://local.invalid/v1", Model: "new"}
	for name, placeholder := range map[string]string{
		"fixed mask": "****", "partial mask": "abcd****wxyz", "padded mask": "  **** ", "whitespace": " \t ",
	} {
		t.Run(name, func(t *testing.T) {
			change := input
			change.ApiKey = placeholder
			for _, doc := range []*model.APIConfig{nil, old} {
				secret, err := aiConfigSecret(&change, doc)
				require.Error(t, err)
				require.Empty(t, secret)
				require.NotContains(t, err.Error(), old.Secret)
			}
		})
	}
	secret, err := aiConfigSecret(&input, old)
	require.NoError(t, err)
	require.Equal(t, old.Secret, secret)
	input.Protocol = "anthropic"
	_, err = aiConfigSecret(&input, old)
	require.Error(t, err)
	input.Protocol = "openai"
	input.BaseUrl = "https://other.invalid"
	_, err = aiConfigSecret(&input, old)
	require.Error(t, err)
	input.ApiKey = "fixture-new"
	secret, err = aiConfigSecret(&input, old)
	require.NoError(t, err)
	require.Equal(t, "fixture-new", secret)
	input.ClearApiKey = true
	_, err = aiConfigSecret(&input, old)
	require.Error(t, err)
	input.ApiKey = ""
	secret, err = aiConfigSecret(&input, old)
	require.NoError(t, err)
	require.Empty(t, secret)
	for _, address := range []string{"https://local.invalid/?token=fixture", "https://user:fixture@local.invalid", "https://local.invalid|model"} {
		input.BaseUrl = address
		_, err = aiConfigSecret(&input, old)
		require.Error(t, err)
	}
}

func TestAIKeyStorageMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	s := &svc.ServiceContext{MongoDB: db}
	s.Config.AIConfigKey = "local fixture storage key"
	l := NewAIConfigLogic(ctx, s)
	store := model.NewAPIConfigModel(db)
	request := types.AIConfigSaveReq{Protocol: "openai", BaseUrl: "https://service.invalid/v1", Model: "demo"}
	const value = "disposable-example"
	save := func(code int) {
		t.Helper()
		result, err := l.SaveConfig(&request)
		require.NoError(t, err)
		require.Equal(t, code, result.Code)
		require.NotContains(t, result.Msg, value)
		if code != 0 {
			require.Empty(t, result.Revision)
			return
		}
		require.NotEmpty(t, result.Revision)
		require.NotEqual(t, request.Revision, result.Revision)
		request.Revision = result.Revision
	}
	load := func() *model.APIConfig {
		t.Helper()
		row, err := store.FindByPlatform(ctx, "ai")
		require.NoError(t, err)
		require.NotNil(t, row)
		return row
	}
	check := func() *model.APIConfig {
		t.Helper()
		row := load()
		require.Empty(t, row.Secret)
		require.NotEmpty(t, row.SealedSecret)
		plain, err := openAIConfigSecret(s.Config.AIConfigKey, row)
		require.NoError(t, err)
		require.Equal(t, value, plain)
		view, err := l.GetConfig()
		require.NoError(t, err)
		require.Equal(t, request.Id, view.Data.Id)
		require.Equal(t, request.Revision, view.Data.Revision)
		require.True(t, view.Data.HasApiKey)
		encoded, err := json.Marshal([]any{view, row})
		require.NoError(t, err)
		require.NotContains(t, string(encoded), value)
		require.NotContains(t, string(encoded), "SealedSecret")
		return row
	}
	require.NoError(t, store.InsertPlatform(ctx, &model.APIConfig{
		Platform: "ai", Key: "openai|https://service.invalid/v1|old", Secret: value, Status: "enable",
	}))
	current, err := l.GetConfig()
	require.NoError(t, err)
	require.Equal(t, model.InitialAPIConfigRevision, current.Data.Revision)
	request.Id, request.Revision = current.Data.Id, current.Data.Revision
	save(0) // An authorized save upgrades legacy storage, including a metadata-only edit.
	first := check()
	request.Model = "new"
	save(0)
	second := check()
	require.NotEqual(t, first.SealedSecret, second.SealedSecret)
	require.ErrorIs(t, store.UpdatePlatform(ctx, first.Id.Hex(), "ai", first.Revision, bson.M{"secret": "obsolete"}), model.ErrAPIConfigConflict)
	require.Equal(t, second.SealedSecret, check().SealedSecret)
	// A changed endpoint or an unavailable key must not expose or erase the saved value.
	first.Key = "openai|https://other.invalid/v1|demo"
	_, err = openAIConfigSecret(s.Config.AIConfigKey, first)
	require.Error(t, err)
	s.Config.AIConfigKey = "rotated"
	save(500)
	require.Equal(t, second.SealedSecret, load().SealedSecret)
	request.ClearApiKey = true
	save(0)
	require.Empty(t, load().SealedSecret)
	require.Empty(t, load().Secret)
	request.ClearApiKey, request.ApiKey = false, value
	s.Config.AIConfigKey = ""
	save(500)
	require.Empty(t, load().Secret)
	s.Config.AIConfigKey = "replacement fixture storage key"
	save(0)
	check()
}

func TestAIConfigReadAndPlatformIsolation(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("write-only", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB}
		row := bson.D{{Key: "_id", Value: primitive.NewObjectID()}, {Key: "platform", Value: "ai"}, {Key: "status", Value: model.StatusEnable}, {Key: "secret", Value: "fixture-private"}, {Key: "key", Value: "openai|https://local.invalid/v1|m"}}
		mt.AddMockResponses(reportCursor("api_config", row), reportCursor("api_config", row))
		res, err := NewAIConfigLogic(mt.Context(), s).GetConfig()
		require.NoError(mt, err)
		require.Zero(mt, res.Code)
		require.True(mt, res.Data.HasApiKey)
		require.Empty(mt, res.Data.ApiKey)
		encoded, err := json.Marshal(res)
		require.NoError(mt, err)
		require.NotContains(mt, string(encoded), "fixture-private")
		generic := NewOnlineAPILogic(mt.Context(), s)
		list, err := generic.ConfigList()
		require.NoError(mt, err)
		require.Zero(mt, list.Code)
		require.Empty(mt, list.List)
		for _, platform := range []string{"ai", "AI", " ai "} {
			denied, err := generic.ConfigSave(&types.APIConfigSaveReq{Platform: platform, Key: "fixture"})
			require.NoError(mt, err)
			require.Equal(mt, 400, denied.Code)
		}
		require.Len(mt, mt.GetAllStartedEvents(), 2)
	})
}

func TestAIConfigLegacyIsolationMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	s := &svc.ServiceContext{MongoDB: db}
	s.Config.AIConfigKey = "disposable configuration key"
	config := NewOnlineAPILogic(ctx, s)
	collection := db.Collection("api_config")
	for _, name := range []string{"ai", "Ai", " ai ", "\tAI\u3000"} {
		id := primitive.NewObjectID()
		_, err := collection.InsertOne(ctx, bson.M{"_id": id, "platform": name, "secret": "private-data"})
		require.NoError(t, err)
		for _, platform := range []string{name, "sample"} {
			denied, err := config.ConfigSave(&types.APIConfigSaveReq{Id: id.Hex(), Platform: platform, Secret: "new"})
			require.NoError(t, err)
			require.Contains(t, []int{400, 409}, denied.Code)
		}
		n, err := collection.CountDocuments(ctx, bson.M{"_id": id, "secret": "private-data"})
		require.NoError(t, err)
		require.EqualValues(t, 1, n)
	}
	saved, err := config.ConfigSave(&types.APIConfigSaveReq{Platform: "sample", Key: "demo", Status: "disable"})
	require.NoError(t, err)
	require.Zero(t, saved.Code)
	resp, err := config.ConfigList()
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	require.Len(t, resp.List, 1)
	require.Equal(t, "sample", resp.List[0].Platform)
	require.Equal(t, "****", resp.List[0].Key)
}

// Storage and display only. No provider is constructed and no message is sent.
func TestNotifyChannelSecretsMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	store := model.NewNotifyConfigStore(db, "fixture-notice-store")
	service := &svc.ServiceContext{NotifyConfigModel: store}
	for _, tc := range []struct {
		provider, replace string
		extra             map[string]any
	}{
		{"smtp", "password", nil},
		{"gotify", "token", nil},
		{"telegram", "botToken", nil},
		{"webhook", "bodyTemplate", map[string]any{"url": "private-url", "headers": map[string]any{"X-Test": "private-header"}}},
		{"feishu", "secret", map[string]any{"webhookUrl": "private-url"}},
		{"dingtalk", "secret", map[string]any{"webhookUrl": "private-url"}},
		{"wecom", "webhookUrl", nil},
		{"slack", "webhookUrl", nil},
		{"discord", "webhookUrl", nil},
		{"teams", "webhookUrl", nil},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			cfg := map[string]any{tc.replace: "private-original"}
			keys := []string{tc.replace}
			for field, value := range tc.extra {
				cfg[field] = value
				keys = append(keys, field)
			}
			encode := func(v any) string {
				t.Helper()
				b, err := json.Marshal(v)
				require.NoError(t, err)
				return string(b)
			}
			list := func() types.NotifyConfig {
				t.Helper()
				res, err := NewNotifyConfigListLogic(ctx, service).NotifyConfigList()
				require.NoError(t, err)
				require.Zero(t, res.Code)
				require.NotContains(t, encode(res), "private-")
				var found []types.NotifyConfig
				for _, row := range res.List {
					if row.Provider == tc.provider {
						found = append(found, row)
					}
				}
				require.Len(t, found, 1)
				require.ElementsMatch(t, keys, found[0].ConfiguredSecrets)
				return found[0]
			}
			save := func(req types.NotifyConfigSaveReq, want int) {
				t.Helper()
				resp, err := NewNotifyConfigSaveLogic(ctx, service).NotifyConfigSave(&req)
				require.NoError(t, err)
				require.Equal(t, want, resp.Code)
				require.NotContains(t, encode(resp), "private-")
			}
			req := types.NotifyConfigSaveReq{Name: "original", Provider: tc.provider, Config: encode(cfg), Status: "disable"}
			save(req, 0)
			row := list()
			stored := func() *model.NotifyConfig {
				t.Helper()
				result, err := store.FindById(ctx, row.Id)
				require.NoError(t, err)
				require.NotNil(t, result)
				return result
			}
			original := stored()
			require.JSONEq(t, req.Config, original.Config)
			checkStorage := func() {
				t.Helper()
				raw, err := db.Collection("notify_config").FindOne(ctx, bson.M{"provider": tc.provider}).Raw()
				require.NoError(t, err)
				require.False(t, bytes.Contains(raw, []byte("private-")), "channel fields persisted in plaintext")
				kind, sealed, ok := raw.Lookup("sealed_config").BinaryOK()
				require.True(t, ok && kind == 0 && len(sealed) > 0)
				require.NotContains(t, encode(stored()), "private-")
			}
			checkStorage()
			duplicate := req
			duplicate.Name = "duplicate"
			duplicate.Config = encode(map[string]string{tc.replace: "private-other"})
			save(duplicate, 409)
			require.Equal(t, original, stored())
			require.Equal(t, row, list())
			req.Id, req.Revision = row.Id, row.Revision
			req.KeepConfig, req.Config = true, row.Config
			for _, change := range []string{"name", "template", "status"} {
				switch change {
				case "name":
					req.Name = "updated"
				case "template":
					req.MessageTemplate = "updated text"
				case "status":
					req.Status = "enable"
				}
				save(req, 0)
				got := stored()
				require.Equal(t, original.Config, got.Config)
				require.Equal(t, req.Name, got.Name)
				require.Equal(t, req.MessageTemplate, got.MessageTemplate)
				require.Equal(t, req.Status, got.Status)
				req.Revision = list().Revision
			}
			req.KeepConfig = false
			req.Config = encode(map[string]string{tc.replace: "private-new"})
			save(req, 0)
			cfg[tc.replace] = "private-new"
			require.JSONEq(t, encode(cfg), stored().Config)
			checkStorage()
			require.NotEqual(t, req.Revision, list().Revision)
		})
	}
}

func TestNotifyConcurrentCreateMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	service := &svc.ServiceContext{NotifyConfigModel: model.NewNotifyConfigStore(db, "fixture-notice-store")}
	start := make(chan struct{})
	outcomes := make(chan int, 8)
	for range cap(outcomes) {
		go func() {
			<-start
			res, err := NewNotifyConfigSaveLogic(ctx, service).NotifyConfigSave(&types.NotifyConfigSaveReq{
				Name: "fixture", Provider: "mock", Config: "{}", Status: "disable",
			})
			if err != nil || res == nil {
				outcomes <- -1
				return
			}
			outcomes <- res.Code
		}()
	}
	close(start)
	counts := map[int]int{}
	for range cap(outcomes) {
		counts[<-outcomes]++
	}
	require.Equal(t, map[int]int{0: 1, 409: 7}, counts)
	rows, err := service.NotifyConfigModel.FindAll(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
}

func TestNotifyAmbiguousStoredFields(t *testing.T) {
	for _, stored := range []string{
		`{"server":"one.invalid","Server":"two.invalid","password":"private-value"}`,
		`{"password":"private-value","pass\u0077ord":"different"}`,
		`{"headers":{"X-Sample":"first","x-sample":"second"}}`,
	} {
		public, names := notifyConfigView(stored)
		require.JSONEq(t, "{}", public)
		require.Empty(t, names)
		result, err := mergeNotifyConfig(stored, "{}", nil)
		require.Error(t, err)
		require.Empty(t, result)
		require.NotContains(t, err.Error(), "private-value")
	}
}

func TestNotifyStoredHeaderRecovery(t *testing.T) {
	for _, tc := range []struct{ name, headers string }{
		{"text", `"{\"X-Test\":\"first\",\"X-\\u0054est\":\"second\"}"`},
		{"text case", `"{\"X-Test\":\"first\",\"x-test\":\"second\"}"`},
		{"object", `{"X-Test":"first","x-test":"second"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stored := `{"url":"private-url","headers": ` + tc.headers + ` ,"method":"POST"}`
			t.Run("display", func(t *testing.T) {
				public, names := notifyConfigView(stored)
				if public != "{}" || len(names) != 0 {
					t.Error("ambiguous configuration displayed as usable")
				}
			})
			t.Run("status", func(t *testing.T) {
				if _, err := notifyChannelStatus("webhook", stored, "enable", nil); err == nil {
					t.Error("enabled a channel with ambiguous stored headers")
				}
				status, err := notifyChannelStatus("webhook", stored, "disable", nil)
				if err != nil || status != "disable" {
					t.Error("could not disable a channel with ambiguous stored headers")
				}
			})
			t.Run("preserve", func(t *testing.T) {
				for _, patch := range []string{"{}", `{"headers":""}`, `{"headers":null}`} {
					if result, err := mergeNotifyConfig(stored, patch, nil); err == nil || result != "" {
						t.Error("silently reused or dropped ambiguous headers")
					}
				}
			})
			t.Run("clear", func(t *testing.T) {
				result, err := mergeNotifyConfig(stored, "{}", []string{"headers"})
				if err != nil || result != `{"method":"POST","url":"private-url"}` {
					t.Error("explicit clearing must remove only the ambiguous headers")
				}
			})
			t.Run("replace", func(t *testing.T) {
				result, err := mergeNotifyConfig(stored, `{"headers":"{\"X-Test\":\"edited\"}"}`, nil)
				if err != nil || result != `{"headers":{"X-Test":"edited"},"method":"POST","url":"private-url"}` {
					t.Fatal("explicit replacement must preserve the other channel fields")
				}
				if status, err := notifyChannelStatus("webhook", result, "enable", nil); err != nil || status != "enable" {
					t.Error("could not enable a repaired channel")
				}
			})
		})
	}

	for _, stored := range []string{
		`{"headers":{},"headers":{},"url":"first"}`,
		`{"headers":{"X":"1","x":"2"},"url":"first","Url":"second"}`,
		`{"headers":{"X":"1","x":"2"},"extra":{"a":"1","a":"2"}}`,
		`{"headers":{"X":"1","x":"2"}} {}`,
	} {
		if result, err := mergeNotifyConfig(stored, "{}", []string{"headers"}); err == nil || result != "" {
			t.Error("header recovery ignored ambiguity outside the replaced value")
		}
	}
}

func TestNotifyConfigWriteOnly(t *testing.T) {
	raw := `{"url":"https://example.invalid/fixture-url","headers":{"Authorization":"fixture-header"},"bodyTemplate":"fixture-body","method":"POST","unexpected":{"secret":"fixture-nested"}}`
	public, configured := notifyConfigView(raw)
	require.JSONEq(t, `{"method":"POST"}`, public)
	require.Equal(t, []string{"bodyTemplate", "headers", "url"}, configured)
	for _, s := range []string{"invalid fixture", `{"webhookUrl":"fixture","password":"fixture","botToken":"fixture","secret":"fixture","token":"fixture"}`, `{"serverUrl":"https://user:fixture@example.invalid","subject":{"password":"fixture"}}`} {
		require.NotContains(t, maskNotifyConfigSensitive(s), "fixture")
	}
	preserved, err := mergeNotifyConfig(raw, `{"method":"GET","url":"","headers":""}`, nil)
	require.NoError(t, err)
	require.Contains(t, preserved, "fixture-header")
	require.Contains(t, preserved, "fixture-url")
	_, err = mergeNotifyConfig(raw, `{"url":"https://new.invalid"}`, nil)
	require.Error(t, err)
	changed, err := mergeNotifyConfig(raw, `{"url":"https://new.invalid","headers":"{\"X-Api-Key\":\"new-value\"}"}`, []string{"bodyTemplate"})
	require.NoError(t, err)
	require.Contains(t, changed, `"headers":{"X-Api-Key":"new-value"}`)
	require.NotContains(t, changed, "fixture-header")
	require.NotContains(t, changed, "fixture-body")
	_, err = mergeNotifyConfig(raw, `{"url":"https://new.invalid"}`, []string{"url"})
	require.Error(t, err)
	_, err = mergeNotifyConfig(raw, `{"headers":"****"}`, nil)
	require.Error(t, err)
	_, err = mergeNotifyConfig(raw, `{"url":"https://new.invalid","headers":"invalid"}`, nil)
	require.Error(t, err)
}

func TestNotifyConfigTargetGuard(t *testing.T) {
	for _, tc := range []struct{ old, patch string }{
		{`{"webhookUrl":"https://old.invalid","secret":"value"}`, `{"webhookUrl":"https://new.invalid"}`},
		{`{"server":"old.invalid","password":"value"}`, `{"server":"new.invalid"}`},
		{`{"server":"old.invalid","password":"value","useTLS":true}`, `{"useTLS":false}`},
		{`{"serverUrl":"https://old.invalid","token":"value"}`, `{"serverUrl":"https://new.invalid"}`},
		{`{"chatId":"before","botToken":"value"}`, `{"chatId":"after"}`},
	} {
		_, err := mergeNotifyConfig(tc.old, tc.patch, nil)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "value")
	}
	old := `{"server":"old.invalid","password":"fixture","port":465}`
	config, err := mergeNotifyConfig(old, `{"subject":"changed","password":""}`, nil)
	require.NoError(t, err)
	require.Contains(t, config, "fixture")
	config, err = mergeNotifyConfig(old, `{"server":"new.invalid"}`, []string{"password"})
	require.NoError(t, err)
	require.NotContains(t, config, "fixture")
	status, err := notifyChannelStatus("smtp", config, "enable", []string{"password"})
	require.NoError(t, err)
	require.Equal(t, "disable", status)
	_, err = notifyChannelStatus("smtp", config, "enable", nil)
	require.Error(t, err)
}

func TestNotifyConfigSavedChannel(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("unavailable storage is not a version conflict", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s := &svc.ServiceContext{NotifyConfigModel: model.NewNotifyConfigModel(mt.DB)}
		mt.ClearEvents()
		mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private-store-detail"}))
		tester := NewNotifyConfigTestLogic(mt.Context(), s)
		req := &types.NotifyConfigTestReq{Id: primitive.NewObjectID().Hex(), Revision: "previous", Provider: "mock", Config: "{}"}
		resp, err := tester.NotifyConfigTest(req)
		require.NoError(mt, err)
		require.Equal(mt, 500, resp.Code)
		require.NotContains(mt, resp.Msg, "private-store-detail")
		req.Id = "invalid"
		resp, err = tester.NotifyConfigTest(req)
		require.NoError(mt, err)
		require.Equal(mt, 400, resp.Code)
		resp, err = NewNotifyConfigSaveLogic(mt.Context(), s).NotifyConfigSave(&types.NotifyConfigSaveReq{Id: req.Id, Provider: req.Provider})
		require.NoError(mt, err)
		require.Equal(mt, 400, resp.Code)
		require.Len(mt, mt.GetAllStartedEvents(), 1)
	})
	mt.Run("ordinary edit", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s := &svc.ServiceContext{NotifyConfigModel: model.NewNotifyConfigStore(mt.DB, "fixture-notice-store")}
		id := primitive.NewObjectID()
		record := bson.D{{Key: "_id", Value: id}, {Key: "provider", Value: "dingtalk"}, {Key: "config", Value: `{"webhookUrl":"https://old.invalid/fixture-url","secret":"fixture-secret"}`}}
		row := bson.D{{Key: "record", Value: record}, {Key: "hash", Value: int64(42)}}
		mt.AddMockResponses(reportCursor("notify_config", row), reportCursor("notify_config", row), mtest.CreateSuccessResponse(bson.E{Key: "n", Value: int32(1)}), reportCursor("notify_config", row))
		list, err := NewNotifyConfigListLogic(mt.Context(), s).NotifyConfigList()
		require.NoError(mt, err)
		require.Len(mt, list.List, 1)
		encoded, err := json.Marshal(list)
		require.NoError(mt, err)
		require.NotContains(mt, string(encoded), "fixture-")
		require.Equal(mt, []string{"secret", "webhookUrl"}, list.List[0].ConfiguredSecrets)
		saver := NewNotifyConfigSaveLogic(mt.Context(), s)
		req := &types.NotifyConfigSaveReq{Id: id.Hex(), Revision: list.List[0].Revision, Provider: "dingtalk", Config: "{}", Status: "enable", Name: "new"}
		changed, err := saver.NotifyConfigSave(req)
		require.NoError(mt, err)
		require.Zero(mt, changed.Code)
		req.Config = `{"webhookUrl":"https://new.invalid"}`
		denied, err := saver.NotifyConfigSave(req)
		require.NoError(mt, err)
		require.Equal(mt, 400, denied.Code)
		events := mt.GetAllStartedEvents()
		require.Equal(mt, "find", events[len(events)-1].CommandName)
		require.Equal(mt, "$$ROOT", events[len(events)-1].Command.Lookup("projection", "hash", "$toHashedIndexKey").StringValue())
		write := events[len(events)-2]
		require.Equal(mt, "update", write.CommandName)
		predicate := write.Command.Lookup("updates", "0", "q").Document()
		require.NotContains(mt, predicate.String(), "fixture-")
		require.Equal(mt, int64(42), predicate.Lookup("$expr", "$eq", "1", "$literal", "0").Int64())
	})
}
