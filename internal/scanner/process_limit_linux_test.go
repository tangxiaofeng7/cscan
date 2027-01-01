package scanner

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestToolIsKilledBeforeWorker(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	require.NoError(t, startTool(cmd))
	t.Cleanup(func() { killProcessTree(cmd); _ = cmd.Wait() })
	score, err := os.ReadFile(fmt.Sprintf("/proc/%d/oom_score_adj", cmd.Process.Pid))
	require.NoError(t, err)
	require.Equal(t, "500", strings.TrimSpace(string(score)))
}

func TestExplainExitReportsSystemKill(t *testing.T) {
	killed := explainExit("nuclei", exec.Command("sh", "-c", "kill -9 $$").Run())
	require.ErrorContains(t, killed, "nuclei 被系统强制终止")
	failed := exec.Command("sh", "-c", "exit 3").Run()
	require.Equal(t, failed, explainExit("nuclei", failed))
	require.NoError(t, explainExit("nuclei", nil))
}
