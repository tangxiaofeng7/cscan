package scanner

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestProcessSlotsLimitMemory(t *testing.T) {
	slots := newProcessSlots(2 << 30) // 工具可用约 1.2GB
	short := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 30*time.Millisecond)
	}

	first, err := slots.acquire(context.Background(), 512)
	require.NoError(t, err)
	second, err := slots.acquire(context.Background(), 512)
	require.NoError(t, err)

	ctx, cancel := short()
	defer cancel()
	_, err = slots.acquire(ctx, 512)
	require.ErrorIs(t, err, context.DeadlineExceeded, "内存不足时应排队")
	require.Len(t, slots.count, 2, "放弃等待后应归还进程名额")

	light, err := slots.acquire(context.Background(), 128)
	require.NoError(t, err, "剩余内存足够的工具不受影响")
	for _, release := range []func(){first, second, light} {
		release()
	}

	large, err := slots.acquire(context.Background(), 64<<10)
	require.NoError(t, err, "声明值超过总量的工具也要能独自运行")
	large()
	require.Empty(t, slots.count)
}

func TestProcessSlotsLimitCount(t *testing.T) {
	slots := newProcessSlots(0)
	for range maxConcurrentProcesses {
		_, err := slots.acquire(context.Background(), 1<<20)
		require.NoError(t, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := slots.acquire(ctx, 1)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// 排队等待名额不应消耗单目标的扫描时间，否则名额较少的节点会把尚未扫描的目标报告为超时。
func TestQueueingDoesNotConsumeTargetBudget(t *testing.T) {
	const budgetSeconds, queued = 1, 1500 * time.Millisecond
	previous := toolSlots
	t.Cleanup(func() { toolSlots = previous })
	toolSlots = newProcessSlots(0)
	for range maxConcurrentProcesses {
		release, err := toolSlots.acquire(t.Context(), 1)
		require.NoError(t, err)
		time.AfterFunc(queued, release)
	}

	// 不存在的工具在取得名额后立即启动失败，与机器负载无关。
	tool := NewCmdExecutor("cscan-missing-tool", 0, time.Minute)
	quiet := func(string, string, ...interface{}) {}
	var naabuOutcome string
	var nucleiErr error
	var nmapBudget time.Duration
	var wg sync.WaitGroup
	wg.Go(func() {
		s := &NaabuScanner{executor: tool}
		naabuOutcome = s.scanTargetCLI(t.Context(), "192.0.2.1", "80", &NaabuOptions{TargetTimeout: budgetSeconds}, quiet, nil).diagnostic.ProcessOutcome
	})
	wg.Go(func() {
		s := &NucleiScanner{executor: tool}
		_, nucleiErr = s.scanSingleTargetCLI(t.Context(), "http://192.0.2.1", &NucleiOptions{TargetTimeout: budgetSeconds}, []string{"fixture/template.yaml"}, quiet)
	})
	wg.Go(func() {
		s := NewNmapScanner()
		s.commandRunner = func(ctx context.Context, _ []string) nmapCommandResult {
			deadline, _ := ctx.Deadline()
			nmapBudget = time.Until(deadline)
			return nmapCommandResult{WaitErr: errors.New("fixture")}
		}
		log := func(string, ...interface{}) {}
		s.scanSinglePortWithLogger(t.Context(), []string{"192.0.2.1"}, 80, &NmapOptions{Timeout: budgetSeconds}, log, log, log)
	})
	wg.Wait()

	require.Equal(t, "exit_error", naabuOutcome)
	require.Error(t, nucleiErr)
	require.NotErrorIs(t, nucleiErr, context.DeadlineExceeded)
	require.Greater(t, nmapBudget, time.Duration(budgetSeconds)*time.Second/2)
}

func TestToolEnvSetsMemoryLimit(t *testing.T) {
	base := []string{"A=1"}
	require.Equal(t, []string{"A=1", "GOMEMLIMIT=512MiB"}, toolEnv(base, 512))
	require.Equal(t, []string{"A=1"}, base)
	require.Contains(t, toolEnv(nil, 256), "GOMEMLIMIT=256MiB")
	require.Nil(t, toolEnv(nil, 0))
}

func TestToolEnvKeepsPresetVariables(t *testing.T) {
	require.Equal(t, []string{"A=1", "B=2"}, toolEnv([]string{"A=1"}, 0, "B=2"))
	require.Equal(t, []string{"A=1", "B=2", "GOMEMLIMIT=64MiB"}, toolEnv([]string{"A=1"}, 64, "B=2"))
	t.Setenv("CSCAN_TOOL_ENV_FIXTURE", "1")
	require.Contains(t, toolEnv(nil, 0, "B=2"), "CSCAN_TOOL_ENV_FIXTURE=1", "a preset must not drop the inherited environment")

	// subfinder 的 crtsh 数据源不受 -proxy 约束，必须始终禁用它直连数据库的路径。
	require.Equal(t, []string{"PGPORT=disabled"}, NewExecutorForTool("subfinder").presetEnv)
	require.Empty(t, NewExecutorForTool("httpx").presetEnv)
}
