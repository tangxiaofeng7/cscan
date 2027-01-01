package blacklist

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"
	"cscan/pkg/xerr"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func blacklistStore(t *testing.T) (*svc.ServiceContext, *miniredis.Miniredis) {
	t.Helper()
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().SetHosts([]string{"127.0.0.1:" + port}).SetDirect(true))
	require.NoError(t, err)
	db := client.Database("blacklist_" + primitive.NewObjectID().Hex())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		require.NoError(t, db.Drop(ctx))
		require.NoError(t, client.Disconnect(ctx))
	})
	cache := miniredis.RunT(t)
	r := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	t.Cleanup(func() { require.NoError(t, r.Close()) })
	return &svc.ServiceContext{MongoDB: db, RedisClient: r}, cache
}

type problem struct {
	Line   int
	Reason string
}

// 在第一个客户端已经读完配置、尚未写回时，用独立连接提交另一笔操作。
func afterBlacklistRead(t *testing.T, s *svc.ServiceContext, change func()) *svc.ServiceContext {
	t.Helper()
	var once sync.Once
	monitor := &event.CommandMonitor{Succeeded: func(_ context.Context, e *event.CommandSucceededEvent) {
		if e.DatabaseName == s.MongoDB.Name() && e.CommandName == "find" {
			once.Do(change)
		}
	}}
	port := testdb.Port(t)
	client, err := mongo.Connect(t.Context(), options.Client().SetHosts([]string{"127.0.0.1:" + port}).SetDirect(true).SetMonitor(monitor))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Disconnect(context.Background())) })
	return &svc.ServiceContext{MongoDB: client.Database(s.MongoDB.Name()), RedisClient: s.RedisClient}
}

func TestBlacklistFirstSaveMongo(t *testing.T) {
	for _, action := range []string{"admin", "seed", "invalid reservation"} {
		t.Run(action, func(t *testing.T) {
			s, cache := blacklistStore(t)
			ctx := t.Context()
			store := model.NewBlacklistConfigModel(s.MongoDB)
			coll := s.MongoDB.Collection("blacklist_config")
			const key = "cscan:blacklist:rules"
			require.NoError(t, cache.Set(key, "previous"))
			var ran bool
			var otherErr error
			var before bson.Raw
			other := afterBlacklistRead(t, s, func() {
				ran = true
				switch action {
				case "admin":
					otherErr = store.Save(ctx, &model.BlacklistConfig{Status: "disable", Rules: ""})
				case "seed":
					_, otherErr = store.SeedBuiltin(ctx, "factory.invalid")
				default:
					_, otherErr = s.MongoDB.Collection("builtin_seed_history").InsertOne(ctx, bson.M{
						"_id": "blacklist_config:global", "reserved": primitive.NewObjectID().Hex(), "done": true,
					})
					return
				}
				if otherErr == nil {
					otherErr = coll.FindOne(ctx, bson.M{}).Decode(&before)
				}
			})
			w := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(ctx, "POST", "/", strings.NewReader(`{"rules":"loser.invalid"}`))
			BlacklistConfigSaveHandler(other)(w, req)
			require.True(t, ran)
			require.NoError(t, otherErr)
			var res types.BaseResp
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
			n, err := coll.CountDocuments(ctx, bson.M{})
			require.NoError(t, err)
			if action == "invalid reservation" {
				require.Zero(t, n)
				require.NotZero(t, res.Code)
			} else {
				require.EqualValues(t, 1, n)
				require.Equal(t, 409, res.Code)
				inserted, err := store.SeedBuiltin(ctx, "restarted.invalid")
				require.NoError(t, err)
				require.Zero(t, inserted)
				var after bson.Raw
				require.NoError(t, coll.FindOne(ctx, bson.M{}).Decode(&after))
				require.Equal(t, before, after)
			}
			value, err := cache.Get(key)
			require.NoError(t, err)
			require.Equal(t, "previous", value)
		})
	}
}

