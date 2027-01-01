package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"cscan/api/internal/handler/asset"
	"cscan/api/internal/handler/blacklist"
	"cscan/api/internal/handler/notify"
	"cscan/api/internal/handler/onlineapi"
	"cscan/api/internal/handler/task"
	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"
	"cscan/pkg/testdb"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Opt in only with a disposable local server. No normal application config,
// default database, worker, queue or external provider is used here.
func isolatedConsoleDB(t *testing.T) *svc.ServiceContext {
	t.Helper()
	port := testdb.Port(t)
	c, err := mongo.Connect(t.Context(), options.Client().SetHosts([]string{"127.0.0.1:" + port}).SetDirect(true).SetServerSelectionTimeout(5*time.Second))
	require.NoError(t, err)
	db := c.Database("console_ui_" + primitive.NewObjectID().Hex())
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		defer closeFixtureClient(t, c)
		require.NoError(t, db.Drop(cleanup))
	})
	s := &svc.ServiceContext{MongoClient: c, MongoDB: db, UserModel: model.NewUserModel(db)}
	s.Config.Mongo.DbName = db.Name()
	return s
}

func TestOnboardingByAccountMongo(t *testing.T) {
	s := isolatedConsoleDB(t)
	id := primitive.NewObjectID()
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, id.Hex())
	_, err := s.MongoDB.Collection(model.UserCollection).InsertOne(ctx, bson.M{"_id": id, "username": "fixture", "status": "enable"})
	require.NoError(t, err)
	tasks := s.MongoDB.Collection("maintask")
	_, err = tasks.InsertOne(ctx, bson.M{"created_by": primitive.NewObjectID().Hex(), "task_id": "unrelated"})
	require.NoError(t, err)
	l := logic.NewUserOnboardingLogic(ctx, s)
	check := func(expected bool) {
		t.Helper()
		status, err := l.UserOnboardingStatus()
		require.NoError(t, err)
		require.Zero(t, status.Code)
		require.Equal(t, expected, status.Done)
	}
	check(false)
	_, err = tasks.InsertOne(ctx, bson.M{"created_by": id.Hex(), "task_id": "mine"})
	require.NoError(t, err)
	check(true)
	_, err = tasks.DeleteOne(ctx, bson.M{"created_by": id.Hex()})
	require.NoError(t, err)
	check(false)
	done, err := l.UserOnboardingComplete()
	require.NoError(t, err)
	require.Zero(t, done.Code)
	check(true)
}

// The browser uses the production build from npm run test:e2e. Only the two
// branding handlers under test are registered. Authentication is a fixture.
func TestBrandingBrowserMongo(t *testing.T) {
	if os.Getenv("CSCAN_TEST_WEB_UI") != "1" {
		t.Skip("requires production UI build and Chromium")
	}
	s := isolatedConsoleDB(t)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/branding/config/get", notify.BrandingConfigGetHandler(s))
	mux.HandleFunc("POST /api/v1/branding/config/save", notify.BrandingConfigSaveHandler(s))
	runConsoleBrowser(t, mux, "/settings-branding", "branding-roundtrip.mjs")
	got := invokeSetting(notify.BrandingConfigGetHandler(s), nil)
	require.Zero(t, got.Code)
	require.Equal(t, "Shared fixture", got.Config["title"])
}

func runConsoleBrowser(t *testing.T, mux *http.ServeMux, path, fixture string) {
	t.Helper()
	web, err := filepath.Abs("../../../web")
	require.NoError(t, err)
	// A simultaneous Playwright build replaces .e2e-dist. In CI each
	// integration run owns its own immutable production build instead.
	dist := os.Getenv("CSCAN_TEST_WEB_DIST")
	if dist == "" {
		dist = filepath.Join(web, ".e2e-dist")
	}
	require.True(t, filepath.IsAbs(dist), "CSCAN_TEST_WEB_DIST must be absolute")
	index := filepath.Join(dist, "index.html")
	require.FileExists(t, index)
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, index) })
	mux.Handle("GET /", http.FileServer(http.Dir(dist)))
	server := httptest.NewServer(mux)
	defer server.Close()
	// Include cold Chromium startup and shutdown in the process budget.
	// Individual UI assertions retain their shorter Playwright deadlines.
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", filepath.Join("e2e", "fixtures", fixture), server.URL)
	cmd.Dir = web
	out, err := cmd.CombinedOutput()
	require.NoError(t, ctx.Err(), "browser fixture %s exceeded its process deadline", fixture)
	require.NoError(t, err, "%s", out)
}

