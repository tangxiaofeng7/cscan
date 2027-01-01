package worker

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"cscan/internal/scheduler"

	"github.com/stretchr/testify/assert"
)

// TestTaskQueueManagerEnqueueDequeueOrder 验证 TaskQueueManager 按优先级出队
func TestTaskQueueManagerEnqueueDequeueOrder(t *testing.T) {
	m := NewTaskQueueManager(10, 5*time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	defer m.Stop()

	// 入队顺序：Low -> Normal -> High -> Urgent
	m.Enqueue(&scheduler.TaskInfo{TaskId: "low"}, PriorityLow)
	m.Enqueue(&scheduler.TaskInfo{TaskId: "normal"}, PriorityNormal)
	m.Enqueue(&scheduler.TaskInfo{TaskId: "high"}, PriorityHigh)
	m.Enqueue(&scheduler.TaskInfo{TaskId: "urgent"}, PriorityUrgent)

	// 出队顺序应为：Urgent -> High -> Normal -> Low
	expected := []string{"urgent", "high", "normal", "low"}
	for _, want := range expected {
		task, _ := m.Dequeue()
		if task == nil {
			t.Fatalf("Dequeue 返回 nil，期望 %s", want)
		}
		if task.TaskId != want {
			t.Errorf("Dequeue 返回 %s，期望 %s", task.TaskId, want)
		}
	}

	// 队列应空
	if task, _ := m.Dequeue(); task != nil {
		t.Errorf("空队列 Dequeue 应返回 nil，实际 %+v", task)
	}
}

// TestTaskQueueManagerFullAndDrop 验证队列满时丢弃低优先级任务
func TestTaskQueueManagerFullAndDrop(t *testing.T) {
	m := NewTaskQueueManager(3, 5*time.Minute)
	m.SetLogger(func(level, format string, args ...interface{}) {
		// 静默
	})

	// 填满队列（3 个 Low 任务）
	m.Enqueue(&scheduler.TaskInfo{TaskId: "low1"}, PriorityLow)
	m.Enqueue(&scheduler.TaskInfo{TaskId: "low2"}, PriorityLow)
	m.Enqueue(&scheduler.TaskInfo{TaskId: "low3"}, PriorityLow)

	assert.Equal(t, 3, m.Size())
	assert.True(t, m.IsFull())

	// 再入队一个 Urgent，应丢弃一个 Low
	ok := m.Enqueue(&scheduler.TaskInfo{TaskId: "urgent"}, PriorityUrgent)
	assert.True(t, ok, "入队 Urgent 应触发低优先级丢弃后成功")
	assert.Equal(t, 3, m.Size(), "队列大小仍为 3")

	// 第一个出队应为 urgent
	task, _ := m.Dequeue()
	assert.NotNil(t, task)
	assert.Equal(t, "urgent", task.TaskId)

	// 剩余两个应为 low1/low2（dropLowPriorityTaskLocked 丢弃队列末尾 low3）
	remaining := []string{}
	for i := 0; i < 2; i++ {
		if t, _ := m.Dequeue(); t != nil {
			remaining = append(remaining, t.TaskId)
		}
	}
	assert.ElementsMatch(t, []string{"low1", "low2"}, remaining)
}

// TestTaskQueueManagerExpire 验证过期任务被清理
func TestTaskQueueManagerExpire(t *testing.T) {
	m := NewTaskQueueManager(10, 50*time.Millisecond)
	m.SetLogger(func(level, format string, args ...interface{}) {})

	m.Enqueue(&scheduler.TaskInfo{TaskId: "expire-me"}, PriorityNormal)
	assert.Equal(t, 1, m.Size())

	// 等待超过 maxWaitTime
	time.Sleep(100 * time.Millisecond)

	// 手动触发清理
	m.cleanupExpiredTasks()

	assert.Equal(t, 0, m.Size(), "过期任务应被清理")
	assert.Equal(t, int64(1), m.GetStats().TotalExpired)
}

// TestTaskQueueManagerStats 验证统计信息正确
func TestTaskQueueManagerStats(t *testing.T) {
	m := NewTaskQueueManager(10, 5*time.Minute)

	m.Enqueue(&scheduler.TaskInfo{TaskId: "t1"}, PriorityNormal)
	m.Enqueue(&scheduler.TaskInfo{TaskId: "t2"}, PriorityUrgent)
	m.Dequeue()

	stats := m.GetStats()
	assert.Equal(t, int64(2), stats.TotalEnqueued)
	assert.Equal(t, int64(1), stats.TotalDequeued)
	assert.Equal(t, 1, stats.CurrentSize)
	assert.Equal(t, 1, stats.QueueSizes["normal"])
}

// Every path that removes a queued task without executing it must hand the
// exact task back, and the callback must run outside the queue lock.
func TestTaskQueueManagerReportsDroppedTasks(t *testing.T) {
	type dropped struct {
		task   *scheduler.TaskInfo
		reason string
	}
	var mu sync.Mutex
	var got []dropped
	var m *TaskQueueManager
	record := func(task *scheduler.TaskInfo, reason string) {
		// Takes the queue lock: deadlocks if the callback ran while holding it.
		_ = m.GetStats()
		mu.Lock()
		got = append(got, dropped{task, reason})
		mu.Unlock()
	}
	m = NewTaskQueueManager(2, 20*time.Millisecond)
	m.SetLogger(func(string, string, ...interface{}) {})
	m.SetOnDropped(record)

	// eviction: queue full, an urgent arrival pushes out the newest low task
	m.Enqueue(&scheduler.TaskInfo{TaskId: "low-1"}, PriorityLow)
	m.Enqueue(&scheduler.TaskInfo{TaskId: "low-2"}, PriorityLow)
	if !m.Enqueue(&scheduler.TaskInfo{TaskId: "urgent"}, PriorityUrgent) {
		t.Fatal("urgent arrival should evict a low task and be accepted")
	}
	for task, _ := m.Dequeue(); task != nil; task, _ = m.Dequeue() {
	}

	// rejection: only urgent tasks are queued, nothing may be evicted
	m.Enqueue(&scheduler.TaskInfo{TaskId: "urgent-a"}, PriorityUrgent)
	m.Enqueue(&scheduler.TaskInfo{TaskId: "urgent-b"}, PriorityUrgent)
	if m.Enqueue(&scheduler.TaskInfo{TaskId: "urgent-c"}, PriorityUrgent) {
		t.Fatal("queue of urgent tasks must reject instead of evicting")
	}
	// expiry: both remaining items outlive maxWaitTime
	time.Sleep(40 * time.Millisecond)
	m.cleanupExpiredTasks()
	// stop: whatever is still queued comes back
	m.Enqueue(&scheduler.TaskInfo{TaskId: "late"}, PriorityNormal)
	m.Stop()

	mu.Lock()
	defer mu.Unlock()
	want := []dropped{
		{&scheduler.TaskInfo{TaskId: "low-2"}, "evicted"},
		{&scheduler.TaskInfo{TaskId: "urgent-a"}, "expired"},
		{&scheduler.TaskInfo{TaskId: "urgent-b"}, "expired"},
		{&scheduler.TaskInfo{TaskId: "late"}, "stopped"},
	}
	if len(got) != len(want) {
		t.Fatalf("dropped = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].task.TaskId != want[i].task.TaskId || got[i].reason != want[i].reason {
			t.Fatalf("dropped[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
	if m.Size() != 0 {
		t.Fatalf("stopped queue must be empty, size %d", m.Size())
	}
}

// requeueDroppedTask is the worker-side sink of the queue callback: an exact
// requeue releases local ownership, a failed one keeps it for lease recovery.
func TestWorkerRequeueDroppedTask(t *testing.T) {
	newWorker := func(requeueErr error) (*Worker, *int) {
		calls := 0
		w := &Worker{logger: NewWorkerLoggerLocal("fixture"), schedClient: &SchedulerClient{}}
		w.requeueLeasedTask = func(_ context.Context, got *scheduler.TaskInfo) error {
			calls++
			if got.TaskId != "t-1" || got.LeaseToken != "lease-1" {
				t.Errorf("requeue must carry the exact leased task, got %+v", got)
			}
			return requeueErr
		}
		return w, &calls
	}
	newTask := func() *scheduler.TaskInfo {
		return &scheduler.TaskInfo{TaskId: "t-1", MainTaskId: "m-1", DispatchGeneration: "g-1", LeaseToken: "lease-1"}
	}

	w, calls := newWorker(nil)
	task := newTask()
	w.registerOwnedTask(task)
	w.requeueDroppedTask(task, "evicted")
	if *calls != 1 || w.ownsExactTask(task) {
		t.Fatalf("successful requeue: calls=%d owned=%v", *calls, w.ownsExactTask(task))
	}

	w, calls = newWorker(errors.New("scheduler unavailable"))
	task = newTask()
	w.registerOwnedTask(task)
	w.requeueDroppedTask(task, "stopped")
	if *calls != 1 || !w.ownsExactTask(task) {
		t.Fatalf("failed requeue must keep local ownership: calls=%d owned=%v", *calls, w.ownsExactTask(task))
	}

	w, calls = newWorker(nil)
	w.requeueDroppedTask(nil, "evicted")
	if *calls != 0 {
		t.Fatal("nil task must not reach the scheduler")
	}
}

// TestWorkerSubmitTaskWithQueueEnabled 验证启用 taskQueue 时 SubmitTask 走优先级入队
func TestWorkerSubmitTaskWithQueueEnabled(t *testing.T) {
	w := &Worker{
		config: WorkerConfig{
			Name:                   "test",
			Concurrency:            5,
			EnableTaskQueueManager: true,
		},
		logger:    NewWorkerLoggerLocal("test"),
		taskChan:  make(chan *scheduler.TaskInfo, 5),
		stopChan:  make(chan struct{}),
		taskQueue: NewTaskQueueManager(10, 5*time.Minute),
	}

	// SubmitTask 应走 taskQueue 路径
	w.SubmitTask(&scheduler.TaskInfo{TaskId: "urgent-task", Config: `{"urgent":true}`})
	w.SubmitTask(&scheduler.TaskInfo{TaskId: "normal-task", Config: `{}`})

	// taskQueue 应有 2 个任务
	assert.Equal(t, 2, w.taskQueue.Size())

	// taskChan 应为空（未被填充）
	assert.Equal(t, 0, len(w.taskChan))

	// 出队顺序：urgent-task 优先
	task, _ := w.taskQueue.Dequeue()
	assert.NotNil(t, task)
	assert.Equal(t, "urgent-task", task.TaskId)
}

// TestWorkerSubmitTaskWithChannelFallback 验证未启用 taskQueue 时 SubmitTask 走 taskChan
func TestWorkerSubmitTaskWithChannelFallback(t *testing.T) {
	w := &Worker{
		config:   WorkerConfig{Name: "test", Concurrency: 5},
		logger:   NewWorkerLoggerLocal("test"),
		taskChan: make(chan *scheduler.TaskInfo, 5),
		stopChan: make(chan struct{}),
		// taskQueue 为 nil
	}

	w.SubmitTask(&scheduler.TaskInfo{TaskId: "channel-task"})

	assert.Equal(t, 1, len(w.taskChan))
	select {
	case task := <-w.taskChan:
		assert.Equal(t, "channel-task", task.TaskId)
	default:
		t.Fatal("taskChan 应有任务")
	}
}

// Observe the actual admission decision. Recomputing capacity here missed
// the case where a consumer had taken a task but had not finished it.
func TestWorkerPullTaskSlotCheckWithQueue(t *testing.T) {
	for _, mode := range []string{"channel", "queue"} {
		exercise := func(t *testing.T) {
			rt := &failingTransport{}
			client := NewWorkerHTTPClient("http://worker.invalid", "", "fixture")
			client.httpClient.Transport = rt
			w := &Worker{
				ctx:          t.Context(),
				config:       WorkerConfig{Concurrency: 2},
				logger:       NewWorkerLoggerLocal("fixture"),
				httpClient:   client,
				taskChan:     make(chan *scheduler.TaskInfo, 2),
				taskStarted:  3,
				taskExecuted: 2,
			}
			task := &scheduler.TaskInfo{TaskId: "queued"}
			if mode == "queue" {
				w.taskQueue = NewTaskQueueManager(10, 5*time.Minute)
				w.taskQueue.Enqueue(task, PriorityNormal)
			} else {
				w.taskChan <- task
			}
			if w.pullTask() || rt.calls != 0 {
				t.Fatal("polled while one task was running and another was queued")
			}
			w.taskExecuted++
			if w.pullTask() || rt.calls == 0 {
				t.Fatal("did not reach the fake transport after capacity was released")
			}
		}
		t.Run(mode, func(t *testing.T) { synctest.Test(t, exercise) })
	}
}

func TestWorkerPullTaskSlotDuringResize(t *testing.T) {
	// Keep all slots occupied. This exercises the concurrency read without
	// starting executors, opening a socket or relying on retry timing.
	w := &Worker{
		config:   WorkerConfig{Concurrency: 1},
		taskChan: make(chan *scheduler.TaskInfo, 2),
	}
	w.taskChan <- &scheduler.TaskInfo{}
	w.taskChan <- &scheduler.TaskInfo{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 128 {
			w.mu.Lock()
			w.config.Concurrency = 1 + i%2
			w.mu.Unlock()
		}
	}()
	for range 128 {
		if w.pullTask() {
			t.Error("accepted work while all slots were occupied")
		}
	}
	<-done
}

// TestWorkerTaskSourceLabel 验证 taskSource 返回正确的来源标签
func TestWorkerTaskSourceLabel(t *testing.T) {
	w1 := &Worker{
		taskQueue: NewTaskQueueManager(10, 5*time.Minute),
	}
	assert.Equal(t, "taskQueue", w1.taskSource())

	w2 := &Worker{}
	assert.Equal(t, "taskChan", w2.taskSource())
}

// TestGetTaskPriority 验证任务优先级推断
func TestGetTaskPriority(t *testing.T) {
	cases := []struct {
		name     string
		config   string
		expected TaskPriority
	}{
		{
			name:     "urgent 标记",
			config:   `{"urgent":true}`,
			expected: PriorityUrgent,
		},
		{
			name:     "priority 配置 urgent",
			config:   `{"priority":"urgent"}`,
			expected: PriorityUrgent,
		},
		{
			name:     "priority 配置 high",
			config:   `{"priority":"high"}`,
			expected: PriorityHigh,
		},
		{
			name:     "priority 配置 low",
			config:   `{"priority":"low"}`,
			expected: PriorityLow,
		},
		{
			name:     "POC 验证任务",
			config:   `{"taskType":"poc_validate"}`,
			expected: PriorityHigh,
		},
		{
			name:     "POC 批量验证任务",
			config:   `{"taskType":"poc_batch_validate"}`,
			expected: PriorityHigh,
		},
		{
			name:     "小批量目标（≤10）",
			config:   `{"target":"1.1.1.1"}`,
			expected: PriorityHigh,
		},
		{
			name:     "中批量目标（11-999）",
			config:   `{"target":"1.1.1.1\n2.2.2.2\n3.3.3.3\n4.4.4.4\n5.5.5.5\n6.6.6.6\n7.7.7.7\n8.8.8.8\n9.9.9.9\n10.10.10.10\n11.11.11.11"}`,
			expected: PriorityNormal,
		},
		// 注意：JSON 字符串字面量内的 \n 是两个字符（反斜杠+n），Go raw string 中保持原样
		// json.Unmarshal 会把 \n 转义序列解析为真正的换行符
		{
			name:     "大批量目标（≥1000）",
			config:   buildLargeTarget(1000),
			expected: PriorityLow,
		},
		{
			name:     "默认优先级",
			config:   `{}`,
			expected: PriorityNormal,
		},
		{
			name:     "无效 JSON",
			config:   `not-json`,
			expected: PriorityNormal,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			task := &scheduler.TaskInfo{Config: c.config}
			got := GetTaskPriority(task)
			if got != c.expected {
				t.Errorf("GetTaskPriority() = %d，期望 %d", got, c.expected)
			}
		})
	}
}

// buildLargeTarget 构造包含 n 行 IP 的 target 字段
// 注意：JSON 字符串内的换行符必须用 \n 转义（\\n 在 Go 字符串中表示 \n 字面量）
func buildLargeTarget(n int) string {
	parts := make([]string, n)
	for i := 0; i < n; i++ {
		parts[i] = "10.0.0." + itoa(i%256)
	}
	// 用 strings.Join 构造，再用 \\n 转义
	target := strings.Join(parts, "\\n")
	return `{"target":"` + target + `"}`
}

// itoa 简易整数转字符串
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}