func TestBlacklistEditMongo(t *testing.T) {
	for _, state := range []string{"empty", "legacy", "same second"} {
		t.Run(state, func(t *testing.T) {
			s, cache := blacklistStore(t)
			ctx := t.Context()
			coll := s.MongoDB.Collection("blacklist_config")
			if state != "empty" {
				doc := bson.M{"rules": "before.invalid", "status": "enable"}
				if state == "same second" {
					doc["update_time"] = time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
				}
				_, err := coll.InsertOne(ctx, doc)
				require.NoError(t, err)
			}
			type envelope struct {
				Code int
				Data struct{ Revision, Rules, Status string }
			}
			post := func(path string, body any, code int) envelope {
				t.Helper()
				raw, err := json.Marshal(body)
				require.NoError(t, err)
				req := httptest.NewRequestWithContext(ctx, "POST", "/api/v1/blacklist/"+path, bytes.NewReader(raw))
				w := httptest.NewRecorder()
				if path == "config/get" {
					BlacklistConfigGetHandler(s)(w, req)
				} else {
					BlacklistConfigSaveHandler(s)(w, req)
					require.NotContains(t, w.Body.String(), ".invalid")
				}
				var result envelope
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
				require.Equal(t, code, result.Code)
				return result
			}
			read := func() string { return post("config/get", bson.M{}, 0).Data.Revision }
			first := read()
			require.NotEmpty(t, first)
			require.Equal(t, first, read())
			next := post("save", bson.M{"rules": "next.invalid", "revision": first}, 0).Data.Revision
			require.NotEmpty(t, next)
			require.NotEqual(t, first, next)
			require.Equal(t, next, read())
			post("config/save", bson.M{"rules": "stale.invalid", "revision": first}, 409)
			// 不带版本的旧客户端改回原内容，也必须阻断先前两个版本。
			post("save", bson.M{"rules": "before.invalid"}, 0)
			current := read()
			require.NotEqual(t, first, current)
			require.NotEqual(t, next, current)
			before, err := coll.FindOne(ctx, bson.M{}).Raw()
			require.NoError(t, err)
			for _, path := range []string{"save", "config/save"} {
				for _, revision := range []string{first, next} {
					post(path, bson.M{"rules": "", "revision": revision}, 409)
				}
				for _, invalid := range []any{nil, "", false, " "} {
					post(path, bson.M{"rules": "", "revision": invalid}, 400)
				}
				post(path, json.RawMessage(`{"rules":"","revision":"","revision":"`+current+`"}`), 400)
			}
			after, err := coll.FindOne(ctx, bson.M{}).Raw()
			require.NoError(t, err)
			require.Equal(t, before, after)
			value, err := cache.Get("cscan:blacklist:rules")
			require.NoError(t, err)
			require.Equal(t, "before.invalid", value)
			final := post("config/save", bson.M{"rules": "", "status": "disable", "revision": current}, 0)
			require.Equal(t, final.Data.Revision, read())
			require.False(t, cache.Exists("cscan:blacklist:rules"))
		})
	}
}

func TestBlacklistInterleavedEditMongo(t *testing.T) {
	for _, field := range []string{"rules", "status", "update_time"} {
		t.Run(field, func(t *testing.T) {
			s, cache := blacklistStore(t)
			ctx := t.Context()
			coll := s.MongoDB.Collection("blacklist_config")
			old := bson.M{"rules": "saved.invalid", "status": "enable", "update_time": time.Now().Truncate(time.Millisecond)}
			_, err := coll.InsertOne(ctx, old)
			require.NoError(t, err)
			var before bson.Raw
			var changeErr error
			other := afterBlacklistRead(t, s, func() {
				_, changeErr = coll.UpdateOne(ctx, bson.M{}, bson.M{"$set": bson.M{field: bson.A{old[field]}}})
				if changeErr == nil {
					before, changeErr = coll.FindOne(ctx, bson.M{}).Raw()
				}
			})
			req := httptest.NewRequestWithContext(ctx, "POST", "/", strings.NewReader(`{"rules":""}`))
			w := httptest.NewRecorder()
			BlacklistConfigSaveHandler(other)(w, req)
			require.NoError(t, changeErr)
			require.NotEmpty(t, before)
			var res types.BaseResp
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
			require.Equal(t, 409, res.Code)
			after, err := coll.FindOne(ctx, bson.M{}).Raw()
			require.NoError(t, err)
			require.Equal(t, before, after)
			require.False(t, cache.Exists("cscan:blacklist:rules"))
		})
	}
}

func TestBlacklistBodyBoundary(t *testing.T) {
	for _, body := range []string{
		`{"rules":""`, `{"rules":""}{}`, `{"rules":""} garbage`,
		`{"rules":""}` + strings.Repeat(" ", 8<<20),
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		BlacklistConfigSaveHandler(nil)(w, req)
		var resp types.BaseResp
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		require.Equal(t, xerr.ParamError, resp.Code)
	}
}

