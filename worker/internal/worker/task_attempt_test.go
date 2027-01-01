package worker

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"cscan/internal/scheduler"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// attemptWorker 返回共用同一份执行记录的节点；每次调用相当于节点重启后的新进程。
func attemptWorker(rdb *redis.Client) *Worker {
	w := newTestWorker(1)
	w.attempts = &attemptLog{rdb: rdb}
	return w
}

func attemptRedis(t *testing.T) (*redis.Client, *miniredis.Miniredis) {
	server := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { rdb.Close() })
	return rdb, server
}

func attemptTask(id string) *scheduler.TaskInfo {
	return &scheduler.TaskInfo{TaskId: id, DispatchGeneration: "g1"}
}

func interruptedAttempts(t *testing.T, rdb *redis.Client, task *scheduler.TaskInfo) int {
	t.Helper()
	count, err := (&attemptLog{rdb: rdb}).interrupted(t.Context(), task)
	require.NoError(t, err)
	return count
}

// crash 让任务在同一节点上开始执行但不核销，相当于节点异常退出 times 次。
func crash(t *testing.T, rdb *redis.Client, times int, tasks ...*scheduler.TaskInfo) {
	t.Helper()
	for range times {
		w := attemptWorker(rdb)
		for _, task := range tasks {
			_, err := w.enterAttempt(t.Context(), task)
			require.NoError(t, err)
		}
	}
}

func shortContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	t.Cleanup(cancel)
	return ctx
}

func TestInterruptedTaskIsIsolatedThenRejected(t *testing.T) {
	rdb, _ := attemptRedis(t)
	suspect, bystander := attemptTask("suspect"), attemptTask("bystander")
	crash(t, rdb, isolateAfterInterrupted-1, suspect, bystander)
	crash(t, rdb, 1, suspect)

	// 第三次单独执行：正常任务先跑完并核销，不会被误判。
	w := attemptWorker(rdb)
	leave, err := w.enterAttempt(t.Context(), bystander)
	require.NoError(t, err)
	_, err = w.enterAttempt(shortContext(t), suspect)
	require.ErrorIs(t, err, context.DeadlineExceeded, "需要隔离的任务应等待其他任务结束")
	leave()

	_, err = w.enterAttempt(t.Context(), suspect)
	require.NoError(t, err)
	waiting := attemptTask("waiting")
	_, err = w.enterAttempt(shortContext(t), waiting)
	require.ErrorIs(t, err, context.DeadlineExceeded, "单独执行期间不应开始其他任务")

	// 单独执行仍使节点退出，确认是它造成的；排队中的任务没有开始，不受牵连。
	w = attemptWorker(rdb)
	_, err = w.enterAttempt(t.Context(), suspect)
	require.EqualError(t, err, "该任务已连续 3 次使执行节点异常退出，不再重试")
	require.Zero(t, interruptedAttempts(t, rdb, waiting))

	// 用户重试会更换派发代次，重新计数。
	leave, err = w.enterAttempt(t.Context(), &scheduler.TaskInfo{TaskId: "suspect", DispatchGeneration: "g2"})
	require.NoError(t, err)
	leave()
}

// 有任务等待或正在单独执行时，节点领取的新任务只会占着不执行。
func TestIsolatedTaskPausesPulling(t *testing.T) {
	rdb, _ := attemptRedis(t)
	suspect := attemptTask("suspect")
	crash(t, rdb, isolateAfterInterrupted, suspect)

	w := attemptWorker(rdb)
	w.ctx = t.Context()
	transport := &failingTransport{}
	w.httpClient = NewWorkerHTTPClient("http://worker.invalid", "", "fixture")
	w.httpClient.httpClient.Transport = transport
	pulled := func() bool {
		transport.calls = 0
		w.pullTask()
		return transport.calls > 0
	}

	finishRunning, err := w.enterAttempt(t.Context(), attemptTask("running"))
	require.NoError(t, err)
	require.True(t, pulled())

	entered := make(chan func())
	go func() {
		leave, err := w.enterAttempt(context.Background(), suspect)
		if err != nil {
			t.Error(err)
		}
		entered <- leave
	}()
	require.Eventually(t, func() bool { return w.isolating.Load() > 0 }, 5*time.Second, time.Millisecond)
	require.False(t, pulled(), "等待单独执行期间")
	finishRunning()
	leave := <-entered
	require.False(t, pulled(), "单独执行期间")
	leave()
	require.True(t, pulled())

	// 等待中被取消后也要恢复领取。
	finishRunning, err = w.enterAttempt(t.Context(), attemptTask("running"))
	require.NoError(t, err)
	defer finishRunning()
	_, err = w.enterAttempt(shortContext(t), suspect)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.True(t, pulled())
}

