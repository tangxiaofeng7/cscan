package scanner

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// masscan 不设诊断时上层按 COMPLETE 处理，因此拿不到进程槽或被超时掐断时必须显式报告失败，
// 不能把"零端口"误判为"扫描完成"。
func TestMasscanDiagnostic(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	deadline, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Hour))
	defer cancel2()

	exitErr := errors.New("exit status 1")
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		ran    bool
		assets int
		runErr error
		status PhaseStatus
	}{
		{"no slot before deadline", deadline, false, 0, context.DeadlineExceeded, PhaseFailed},
		{"no slot after cancel", canceled, false, 0, context.Canceled, PhaseCanceled},
		{"start failed", context.Background(), false, 0, errors.New("not installed"), PhaseFailed},
		{"timed out with nothing", deadline, true, 0, nil, PhaseFailed},
		{"timed out with partial", deadline, true, 3, nil, PhasePartial},
		{"canceled by user", canceled, false, 0, context.Canceled, PhaseCanceled},
		{"non-zero exit with nothing", context.Background(), true, 0, exitErr, PhaseFailed},
		{"non-zero exit with partial", context.Background(), true, 2, exitErr, PhasePartial},
		{"ran and found nothing", context.Background(), true, 0, nil, PhaseComplete},
		{"ran and found ports", context.Background(), true, 5, nil, PhaseComplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 上层按诊断 Status 判定阶段结果；只有 PhaseComplete 才算"扫描完成"。
			diag := masscanDiagnostic(tc.ctx, 3, tc.ran, tc.assets, tc.runErr)
			require.Equal(t, tc.status, diag.Status)
			// 非零退出不得被当作超时。
			if tc.name == "non-zero exit with nothing" {
				require.Equal(t, []string{ReasonExecutionError}, diag.WarningCodes)
			}
		})
	}
}