func TestBlacklistReadMongo(t *testing.T) {
	s, cache := blacklistStore(t)
	coll := s.MongoDB.Collection("blacklist_config")
	read := BlacklistRulesHandler(s)
	snapshot := func(t *testing.T) []bson.Raw {
		t.Helper()
		cur, err := coll.Find(t.Context(), bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var docs []bson.Raw
		require.NoError(t, cur.All(t.Context(), &docs))
		return docs
	}
	ok := bson.M{"rules": "# comment\r\n\n *.example.test \n192.0.2.1", "status": "enable"}
	for _, tc := range []struct {
		name     string
		docs     []any
		accepted bool
		want     []string
	}{
		{"absent", nil, false, nil},
		{"empty document", []any{bson.M{}}, false, nil},
		{"missing rules", []any{bson.M{"status": "enable"}}, false, nil},
		{"null rules", []any{bson.M{"rules": nil, "status": "enable"}}, false, nil},
		{"binary rules", []any{bson.M{"rules": []byte("sensitive"), "status": "enable"}}, false, nil},
		{"missing status", []any{bson.M{"rules": "sensitive"}}, false, nil},
		{"unknown status", []any{bson.M{"rules": "sensitive", "status": "bad"}}, false, nil},
		{"corrupt", []any{bson.M{"rules": "sensitive\n10.0.0.0/33", "status": "enable"}}, false, nil},
		{"ambiguous", []any{ok, bson.M{"rules": "", "status": "disable"}}, false, nil},
		{"case alias", []any{bson.D{{Key: "status", Value: "enable"}, {Key: "rules", Value: "original"}, {Key: "Rules", Value: ""}}}, false, nil},
		{"disabled", []any{bson.M{"rules": "sensitive", "status": "disable"}}, true, nil},
		{"empty choice", []any{bson.M{"rules": "", "status": "enable"}}, true, nil},
		{"valid", []any{ok}, true, []string{"*.example.test", "192.0.2.1"}},
		{"canceled", []any{ok}, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := coll.DeleteMany(t.Context(), bson.M{})
			require.NoError(t, err)
			if len(tc.docs) > 0 {
				_, err = coll.InsertMany(t.Context(), tc.docs)
				require.NoError(t, err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if tc.name == "canceled" {
				cancel()
			}
			w := httptest.NewRecorder()
			read(w, httptest.NewRequestWithContext(ctx, "POST", "/", nil))
			var res types.BlacklistRulesResp
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
			require.Equal(t, tc.accepted, res.Code == 0)
			require.Equal(t, tc.want, res.Rules)
			if !tc.accepted {
				require.Equal(t, "获取黑名单规则失败", res.Msg)
			}
			require.NotContains(t, w.Body.String(), "sensitive")

			w = httptest.NewRecorder()
			BlacklistConfigGetHandler(s)(w, httptest.NewRequestWithContext(ctx, "POST", "/", nil))
			var edit types.BlacklistConfigResp
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &edit))
			if tc.name == "absent" {
				require.Zero(t, edit.Code)
				require.NotNil(t, edit.Data)
				require.Empty(t, edit.Data.Rules)
				require.Equal(t, "enable", edit.Data.Status)
				require.Empty(t, snapshot(t))
				return
			}
			// 旧文本有语法错误时仍能看到原文并修正，绝不能用空串代替损坏字段。
			if tc.accepted || tc.name == "corrupt" {
				require.Zero(t, edit.Code)
				require.NotNil(t, edit.Data)
				require.Equal(t, tc.docs[0].(bson.M)["rules"], edit.Data.Rules)
				require.Equal(t, tc.docs[0].(bson.M)["status"], edit.Data.Status)
				return
			}
			const key = "cscan:blacklist:rules"
			require.NoError(t, cache.Set(key, "previous"))
			before := snapshot(t)
			for _, path := range []string{"/api/v1/blacklist/config/save", "/api/v1/blacklist/save"} {
				t.Run(path, func(t *testing.T) {
					w := httptest.NewRecorder()
					req := httptest.NewRequestWithContext(ctx, "POST", path, strings.NewReader(`{"rules":""}`))
					req.Header.Set("Content-Type", "application/json")
					BlacklistConfigSaveHandler(s)(w, req)
					var result types.BaseResp
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
					require.NotZero(t, result.Code)
					require.NotContains(t, w.Body.String(), "sensitive")
					require.Equal(t, before, snapshot(t))
					got, err := cache.Get(key)
					require.NoError(t, err)
					require.Equal(t, "previous", got)
				})
			}
			require.NotZero(t, edit.Code)
			require.Nil(t, edit.Data)
			require.NotContains(t, w.Body.String(), "sensitive")
		})
	}
}

