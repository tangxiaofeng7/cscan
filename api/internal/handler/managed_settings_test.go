package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"cscan/api/internal/handler/ai"
	"cscan/api/internal/handler/asset"
	"cscan/api/internal/handler/cert"
	"cscan/api/internal/handler/dashboard"
	"cscan/api/internal/handler/notify"
	"cscan/api/internal/handler/onlineapi"
	"cscan/api/internal/handler/role"
	"cscan/api/internal/handler/user"
	"cscan/api/internal/handler/worker"
	"cscan/api/internal/svc"
	"cscan/pkg/testdb"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type settingReply struct {
	Configured bool
	Code       int
	Revision   string
	Config     map[string]any
}

// Only call the configuration handlers with in-memory HTTP requests. No live users or HTTP server.
func invokeSetting(handler http.HandlerFunc, body map[string]any) settingReply {
	data, err := json.Marshal(body)
	if err != nil {
		return settingReply{Code: -1}
	}
	req := httptest.NewRequest("POST", "/", bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var reply settingReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
		return settingReply{Code: -2}
	}
	return reply
}

func TestManagedSettingsMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().SetHosts([]string{net.JoinHostPort("127.0.0.1", port)}).SetDirect(true))
	require.NoError(t, err)
	t.Cleanup(func() { closeFixtureClient(t, client) })
	for _, key := range []string{"branding_config", "registration_config"} {
		t.Run(key, func(t *testing.T) {
			db := client.Database("prefs_" + primitive.NewObjectID().Hex())
			defer func() { require.NoError(t, db.Drop(context.Background())) }()
			c := db.Collection("system_config")
			s := &svc.ServiceContext{MongoClient: client, MongoDB: db}
			s.Config.Mongo.DbName = db.Name()
			get, save := notify.BrandingConfigGetHandler(s), notify.BrandingConfigSaveHandler(s)
			legacy := bson.M{"title": "Previous", "logodata": ""}
			if key == "registration_config" {
				get, save = user.RegistrationConfigGetHandler(s), user.RegistrationConfigSaveHandler(s)
				legacy = bson.M{"enabled": false, "requireapproval": true}
			}
			read := func() settingReply { return invokeSetting(get, map[string]any{}) }
			write := func(rev string, sequence int) settingReply {
				input := map[string]any{}
				if rev != "" {
					input["revision"] = rev
				}
				if key == "registration_config" {
					input["enabled"] = sequence%2 == 0
					input["requireApproval"] = sequence%3 == 0
				} else {
					input["logoData"] = ""
					input["title"] = fmt.Sprintf(" Brand %d ", sequence)
				}
				return invokeSetting(save, input)
			}
			runWriters := func(t *testing.T, rev string) settingReply {
				t.Helper()
				gate := make(chan struct{})
				type submission struct {
					sequence int
					settingReply
				}
				responses := make(chan submission, 8)
				for i := 0; i < cap(responses); i++ {
					go func(n int) { <-gate; responses <- submission{n, write(rev, n)} }(i)
				}
				close(gate)
				var winner settingReply
				counts := map[int]int{}
				for i := 0; i < cap(responses); i++ {
					response := <-responses
					counts[response.Code]++
					if response.Code == 0 {
						winner = response.settingReply
						if key == "registration_config" {
							require.True(t, winner.Configured)
							require.Equal(t, response.sequence%2 == 0, winner.Config["enabled"])
							require.Equal(t, response.sequence%3 == 0, winner.Config["requireApproval"])
						} else {
							require.Equal(t, fmt.Sprintf("Brand %d", response.sequence), winner.Config["title"])
							require.Equal(t, "", winner.Config["logoData"])
						}
						require.NotContains(t, winner.Config, "extension")
					} else {
						require.Empty(t, response.Config)
					}
				}
				t.Logf("submitted=8 successful=%d conflicts=%d", counts[0], counts[409])
				require.Equal(t, map[int]int{0: 1, 409: 7}, counts)
				require.Regexp(t, "^[0-9a-f]{24}$", winner.Revision)
				require.NotEqual(t, rev, winner.Revision)
				require.Equal(t, winner, read())
				require.Equal(t, 409, write(rev, 9).Code)
				require.Equal(t, winner, read())
				n, err := c.CountDocuments(ctx, bson.M{"key": key})
				require.NoError(t, err)
				require.EqualValues(t, 1, n)
				return winner
			}
			reset := func(t *testing.T) {
				_, err := c.DeleteMany(ctx, bson.M{"key": key})
				require.NoError(t, err)
			}
			t.Run("creation_and_same_version_edits", func(t *testing.T) {
				initial := read()
				require.Zero(t, initial.Code)
				first := runWriters(t, "absent")
				require.Equal(t, "absent", initial.Revision)
				second := runWriters(t, first.Revision)
				for _, rev := range []string{"", "legacy", "absent", "broken", "000000000000000000000000"} {
					require.NotZero(t, write(rev, 30).Code)
				}
				require.Equal(t, second, read())
			})
			t.Run("late_response_after_edit", func(t *testing.T) {
				reset(t)
				first := write("absent", 1)
				require.Zero(t, first.Code)
				old := read()
				updated := write(old.Revision, 2)
				require.Zero(t, updated.Code)
				late := write(old.Revision, 3)
				t.Logf("late=%d latest_preserved=%t", late.Code, reflect.DeepEqual(read(), updated))
				require.Equal(t, 409, late.Code)
				require.Equal(t, updated, read())
			})
			t.Run("versionless_and_legacy", func(t *testing.T) {
				reset(t)
				require.NotZero(t, write("", 1).Code)
				id := primitive.NewObjectID()
				historical := bson.M{"extension": "preserved"}
				for field, value := range legacy {
					historical[field] = value
				}
				_, err := c.InsertOne(ctx, bson.M{"_id": id, "key": key, "config": historical, "note": "keep"})
				require.NoError(t, err)
				before := read()
				require.Equal(t, "legacy", before.Revision)
				require.NotZero(t, write("", 1).Code)
				require.Equal(t, before, read())
				runWriters(t, before.Revision)
				require.NoError(t, c.FindOne(ctx, bson.M{"_id": id, "note": "keep", "config.extension": "preserved"}).Err())
			})
			t.Run("duplicate_is_not_a_default", func(t *testing.T) {
				reset(t)
				for range 2 {
					_, err := c.InsertOne(ctx, bson.M{"key": key, "config": legacy})
					require.NoError(t, err)
				}
				require.NotZero(t, read().Code)
				require.Nil(t, read().Config)
				for _, rev := range []string{"absent", "legacy", ""} {
					require.NotZero(t, write(rev, 1).Code)
				}
				n, err := c.CountDocuments(ctx, bson.M{"key": key, "revision": bson.M{"$exists": false}})
				require.NoError(t, err)
				require.EqualValues(t, 2, n)
			})
			t.Run("ambiguous_key_type", func(t *testing.T) {
				reset(t)
				_, err := c.InsertOne(ctx, bson.M{"key": bson.A{key}, "config": legacy})
				require.NoError(t, err)
				before, err := c.FindOne(ctx, bson.M{"key": key}).Raw()
				require.NoError(t, err)
				require.NotZero(t, read().Code)
				require.NotZero(t, write("legacy", 4).Code)
				require.NotZero(t, write("absent", 4).Code)
				after, err := c.FindOne(ctx, bson.M{"key": key}).Raw()
				require.NoError(t, err)
				require.Equal(t, before, after)
			})
			t.Run("incomplete_submission", func(t *testing.T) {
				reset(t)
				initial := write("absent", 1)
				require.Zero(t, initial.Code)
				for _, body := range []map[string]any{
					{"revision": initial.Revision},
					{"revision": initial.Revision, "title": "partial", "enabled": true},
					{"revision": initial.Revision, "logoData": "", "requireApproval": false},
				} {
					require.NotZero(t, invokeSetting(save, body).Code)
					require.Equal(t, initial, read())
				}
			})
			t.Run("invalid_fields_cannot_be_overwritten", func(t *testing.T) {
				for _, doc := range []bson.M{
					{"config": legacy, "revision": nil}, {"config": legacy, "revision": ""}, {"config": legacy, "revision": "legacy"},
					{"config": legacy, "revision": 17}, {"config": bson.M{}}, {"config": nil},
					{"config": bson.M{"enabled": false, "title": "partial"}},
					{"config": bson.M{"enabled": 1, "requireapproval": true, "title": primitive.Binary{Data: []byte("test")}, "logodata": ""}},
					{"config": legacy, "revision": "ABCDEFABCDEFABCDEFABCDEF"},
				} {
					reset(t)
					doc["key"] = key
					_, err := c.InsertOne(ctx, doc)
					require.NoError(t, err)
					// Compare the original BSON bytes by key. A bson.M predicate can change
					// nested field order when re-encoded and fail a document equality query.
					before, err := c.FindOne(ctx, bson.M{"key": key}).Raw()
					require.NoError(t, err)
					require.NotZero(t, read().Code)
					require.NotZero(t, write("legacy", 4).Code)
					require.NotZero(t, write("absent", 4).Code)
					after, err := c.FindOne(ctx, bson.M{"key": key}).Raw()
					require.NoError(t, err)
					require.Equal(t, before, after)
				}
			})
		})
	}
}

