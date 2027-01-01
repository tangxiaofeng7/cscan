package report

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Retained records also require a current user and a report menu grant.
func withReportAccess(s *svc.ServiceContext, next http.HandlerFunc) http.HandlerFunc {
	return withReportRole(s, func(w http.ResponseWriter, r *http.Request, _ *model.Role) { next(w, r) })
}

func withReportRole(s *svc.ServiceContext, next func(http.ResponseWriter, *http.Request, *model.Role)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx := r.Context()
		owner, err := primitive.ObjectIDFromHex(middleware.GetUserId(ctx))
		if err != nil || owner.IsZero() || s == nil || s.UserModel == nil || s.RoleModel == nil {
			reportFailure(w, 403, "无权访问报告")
			return
		}
		user, err := s.UserModel.FindSessionByID(ctx, owner)
		if err != nil {
			reportFailure(w, 500, "无法确认账号权限")
			return
		}
		if user == nil || user.Id != owner || user.Status != model.StatusEnable ||
			user.SessionVersion != middleware.GetSessionVersion(ctx) {
			reportFailure(w, 403, "无权访问报告")
			return
		}
		roleName := user.EffectiveRole()
		// 旧版直接调用仅传用户 ID。认证中间件提供的角色必须与当前账号一致。
		if sessionRole := middleware.GetRole(ctx); sessionRole != "" && sessionRole != roleName {
			reportFailure(w, 403, "无权访问报告")
			return
		}
		role, err := s.RoleModel.FindByName(ctx, roleName)
		if err != nil {
			reportFailure(w, 500, "无法确认报告权限")
			return
		}
		if role == nil || role.Name != roleName || !slices.Contains(role.MenuPaths, "/report") {
			reportFailure(w, 403, "无权访问报告")
			return
		}
		next(w, r, role)
	}
}

// 版本和筛选条件只接受单个 JSON 对象。错误输入不能回退到生成新版本。
func readReportForm(w http.ResponseWriter, r *http.Request, fields map[string]any) bool {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	return middleware.ReadSettingsObject(w, r, fields)
}

func ReportDetailHandler(s *svc.ServiceContext) http.HandlerFunc {
	return withReportAccess(s, func(w http.ResponseWriter, r *http.Request) {
		var req types.ReportDetailReq
		if !readReportForm(w, r, map[string]any{
			"current": &req.Current, "taskId": &req.TaskId, "versionId": &req.VersionId, "refresh": &req.Refresh,
		}) {
			httpResult(w, &types.BaseResp{Code: 400, Msg: "参数错误"})
			return
		}
		resp, err := logic.NewReportDetailLogic(r.Context(), s).ReportDetail(&req)
		if err != nil {
			reportFailure(w, 500, "报告查询失败")
			return
		}
		httpResult(w, resp)
	})
}

func ReportHistoryHandler(s *svc.ServiceContext) http.HandlerFunc {
	return withReportRole(s, func(w http.ResponseWriter, r *http.Request, role *model.Role) {
		var req types.ReportHistoryReq
		if !readReportForm(w, r, map[string]any{
			"kind": &req.Kind, "taskId": &req.TaskId, "byTask": &req.ByTask, "status": &req.Status,
			"keyword": &req.Keyword, "page": &req.Page, "pageSize": &req.PageSize,
			// 接受旧客户端的展示选项，实际权限始终由服务端确定。
			"includeTasks": new(bool), "scope": new(string),
		}) {
			httpResult(w, &types.BaseResp{Code: 400, Msg: "参数错误"})
			return
		}
		if req.ByTask {
			// Report-only sessions and report tokens cannot enumerate the task collection.
			includeTasks := middleware.GetTokenId(r.Context()) == "" && slices.Contains(role.MenuPaths, "/task")
			httpResult(w, logic.TaskReports(r.Context(), s, req, includeTasks))
			return
		}
		httpResult(w, logic.ReportHistory(r.Context(), s, req))
	})
}

func ReportCertAlertsHandler(s *svc.ServiceContext) http.HandlerFunc {
	return withReportAccess(s, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		body = bytes.TrimSpace(body)
		var fields map[string]json.RawMessage
		if err != nil || r.URL.RawQuery != "" || r.URL.ForceQuery ||
			(len(body) > 0 && (json.Unmarshal(body, &fields) != nil || fields == nil || len(fields) != 0)) {
			httpResult(w, &types.BaseResp{Code: 400, Msg: "参数错误"})
			return
		}
		httpResult(w, logic.ReportCertAlerts(r.Context(), s))
	})
}

func ReportExportHandler(s *svc.ServiceContext) http.HandlerFunc {
	return withReportAccess(s, func(w http.ResponseWriter, r *http.Request) {
		var req types.ReportExportReq
		if !readReportForm(w, r, map[string]any{
			"versionId": &req.VersionId, "taskId": &req.TaskId, "format": &req.Format,
		}) {
			reportFailure(w, 400, "参数错误")
			return
		}
		data, filename, err := logic.NewReportExportLogic(r.Context(), s).ReportExport(&req)
		writeExport(w, data, filename, err)
	})
}

func writeExport(w http.ResponseWriter, data []byte, filename string, err error) {
	if err != nil {
		code, msg := logic.ReportErrorStatus(err)
		reportFailure(w, code, msg)
		return
	}
	if len(data) == 0 {
		reportFailure(w, 500, "报告文件生成失败")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(filename))
	w.Write(data)
}

func reportFailure(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(&types.BaseResp{Code: status, Msg: msg})
}

func httpResult(w http.ResponseWriter, resp any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}
