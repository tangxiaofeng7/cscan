package scanner

import (
	"context"
	"testing"
	"time"

	"cscan/internal/scanner/brute"

	"github.com/stretchr/testify/require"
)

// stubBrute 命中指定口令即成功，不建立真实连接。
type stubBrute struct{ accept string }

func (stubBrute) Name() string                            { return "stub" }
func (stubBrute) DefaultPort() int                        { return 22 }
func (stubBrute) Probe(context.Context, string, int) bool { return true }
func (p stubBrute) Brute(_ context.Context, host string, port int, users, passwords []string, _ int) *brute.BruteResult {
	return &brute.BruteResult{Host: host, Port: port, Username: users[0], Password: passwords[0], Success: passwords[0] == p.accept}
}

// blockingBrute 直到 ctx 取消才返回，用于模拟任务执行中被停止。
type blockingBrute struct{}

func (blockingBrute) Name() string                            { return "blocking" }
func (blockingBrute) DefaultPort() int                        { return 3306 }
func (blockingBrute) Probe(context.Context, string, int) bool { return true }
func (blockingBrute) Brute(ctx context.Context, host string, port int, _, _ []string, _ int) *brute.BruteResult {
	<-ctx.Done()
	return &brute.BruteResult{Host: host, Port: port, Success: false, Message: "canceled"}
}

// 开启“找到即停止”时，若任务在爆破过程中被停止，单服务爆破必须返回非 nil 结果，
// 否则调用方解引用 result.Success 会使 Worker 崩溃。父 ctx 与派生的 bruteCtx 同时就绪，
// select 随机命中其一，循环足够多次即可覆盖命中 bruteCtx 分支的情形。
func TestBruteServiceNeverReturnsNilWhenStopped(t *testing.T) {
	config := &BruteScanConfig{Threads: 2, Timeout: 1, StopOnFirst: true}
	for range 200 {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		result := NewBruteScanScanner().bruteService(ctx, blockingBrute{}, "192.0.2.1", 3306,
			[]string{"root"}, []string{"a", "b", "c", "d"}, config, "mysql", nil)
		require.NotNil(t, result, "任务停止后仍必须返回结果")
		require.False(t, result.Success)
	}
}

// 开启"找到即停止"并命中弱口令后，单服务爆破必须立即收尾，不能空转忽略 STOP。
func TestBruteServiceStopOnFirstReturnsPromptly(t *testing.T) {
	config := &BruteScanConfig{Threads: 4, Timeout: 1, StopOnFirst: true}
	done := make(chan *brute.BruteResult, 1)
	go func() {
		done <- NewBruteScanScanner().bruteService(t.Context(), stubBrute{accept: "p0"}, "192.0.2.1", 22,
			[]string{"root"}, []string{"p0", "p1", "p2", "p3", "p4", "p5"}, config, "ssh", nil)
	}()
	select {
	case result := <-done:
		require.True(t, result.Success)
		require.Equal(t, "p0", result.Password)
	case <-time.After(5 * time.Second):
		t.Fatal("StopOnFirst 命中后未收尾，疑似空转")
	}
}

// 任务在弱口令扫描中途被停止：整轮扫描必须正常收尾，不能让 Worker 崩溃。
func TestBruteScanStoppedMidScanDoesNotCrash(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assets := make([]*Asset, 10)
	for i := range assets {
		assets[i] = &Asset{Host: "192.0.2.1", Port: 3306, Service: "mysql"}
	}
	result, err := NewBruteScanScanner().Scan(ctx, &ScanConfig{Assets: assets, Options: &BruteScanConfig{
		Services: []string{"mysql"}, Threads: 2, Timeout: 1, StopOnFirst: true, ForceScan: true,
		UsernameDict: "root\n", PasswordDict: "a\nb\nc\n",
	}})
	require.NoError(t, err)
	require.NotNil(t, result)
}
