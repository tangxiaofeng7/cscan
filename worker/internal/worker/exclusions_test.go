package worker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/internal/scheduler"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// 不提供目标或执行器。通过排除检查的对照必须止于下一步的空目标检查。
func assertExclusionStop(t *testing.T, db *mongo.Database, raw string, want string) {
	t.Helper()
	events := make(chan TaskUpdateReq, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var update TaskUpdateReq
		if r.URL.Path != "/api/v1/worker/task/update" || json.NewDecoder(r.Body).Decode(&update) != nil {
			t.Error("unexpected worker request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case events <- update:
		default:
			t.Error("too many status updates")
		}
		_, _ = w.Write([]byte(`{"code":0,"success":true}`))
	}))
	defer server.Close()
	w := newTestWorker(1)
	w.mongoDB = db
	w.httpClient = NewWorkerHTTPClient(server.URL, "", "test")
	w.executeTask(&scheduler.TaskInfo{TaskId: "test", Config: raw, LeaseToken: "synthetic", DispatchGeneration: "local"})
	require.Equal(t, 2, len(events))
	first, last := <-events, <-events
	require.Equal(t, scheduler.TaskStatusStarted, first.State)
	require.Equal(t, scheduler.TaskStatusFailure, last.State)
	require.Equal(t, want, last.Result)
	require.NotContains(t, last.Phase, "完成")
	if want != "Target is empty" {
		require.Equal(t, want, last.Phase)
	}
	require.Equal(t, w.taskStarted, w.taskExecuted)
}

func TestExclusionUnavailable(t *testing.T) {
	assertExclusionStop(t, nil, `{}`, "全局黑名单无法确认，已拒绝执行")
}

func TestExclusionReverifyRefusal(t *testing.T) {
	replies := make(chan VulReverifyReq, 2)
	updates := make(chan TaskUpdateReq, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/worker/task/update":
			var req TaskUpdateReq
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			updates <- req
		case "/api/v1/worker/task/vul/reverify":
			var req VulReverifyReq
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			replies <- req
		default:
			t.Error("unexpected request")
		}
		_, _ = w.Write([]byte(`{"code":0,"success":true}`))
	}))
	defer server.Close()
	w := newTestWorker(1)
	w.httpClient = NewWorkerHTTPClient(server.URL, "", "test")
	w.executeTask(&scheduler.TaskInfo{TaskId: "owner", Config: `{"taskType":"vuln_reverify","vulnId":"record"}`, LeaseToken: "synthetic"})
	require.Equal(t, 2, len(updates))
	require.Equal(t, scheduler.TaskStatusStarted, (<-updates).State)
	require.Equal(t, scheduler.TaskStatusFailure, (<-updates).State)
	require.Equal(t, 1, len(replies))
	req := <-replies
	require.Equal(t, "owner", req.TaskID)
	require.Equal(t, "record", req.VulnId)
	require.Equal(t, "inconclusive", req.Conclusion)
	require.Equal(t, "排除配置无法确认，未执行复验", req.Message)
	require.NotNil(t, req.Evidence)
	require.Equal(t, []string{"exclusions_unavailable"}, req.Evidence.ReasonCodes)
}

func TestExclusionStatusLabels(t *testing.T) {
	events := make(chan TaskUpdateReq, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var update TaskUpdateReq
		if err := json.NewDecoder(r.Body).Decode(&update); err != nil {
			t.Error(err)
		}
		events <- update
		_, _ = w.Write([]byte(`{"code":0,"success":true}`))
	}))
	defer server.Close()
	w := newTestWorker(1)
	w.httpClient = NewWorkerHTTPClient(server.URL, "", "test")
	for state, phase := range map[string]string{scheduler.TaskStatusSuccess: "完成", scheduler.TaskStatusFailure: "失败"} {
		task := &scheduler.TaskInfo{TaskId: "label-" + state, LeaseToken: "synthetic"}
		require.NoError(t, w.updateTaskStatus(t.Context(), task, state, "untrusted"))
		require.Equal(t, 1, len(events))
		update := <-events
		require.Equal(t, phase, update.Phase)
		require.Equal(t, 100, update.Progress)
	}
}

