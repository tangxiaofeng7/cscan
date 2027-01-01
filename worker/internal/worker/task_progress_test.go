package worker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/internal/model"
	"cscan/internal/scanner"
	"cscan/internal/scheduler"

	"github.com/stretchr/testify/require"
)

// pausedProgress 让 run 在任务已收到暂停信号的情况下执行，返回它上报的快照。
func pausedProgress(t *testing.T, run func(*Worker, *scheduler.TaskInfo)) string {
	t.Helper()
	snapshots := make(chan string, 1)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req TaskUpdateReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.State == model.TaskStatusPaused {
			snapshots <- req.TaskState
		}
		_, _ = w.Write([]byte(`{"code":0,"success":true}`))
	}))
	t.Cleanup(api.Close)

	w := newTestWorker(1)
	w.httpClient = NewWorkerHTTPClient(api.URL, "", "fixture")
	task := &scheduler.TaskInfo{TaskId: "child", MainTaskId: "parent", DispatchGeneration: "g1", LeaseToken: "fixture"}
	require.True(t, w.registerOwnedTask(task))
	w.handleControlSignal(&scheduler.TaskControlEnvelope{
		IntentID: "pause", MainTaskID: task.MainTaskId, TaskID: task.TaskId, Action: scheduler.TaskControlActionPause,
		DispatchGeneration: task.DispatchGeneration, Timestamp: time.Now(),
	})
	run(w, task)
	require.Len(t, snapshots, 1)
	return <-snapshots
}

// 恢复后的任务在开始执行前再次暂停，之前的进度（含已上报阶段）必须原样保留。
func TestPauseBeforeStartKeepsProgress(t *testing.T) {
	const progress = `{"completedPhases":["portscan"],"reportedPhases":["portscan"],"assets":"[{\"host\":\"192.0.2.1\",\"port\":443}]","timedOutHostPorts":["192.0.2.1:22"]}`
	config, err := json.Marshal(map[string]any{"target": "192.0.2.1", "resumeState": progress})
	require.NoError(t, err)

	var state savedProgress
	require.NoError(t, json.Unmarshal([]byte(pausedProgress(t, func(w *Worker, task *scheduler.TaskInfo) {
		task.Config = string(config)
		w.executeTask(task)
	})), &state))
	require.Equal(t, []string{"portscan"}, state.CompletedPhases)
	require.Equal(t, []string{"portscan"}, state.ReportedPhases, "恢复后再次暂停必须保留已上报阶段")
	require.Equal(t, []string{"192.0.2.1:22"}, state.TimedOutHostPorts)
	require.Contains(t, state.Assets, `"port":443`)
}

func TestPausedSnapshotSize(t *testing.T) {
	page := &scanner.Asset{
		Host: "192.0.2.1", Port: 443, Service: "https", App: []string{"nginx"}, Title: "fixture",
		HttpHeader: strings.Repeat("h", 2<<10), HttpBody: strings.Repeat("b", 50<<10), Cert: strings.Repeat("c", 4<<10),
		Screenshot: strings.Repeat("s", 200<<10), IconData: make([]byte, 10<<10),
	}
	reported := map[string]bool{"portscan": true, "fingerprint": true}
	for _, tc := range []struct {
		name         string
		assets       int
		dropped      bool
		savedAssets  int
		keepComplete bool
	}{
		{"page content is left out", 400, false, 400, true},
		{"oversized progress drops assets and completed phases", 20000, true, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assets := make([]*scanner.Asset, tc.assets, tc.assets+1)
			for i := range assets {
				assets[i] = page
			}
			state := pausedProgress(t, func(w *Worker, task *scheduler.TaskInfo) {
				w.saveTaskProgress(t.Context(), task, map[string]bool{"fingerprint": true}, reported, append(assets, nil), nil)
			})
			require.LessOrEqual(t, len(state), maxSnapshotBytes)

			// 恢复时快照嵌入任务配置，与再次暂停的快照同在一个文档，合计不能超过 16MB。
			config, err := json.Marshal(map[string]string{"resumeState": state})
			require.NoError(t, err)
			require.Less(t, len(config)+maxSnapshotBytes, 14<<20)

			completed, restored, _, restoredReported := newTestWorker(1).restoreProgress(
				&scheduler.TaskInfo{TaskId: "child"}, map[string]any{"resumeState": state})
			require.Len(t, restored, tc.savedAssets)
			// 已上报阶段无论资产是否被丢弃都必须保留，避免恢复后重复上报冲突。
			require.ElementsMatch(t, []string{"portscan", "fingerprint"}, restoredReported)
			// 丢资产时同时清空已完成阶段：恢复后所有阶段重扫、重新生成资产，不会静默跳过产生空结果。
			require.Equal(t, tc.keepComplete, completed["fingerprint"])
			if tc.savedAssets > 0 {
				require.Equal(t, []string{"nginx"}, restored[0].App)
			}
		})
	}
	require.Len(t, page.HttpBody, 50<<10, "不应改动正在使用的资产")
}

func TestUnreadableProgressRestartsFromScratch(t *testing.T) {
	for _, state := range []string{"{", `{"completedPhases":["portscan"],"assets":"["}`} {
		completed, assets, timedOut, reported := newTestWorker(1).restoreProgress(
			&scheduler.TaskInfo{TaskId: "child"}, map[string]any{"resumeState": state})
		require.Empty(t, completed, "资产缺失时不能跳过已完成的阶段")
		require.Empty(t, assets)
		require.Empty(t, timedOut)
		require.Empty(t, reported)
	}
}
