package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"cscan/api/internal/handler/ai"
	"cscan/api/internal/handler/notify"
	"cscan/api/internal/handler/onlineapi"
	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// 与路由表的静态覆盖检查互补，走登录、角色和令牌检查以及正式配置处理器。
// 不启动 WebSocket、后台订阅或真实第三方服务。
func TestManagedSettingsAccessMongo(t *testing.T) {
	s := isolatedConsoleDB(t)
	ctx, db := t.Context(), s.MongoDB
	s.Config.Auth.AccessSecret = primitive.NewObjectID().Hex()
	s.Config.Auth.AccessExpire = 600
	s.RoleModel = model.NewRoleModel(db)
	s.UserTokenModel = model.NewUserTokenModel(db)
	s.NotifyConfigModel = model.NewNotifyConfigModel(db)
	_, err := db.Collection(model.RoleCollection).InsertMany(ctx, []any{
		model.Role{Name: "reader", MenuPaths: []string{"/ai-config", "/settings-notify", "/space-engine/api-config"}},
		model.Role{Name: model.RoleAdmin, MenuPaths: model.MenuPathList()},
	})
	require.NoError(t, err)
	login := func(role string) (*model.User, string) {
		t.Helper()
		password := primitive.NewObjectID().Hex()
		account := &model.User{Role: role, Username: role, Status: model.StatusEnable, Password: password}
		require.NoError(t, s.UserModel.Insert(ctx, account))
		reply, err := logic.NewLoginLogic(ctx, s).Login(&types.LoginReq{Username: role, Password: password})
		require.NoError(t, err)
		require.Zero(t, reply.Code)
		require.NotEmpty(t, reply.Token)
		return account, reply.Token
	}
	_, reader := login("reader")
	owner, admin := login(model.RoleAdmin)
	pat, err := model.GeneratePAT()
	require.NoError(t, err)
	require.NoError(t, s.UserTokenModel.Insert(ctx, &model.UserToken{
		UserId: owner.Id, SessionVersion: owner.SessionVersion, TokenHash: model.HashPAT(pat), Scopes: []string{"notify:read"}, Name: "notification list",
	}))
	auth := middleware.NewAuthMiddleware(s.Config.Auth.AccessSecret).WithPAT(lookupPersonalToken(s), nil, s.UserModel).
		WithRoleAdmin(s.IsAdminRole).WithSessionLookup(s.UserModel.FindSessionByID)
	var deliveries atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deliveries.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(sink.Close)
	const secret = "local-only-private-marker"
	aiID := primitive.NewObjectID()
	_, err = db.Collection("api_config").InsertMany(ctx, []any{
		model.APIConfig{Id: aiID, Platform: "ai", Key: "openai|" + sink.URL + "|local-model", Secret: secret, Status: "enable"},
		model.APIConfig{Id: primitive.NewObjectID(), Platform: "fixture", Key: secret, Status: "enable"},
	})
	require.NoError(t, err)
	cfg, err := json.Marshal(map[string]string{"url": sink.URL + "/" + secret})
	require.NoError(t, err)
	channel := model.NotifyConfig{Id: primitive.NewObjectID(), Name: "fixture", Provider: "webhook", Status: "enable", Config: string(cfg)}
	_, err = db.Collection("notify_config").InsertOne(ctx, channel)
	require.NoError(t, err)
	snapshot := func() []bson.Raw {
		t.Helper()
		var all []bson.Raw
		for _, name := range []string{"api_config", "notify_config"} {
			cur, err := db.Collection(name).Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
			require.NoError(t, err)
			var rows []bson.Raw
			require.NoError(t, cur.All(ctx, &rows))
			all = append(all, rows...)
		}
		return all
	}
	before := snapshot()
	require.Len(t, before, 3)
	type endpoint struct {
		path      string
		adminOnly bool
		handler   http.HandlerFunc
		input     any
	}
	id, rev := channel.Id.Hex(), channel.EditRevision()
	routes := []endpoint{
		{"onlineapi/config/list", false, onlineapi.APIConfigListHandler(s), bson.M{}},
		{"onlineapi/config/save", false, onlineapi.APIConfigSaveHandler(s), types.APIConfigSaveReq{Id: aiID.Hex(), Platform: "ai", Key: "changed"}},
		{"ai/config/get", true, ai.AIConfigGetHandler(s), bson.M{}},
		{"ai/config/save", true, ai.AIConfigSaveHandler(s), types.AIConfigSaveReq{Protocol: "openai", BaseUrl: sink.URL, Model: "changed"}},
		{"ai/config/models", true, ai.AIConfigModelsHandler(s), types.AIConfigActionReq{Protocol: "openai", BaseUrl: sink.URL}},
		{"ai/config/test", true, ai.AIConfigTestHandler(s), types.AIConfigActionReq{Protocol: "openai", BaseUrl: sink.URL, Model: "local-model"}},
		{"notify/config/list", false, notify.NotifyConfigListHandler(s), bson.M{}},
		{"notify/config/test", false, notify.NotifyConfigTestHandler(s), types.NotifyConfigTestReq{Id: id, Revision: rev, Provider: "webhook", Config: "{}"}},
		{"notify/config/save", true, notify.NotifyConfigSaveHandler(s), types.NotifyConfigSaveReq{Id: id, Revision: rev, Provider: "webhook", Name: "changed", Config: "{}", KeepConfig: true, Status: "disable"}},
		{"notify/config/delete", true, notify.NotifyConfigDeleteHandler(s), types.NotifyConfigDeleteReq{Id: id, Revision: rev}},
	}
	call := func(route endpoint, token string, want int) []byte {
		t.Helper()
		path := "/api/v1/" + route.path
		body, err := json.Marshal(route.input)
		require.NoError(t, err)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		auth.Handle(middleware.ConsoleAccess(req.Method, path, s.ConsoleRole, route.adminOnly, route.handler))(w, req)
		require.Equal(t, want, w.Code, route.path)
		require.NotContains(t, w.Body.String(), secret)
		return w.Body.Bytes()
	}
	for _, route := range routes {
		if route.path == "onlineapi/config/list" {
			var reply types.APIConfigListResp
			require.NoError(t, json.Unmarshal(call(route, reader, 200), &reply))
			require.Zero(t, reply.Code)
			require.Len(t, reply.List, 1)
			require.Equal(t, "fixture", reply.List[0].Platform)
			require.Contains(t, reply.List[0].Key, "****")
		} else {
			call(route, reader, 403)
		}
		if route.path == "notify/config/list" {
			for _, token := range []string{pat, admin} {
				var reply struct {
					Code int
					Data *types.NotifyConfigListResp
				}
				require.NoError(t, json.Unmarshal(call(route, token, 200), &reply))
				require.Zero(t, reply.Code)
				require.NotNil(t, reply.Data)
				require.Zero(t, reply.Data.Code)
				require.Len(t, reply.Data.List, 1)
				require.Equal(t, "{}", reply.Data.List[0].Config)
				require.Equal(t, []string{"url"}, reply.Data.List[0].ConfiguredSecrets)
			}
		} else {
			call(route, pat, 403)
		}
	}
	require.Zero(t, deliveries.Load())
	require.Equal(t, before, snapshot())
	for _, route := range routes {
		switch route.path {
		case "ai/config/get":
			var reply types.AIConfigGetResp
			require.NoError(t, json.Unmarshal(call(route, admin, 200), &reply))
			require.Zero(t, reply.Code)
			require.NotNil(t, reply.Data)
			require.True(t, reply.Data.HasApiKey)
			require.Empty(t, reply.Data.ApiKey)
		case "onlineapi/config/save":
			var reply types.APIConfigSaveResp
			require.NoError(t, json.Unmarshal(call(route, admin, 200), &reply))
			require.Equal(t, 400, reply.Code)
		case "notify/config/test":
			var reply struct {
				Code int
				Data *types.BaseResp
			}
			require.NoError(t, json.Unmarshal(call(route, admin, 200), &reply))
			require.Zero(t, reply.Code)
			require.NotNil(t, reply.Data)
			require.Zero(t, reply.Data.Code)
		}
	}
	require.EqualValues(t, 1, deliveries.Load())
	require.NoError(t, s.UserModel.UpdateAccount(ctx, owner, bson.M{"role": "reader"}))
	for _, route := range routes {
		call(route, admin, 401)
		if strings.HasPrefix(route.path, "notify/") {
			call(route, pat, 401)
		}
	}
	require.Equal(t, before, snapshot())
	require.EqualValues(t, 1, deliveries.Load())
}