func TestSettingsInputPrivacy(t *testing.T) {
	for _, tc := range []struct {
		name         string
		handler      http.HandlerFunc
		status, code int
		msg          string
	}{
		{"AIConfigSave", ai.AIConfigSaveHandler(nil), 200, xerr.ParamError, "AI 配置参数格式错误"},
		{"AssetList", asset.AssetListHandler(nil), 200, xerr.ParamError, "请求参数格式错误"},
		{"CertList", cert.CertListHandler(nil), 200, xerr.ParamError, "请求参数格式错误"},
		{"DashboardChanges", dashboard.DashboardChangesHandler(nil), 200, xerr.ParamError, "请求参数格式错误"},
		{"OnlineImportProgress", onlineapi.OnlineImportProgressHandler(nil), 200, xerr.ParamError, "请求参数格式错误"},
		{"PersonalSettings", user.SaveScanConfigHandler(nil), 200, xerr.ParamError, "个人配置参数格式错误"},
		{"AIConfigModels", ai.AIConfigModelsHandler(nil), 200, xerr.ParamError, "AI 配置参数格式错误"},
		{"AIConfigTest", ai.AIConfigTestHandler(nil), 200, xerr.ParamError, "AI 配置参数格式错误"},
		{"APIConfigSave", onlineapi.APIConfigSaveHandler(nil), 200, xerr.ParamError, "API 配置参数格式错误"},
		{"HighRiskFilterConfigSave", notify.HighRiskFilterConfigSaveHandler(nil), 200, xerr.ParamError, "通知过滤配置参数格式错误"},
		{"theme", notify.ThemeConfigSaveHandler(nil), 400, 400, "主题配置参数格式错误"},
		{"branding", notify.BrandingConfigSaveHandler(nil), 200, xerr.ParamError, "品牌配置参数格式错误"},
		{"registration", user.RegistrationConfigSaveHandler(nil), 200, xerr.ParamError, "注册配置参数格式错误"},
		{"login", user.LoginHandler(&svc.ServiceContext{}), 200, xerr.ParamError, "登录参数格式错误"},
		{"register", user.RegisterHandler(nil), 200, xerr.ParamError, "注册参数格式错误"},
		{"create", user.UserCreateHandler(nil), 200, xerr.ParamError, "用户参数格式错误"},
		{"update", user.UserUpdateHandler(nil), 200, xerr.ParamError, "用户参数格式错误"},
		{"UserList", user.UserListHandler(nil), 200, xerr.ParamError, "用户参数格式错误"},
		{"UserDelete", user.UserDeleteHandler(nil), 200, xerr.ParamError, "用户参数格式错误"},
		{"UserApprove", user.UserApproveHandler(nil), 200, xerr.ParamError, "用户参数格式错误"},
		{"UserProfileUpdate", user.UserProfileUpdateHandler(nil), 200, xerr.ParamError, "个人资料参数格式错误"},
		{"UserPasswordChange", user.UserPasswordChangeHandler(nil), 200, xerr.ParamError, "修改密码参数格式错误"},
		{"UserTokenCreate", user.UserTokenCreateHandler(nil), 200, xerr.ParamError, "令牌参数格式错误"},
		{"UserTokenSetStatus", user.UserTokenSetStatusHandler(nil), 200, xerr.ParamError, "令牌参数格式错误"},
		{"RoleDetail", role.RoleDetailHandler(nil), 200, xerr.ParamError, "角色参数格式错误"},
		{"RoleCreate", role.RoleCreateHandler(nil), 200, xerr.ParamError, "角色参数格式错误"},
		{"RoleUpdate", role.RoleUpdateHandler(nil), 200, xerr.ParamError, "角色参数格式错误"},
		{"RoleDelete", role.RoleDeleteHandler(nil), 200, xerr.ParamError, "角色参数格式错误"},
		{"reset", user.UserResetPasswordHandler(nil), 200, xerr.ParamError, "重置密码参数格式错误"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(`{"private":"fixture-private",`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			tc.handler(rec, req)
			require.Equal(t, tc.status, rec.Code)
			require.JSONEq(t, fmt.Sprintf(`{"code":%d,"msg":%q}`, tc.code, tc.msg), rec.Body.String())
		})
	}
}