func TestBlacklistValidationMongo(t *testing.T) {
	svcCtx, cache := blacklistStore(t)
	save := BlacklistConfigSaveHandler(svcCtx)
	coll := svcCtx.MongoDB.Collection("blacklist_config")
	const key = "cscan:blacklist:rules"
	const original = "# keep\r\n *.example.test \r\n*cdn*\r\n192.0.2.1\r\n2001:db8::/32\r\nsensitive"
	post := func(t *testing.T, path string, input any, code int, want []problem) {
		t.Helper()
		raw, err := json.Marshal(input)
		require.NoError(t, err)
		req := httptest.NewRequestWithContext(t.Context(), "POST", path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		save(w, req)
		require.Equal(t, 200, w.Code)
		require.Contains(t, w.Header().Get("Content-Type"), "application/json")
		var res struct {
			Code *int
			Msg  string
			Data struct{ Errors []problem }
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &res))
		if res.Code == nil {
			t.Fatal("missing code")
		}
		require.Equal(t, code, *res.Code)
		require.NotZero(t, res.Msg)
		require.Equal(t, want, res.Data.Errors)
		for _, v := range []string{"sensitive", "example.test", "qa-bad"} {
			require.NotContains(t, w.Body.String(), v)
		}
	}
	read := func(t *testing.T) model.BlacklistConfig {
		t.Helper()
		var doc model.BlacklistConfig
		require.NoError(t, coll.FindOne(t.Context(), bson.M{}).Decode(&doc))
		return doc
	}
	const primary = "/api/v1/blacklist/config/save"
	const alias = "/api/v1/blacklist/save"
	for _, endpoint := range []string{primary, alias} {
		for name, input := range map[string]string{
			"duplicate rules":  `{"rules":"sensitive","rules":""}`,
			"duplicate status": `{"rules":"","status":"qa-bad","status":"disable"}`,
			"escaped name":     `{"rules":"sensitive","r\u0075les":""}`,
			"case alias":       `{"rules":"sensitive","RULES":""}`,
			"case status":      `{"rules":"sensitive","Status":"disable"}`,
			"misspelled":       `{"rules":"sensitive","statuz":"disable"}`,
			"not object":       `["sensitive"]`,
		} {
			t.Run(endpoint+"/"+name, func(t *testing.T) {
				post(t, endpoint, map[string]any{"rules": original}, 0, nil)
				before := read(t)
				post(t, endpoint, json.RawMessage(input), xerr.ParamError, nil)
				require.Equal(t, before, read(t))
				got, err := cache.Get(key)
				require.NoError(t, err)
				require.Equal(t, original, got)
			})
		}
	}
	bad := strings.Join([]string{"999.999.999.999", "10.0.0.0/33", "192.168.1.1/", "not a domain !!", "http://qa-m12.example.test/path?x=1", "*.example.test", "*.example.test", "", "   ", "# comment", "  203.0.113.7  ", "2001:db8::/129"}, "\r\n")
	for _, tc := range []struct {
		name     string
		input    map[string]any
		problems []problem
	}{
		{"validation", map[string]any{"rules": bad, "status": "enable"}, []problem{{1, "invalid"}, {2, "invalid"}, {3, "invalid"}, {4, "invalid"}, {5, "invalid"}, {7, "duplicate"}, {12, "invalid"}}},
		{"disabled", map[string]any{"rules": "# sensitive\n\n*", "status": "disable"}, []problem{{3, "invalid"}}},
		{"duplicate", map[string]any{"rules": "  *.EXAMPLE.test\n*.example.test "}, []problem{{2, "duplicate"}}},
		{"malformed labels", map[string]any{"rules": "a..example\n*.\nno*match\n-abc.invalid"}, []problem{{1, "invalid"}, {2, "invalid"}, {3, "invalid"}, {4, "invalid"}}},
		{"bad status", map[string]any{"rules": "sensitive", "status": "qa-bad"}, nil},
		{"empty status", map[string]any{"rules": "sensitive", "status": ""}, nil},
		{"null status", map[string]any{"rules": "sensitive", "status": nil}, nil},
		{"missing rules", map[string]any{"status": "enable"}, nil},
		{"null rules", map[string]any{"rules": nil}, nil},
		{"bad type", map[string]any{"rules": 12}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			post(t, alias, map[string]any{"rules": original, "status": "enable"}, 0, nil)
			before := read(t)
			post(t, primary, tc.input, xerr.ParamError, tc.problems)
			require.Equal(t, before, read(t))
			got, err := cache.Get(key)
			require.NoError(t, err)
			require.Equal(t, original, got)
		})
	}
	t.Run("default enabled and explicit empty", func(t *testing.T) {
		post(t, alias, map[string]any{"rules": original}, 0, nil)
		doc := read(t)
		require.Equal(t, original, doc.Rules)
		require.Equal(t, "enable", doc.Status)
		got, err := cache.Get(key)
		require.NoError(t, err)
		require.Equal(t, original, got)
		post(t, primary, map[string]any{"rules": "", "status": "disable"}, 0, nil)
		require.Equal(t, "disable", read(t).Status)
		require.Equal(t, "", read(t).Rules)
		require.False(t, cache.Exists(key))
	})
}
