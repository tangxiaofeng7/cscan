package mcpbridge

import (
	"context"
	"time"

	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
)

type taskStatistics struct {
	Total    int64 `json:"total"`
	Archived int64 `json:"archived"`
	Created  int64 `json:"created"`
	Pending  int64 `json:"pending"`
	Started  int64 `json:"started"`
	Paused   int64 `json:"paused"`
	Success  int64 `json:"success"`
	Partial  int64 `json:"partial"`
	Failed   int64 `json:"failed"`
	Revoked  int64 `json:"revoked"`
	Stopped  int64 `json:"stopped"`
	Unknown  int64 `json:"unknown"`
}

func (v orgRead) taskStatistics(ctx context.Context, _ projectInput) (taskStatistics, error) {
	count := func(status string) bson.M { return sumIf(equals("status", status)) }
	out, err := summarize[taskStatistics](ctx, v.db.Collection("maintask"), v.owned(), bson.M{
		"_id": nil, "total": bson.M{"$sum": 1}, "archived": sumIf(equals("archived", true)),
		"created": count(model.TaskStatusCreated), "pending": count(model.TaskStatusPending),
		"started": count(model.TaskStatusStarted), "paused": count(model.TaskStatusPaused),
		"success": sumIf(bson.M{"$in": bson.A{"$status", bson.A{model.TaskStatusSuccess, model.TaskStatusLegacyCompleted}}}),
		"partial": count(model.TaskStatusPartial), "failed": count(model.TaskStatusFailure),
		"revoked": count(model.TaskStatusRevoked), "stopped": count(model.TaskStatusStopped),
	})
	out.Unknown = out.Total - out.Created - out.Pending - out.Started - out.Paused - out.Success - out.Partial - out.Failed - out.Revoked - out.Stopped
	return out, err
}

type taskProgress struct {
	Status    string `json:"status"`
	Progress  int    `json:"progress"`
	Archived  bool   `json:"archived"`
	Subtasks  int    `json:"subtasks"`
	Completed int    `json:"completed"`
	Batches   int    `json:"batches"`
}

func (v taskRead) progress(_ context.Context, _ taskInput) (taskProgress, error) {
	t := v.task
	return taskProgress{Status: state(t.Status, model.TaskStatusCreated, model.TaskStatusPending,
		model.TaskStatusStarted, model.TaskStatusPaused, model.TaskStatusSuccess, model.TaskStatusPartial,
		model.TaskStatusFailure, model.TaskStatusRevoked, model.TaskStatusStopped, model.TaskStatusLegacyCompleted),
		Progress: t.Progress, Archived: t.Archived, Subtasks: t.SubTaskCount,
		Completed: t.SubTaskDone, Batches: t.BatchCount}, nil
}

type logTotals struct {
	Total    int64 `json:"total"`
	Debug    int64 `json:"debug"`
	Info     int64 `json:"info"`
	Warnings int64 `json:"warnings"`
	Errors   int64 `json:"errors"`
	Other    int64 `json:"other"`
}

func (v taskRead) logTotals(ctx context.Context, _ taskInput) (logTotals, error) {
	levels := func(values ...string) bson.M {
		return sumIf(bson.M{"$in": bson.A{bson.M{"$toLower": "$level"}, values}})
	}
	out, err := summarize[logTotals](ctx, v.db.Collection("worker_log"), v.records("task_id"), bson.M{
		"_id": nil, "total": bson.M{"$sum": 1}, "debug": levels("debug"), "info": levels("info"),
		"warnings": levels("warn", "warning"), "errors": levels("error", "fatal"),
	})
	out.Other = out.Total - out.Debug - out.Info - out.Warnings - out.Errors
	return out, err
}

type scheduleQuery struct {
	projectInput
	ID string `json:"scheduleId" jsonschema:"An ID returned by list_schedules."`
}

type schedule struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	Frequency string `json:"frequency"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	LastRun   string `json:"lastRun,omitempty"`
	NextRun   string `json:"nextRun,omitempty"`
}

var scheduleFields = bson.M{"status": 1, "schedule_type": 1, "update_time": 1, "last_run_time": 1, "next_run_time": 1}

// Historical scheduling fields are strings. Only return recognized timestamps.
func storedTime(raw string) string {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return iso(t)
	}
	if t, err := time.Parse(time.DateTime, raw); err == nil {
		return t.Format(time.DateTime)
	}
	return ""
}

func scheduled(r model.CronTask) (schedule, error) {
	id, err := objectKey(r.Id)
	return schedule{ID: id, Status: state(r.Status, model.StatusEnable, model.StatusDisable),
		Frequency: state(r.ScheduleType, "cron", "once"), UpdatedAt: iso(r.UpdateTime),
		LastRun: storedTime(r.LastRunTime), NextRun: storedTime(r.NextRunTime)}, err
}

func (v orgRead) schedules(ctx context.Context, q projectPage) (results[schedule], error) {
	return readPage(ctx, v.db.Collection("cron_task"), v.owned(), scheduleFields, q.paging, scheduled)
}

func (v orgRead) schedule(ctx context.Context, q scheduleQuery) (schedule, error) {
	r, err := fetchRecord[model.CronTask](ctx, v.db.Collection("cron_task"), v.owned(), scheduleFields, q.ID)
	if err != nil {
		return schedule{}, err
	}
	return scheduled(r)
}