func TestOrderlyEndIsNotCounted(t *testing.T) {
	rdb, server := attemptRedis(t)
	task := attemptTask("task")
	for range maxInterruptedAttempts + 2 {
		leave, err := attemptWorker(rdb).enterAttempt(t.Context(), task)
		require.NoError(t, err)
		leave()
	}
	require.Empty(t, server.Keys())

	// 执行时间超过记录有效期时，核销不应留下永不过期的负数。
	leave, err := attemptWorker(rdb).enterAttempt(t.Context(), task)
	require.NoError(t, err)
	server.FastForward(taskAttemptTTL + time.Second)
	leave()
	require.Empty(t, server.Keys())
}

func TestAttemptRecordFailureDoesNotBlockTask(t *testing.T) {
	rdb, _ := attemptRedis(t)
	rdb.Close()
	leave, err := attemptWorker(rdb).enterAttempt(t.Context(), attemptTask("task"))
	require.NoError(t, err)
	leave()
}

// 停机时无法中断的任务随进程一起结束，这是主动停机，不能计为异常退出。
func TestForcedShutdownIsNotCounted(t *testing.T) {
	rdb, _ := attemptRedis(t)
	stuck := attemptTask("stuck")
	w := attemptWorker(rdb)
	crash(t, rdb, 1, stuck)
	leave, err := w.enterAttempt(t.Context(), stuck)
	require.NoError(t, err)
	require.Equal(t, 2, interruptedAttempts(t, rdb, stuck))

	w.settleAttempts()
	require.Equal(t, 1, interruptedAttempts(t, rdb, stuck))
	leave()
	require.Equal(t, 1, interruptedAttempts(t, rdb, stuck), "同一次执行只核销一次")
}

// 停机开始后不再登记新执行：即便宽限期很短、任务随进程被杀，也不计为异常退出。
func TestShutdownStopsRecordingNewAttempts(t *testing.T) {
	rdb, _ := attemptRedis(t)
	task := attemptTask("task")
	w := attemptWorker(rdb)
	w.shuttingDown.Store(true)

	leave, err := w.enterAttempt(t.Context(), task)
	require.NoError(t, err)
	require.Zero(t, interruptedAttempts(t, rdb, task), "停机期间开始的执行不应登记")
	leave()
	require.Zero(t, interruptedAttempts(t, rdb, task))
}

// 不再重试只结束这个子任务：上报它的各个阶段失败，不把主任务置为失败。
func TestExhaustedSubTaskOnlyEndsItself(t *testing.T) {
	rdb, _ := attemptRedis(t)
	task := attemptTask("child-1")
	task.MainTaskId, task.LeaseToken = primitive.NewObjectID().Hex(), "fixture"
	task.Config = `{"target":"192.0.2.1","portscan":{"enable":true},"pocscan":{"enable":true}}`
	crash(t, rdb, maxInterruptedAttempts, task)

	api, reports := newLifecycleAPI(t)
	w := attemptWorker(rdb)
	w.httpClient = NewWorkerHTTPClient(api.URL, "", "fixture")
	w.progressByMain = map[string]*mainTaskProgressState{}
	w.executeTask(task)

	var phases []string
	for _, report := range reports() {
		if report.path != "/api/v1/worker/task/subtask/done" {
			require.NotEqual(t, scheduler.TaskStatusFailure, report.state)
			continue
		}
		require.Equal(t, "FAILED", report.status)
		phases = append(phases, report.phase)
	}
	require.Equal(t, []string{"portscan:missing", "poc:missing", "该任务已连续 3 次使执行节点异常退出，不再重试"}, phases)
	require.Equal(t, w.taskStarted, w.taskExecuted)
}