func TestPlainInputErrorPrivacy(t *testing.T) {
	for name, handle := range map[string]http.HandlerFunc{
		"diff":    asset.AssetDiffListHandler(nil),
		"stats":   asset.AssetDiffStatHandler(nil),
		"install": worker.WorkerInstallCommandHandler(nil),
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(`{"private":"fixture-private",`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			handle(rec, req)
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Equal(t, "text/plain; charset=utf-8", rec.Header().Get("Content-Type"))
			require.Equal(t, "请求参数格式错误\n", rec.Body.String())
		})
	}
}

func TestAIConfigSavedActions(t *testing.T) {
	t.Setenv("CSCAN_DEV", "1")
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-saved" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"fixture-model"}]}`))
		case "POST /v1/chat/completions":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"fixture-private"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(provider.Close)

	call := func(t *testing.T, handler http.HandlerFunc, input map[string]string, want string) {
		t.Helper()
		body, err := json.Marshal(input)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		require.JSONEq(t, want, rec.Body.String())
	}
	check := func(t *testing.T, s *svc.ServiceContext, id, revision string) {
		t.Helper()
		input := map[string]string{"id": id, "revision": revision, "protocol": "openai", "baseUrl": provider.URL}
		call(t, ai.AIConfigModelsHandler(s), input, `{"code":0,"msg":"success","models":["fixture-model"]}`)
		input["model"] = "fixture-model"
		call(t, ai.AIConfigTestHandler(s), input, `{"code":0,"msg":"success"}`)
	}
	t.Run("save and reuse with isolated Mongo", func(t *testing.T) {
		s := isolatedConsoleDB(t)
		s.Config.AIConfigKey = "fixture-storage-key"
		save := map[string]string{"protocol": "openai", "baseUrl": provider.URL, "model": "fixture-model", "apiKey": "fixture-saved"}
		saveAndVerify := func() {
			t.Helper()
			data, err := json.Marshal(save)
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(data))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			ai.AIConfigSaveHandler(s)(rec, req)
			require.Equal(t, http.StatusOK, rec.Code)
			var stored bson.M
			require.NoError(t, s.MongoDB.Collection("api_config").FindOne(t.Context(), bson.M{"platform": "ai"}).Decode(&stored))
			require.Empty(t, stored["secret"])
			require.NotEmpty(t, stored["sealed_secret"])
			revision := stored["revision"].(string)
			require.NotEmpty(t, revision)
			require.NotEqual(t, save["revision"], revision)
			require.JSONEq(t, fmt.Sprintf(`{"code":0,"msg":"保存成功","revision":%q}`, revision), rec.Body.String())
			save["id"], save["revision"] = stored["_id"].(primitive.ObjectID).Hex(), revision
		}
		saveAndVerify()
		check(t, s, save["id"], save["revision"])
		delete(save, "apiKey")
		saveAndVerify()
		check(t, s, save["id"], save["revision"])
	})
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("model list and connection test", func(mt *mtest.T) {
		id := primitive.NewObjectID()
		doc := bson.D{
			{Key: "_id", Value: id},
			{Key: "platform", Value: "ai"}, {Key: "status", Value: "enable"},
			{Key: "key", Value: "openai|" + provider.URL + "|fixture-model"}, {Key: "secret", Value: "fixture-saved"},
		}
		reply := mtest.CreateCursorResponse(0, "test.api_config", mtest.FirstBatch, doc)
		mt.AddMockResponses(reply, reply)
		check(mt.T, &svc.ServiceContext{MongoDB: mt.DB}, id.Hex(), "initial")
	})
}

