package handler

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredAIActionIntegrityMongo(t *testing.T) {
	// Only a loopback fixture with static replies. Never use a real provider.
	t.Setenv("CSCAN_DEV", "1")
	const secret = "fixture-private-key"
	const marker = "fixture-private-response"
	var calls atomic.Int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, marker, http.StatusBadRequest)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/denied/"):
			http.Error(w, marker, http.StatusUnauthorized)
		case strings.HasPrefix(r.URL.Path, "/redirect/"):
			http.Redirect(w, r, "/unexpected", http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/broken/"):
			_, _ = w.Write([]byte(`{"error":{"message":"` + marker + `"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"selected"},{"id":"echo-` + secret + `"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			var input struct{ Model string }
			if json.NewDecoder(r.Body).Decode(&input) != nil || input.Model != "selected" {
				http.Error(w, marker, http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"` + marker + `"}}]}`))
		default:
			http.Error(w, marker, http.StatusNotFound)
		}
	}))
	t.Cleanup(fake.Close)

	a := newManagementAPI(t)
	ctx := t.Context()
	a.s.Config.AIConfigKey = "fixture-private-storage"
	session := func(role model.Role) (*model.User, string) {
		t.Helper()
		require.NoError(t, a.s.RoleModel.Insert(ctx, &role))
		return a.account(t, "ai-action-"+role.Name, role.Name)
	}
	menus := []string{"/ai-config"}
	owner, admin := session(model.Role{Name: model.RoleAdmin, MenuPaths: menus})
	_, reader := session(model.Role{Name: "reader", MenuPaths: menus})
	_, noMenu := session(model.Role{Name: "other-admin", IsSuperadmin: true, MenuPaths: []string{"/dashboard"}})
	// Even a synthetic administrator PAT with all scopes lacks a browser session.
	pat := model.PATPrefix + primitive.NewObjectID().Hex()
	require.NoError(t, a.s.UserTokenModel.Insert(ctx, &model.UserToken{
		UserId: owner.Id, SessionVersion: owner.SessionVersion, TokenHash: model.HashPAT(pat), Scopes: []string{"*"},
	}))

	coll := a.s.MongoDB.Collection("api_config")
	snapshot := func(t *testing.T) []bson.Raw {
		t.Helper()
		cursor, err := coll.Find(t.Context(), bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var rows []bson.Raw
		require.NoError(t, cursor.All(t.Context(), &rows))
		return rows
	}
	seed := func(t *testing.T, rows ...bson.M) {
		t.Helper()
		require.Empty(t, snapshot(t))
		t.Cleanup(func() {
			_, err := coll.DeleteMany(ctx, bson.M{"platform": "ai"})
			require.NoError(t, err)
		})
		for _, row := range rows {
			_, err := coll.InsertOne(t.Context(), row)
			require.NoError(t, err)
		}
	}
	id, rev := primitive.NewObjectID(), primitive.NewObjectID().Hex()
	saved := bson.M{
		"_id": id, "platform": "ai", "status": model.StatusEnable, "revision": rev,
		"key": "openai|" + fake.URL + "|original", "secret": secret,
	}
	form := bson.M{"id": id.Hex(), "revision": rev, "protocol": "openai", "baseUrl": fake.URL, "model": "selected"}
	encode := func(input bson.M) string {
		body, err := json.Marshal(input)
		require.NoError(t, err)
		return string(body)
	}

	for _, action := range []string{"models", "test"} {
		path := "/api/v1/ai/config/" + action
		call := func(t *testing.T, token, query, body, media string, code int, reason string, upstream int) {
			t.Helper()
			before, n := snapshot(t), calls.Load()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path+query, strings.NewReader(body))
			if media != "" {
				req.Header.Set("Content-Type", media)
			}
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			w := httptest.NewRecorder()
			a.app.Serve(w, req)
			status := http.StatusOK
			if code == 401 || code == 403 {
				status = code
			}
			assert.Equal(t, status, w.Code)
			assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
			assert.True(t, reflect.DeepEqual(before, snapshot(t)), "action changed saved configuration")
			var wantCalls int32
			if code == 0 || code == 502 {
				wantCalls = 1
			}
			assert.Equal(t, wantCalls, calls.Load()-n, "unexpected loopback calls")
			for _, hidden := range []string{secret, marker, a.s.Config.AIConfigKey, admin, pat, fake.URL, id.Hex(), rev} {
				require.False(t, bytes.Contains(w.Body.Bytes(), []byte(hidden)), "private field in action response")
			}
			var reply struct {
				Code        *int
				Msg, Reason string
				Status      int
				Models      []string
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
			require.NotNil(t, reply.Code)
			assert.Equal(t, code, *reply.Code)
			assert.Equal(t, reason, reply.Reason)
			assert.Equal(t, upstream, reply.Status)
			if code == 0 && action == "models" {
				assert.Equal(t, []string{"selected"}, reply.Models)
			} else {
				assert.Nil(t, reply.Models)
			}
			switch {
			case code == 0:
				assert.Equal(t, "success", reply.Msg)
			case reason != "":
				assert.Equal(t, "AI 服务请求失败", reply.Msg)
			case code == 400:
				assert.Equal(t, "AI 配置参数格式错误", reply.Msg)
			case code == 500:
				assert.Equal(t, "读取 AI 密钥失败", reply.Msg)
			}
			t.Logf("POST %s http=%d business=%d", path, w.Code, *reply.Code)
		}
		const media = "application/json"
		t.Run(action+"/permissions", func(t *testing.T) {
			seed(t, saved)
			call(t, "", "", encode(form), media, 401, "", 0)
			for _, token := range []string{reader, noMenu, pat} {
				call(t, token, "", encode(form), media, 403, "", 0)
			}
		})
		t.Run(action+"/strict form", func(t *testing.T) {
			seed(t, saved)
			body := encode(form)
			call(t, admin, "?id="+id.Hex(), body, media, 400, "", 0)
			for _, contentType := range []string{"", "text/plain"} {
				call(t, admin, "", body, contentType, 400, "", 0)
			}
			for _, extra := range []string{`"apiKey":"` + marker + `"`, `"clearApiKey":true`, `"other":true`,
				`"id":"` + id.Hex() + `"`, `"ID":"` + id.Hex() + `"`, `"\u0072evision":"` + rev + `"`} {
				call(t, admin, "", strings.TrimSuffix(body, "}")+","+extra+"}", media, 400, "", 0)
			}
			call(t, admin, "", body+" {}", media, 400, "", 0)
			for field, value := range (bson.M{"id": nil, "revision": 1, "model": false, "baseUrl": bson.A{}, "protocol": bson.M{}}) {
				input := maps.Clone(form)
				input[field] = value
				call(t, admin, "", encode(input), media, 400, "", 0)
			}
		})
		t.Run(action+"/selection", func(t *testing.T) {
			seed(t, saved)
			for _, field := range []string{"id", "revision"} {
				input := maps.Clone(form)
				delete(input, field)
				call(t, admin, "", encode(input), media, 409, "CHANGED", 0)
				for _, wrong := range []string{"", primitive.NewObjectID().Hex()} {
					input[field] = wrong
					call(t, admin, "", encode(input), media, 409, "CHANGED", 0)
				}
			}
			for field, value := range (bson.M{"protocol": "anthropic", "baseUrl": fake.URL + "/changed", "revision": "initial"}) {
				input := maps.Clone(form)
				input[field] = value
				call(t, admin, "", encode(input), media, 409, "CHANGED", 0)
			}
			if action == "test" {
				blank := maps.Clone(form)
				blank["model"] = " "
				call(t, admin, "", encode(blank), media, 400, "NO_MODEL", 0)
			}
			call(t, admin, "", encode(form), media, 0, "", 0)
		})
		t.Run(action+"/missing", func(t *testing.T) {
			call(t, admin, "", encode(form), media, 409, "CHANGED", 0)
		})
		for _, status := range []string{model.StatusEnable, model.StatusDisable} {
			t.Run(action+"/duplicate "+status, func(t *testing.T) {
				other := maps.Clone(saved)
				other["_id"], other["status"] = primitive.NewObjectID(), status
				seed(t, saved, other)
				call(t, admin, "", encode(form), media, 409, "CHANGED", 0)
			})
		}
		for _, tc := range []struct{ field, value string }{
			{"status", model.StatusDisable}, {"status", "unknown"}, {"secret", ""}, {"revision", "invalid"},
		} {
			t.Run(action+"/stored "+tc.field+" "+tc.value, func(t *testing.T) {
				row := maps.Clone(saved)
				row[tc.field] = tc.value
				seed(t, row)
				call(t, admin, "", encode(form), media, 409, "CHANGED", 0)
			})
		}
		t.Run(action+"/legacy", func(t *testing.T) {
			row, input := maps.Clone(saved), maps.Clone(form)
			delete(row, "revision")
			seed(t, row)
			call(t, admin, "", encode(input), media, 409, "CHANGED", 0)
			input["revision"] = "initial"
			call(t, admin, "", encode(input), media, 0, "", 0)
		})
		t.Run(action+"/check identity before opening stored key", func(t *testing.T) {
			row, stale := maps.Clone(saved), maps.Clone(form)
			row["secret"], row["sealed_secret"] = "", []byte(marker)
			stale["revision"] = primitive.NewObjectID().Hex()
			seed(t, row)
			call(t, admin, "", encode(stale), media, 409, "CHANGED", 0)
			call(t, admin, "", encode(form), media, 500, "", 0)
		})
		for _, tc := range []struct {
			suffix, reason string
			status         int
		}{{"/denied", "HTTP", 401}, {"/redirect", "HTTP", 302}, {"/broken", "INVALID_RESPONSE", 0}} {
			t.Run(action+tc.suffix, func(t *testing.T) {
				row, input := maps.Clone(saved), maps.Clone(form)
				row["key"] = "openai|" + fake.URL + tc.suffix + "|original"
				input["baseUrl"] = fake.URL + tc.suffix
				seed(t, row)
				call(t, admin, "", encode(input), media, 502, tc.reason, tc.status)
			})
		}
	}
}
