package scanner

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"

	"cscan/internal/sysresources"

	"golang.org/x/sync/semaphore"
)

const (
	// maxConcurrentProcesses 限制所有扫描模块合计的外部进程数，与任务并行度和各扫描器的内部并发无关。
	maxConcurrentProcesses = 5
	// toolMemoryShare 外部工具合计可用的内存比例，其余留给 Worker 与截图浏览器。
	toolMemoryShare = 0.6
	// systemToolMemoryMB 未在 ToolConfigs 中声明上限的系统工具（nmap、masscan、ksubdomain）按此值计入内存。
	systemToolMemoryMB = 256
)

// processSlots 同时按进程数和声明的内存上限限流：内存不够时后来的工具排队，而不是一起启动后被系统终止。
type processSlots struct {
	count    chan struct{}
	memory   *semaphore.Weighted
	budgetMB int64
}

// newProcessSlots 按节点内存上限创建限流器；limitBytes 为 0 表示未知，此时只限制进程数。
func newProcessSlots(limitBytes uint64) *processSlots {
	budget := int64(math.MaxInt64)
	if limitBytes > 0 {
		budget = max(int64(float64(limitBytes)*toolMemoryShare)>>20, 1)
	}
	return &processSlots{
		count:    make(chan struct{}, maxConcurrentProcesses),
		memory:   semaphore.NewWeighted(budget),
		budgetMB: budget,
	}
}

var toolSlots = newProcessSlots(sysresources.MemoryLimit())

// acquire 等待槽位，ctx 结束时返回其错误。声明值超过总量的工具按总量计，保证它仍能独自运行。
func (s *processSlots) acquire(ctx context.Context, memoryMB int64) (release func(), err error) {
	select {
	case s.count <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	weight := min(memoryMB, s.budgetMB)
	if err := s.memory.Acquire(ctx, weight); err != nil {
		<-s.count
		return nil, err
	}
	return func() {
		s.memory.Release(weight)
		<-s.count
	}, nil
}

// capacity 返回同类工具最多能同时运行的进程数，扫描器据此设置并发。
func (s *processSlots) capacity(memoryMB int64) int {
	if memoryMB <= 0 {
		return maxConcurrentProcesses
	}
	return int(min(max(s.budgetMB/memoryMB, 1), maxConcurrentProcesses))
}

// toolEnv 追加工具的固定环境变量，并把内存上限交给 Go 编写的工具，接近上限时由其运行时加紧回收；其他工具忽略该变量。
func toolEnv(env []string, memoryMB int64, preset ...string) []string {
	if memoryMB > 0 {
		preset = append(preset[:len(preset):len(preset)], fmt.Sprintf("GOMEMLIMIT=%dMiB", memoryMB))
	}
	if len(preset) == 0 {
		return env
	}
	if len(env) == 0 {
		env = os.Environ()
	}
	return append(env[:len(env):len(env)], preset...)
}

// startTool 启动外部工具，并让系统在内存不足时优先终止它而不是 Worker。
func startTool(cmd *exec.Cmd) error {
	setSysProcAttr(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	preferOOMKill(cmd.Process.Pid)
	return nil
}

// explainExit 说明工具被系统强制终止的情况，避免只留下 "signal: killed"。
func explainExit(tool string, err error) error {
	if killedBySystem(err) {
		return fmt.Errorf("%s 被系统强制终止，通常是内存不足: %w", tool, err)
	}
	return err
}
