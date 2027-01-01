package worker

import (
	"testing"

	"cscan/internal/scheduler"

	"github.com/stretchr/testify/require"
)

// 退回队列时按原优先级与节点绑定重排，因此 CheckTask 响应必须带上这两项，不能丢。
func TestCheckTaskResponseCarriesPriorityAndWorkers(t *testing.T) {
	task := &scheduler.TaskInfo{
		TaskId: "child", MainTaskId: "parent", Config: `{"target":"192.0.2.1"}`,
		LeaseToken: "fixture", DispatchGeneration: "g1",
		Priority: scheduler.PriorityHigh, Workers: []string{"node-a"},
	}
	resp := checkTaskResponse(task)
	require.Equal(t, scheduler.PriorityHigh, resp.Priority)
	require.Equal(t, []string{"node-a"}, resp.Workers)
}