func TestProxyNodePasswordsBrowserMongo(t *testing.T) {
	if os.Getenv("CSCAN_TEST_WEB_UI") != "1" {
		t.Skip("requires production UI build and Chromium")
	}
	t.Setenv("CSCAN_PROXY_KEY", "")
	s := isolatedConsoleDB(t)
	s.Config.Redis.Pass = "shared-redis-fixture"
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/proxy/config/get", notify.ProxyConfigGetHandler(s))
	mux.HandleFunc("POST /api/v1/proxy/config/save", notify.ProxyConfigSaveHandler(s))
	mux.HandleFunc("POST /api/v1/proxy/config/history", notify.ProxyConfigHistoryHandler(s))
	mux.HandleFunc("POST /api/v1/proxy/import", notify.ProxyImportHandler(s))
	runConsoleBrowser(t, mux, "/proxy-pool", "proxy-node-passwords.mjs")
	cfg, err := model.LoadProxyConfig(t.Context(), s.MongoDB)
	require.NoError(t, err)
	require.EqualValues(t, 4, cfg.Revision)
	require.Len(t, cfg.Nodes, 2)
	for i, want := range []string{"fixture-private-manual", "fixture-private-updated"} {
		secret, err := model.NewProxyPasswords(s.Config.Redis.Pass).Password(cfg.Nodes[i])
		require.NoError(t, err)
		require.Equal(t, want, secret)
	}
	raw, err := s.MongoDB.Collection("proxy_config").FindOne(t.Context(), bson.M{}).Raw()
	require.NoError(t, err)
	require.NotContains(t, string(raw), "fixture-private")
	require.NotContains(t, string(raw), s.Config.Redis.Pass)
}