func TestThemeSaveResponse(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("changed after read", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoClient: mt.Client}
		s.Config.Mongo.DbName = mt.DB.Name()
		row := bson.D{{Key: "_id", Value: "legacy"}, {Key: "key", Value: "theme_config"},
			{Key: "config", Value: bson.M{"theme": "light", "note": "private-fixture"}}}
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.system_config", mtest.FirstBatch, row),
			mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0}))
		req := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(`{"theme":"dark"}`))
		rec := httptest.NewRecorder()
		notify.ThemeConfigSaveHandler(s)(rec, req)
		require.Equal(mt, http.StatusOK, rec.Code)
		require.JSONEq(mt, `{"code":409,"msg":"主题配置已变化，请重新加载"}`, rec.Body.String())
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 2)
		require.Equal(mt, "update", events[1].CommandName)
		filter := events[1].Command.Lookup("updates", "0", "q").Document()
		require.Equal(mt, "legacy", filter.Lookup("_id", "$eq").StringValue())
		require.Equal(mt, "light", filter.Lookup("config", "$eq", "theme").StringValue())
		require.False(mt, filter.Lookup("revision", "$exists").Boolean())
	})
	mt.Run("driver failure and retry", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoClient: mt.Client}
		s.Config.Mongo.DbName = mt.DB.Name()
		empty := mtest.CreateCursorResponse(0, "test.system_config", mtest.FirstBatch)
		mt.AddMockResponses(empty, mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "fixture-private-storage"}),
			empty, mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}))
		save := notify.ThemeConfigSaveHandler(s)
		call := func() *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(`{"theme":"dark","themeStyle":"classic"}`))
			rec := httptest.NewRecorder()
			save(rec, req)
			require.Equal(mt, http.StatusOK, rec.Code)
			require.Equal(mt, "application/json", rec.Header().Get("Content-Type"))
			return rec
		}
		require.JSONEq(mt, `{"code":500,"msg":"保存主题配置失败"}`, call().Body.String())
		var result settingReply
		require.NoError(mt, json.Unmarshal(call().Body.Bytes(), &result))
		require.Zero(mt, result.Code)
		require.Equal(mt, "dark", result.Config["theme"])
		require.Equal(mt, "classic", result.Config["themeStyle"])
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 4)
		for i, command := range []string{"find", "insert", "find", "insert"} {
			require.Equal(mt, command, events[i].CommandName)
		}
	})
}

func closeFixtureClient(t *testing.T, client *mongo.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Disconnect(ctx); err != nil {
		t.Errorf("disconnect settings fixture: %T", err)
	}
}
