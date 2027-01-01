package task

import (
	"net/http"

	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// 独立路由按 task:update 检查令牌，不能因缺少 id 回落到创建。
func CronTaskUpdateHandler(s *svc.ServiceContext) http.HandlerFunc {
	return cronTaskSaveHandler(s, true)
}

func cronRecordConflict(w http.ResponseWriter) {
	response.ErrorWithCode(w, http.StatusConflict, "计划已变更或版本不可用，请刷新页面后重新核对")
}

func prepareCronSave(w http.ResponseWriter, r *http.Request, s *svc.ServiceContext, editOnly bool) (CronTaskSaveReq, *model.CronRecordSnapshot, bool) {
	if editOnly {
		if failure := checkRecordEditAccess(r.Context(), s, "/cron-task/edit/:id"); failure != nil {
			httpx.WriteJson(w, failure.Code, failure)
			return CronTaskSaveReq{}, nil, false
		}
	}
	var req CronTaskSaveReq
	if !readRecordRequest(w, r, &req) {
		response.ParamError(w, "请核对计划信息和版本")
		return req, nil, false
	}
	if editOnly {
		if req.Id == "" || req.TaskType != string(model.CronTaskTypeScan) || !validRecordRevision(req.EditRevision) {
			cronRecordConflict(w)
			return req, nil, false
		}
	} else {
		// 旧入口仅用于创建。已存在的两类计划都须通过各自带修订号的更新入口。
		if req.EditRevision != "" || (req.Id != "" && req.TaskType != string(model.CronTaskTypeSpaceEngine)) {
			cronRecordConflict(w)
			return req, nil, false
		}
		if req.Id == "" {
			if req.TaskType == string(model.CronTaskTypeSpaceEngine) && !checkSpacePlanName(w, req.Name) {
				return req, nil, false
			}
			return req, nil, true
		}
	}
	if s == nil || s.CronTaskModel == nil {
		response.ErrorWithCode(w, 500, "无法核对计划记录")
		return req, nil, false
	}
	old, err := s.CronTaskModel.FindRecordForEdit(r.Context(), req.Id)
	if err != nil {
		response.ErrorWithCode(w, 500, "无法核对计划记录")
		return req, nil, false
	}
	if !editOnly || old == nil || old.Record.CronTaskId != req.Id || old.Record.TaskType != req.TaskType || old.EditRevision() != req.EditRevision {
		cronRecordConflict(w)
		return req, nil, false
	}
	return req, old, true
}