func TestTaskEvidenceBrowserMongo(t *testing.T) {
	if os.Getenv("CSCAN_TEST_WEB_UI") != "1" {
		t.Skip("requires production UI build and Chromium")
	}
	s := isolatedConsoleDB(t)
	ctx := t.Context()
	tasks := s.GetMainTaskModel()
	start := time.Now().Add(-time.Minute)
	for _, name := range []string{"历史冲突记录", "本次收尾记录"} {
		id := primitive.NewObjectID()
		doc := model.MainTask{
			Id: id, TaskId: id.Hex(), Name: name, Status: model.TaskStatusStarted, StartTime: &start,
			DispatchGeneration: "g", SubTaskCount: 2, SubTaskDone: 2,
			CompletionReconciliation: &model.TaskCompletionReconciliation{DispatchGeneration: "g"},
			ScanSummary: &model.TaskScanSummary{PhaseCount: 2, Phases: map[string]model.TaskPhaseSummary{
				"p":   {Phase: "poc", Status: model.TaskPhaseComplete, Coverage: model.TaskPhaseCoverage{Input: 2, Attempted: 2, Succeeded: 1, TimedOut: 1}},
				"end": {Phase: "complete", Status: model.TaskPhaseComplete, ReasonCodes: []string{"parse_error", "private-detail"}},
			}},
		}
		if name == "历史冲突记录" {
			doc.Progress, doc.Status = 100, model.TaskStatusSuccess
			doc.ScanSummary.Outcome, doc.ScanSummary.Complete = doc.Status, true
			doc.ScanSummary.VulnerabilityConclusion = model.VulnerabilityConclusionNoFindings
		}
		_, err := tasks.Collection().InsertOne(ctx, doc)
		require.NoError(t, err)
		if doc.Status == model.TaskStatusStarted {
			summary, updated, err := tasks.FinalizeFromScanSummaryForDispatch(ctx, id.Hex(), "g")
			require.NoError(t, err)
			require.True(t, updated)
			require.Equal(t, model.TaskStatusPartial, summary.Outcome)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/task/list", task.MainTaskListHandler(s))
	mux.HandleFunc("POST /api/v1/task/detail", task.MainTaskDetailHandler(s))
	runConsoleBrowser(t, mux, "/task", "task-evidence.mjs")
	count, err := tasks.Collection().CountDocuments(ctx, bson.M{"status": model.TaskStatusSuccess, "name": "历史冲突记录"})
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}

func TestBlacklistBrowserMongo(t *testing.T) {
	if os.Getenv("CSCAN_TEST_WEB_UI") != "1" {
		t.Skip("requires production UI build and Chromium")
	}
	s := isolatedConsoleDB(t)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/blacklist/config/get", blacklist.BlacklistConfigGetHandler(s))
	mux.HandleFunc("POST /api/v1/blacklist/config/save", blacklist.BlacklistConfigSaveHandler(s))
	mux.HandleFunc("POST /api/v1/blacklist/save", blacklist.BlacklistConfigSaveHandler(s))
	runConsoleBrowser(t, mux, "/blacklist", "blacklist-roundtrip.mjs")
	var doc model.BlacklistConfig
	require.NoError(t, s.MongoDB.Collection("blacklist_config").FindOne(t.Context(), bson.M{}).Decode(&doc))
	require.Equal(t, "enable", doc.Status)
	require.Equal(t, "# edited\n*.example.test\n  192.0.2.1  ", doc.Rules)
	rules, err := model.NewBlacklistConfigModel(s.MongoDB).GetRules(t.Context())
	require.NoError(t, err)
	require.Equal(t, []string{"*.example.test", "192.0.2.1"}, rules)
}

func TestOnlineImportBrowserMongo(t *testing.T) {
	if os.Getenv("CSCAN_TEST_WEB_UI") != "1" {
		t.Skip("requires production UI build and Chromium")
	}
	s := isolatedConsoleDB(t)
	s.QueryCache = cache.NewLocalCache(time.Minute)
	defer s.QueryCache.Stop()
	db, ctx := s.MongoDB, t.Context()
	const rejected = "192.0.2.11"
	require.NoError(t, db.CreateCollection(ctx, "asset_history", options.CreateCollection().SetValidator(
		bson.M{"host": bson.M{"$ne": rejected}},
	)))
	mux := http.NewServeMux()
	var submits atomic.Int32
	// 使用真实响应类型序列化两条合成记录，空字段也和线上接口保持一致。
	mux.HandleFunc("POST /api/v1/onlineapi/search", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(types.OnlineSearchResp{Total: 2, List: []types.OnlineSearchResult{
			{Host: "192.0.2.10", Port: 80}, {Host: rejected, Port: 80, Title: "original"},
		}}); err != nil {
			t.Error(err)
		}
	})
	owner := primitive.NewObjectID().Hex()
	asOwner := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			next(w, r.WithContext(context.WithValue(r.Context(), middleware.UserIdKey, owner)))
		}
	}
	submit := asOwner(onlineapi.OnlineImportHandler(s))
	mux.HandleFunc("POST /api/v1/onlineapi/import", func(w http.ResponseWriter, r *http.Request) {
		if submits.Add(1) == 2 {
			// 用户已经看过部分完成的回执。保留手动修改，并解除临时库的首次历史拒写条件。
			res, err := db.Collection("asset").UpdateOne(ctx, bson.M{"host": rejected, "pending_import": bson.M{"$exists": true}},
				bson.M{"$set": bson.M{"title": "edited"}})
			if err != nil || res.ModifiedCount != 1 {
				t.Errorf("missing pending record before retry: %v", err)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if err := db.RunCommand(ctx, bson.D{{Key: "collMod", Value: "asset_history"}, {Key: "validator", Value: bson.M{}}}).Err(); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
		}
		submit(w, r)
	})
	mux.HandleFunc("POST /api/v1/onlineapi/import/progress", asOwner(onlineapi.OnlineImportProgressHandler(s)))
	mux.HandleFunc("POST /api/v1/onlineapi/import/result", asOwner(onlineapi.OnlineImportResultHandler(s)))
	runConsoleBrowser(t, mux, "/space-engine/online-search", "import-roundtrip.mjs")
	require.EqualValues(t, 2, submits.Load())
	for _, name := range []string{"asset", "asset_history", "asset_target_meta"} {
		n, err := db.Collection(name).CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.EqualValues(t, 2, n, name)
	}
	row, err := s.GetAssetModel().FindByHostPort(ctx, rejected, 80)
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Nil(t, row.PendingImport)
	require.Equal(t, "edited", row.Title)
	history, err := s.GetAssetHistoryModel().FindByAssetId(ctx, row.Id.Hex(), 0)
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, "original", history[0].Title)
}