func TestExclusionFallback(t *testing.T) {
	done := make(chan SubTaskDoneReq, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/worker/task/update":
			var req TaskUpdateReq
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			if req.State == scheduler.TaskStatusFailure {
				_, _ = w.Write([]byte(`{"code":500,"success":false}`))
				return
			}
			if req.State != scheduler.TaskStatusStarted {
				t.Error("unexpected terminal status")
			}
			_, _ = w.Write([]byte(`{"code":0,"success":true}`))
		case "/api/v1/worker/task/subtask/done":
			var req SubTaskDoneReq
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			done <- req
			_, _ = w.Write([]byte(`{"code":0,"success":true,"recorded":true,"leaseClosed":true}`))
		default:
			t.Error("unexpected worker request")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	w := newTestWorker(1)
	w.httpClient = NewWorkerHTTPClient(server.URL, "", "test")
	w.executeTask(&scheduler.TaskInfo{TaskId: "test", Config: "{}", LeaseToken: "synthetic", DispatchGeneration: "local"})
	require.Equal(t, 1, len(done))
	req := <-done
	require.True(t, req.IsCompleted)
	require.True(t, req.PhaseResult != nil)
	require.Equal(t, "FAILED", string(req.PhaseResult.Status))
	require.Equal(t, "全局黑名单无法确认，已拒绝执行", req.Phase)
}

func TestExclusionGuardMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().SetHosts([]string{"127.0.0.1:" + port}).SetDirect(true))
	require.NoError(t, err)
	defer client.Disconnect(context.Background())
	db := client.Database("refusal_" + primitive.NewObjectID().Hex())
	defer db.Drop(context.Background())
	const global = "全局黑名单无法确认，已拒绝执行"
	const hosts = "排除目标配置无效，已拒绝执行"
	const domains = "域名黑名单无法确认，已拒绝执行"
	const next = "Target is empty"
	ok := bson.M{"status": "enable", "rules": "*.example.test"}
	for _, tc := range []struct {
		name         string
		policy, js   bson.M
		config, want string
	}{
		{"absent", nil, nil, `{}`, global},
		{"bad rule", bson.M{"status": "enable", "rules": "sensitive\n10.0.0.0/33"}, nil, `{}`, global},
		{"bad status", bson.M{"status": "bad", "rules": "sensitive"}, nil, `{}`, global},
		{"blank", ok, nil, `{"portscan":{"excludeHosts":" , "}}`, hosts},
		{"empty item", ok, nil, `{"portscan":{"excludeHosts":"192.0.2.1,,192.0.2.2"}}`, hosts},
		{"comment", ok, nil, `{"portscan":{"excludeHosts":"#sensitive"}}`, hosts},
		{"invalid IP", ok, nil, `{"portscan":{"excludeHosts":"999.999.999.999"}}`, hosts},
		{"invalid prefix", ok, nil, `{"portscan":{"excludeHosts":"192.0.2.1,10.0.0.0/33"}}`, hosts},
		{"null", ok, nil, `{"portscan":{"excludeHosts":null}}`, hosts},
		{"bad type", ok, nil, `{"portscan":{"excludeHosts":["sensitive"]}}`, hosts},
		{"bad group", ok, nil, `{"portscan":null}`, hosts},
		{"shadow group", ok, nil, `{"portscan":{"excludeHosts":"192.0.2.1"},"PortScan":{}}`, hosts},
		{"shadow hosts", ok, nil, `{"portscan":{"excludeHosts":"192.0.2.1","ExcludeHosts":""}}`, hosts},
		{"duplicate group", ok, nil, `{"portscan":{"excludeHosts":"192.0.2.1"},"portscan":{}}`, hosts},
		{"duplicate hosts", ok, nil, `{"portscan":{"excludeHosts":"192.0.2.1","excludeHosts":""}}`, hosts},
		{"bad domain switch", ok, nil, `{"jsfinder":{"enable":"true"}}`, domains},
		{"extra fields", ok, nil, `{"portscan":{"enable":false,"excludeHosts":"192.0.2.1"}}`, next},
		{"domain read error", ok, bson.M{"domain_blacklist": 42}, `{"jsfinder":{"enable":true}}`, domains},
		{"missing domains", ok, bson.M{}, `{"jsfinder":{"enable":true}}`, domains},
		{"empty domains", ok, bson.M{"domain_blacklist": bson.A{}}, `{"jsfinder":{"enable":true}}`, next},
		{"default domains", ok, nil, `{"jsfinder":{"enable":true}}`, next},
		{"explicit empty", bson.M{"status": "enable", "rules": ""}, nil, `{"portscan":{"excludeHosts":""}}`, next},
		{"disabled", bson.M{"status": "disable", "rules": "sensitive"}, nil, `{}`, next},
		{"configured", ok, nil, `{"portscan":{"excludeHosts":"excluded.invalid, 192.0.2.0/24"}}`, next},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for name, doc := range map[string]bson.M{"blacklist_config": tc.policy, "jsfinder_config": tc.js} {
				coll := db.Collection(name)
				_, err := coll.DeleteMany(ctx, bson.M{})
				require.NoError(t, err)
				if doc != nil {
					_, err = coll.InsertOne(ctx, doc)
					require.NoError(t, err)
				}
			}
			assertExclusionStop(t, db, tc.config, tc.want)
		})
	}
	t.Run("deadline", func(t *testing.T) {
		expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		w := newTestWorker(1)
		w.mongoDB = db
		result, err := w.loadTaskExclusions(expired, nil)
		require.Error(t, err)
		require.True(t, result == nil)
	})
}
