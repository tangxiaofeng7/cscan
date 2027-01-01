package worker

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cscan/internal/model"
	"cscan/internal/scanner"
	"cscan/internal/scheduler"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// runPartialDomainScan 执行一次部分主域失败的子域名扫描，返回服务端收到的上报。
// lose 在每次阶段上报时调用，返回 true 表示服务端没有记录这次上报。
func runPartialDomainScan(t *testing.T, lose func(*Worker, *scheduler.TaskInfo) bool) []lifecycleReport {
	t.Helper()
	w := newTestWorker(1)
	task := &scheduler.TaskInfo{
		TaskId: "child", MainTaskId: primitive.NewObjectID().Hex(), DispatchGeneration: "g1", LeaseToken: "fixture",
		Config: `{"target":"example.com","domainscan":{"enable":true,"subfinder":true}}`,
	}
	require.True(t, w.registerOwnedTask(task))

	recorder, reports := newLifecycleAPI(t)
	api := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/subtask/done") && lose(w, task) {
			_, _ = rw.Write([]byte(`{"code":500}`))
			return
		}
		recorder.Config.Handler.ServeHTTP(rw, r)
	}))
	t.Cleanup(api.Close)

	w.mongoDB = egressDatabase(t)
	w.httpClient = NewWorkerHTTPClient(api.URL, "", "fixture")
	w.progressByMain = map[string]*mainTaskProgressState{}
	w.scanners = map[string]scanner.Scanner{"subfinder": scanFunc(func(context.Context, *scanner.ScanConfig) (*scanner.ScanResult, error) {
		return &scanner.ScanResult{Assets: []*scanner.Asset{{Host: "www.example.com"}}}, errors.New("subfinder failed for 1/2 domains")
	})}
	w.executeTask(task)
	return reports()
}

// 部分主域失败时保留其余主域的结果，阶段记为部分完成；上报丢失后按同一结论补报，不能补成完成。
func TestPartialPhaseKeepsItsStatus(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lost  int32
		phase string
	}{
		{"report recorded", 0, "子域名扫描"},
		{"report lost", 3, "domainscan:missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			statuses := map[string]string{}
			for _, report := range runPartialDomainScan(t, func(*Worker, *scheduler.TaskInfo) bool { return calls.Add(1) <= tc.lost }) {
				statuses[report.phase] = report.status
			}
			require.Equal(t, "PARTIAL", statuses[tc.phase], "%v", statuses)
		})
	}
}

// 暂停打断上报时，部分完成的阶段不能存为已完成，否则恢复后会跳过它并补报为完成。
func TestPausedPartialPhaseIsNotSavedAsCompleted(t *testing.T) {
	reports := runPartialDomainScan(t, func(w *Worker, task *scheduler.TaskInfo) bool {
		w.handleControlSignal(&scheduler.TaskControlEnvelope{
			IntentID: "pause", MainTaskID: task.MainTaskId, TaskID: task.TaskId, Action: scheduler.TaskControlActionPause,
			DispatchGeneration: task.DispatchGeneration, Timestamp: time.Now(),
		})
		return true
	})
	last := reports[len(reports)-1]
	require.Equal(t, model.TaskStatusPaused, last.state)
	var saved savedProgress
	require.NoError(t, json.Unmarshal([]byte(last.snapshot), &saved))
	require.Empty(t, saved.CompletedPhases)
	require.Contains(t, saved.Assets, "www.example.com")
}
