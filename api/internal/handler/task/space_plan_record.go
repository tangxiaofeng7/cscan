package task

import (
	"net/http"
	"strings"
	"unicode/utf16"

	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
)

// 空间计划只接收可见字段的差量。禁用状态、上限和其他历史字段不能由表单覆盖。
type spacePlanPatch struct {
	ID           string `json:"id"`
	EditRevision string `json:"editRevision"`
	Name         string `json:"name,optional"`
	Platform     string `json:"platform,optional"`
	Query        string `json:"query,optional"`
	ScheduleType string `json:"scheduleType,optional"`
	CronSpec     string `json:"cronSpec,optional"`
	ScheduleTime string `json:"scheduleTime,optional"`
}

// 与管理页 maxlength 一致，按 UTF-16 码元计数。未提交名称的编辑不影响旧记录。
func checkSpacePlanName(w http.ResponseWriter, name string) bool {
	units := 0
	for _, r := range name {
		units += utf16.RuneLen(r)
		if units > 64 {
			response.ParamError(w, "计划名称不能超过 64 个字符，部分符号占两个字符")
			return false
		}
	}
	return true
}

func (p spacePlanPatch) merge(old model.CronTask) (CronTaskSaveReq, bson.M) {
	req := CronTaskSaveReq{
		Id: p.ID, EditRevision: p.EditRevision, TaskType: old.TaskType, Name: old.Name,
		Platform: old.Platform, Query: old.Query, ScheduleType: old.ScheduleType,
		CronSpec: old.CronSpec, ScheduleTime: old.ScheduleTime, MaxResults: old.MaxResults,
	}
	update := bson.M{"task_type": old.TaskType}
	set := func(key string, field *string, value string) {
		if value != "" && value != *field {
			*field = value
			update[key] = value
		}
	}
	set("name", &req.Name, strings.TrimSpace(p.Name))
	set("platform", &req.Platform, p.Platform)
	set("query", &req.Query, p.Query)
	set("schedule_type", &req.ScheduleType, p.ScheduleType)
	if req.ScheduleType == "once" {
		set("schedule_time", &req.ScheduleTime, p.ScheduleTime)
	} else {
		set("cron_spec", &req.CronSpec, p.CronSpec)
	}
	return req, update
}

func SpacePlanUpdateHandler(s *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if failure := checkRecordEditAccess(ctx, s, "/space-engine/cron-task"); failure != nil {
			httpx.WriteJson(w, failure.Code, failure)
			return
		}
		var patch spacePlanPatch
		if !readRecordRequest(w, r, &patch) || patch.ID == "" || !validRecordRevision(patch.EditRevision) {
			response.ParamError(w, "请核对计划编号、修改字段和版本")
			return
		}
		if !checkSpacePlanName(w, patch.Name) {
			return
		}
		old, err := s.CronTaskModel.FindRecordForEdit(ctx, patch.ID)
		if err != nil {
			response.ErrorWithCode(w, 500, "无法核对计划记录")
			return
		}
		if old == nil || old.Record.TaskType != string(model.CronTaskTypeSpaceEngine) || old.EditRevision() != patch.EditRevision {
			cronRecordConflict(w)
			return
		}
		req, changes := patch.merge(old.Record)
		if len(changes) == 1 {
			response.ParamError(w, "未发现可保存的更改")
			return
		}
		if len(changes) == 2 && changes["name"] != nil {
			// 改名不触碰调度、隐藏字段或已有时间，已过期的旧记录也可更名。
			ok, err := s.CronTaskModel.UpdateRecordIfCurrent(ctx, old, patch.EditRevision, changes)
			if err != nil {
				response.ErrorWithCode(w, 500, "无法确认计划名称是否已保存")
			} else if !ok {
				cronRecordConflict(w)
			} else {
				response.SuccessWithMsg(w, "名称已更新")
			}
			return
		}
		savePlan(w, r, s, req, old, true, changes)
	}
}