// 恢复后的任务被拒绝时，暂停前已被主任务记录的阶段不能再补报为缺失，否则会与已有记录冲突使整任务失败。
func TestRefusedResumedTaskSkipsReportedPhases(t *testing.T) {
	rdb, _ := attemptRedis(t)
	task := attemptTask("child-1")
	task.MainTaskId, task.LeaseToken = primitive.NewObjectID().Hex(), "fixture"
	// 暂停前 portscan 已完成并被主任务记录；恢复后节点连续崩溃被拒绝。
	resume := `{"completedPhases":["portscan"],"reportedPhases":["portscan"]}`
	config, err := json.Marshal(map[string]any{
		"target": "192.0.2.1", "resumeState": resume,
		"portscan": map[string]any{"enable": true}, "pocscan": map[string]any{"enable": true},
	})
	require.NoError(t, err)
	task.Config = string(config)
	crash(t, rdb, maxInterruptedAttempts, task)

	api, reports := newLifecycleAPI(t)
	w := attemptWorker(rdb)
	w.httpClient = NewWorkerHTTPClient(api.URL, "", "fixture")
	w.progressByMain = map[string]*mainTaskProgressState{}
	w.executeTask(task)

	var phases []string
	for _, report := range reports() {
		if report.path == "/api/v1/worker/task/subtask/done" {
			phases = append(phases, report.phase)
		}
	}
	require.Equal(t, []string{"poc:missing", "该任务已连续 3 次使执行节点异常退出，不再重试"}, phases,
		"portscan 已被记录，不应再补报为缺失")
}

// 暂停竞态下阶段已完成但上报丢失：恢复后补报必须是"完成"而非"失败"，不能污染聚合结论。
func TestResumedCompletedPhaseBackfilledAsComplete(t *testing.T) {
	rdb, _ := attemptRedis(t)
	task := attemptTask("child-1")
	task.MainTaskId, task.LeaseToken = primitive.NewObjectID().Hex(), "fixture"
	// portscan 已完成但未记录（上报在暂停竞态中丢失）；poc 从未开始。
	resume := `{"completedPhases":["portscan"],"reportedPhases":[]}`
	config, err := json.Marshal(map[string]any{
		"target": "192.0.2.1", "resumeState": resume,
		"portscan": map[string]any{"enable": true}, "pocscan": map[string]any{"enable": true},
	})
	require.NoError(t, err)
	task.Config = string(config)
	crash(t, rdb, maxInterruptedAttempts, task)

	api, reports := newLifecycleAPI(t)
	w := attemptWorker(rdb)
	w.httpClient = NewWorkerHTTPClient(api.URL, "", "fixture")
	w.progressByMain = map[string]*mainTaskProgressState{}
	w.executeTask(task)

	statusByPhase := map[string]string{}
	for _, report := range reports() {
		if report.path == "/api/v1/worker/task/subtask/done" {
			statusByPhase[report.phase] = report.status
		}
	}
	require.Equal(t, "COMPLETE", statusByPhase["portscan:missing"], "已完成阶段应补报完成")
	require.Equal(t, "FAILED", statusByPhase["poc:missing"], "未执行阶段仍补报失败")
}

// 旧版快照没有 reportedPhases 字段，其 completedPhases 可能含被暂停误标完成的阶段，不可信：
// 缺失阶段必须按失败补报（回到 HEAD 的响亮失败），不能静默补成完成。
func TestOldSnapshotCompletedNotBackfilledAsComplete(t *testing.T) {
	rdb, _ := attemptRedis(t)
	task := attemptTask("child-1")
	task.MainTaskId, task.LeaseToken = primitive.NewObjectID().Hex(), "fixture"
	// 旧格式：只有 completedPhases，没有 reportedPhases 字段。
	config, err := json.Marshal(map[string]any{
		"target": "192.0.2.1", "resumeState": `{"completedPhases":["portscan"]}`,
		"portscan": map[string]any{"enable": true}, "pocscan": map[string]any{"enable": true},
	})
	require.NoError(t, err)
	task.Config = string(config)
	crash(t, rdb, maxInterruptedAttempts, task)

	api, reports := newLifecycleAPI(t)
	w := attemptWorker(rdb)
	w.httpClient = NewWorkerHTTPClient(api.URL, "", "fixture")
	w.progressByMain = map[string]*mainTaskProgressState{}
	w.executeTask(task)

	statusByPhase := map[string]string{}
	for _, report := range reports() {
		if report.path == "/api/v1/worker/task/subtask/done" {
			statusByPhase[report.phase] = report.status
		}
	}
	require.Equal(t, "FAILED", statusByPhase["portscan:missing"], "旧快照的已完成阶段不可信，应按失败补报")
}
