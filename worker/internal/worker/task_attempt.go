package worker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cscan/internal/scheduler"

	"github.com/redis/go-redis/v9"
)

// 进程被系统终止时来不及留下任何记录，因此开始执行时登记、有序结束时核销，未核销的就是随节点一起中断的执行。
const (
	taskAttemptKeyPrefix = "cscan:task:attempt:"
	taskAttemptTTL       = 7 * 24 * time.Hour
	attemptEndTimeout    = 3 * time.Second

	// isolateAfterInterrupted 次中断后改为单独执行。节点退出会连带中断同时运行的正常任务，
	// 单独执行才能确认是哪个任务造成的。
	isolateAfterInterrupted = 2
	// maxInterruptedAttempts 次中断后不再重试。
	maxInterruptedAttempts = 3
	// exclusiveWeight 大于任何可能的任务并发，占满它即独占节点。
	exclusiveWeight = 1 << 20
)

// attemptLog 在 Redis 中登记任务的执行。
type attemptLog struct {
	rdb *redis.Client
}

// 派发代次在崩溃恢复时不变、在用户重试或恢复任务时更新，因此用户重试会重新计数。
func taskAttemptKey(task *scheduler.TaskInfo) string {
	return taskAttemptKeyPrefix + task.TaskId + ":" + task.DispatchGeneration
}

// interrupted 返回任务随节点异常退出而中断的次数。
func (l *attemptLog) interrupted(ctx context.Context, task *scheduler.TaskInfo) (int, error) {
	count, err := l.rdb.Get(ctx, taskAttemptKey(task)).Int()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	return count, err
}

func (l *attemptLog) begin(ctx context.Context, task *scheduler.TaskInfo) error {
	pipe := l.rdb.TxPipeline()
	pipe.Incr(ctx, taskAttemptKey(task))
	pipe.Expire(ctx, taskAttemptKey(task), taskAttemptTTL)
	_, err := pipe.Exec(ctx)
	return err
}

// endAttemptScript 归零时删除记录；直接减一会让已过期的记录变成永不过期的负数。
var endAttemptScript = redis.NewScript(`
if tonumber(redis.call('GET', KEYS[1]) or '0') > 1 then
	return redis.call('DECR', KEYS[1])
end
return redis.call('DEL', KEYS[1])
`)

func (l *attemptLog) end(ctx context.Context, task *scheduler.TaskInfo) error {
	return endAttemptScript.Run(ctx, l.rdb, []string{taskAttemptKey(task)}).Err()
}

// enterAttempt 等待执行资格后登记执行，返回的 leave 必须在执行结束时调用。
// 排队期间不登记，否则节点退出时尚未开始的任务也会被记为中断。
func (w *Worker) enterAttempt(ctx context.Context, task *scheduler.TaskInfo) (leave func(), err error) {
	interrupted := 0
	if w.attempts != nil {
		if interrupted, err = w.attempts.interrupted(ctx, task); err != nil {
			w.taskLog(task.TaskId, LevelWarn, "无法读取执行记录，按首次执行处理: %v", err)
		}
	}

	weight, resumePulling := int64(1), func() {}
	switch {
	case interrupted >= maxInterruptedAttempts:
		return nil, fmt.Errorf("该任务已连续 %d 次使执行节点异常退出，不再重试", interrupted)
	case interrupted >= isolateAfterInterrupted:
		weight = exclusiveWeight
		w.isolating.Add(1)
		resumePulling = func() { w.isolating.Add(-1) }
		w.taskLog(task.TaskId, LevelWarn, "此前 %d 次执行因节点异常退出而中断，本次等待其他任务结束后单独执行", interrupted)
	case interrupted > 0:
		w.taskLog(task.TaskId, LevelWarn, "上次执行因节点异常退出而中断，正在重新执行")
	}

	if !w.taskGate.TryAcquire(weight) {
		if weight == 1 {
			w.taskLog(task.TaskId, LevelInfo, "节点正在单独执行另一个任务，本任务排队等待")
		}
		if err := w.taskGate.Acquire(ctx, weight); err != nil {
			resumePulling()
			return nil, err
		}
	}
	w.beginAttempt(ctx, task)
	return func() {
		// 先核销再让出资格，避免下一个任务使节点退出时连带计入本任务。
		endCtx, cancel := context.WithTimeout(context.Background(), attemptEndTimeout)
		defer cancel()
		w.endAttempt(endCtx, task)
		w.taskGate.Release(weight)
		resumePulling()
	}, nil
}

func (w *Worker) beginAttempt(ctx context.Context, task *scheduler.TaskInfo) {
	if w.attempts == nil || w.shuttingDown.Load() {
		return
	}
	if err := w.attempts.begin(ctx, task); err != nil {
		w.taskLog(task.TaskId, LevelWarn, "无法登记执行记录，本次中断不会被计入: %v", err)
		return
	}
	w.activeAttempts.Store(task, struct{}{})
}

func (w *Worker) endAttempt(ctx context.Context, task *scheduler.TaskInfo) {
	if _, active := w.activeAttempts.LoadAndDelete(task); !active {
		return
	}
	if err := w.attempts.end(ctx, task); err != nil {
		w.taskLog(task.TaskId, LevelWarn, "无法核销执行记录: %v", err)
	}
}

// settleAttempts 在强制退出前核销仍在执行的任务，主动停机不计为中断。
func (w *Worker) settleAttempts() {
	ctx, cancel := context.WithTimeout(context.Background(), attemptEndTimeout)
	defer cancel()
	w.activeAttempts.Range(func(task, _ any) bool {
		w.endAttempt(ctx, task.(*scheduler.TaskInfo))
		return true
	})
}