func TestRegistrationBrowserMongo(t *testing.T) {
	if os.Getenv("CSCAN_TEST_WEB_UI") != "1" {
		t.Skip("requires production UI build and Chromium")
	}
	s := isolatedConsoleDB(t)
	s.QueryCache = cache.NewLocalCache(time.Minute)
	defer s.QueryCache.Stop()
	coll := s.MongoDB.Collection("asset_target_meta")
	targets := []model.AssetTargetMeta{
		{TargetValue: "new.invalid"},
		{TargetValue: "revoked.invalid", RegistrationRevision: 2, Registration: &model.InventoryRegistration{
			AssetAffiliation: "原所属",
		}},
		{TargetValue: "edit.invalid", RegistrationRevision: 5, Registration: &model.InventoryRegistration{
			AssetAffiliation: "原所属", ResponsiblePerson: "原负责人",
		}},
	}
	for i := range targets {
		targets[i].Id = "domain:" + targets[i].TargetValue
		targets[i].TargetType = "domain"
		_, err := coll.InsertOne(t.Context(), targets[i])
		require.NoError(t, err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/asset/target/list", asset.AssetTargetListHandler(s))
	mux.HandleFunc("POST /api/v1/asset/stat", asset.AssetStatHandler(s))
	mux.HandleFunc("POST /api/v1/asset/inventory", asset.AssetInventoryHandler(s))
	mux.HandleFunc("POST /api/v1/asset/target/registration/history", asset.RegistrationHistoryHandler(s))
	mux.HandleFunc("POST /api/v1/asset/target/update", func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), middleware.UserIdKey, "fixture-id")
		ctx = context.WithValue(ctx, middleware.UsernameKey, "Tester")
		asset.AssetTargetUpdateHandler(s)(w, r.WithContext(ctx))
	})
	runConsoleBrowser(t, mux, "/asset-management/space-search", "registration-roundtrip.mjs")
	for _, target := range targets {
		var saved struct {
			model.AssetTargetMeta `bson:",inline"`
			History               []struct {
				model.RegistrationChange `bson:",inline"`
				Before                   *model.InventoryRegistration `bson:"before"`
			} `bson:"registration_history"`
		}
		require.NoError(t, coll.FindOne(t.Context(), bson.M{"_id": target.Id}).Decode(&saved))
		require.Equal(t, target.RegistrationRevision+1, saved.RegistrationRevision)
		require.Len(t, saved.History, 1)
		event := saved.History[0]
		require.Equal(t, "fixture-id", event.ActorID)
		require.Equal(t, "Tester", event.ActorName)
		require.False(t, event.At.IsZero())
		require.Equal(t, "更新资产登记", event.Reason)
		require.Equal(t, saved.RegistrationRevision, event.Revision)
		require.Equal(t, target.Registration, event.Before)
		require.Equal(t, model.InventoryRegistration{
			AssetAffiliation: "所属 " + target.TargetValue, ResponsiblePerson: "负责人 " + target.TargetValue,
		}, event.After)
		require.Equal(t, &event.After, saved.Registration)
	}
}
