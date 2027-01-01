package logic

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type taskReportRow struct {
	Invalid      bool   `json:"invalid,omitempty"`
	TaskID       string `json:"taskId,omitempty"`
	TaskName     string `json:"taskName,omitempty"`
	Target       string `json:"target,omitempty"`
	Status       string `json:"status,omitempty"`
	StatusSource string `json:"statusSource,omitempty"`
	Archived     bool   `json:"archived,omitempty"`
	CreateTime   string `json:"createTime,omitempty"`
	GeneratedAt  string `json:"generatedAt,omitempty"`
	Source       string `json:"source,omitempty"`
	VersionID    string `json:"versionId,omitempty"`
	AssetCount   *int   `json:"assetCount,omitempty"`
	VulCount     *int   `json:"vulCount,omitempty"`
	DirScanCount *int   `json:"dirScanCount,omitempty"`
}

type TaskReportsResp struct {
	Code  int             `json:"code"`
	Msg   string          `json:"msg"`
	Scope string          `json:"scope"`
	List  []taskReportRow `json:"list"`
	Total int64           `json:"total"`
}

func taskReportFilter(req types.ReportHistoryReq, includeTasks bool) (bson.M, error) {
	keyword := strings.TrimSpace(req.Keyword)
	if (req.Kind != "" && req.Kind != taskReportKind) || utf8.RuneCountInString(keyword) > 128 ||
		strings.ContainsRune(keyword, 0) || req.Page > 9999999 {
		return nil, reportError{400, "任务报告查询条件无效"}
	}
	idField, nameField, statusField := "_id", "name", "status"
	if !includeTasks {
		idField, nameField, statusField = "metadata.task_id", "metadata.task_name", "metadata.status"
	}
	idValue := func(id primitive.ObjectID) any {
		if includeTasks {
			return id
		}
		return id.Hex()
	}
	filter := bson.M{}
	if req.TaskId != "" {
		id, err := reportObjectID(req.TaskId)
		if err != nil {
			return nil, err
		}
		filter[idField] = idValue(id)
	}
	if keyword != "" {
		literal := primitive.Regex{Pattern: regexp.QuoteMeta(keyword), Options: "i"}
		matches := bson.A{bson.M{nameField: literal}}
		if includeTasks {
			matches = append(matches, bson.M{"target": literal})
		}
		if id, err := reportObjectID(keyword); err == nil {
			matches = append(matches, bson.M{idField: idValue(id)})
		}
		filter["$or"] = matches
	}
	if req.Status == "UNVERIFIED" {
		filter[statusField] = bson.M{"$nin": recordedMainTaskStatuses}
	} else if req.Status != "" {
		if !slices.Contains(recordedMainTaskStatuses, req.Status) {
			return nil, reportError{400, "任务状态无效"}
		}
		filter[statusField] = req.Status
	}
	return filter, nil
}

// TaskReports is the task-centric view of /report/history. Older clients can
// still request the immutable version history without byTask.
func TaskReports(ctx context.Context, s *svc.ServiceContext, req types.ReportHistoryReq, includeTasks bool) *TaskReportsResp {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if middleware.GetUserId(ctx) == "" || middleware.GetTokenId(ctx) != "" || middleware.TokenGrant(ctx) != nil {
		includeTasks = false
	}
	failed := func(err error) *TaskReportsResp {
		code, msg := ReportErrorStatus(err)
		return &TaskReportsResp{Code: code, Msg: msg}
	}
	filter, err := taskReportFilter(req, includeTasks)
	if err != nil {
		return failed(err)
	}
	page, size := max(1, req.Page), min(100, req.PageSize)
	if size < 1 {
		size = 20
	}
	resp := &TaskReportsResp{Msg: "success", Scope: "saved", List: make([]taskReportRow, 0, size)}
	if !includeTasks {
		items, total, err := reportStore(ctx, s).LatestTaskReports(ctx, filter, page, size)
		if err != nil {
			return failed(err)
		}
		resp.Total = total
		for _, v := range items {
			if v.Invalid {
				resp.List = append(resp.List, taskReportRow{Invalid: true})
				continue
			}
			status, source := mainTaskDisplayStatus(&model.MainTask{Status: v.Status})
			resp.List = append(resp.List, taskReportRow{
				TaskID: v.TaskID, TaskName: v.TaskName, Status: status, StatusSource: source,
				Source: v.Source, VersionID: v.ID.Hex(), GeneratedAt: v.GeneratedAt,
				AssetCount: &v.AssetCount, VulCount: &v.VulCount, DirScanCount: &v.DirScanCount,
			})
		}
		return resp
	}
	tasks, total, err := model.ReportTasks(ctx, s.MongoDB, filter, page, size)
	if err != nil {
		return failed(err)
	}
	captures, err := model.ReportEvidenceForTasks(ctx, s.MongoDB, tasks)
	if err != nil {
		return failed(err)
	}
	resp.Total, resp.Scope = total, "tasks"
	for i := range tasks {
		task := &tasks[i]
		status, source := mainTaskDisplayStatus(task)
		row := taskReportRow{
			TaskID: task.Id.Hex(), TaskName: task.Name, Target: task.Target, Archived: task.Archived,
			Status: status, StatusSource: source, CreateTime: reportTime(task.CreateTime), Source: "preview",
		}
		if capture, ok := captures[task.Id]; ok {
			row.Source = "execution"
			row.AssetCount, row.VulCount, row.DirScanCount = capture.Assets, capture.Vulnerabilities, capture.Directories
		} else if publishableTask(task.Status) {
			if task.EndTime == nil {
				row.Source = "current"
			}
			if summary := task.ScanSummary; summary != nil && summary.Outcome == task.Status {
				if summary.Assets > 0 {
					row.AssetCount = &summary.Assets
				}
				if summary.Vulnerabilities > 0 {
					row.VulCount = &summary.Vulnerabilities
				}
			}
		}
		resp.List = append(resp.List, row)
	}
	return resp
}
