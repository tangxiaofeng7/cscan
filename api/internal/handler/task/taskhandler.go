package task

import (
	"context"
	"net/http"
	"slices"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// MainTaskListHandler 任务列表
func MainTaskListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.MainTaskListReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewMainTaskListLogic(r.Context(), svcCtx)
		resp, err := l.MainTaskList(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// MainTaskDetailHandler 任务详情
func MainTaskDetailHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.MainTaskDetailReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewMainTaskDetailLogic(r.Context(), svcCtx)
		resp, err := l.MainTaskDetail(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// MainTaskCreateHandler 创建任务
func MainTaskCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.MainTaskCreateReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewMainTaskCreateLogic(r.Context(), svcCtx)
		resp, err := l.MainTaskCreate(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

func MainTaskArchiveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return taskArchiveHandler(svcCtx, true)
}

func MainTaskRestoreHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return taskArchiveHandler(svcCtx, false)
}

func taskArchiveHandler(svcCtx *svc.ServiceContext, archive bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.MainTaskBatchDeleteReq
		if !middleware.ReadTaskArchive(w, r, &req) {
			response.ParamError(w, "请求参数格式错误")
			return
		}
		httpx.OkJson(w, logic.SetTaskArchive(r.Context(), svcCtx, req.Ids, archive))
	}
}

// MainTaskDeleteHandler 旧版单条归档入口
func MainTaskDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.MainTaskDeleteReq
		if !middleware.ReadTaskArchive(w, r, &req) {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewMainTaskDeleteLogic(r.Context(), svcCtx)
		resp, err := l.MainTaskDelete(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// MainTaskBatchDeleteHandler 旧版批量归档入口
func MainTaskBatchDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.MainTaskBatchDeleteReq
		if !middleware.ReadTaskArchive(w, r, &req) {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewMainTaskBatchDeleteLogic(r.Context(), svcCtx)
		resp, err := l.MainTaskBatchDelete(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// MainTaskRetryHandler 重试任务
func MainTaskRetryHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.MainTaskRetryReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewMainTaskRetryLogic(r.Context(), svcCtx)
		resp, err := l.MainTaskRetry(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// MainTaskStartHandler 启动任务
func MainTaskStartHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.MainTaskControlReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewMainTaskStartLogic(r.Context(), svcCtx)
		resp, err := l.MainTaskStart(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// MainTaskPauseHandler 暂停任务
func MainTaskPauseHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.MainTaskControlReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewMainTaskPauseLogic(r.Context(), svcCtx)
		resp, err := l.MainTaskPause(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// MainTaskResumeHandler 继续任务
func MainTaskResumeHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.MainTaskControlReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewMainTaskResumeLogic(r.Context(), svcCtx)
		resp, err := l.MainTaskResume(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// MainTaskStopHandler 停止任务
func MainTaskStopHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.MainTaskControlReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewMainTaskStopLogic(r.Context(), svcCtx)
		resp, err := l.MainTaskStop(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// TaskProfileListHandler 任务配置列表
func TaskProfileListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewTaskProfileListLogic(r.Context(), svcCtx)
		resp, err := l.TaskProfileList()
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// TaskProfileSaveHandler 保存任务配置
func TaskProfileSaveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.TaskProfileSaveReq
		if !middleware.ReadTaskProfileWrite(w, r, &req) {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewTaskProfileSaveLogic(r.Context(), svcCtx)
		resp, err := l.TaskProfileSave(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// TaskProfileDeleteHandler 删除任务配置
func TaskProfileDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.TaskProfileDeleteReq
		if !middleware.ReadTaskProfileWrite(w, r, &req) {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewTaskProfileDeleteLogic(r.Context(), svcCtx)
		resp, err := l.TaskProfileDelete(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// TaskStatHandler 任务统计
func TaskStatHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewTaskStatLogic(r.Context(), svcCtx)
		resp, err := l.TaskStat()
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// 保留中间件的令牌权限检查，并按数据库中的当前账号和角色复核对应页面的编辑权限。
func checkRecordEditAccess(ctx context.Context, s *svc.ServiceContext, path string) *types.BaseResp {
	denied := &types.BaseResp{Code: http.StatusForbidden, Msg: "无权编辑该记录"}
	uid := middleware.GetUserId(ctx)
	if uid == "" {
		return denied
	}
	if s == nil || s.UserModel == nil || s.RoleModel == nil {
		return &types.BaseResp{Code: http.StatusInternalServerError, Msg: "无法确认编辑权限"}
	}
	user, err := s.UserModel.FindById(ctx, uid)
	if err != nil {
		return &types.BaseResp{Code: http.StatusInternalServerError, Msg: "无法确认账号权限"}
	}
	if user == nil || user.Status != model.StatusEnable {
		return denied
	}
	roleName := user.Role
	if roleName == "" {
		roleName = model.RoleUser
	}
	role, err := s.RoleModel.FindByName(ctx, roleName)
	if err != nil {
		return &types.BaseResp{Code: http.StatusInternalServerError, Msg: "无法确认编辑权限"}
	}
	if role == nil || !slices.Contains(role.MenuPaths, path) {
		return denied
	}
	return nil
}

// MainTaskUpdateHandler 更新任务
func MainTaskUpdateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if failure := checkRecordEditAccess(r.Context(), svcCtx, "/task/edit/:id"); failure != nil {
			httpx.WriteJson(w, failure.Code, failure)
			return
		}
		var req types.MainTaskUpdateReq
		if !readRecordRequest(w, r, &req) {
			response.ParamError(w, "请核对草稿信息和版本")
			return
		}

		l := logic.NewMainTaskUpdateLogic(r.Context(), svcCtx)
		resp, err := l.MainTaskUpdate(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// GetTaskLogsHandler 获取任务日志
func GetTaskLogsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetTaskLogsReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewGetTaskLogsLogic(r.Context(), svcCtx)
		resp, err := l.GetTaskLogs(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// ChunkProgressHandler 获取任务分片进度
func ChunkProgressHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ChunkProgressReq
		if r.URL.RawQuery != "" || r.URL.ForceQuery ||
			!middleware.ReadSettingsObject(w, r, map[string]any{"taskId": &req.TaskId}, "taskId") {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewChunkProgressLogic(r.Context(), svcCtx)
		resp, err := l.ChunkProgress(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// ChunkPreviewHandler 获取任务分片预览
func ChunkPreviewHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ChunkPreviewReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewChunkPreviewLogic(r.Context(), svcCtx)
		resp, err := l.ChunkPreview(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}
