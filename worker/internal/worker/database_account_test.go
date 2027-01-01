package worker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cscan/internal/model"
	"cscan/internal/notification"
	"cscan/pkg/testdb"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// 节点用最小权限账号访问数据库。缺少权限不会让扫描失败，只会悄悄丢掉资产目标、变化基线、报告证据或
// 完成通知，因此记录一次写库与收尾实际发出的命令，逐条核对 docker/mongo-init-worker.js 的授权。
func TestDatabaseAccountCoversTaskLifecycle(t *testing.T) {
	uri := testdb.URI(t)
	script, err := os.ReadFile("../../../docker/mongo-init-worker.js")
	require.NoError(t, err)
	quoted := func(pattern string) (names []string) {
		block := regexp.MustCompile(pattern).FindSubmatch(script)
		require.NotNil(t, block, pattern)
		for _, name := range regexp.MustCompile(`"([\w.]+)"`).FindAllSubmatch(block[1], -1) {
			names = append(names, string(name[1]))
		}
		return names
	}
	writable, readable := quoted(`(?s)writeCollections = \[(.*?)\]`), quoted(`(?s)readCollections = \[(.*?)\]`)
	writeActions := quoted(`actions: \[(.*?)\]`)

	actionOf := map[string]string{
		"find": "find", "aggregate": "find", "count": "find", "distinct": "find",
		"insert": "insert", "update": "update", "findAndModify": "update", "delete": "remove",
		"createIndexes": "createIndex", "listIndexes": "listIndexes", "dropIndexes": "dropIndex",
	}
	var recording atomic.Bool
	var used sync.Map // 键为“集合 操作”
	client, err := mongo.Connect(t.Context(), options.Client().ApplyURI(uri).SetMonitor(&event.CommandMonitor{
		Started: func(_ context.Context, e *event.CommandStartedEvent) {
			coll, ok := e.Command.Lookup(e.CommandName).StringValueOK()
			if action := actionOf[e.CommandName]; recording.Load() && ok && action != "" {
				used.Store(coll+" "+action, true)
			}
		},
	}))
	require.NoError(t, err)
	db := client.Database("cscan_test_" + primitive.NewObjectID().Hex())
	t.Cleanup(func() {
		_ = db.Drop(context.Background())
		_ = client.Disconnect(context.Background())
	})

	delivered := make(chan struct{}, 1)
	hook := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { delivered <- struct{}{} }))
	defer hook.Close()
	config, err := json.Marshal(map[string]string{"url": hook.URL, "method": http.MethodPost})
	require.NoError(t, err)
	const host = "a.example.test"
	id, now := primitive.NewObjectID(), time.Now().UTC().Truncate(time.Millisecond)
	_, err = db.Collection("maintask").InsertOne(t.Context(), bson.M{
		"_id": id, "task_id": id.Hex(), "name": "fixture", "target": host, "status": model.TaskStatusSuccess, "dispatch_generation": "g",
		"create_time": now, "start_time": now, "end_time": now, "update_time": now,
	})
	require.NoError(t, err)
	_, err = db.Collection("notify_config").InsertOne(t.Context(), bson.M{"provider": "webhook", "status": "enable", "config": string(config)})
	require.NoError(t, err)

	recording.Store(true)
	task := id.Hex()
	_, err = model.NewAssetWriteService(db).SaveAssets(t.Context(), task, "", []*model.ScannerAsset{{Authority: host + ":443", Host: host, Port: 443}})
	require.NoError(t, err)
	_, err = model.NewVulWriteService(db).SaveVuls(t.Context(), task, []*model.ScannerVulnerability{{Host: host, Port: 443, Url: "https://" + host, PocFile: "p.yaml", Severity: "high"}})
	require.NoError(t, err)
	require.NoError(t, model.NewCertWriteService(db).SaveCerts(t.Context(), task, []*model.ScannerCert{{Host: host, Port: 443}}))
	require.NoError(t, model.NewDirScanWriteService(db).SaveResults(t.Context(), task, []*model.ScannerDirScanResult{{Host: host, Port: 443, URL: "https://" + host + "/a"}}))
	require.NoError(t, model.NewJSFinderWriteService(db).SaveResults(t.Context(), task, []*model.ScannerJSFinderResult{{Host: host, Port: 443, URL: "https://" + host + "/a.js"}}))
	require.NoError(t, model.CaptureTaskReportEvidence(t.Context(), db, task, "g"))
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	defer rdb.Close()
	require.NoError(t, notification.NewService(db, rdb).NotifyTaskCompleted(t.Context(), task, model.TaskStatusSuccess))
	select {
	case <-delivered:
	case <-time.After(10 * time.Second):
		t.Fatal("完成通知未送达")
	}

	for _, expected := range []string{"asset_target_meta update", "workspace_baseline update", "task_report_evidence.files insert", "system_config find"} {
		require.True(t, func() bool { _, ok := used.Load(expected); return ok }(), "未执行到：%s", expected)
	}
	used.Range(func(key, _ any) bool {
		coll, action, _ := strings.Cut(key.(string), " ")
		granted := slices.Contains(writable, coll) && slices.Contains(writeActions, action) ||
			// 配置集合的索引由 API 维护，节点建索引被拒不影响读取。
			slices.Contains(readable, coll) && (action == "find" || action == "createIndex")
		if !granted {
			t.Errorf("Worker 数据库账号缺少权限：%s", key)
		}
		return true
	})
}
