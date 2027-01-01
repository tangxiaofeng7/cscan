package worker

import (
	"encoding/json"
	"sort"

	"cscan/internal/scanner"
	"cscan/internal/scheduler"
)

// maxSnapshotBytes 单个子任务暂停快照的上限。恢复时快照会嵌入任务配置并因转义变大，再次暂停时新旧两份
// 同在一个文档，合计需低于 MongoDB 单文档 16MB 的上限。超限时丢弃资产正文、仅保留阶段进度。
const maxSnapshotBytes = 5 << 20

// savedProgress 是任务暂停时保存、恢复时读取的进度。
type savedProgress struct {
	CompletedPhases   []string `json:"completedPhases"`
	ReportedPhases    []string `json:"reportedPhases"` // 已被主任务记录的阶段键，恢复时据此避免重复上报
	Assets            string   `json:"assets"`         // []*scanner.Asset 的 JSON
	TimedOutHostPorts []string `json:"timedOutHostPorts"`
}

// marshalProgress 生成暂停快照。超过单文档上限时丢弃资产正文，并连同已完成阶段与超时端口一起清空，
// 只保留"已被主任务记录的阶段"。恢复后所有阶段都会重扫、重新生成资产（不会静默跳过产生空结果），
// 而已记录阶段在上报时按已记录处理、不重复计数，因此也不会与主任务已有记录冲突。
func marshalProgress(completedPhases, reportedPhaseKeys map[string]bool, assetsJSON []byte, timedOutHostPorts map[string]struct{}) ([]byte, bool, error) {
	state := savedProgress{
		CompletedPhases:   sortedKeys(completedPhases),
		ReportedPhases:    sortedKeys(reportedPhaseKeys),
		Assets:            string(assetsJSON),
		TimedOutHostPorts: sortedSet(timedOutHostPorts),
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, false, err
	}
	if len(data) <= maxSnapshotBytes {
		return data, false, nil
	}
	data, err = json.Marshal(savedProgress{ReportedPhases: state.ReportedPhases})
	return data, true, err
}

// restoreProgress 读取任务配置中的进度；没有进度或无法读取时返回空值，任务从头执行。
func (w *Worker) restoreProgress(task *scheduler.TaskInfo, taskConfig map[string]interface{}) (completed map[string]bool, assets []*scanner.Asset, timedOut map[string]struct{}, reported []string) {
	completed = make(map[string]bool)
	state, _ := taskConfig["resumeState"].(string)
	if state == "" {
		return completed, nil, nil, nil
	}
	var saved savedProgress
	err := json.Unmarshal([]byte(state), &saved)
	if err == nil && saved.Assets != "" {
		err = json.Unmarshal([]byte(saved.Assets), &assets)
	}
	if err != nil {
		w.taskLog(task.TaskId, LevelWarn, "无法读取暂停前的进度，任务将从头执行: %v", err)
		return completed, nil, nil, nil
	}
	for _, phase := range saved.CompletedPhases {
		completed[phase] = true
	}
	timedOut = make(map[string]struct{}, len(saved.TimedOutHostPorts))
	for _, hostPort := range saved.TimedOutHostPorts {
		timedOut[hostPort] = struct{}{}
	}
	w.taskLog(task.TaskId, LevelInfo, "从暂停处继续：已完成阶段 %d 个，恢复资产 %d 个", len(completed), len(assets))
	return completed, assets, timedOut, saved.ReportedPhases
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key, ok := range set {
		if ok {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

func sortedSet(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
