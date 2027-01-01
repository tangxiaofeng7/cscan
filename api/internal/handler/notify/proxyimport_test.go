package notify

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cscan/api/internal/svc"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestProxyLocalNodePasswordsMongo(t *testing.T) {
	s, ctx, db := proxyTestStore(t)
	t.Setenv("CSCAN_PROXY_KEY", "")
	t.Setenv("CSCAN_REDIS_PASSWORD", "")
	dir := t.TempDir()
	for _, name := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(name, dir)
	}
	root, err := os.UserConfigDir()
	require.NoError(t, err)
	rel, err := filepath.Rel(dir, root)
	require.NoError(t, err)
	require.True(t, filepath.IsLocal(rel))
	require.Empty(t, s.Config.Redis.Pass)

	manual := proxyRequest(t, ProxyConfigSaveHandler(s), `{"revision":0,"nodes":[{
		"id":"0123456789abcdef01234567","name":"Local","protocol":"https","host":"local.example",
		"port":443,"username":"team","password":"fixture-private-first","enabled":true}]}`, http.StatusOK)
	require.Contains(t, manual, `"hasPassword":true`)
	t.Setenv("CSCAN_PROXY_KEY", "invalid")
	imported := proxyRequest(t, ProxyImportHandler(s), `{"revision":1,
		"content":"https://team@local.example:443\nteam:fixture-private-second@import.example:8080"}`, http.StatusOK)
	require.Contains(t, imported, `"imported":1`)
	require.Contains(t, imported, `"existed":1`)
	require.Contains(t, imported, `"invalid":0`)
	reply := proxyRequest(t, ProxyConfigGetHandler(s), "{}", http.StatusOK)
	require.NotContains(t, reply, "passwordReady")
	require.Equal(t, 2, strings.Count(reply, `"hasPassword":true`))
	cfg, err := model.LoadProxyConfig(ctx, db)
	require.NoError(t, err)
	require.Len(t, cfg.Nodes, 2)
	for i, want := range []string{"fixture-private-first", "fixture-private-second"} {
		got, err := model.NewProxyPasswords("").Password(cfg.Nodes[i])
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	key, err := os.ReadFile(filepath.Join(root, "cscan", "proxy-node.key"))
	require.NoError(t, err)
	raw, err := db.Collection("proxy_config").FindOne(ctx, bson.M{}).Raw()
	require.NoError(t, err)
	require.NotContains(t, string(raw), "fixture-private")
	require.NotContains(t, string(raw), string(key))
}

func TestProxyImportHandler(t *testing.T) {
	t.Setenv("CSCAN_PROXY_KEY", "invalid")
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("atomic import", func(mt *mtest.T) {
		service := &svc.ServiceContext{MongoDB: mt.DB}
		service.Config.Redis.Pass = "shared-redis-fixture"
		handler := ProxyImportHandler(service)
		for _, body := range []string{`{}`, `{"content":"hello"}`, `{"revision":-1,"content":"abc"}`, `{"revision":0,"content":"  "}`, `{"revision":0,"scanRoute":{},"content":"x"}`} {
			proxyRequest(mt.T, handler, body, http.StatusBadRequest)
		}
		require.Empty(mt, mt.GetAllStartedEvents())
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.proxy_config", mtest.FirstBatch),
			mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}))
		body := `{"revision":0,"content":"# test\nuser:fixture-private@node.test:1080\nbad\nuser@node.test:1080"}`
		reply := proxyRequest(mt.T, handler, body, http.StatusOK)
		require.Contains(mt, reply, `"imported":1`)
		require.Contains(mt, reply, `"existed":1`)
		require.Contains(mt, reply, `"invalid":1`)
		require.Contains(mt, reply, `"line":3`)
		require.Contains(mt, reply, `"hasPassword":true`)
		require.NotContains(mt, reply, `"password"`)
		require.NotContains(mt, reply, "passwordReady")
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 2)
		require.Equal(mt, "update", events[1].CommandName)
		require.NotContains(mt, events[1].Command.String(), "fixture-private")
		require.Contains(mt, events[1].Command.String(), "history")
	})
	mt.Run("compact input must not create a pool that cannot be edited", func(mt *mtest.T) {
		var lines strings.Builder
		for i := range 7500 {
			fmt.Fprintf(&lines, "node%d.test:80\n", i)
		}
		body, err := json.Marshal(map[string]any{"revision": 0, "content": lines.String()})
		require.NoError(mt, err)
		require.Less(mt, len(body), maxProxyConfigBytes)
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.proxy_config", mtest.FirstBatch), mtest.CreateSuccessResponse())
		proxyRequest(mt.T, ProxyImportHandler(&svc.ServiceContext{MongoDB: mt.DB}), string(body), http.StatusRequestEntityTooLarge)
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 2)
		require.Contains(mt, events[1].Command.String(), "invalid")
		require.NotContains(mt, events[1].Command.String(), `"$set"`)
	})
	mt.Run("stale import cannot overwrite settings", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.proxy_config", mtest.FirstBatch),
			mtest.CreateSuccessResponse())
		proxyRequest(mt.T, ProxyImportHandler(&svc.ServiceContext{MongoDB: mt.DB}),
			`{"revision":1,"content":"node.test:80"}`, http.StatusConflict)
		require.Equal(mt, "update", mt.GetAllStartedEvents()[1].CommandName)
		require.NotContains(mt, mt.GetAllStartedEvents()[1].Command.String(), `"$set"`)
	})
}
