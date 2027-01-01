package logic

import (
	"encoding/json"
	"strings"
	"testing"

	"cscan/internal/scheduler"

	"github.com/stretchr/testify/require"
)

// planTask 构造一个带恢复进度的子任务，进度含给定字节数的资产正文与一个已完成/已上报阶段。
func planTask(t *testing.T, id string, assetBytes int) *scheduler.TaskInfo {
	t.Helper()
	state := ""
	if assetBytes > 0 {
		progress, err := json.Marshal(map[string]any{
			"completedPhases": []string{"portscan"},
			"reportedPhases":  []string{"portscan"},
			"assets":          strings.Repeat("a", assetBytes),
		})
		require.NoError(t, err)
		state = string(progress)
	}
	task, err := injectResumeState(&scheduler.TaskInfo{TaskId: id, Config: `{"target":"192.0.2.1"}`}, state)
	require.NoError(t, err)
	return task
}

func TestResumePlanDropsAssetsButKeepsPhases(t *testing.T) {
	plan := []*scheduler.TaskInfo{
		planTask(t, "task-0", 300),
		planTask(t, "task-1", 5000),
		planTask(t, "task-2", 0),
		planTask(t, "task-3", 1000),
	}

	trimmed, err := fitResumePlan(plan, maxResumePlanBytes)
	require.NoError(t, err)
	require.Zero(t, trimmed, "未超限时不应改动任何子任务")

	trimmed, err = fitResumePlan(plan, 2000)
	require.NoError(t, err)
	require.Equal(t, 1, trimmed, "只精简快照最大的一个子任务")

	// 被精简的子任务只保留已上报阶段，丢弃资产与已完成阶段；其余子任务进度完整保留。
	for _, task := range plan {
		require.Contains(t, task.Config, `"target":"192.0.2.1"`)
		progress := resumeProgress(t, task)
		if progress == nil {
			continue
		}
		require.Equal(t, []any{"portscan"}, progress["reportedPhases"], task.TaskId)
	}
	trimmedProgress := resumeProgress(t, plan[1])
	require.NotContains(t, trimmedProgress, "completedPhases", "被精简的子任务不应保留已完成阶段")
	require.NotContains(t, trimmedProgress, "assets", "被精简的子任务不应保留资产")
	require.Equal(t, []any{"portscan"}, resumeProgress(t, plan[0])["completedPhases"], "未精简子任务进度完整保留")
	require.NotEqual(t, "", resumeProgress(t, plan[0])["assets"], "未精简子任务资产应保留")
}

// resumeProgress 解析子任务恢复进度；无进度时返回 nil。
func resumeProgress(t *testing.T, task *scheduler.TaskInfo) map[string]any {
	t.Helper()
	var config map[string]any
	require.NoError(t, json.Unmarshal([]byte(task.Config), &config))
	state, _ := config["resumeState"].(string)
	if state == "" {
		return nil
	}
	var progress map[string]any
	require.NoError(t, json.Unmarshal([]byte(state), &progress))
	return progress
}

// 全部资产丢弃后仍放不下清单时必须报错，而不是写出会被 MongoDB 拒绝的超大文档。
func TestResumePlanRejectsOversizeAfterTrimming(t *testing.T) {
	plan := []*scheduler.TaskInfo{planTask(t, "task-0", 300)}
	plan[0].Config = `{"target":"` + strings.Repeat("t", 3000) + `"}`
	_, err := fitResumePlan(plan, 2000)
	require.Error(t, err)
	require.Contains(t, err.Error(), "over the")
}
