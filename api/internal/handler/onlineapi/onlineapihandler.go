package onlineapi

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"unicode"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// OnlineSearchHandler 在线API搜索
func OnlineSearchHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OnlineSearchReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewOnlineAPILogic(r.Context(), svcCtx)
		resp, err := l.Search(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// OnlineImportHandler 在线API导入（异步，返回taskId）
func OnlineImportHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OnlineImportReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		// Reject the entire batch before publishing a receipt or creating background state.
		switch req.Platform {
		case "fofa", "hunter", "quake":
		default:
			response.ParamError(w, "不支持的平台")
			return
		}
		for i, row := range req.Assets {
			if row.Port < 1 || row.Port > 65535 ||
				(row.IP != "" && net.ParseIP(row.IP) == nil) ||
				strings.IndexFunc(row.Host, unicode.IsSpace) >= 0 ||
				strings.IndexFunc(row.Host, unicode.IsControl) >= 0 {
				response.ParamError(w, fmt.Sprintf("第 %d 条记录的地址或端口无效，整批未提交", i+1))
				return
			}
		}

		// 复制资产数据，避免请求结束后数据被回收
		assets := make([]types.OnlineSearchResult, len(req.Assets))
		copy(assets, req.Assets)
		req.Assets = assets

		// 生成taskId并初始化任务状态（原子写入，避免竞态）
		state := logic.SubmitImportTask(r.Context(), req.Platform, "current", len(req.Assets))
		if state == nil {
			response.StatusError(w, http.StatusUnauthorized, "未认证")
			return
		}

		// 立即返回taskId
		httpx.OkJson(w, &types.OnlineImportTaskSubmitResp{
			Code:   0,
			Msg:    "导入任务已提交，后台处理中",
			TaskId: state.TaskId,
		})

		go state.Run(func() (int, string, error) {
			l := logic.NewOnlineAPILogic(context.Background(), svcCtx)
			resp, err := l.Import(&req, state)
			if err != nil {
				return 500, "", err
			}
			return resp.Code, resp.Msg, nil
		})
	}
}

func readReceiptID(w http.ResponseWriter, r *http.Request, id *string) bool {
	return r.URL.RawQuery == "" && !r.URL.ForceQuery &&
		middleware.ReadSettingsObject(w, r, map[string]any{"taskId": id}, "taskId")
}

// OnlineImportProgressHandler 查询导入任务进度
func OnlineImportProgressHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OnlineImportTaskProgressReq
		if !readReceiptID(w, r, &req.TaskId) {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewOnlineAPILogic(r.Context(), svcCtx)
		resp, err := l.GetImportTaskProgress(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// OnlineImportResultHandler 查询导入任务结果
func OnlineImportResultHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OnlineImportTaskResultReq
		if !readReceiptID(w, r, &req.TaskId) {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewOnlineAPILogic(r.Context(), svcCtx)
		resp, err := l.GetImportTaskResult(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// APIConfigListHandler API配置列表
func APIConfigListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewOnlineAPILogic(r.Context(), svcCtx)
		resp, err := l.ConfigList()
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// APIConfigSaveHandler 保存API配置
func APIConfigSaveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.APIConfigSaveReq
		if !middleware.ReadManagementWrite(w, r, &req) {
			response.ParamError(w, "API 配置参数格式错误")
			return
		}

		l := logic.NewOnlineAPILogic(r.Context(), svcCtx)
		resp, err := l.ConfigSave(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// OnlineImportAllHandler 导入全部资产（异步，返回taskId）
func OnlineImportAllHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.OnlineImportAllReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		// 生成taskId并初始化任务状态（原子写入，避免竞态）
		state := logic.SubmitImportTask(r.Context(), req.Platform, "all", max(0, req.ExpectedTotal))
		if state == nil {
			response.StatusError(w, http.StatusUnauthorized, "未认证")
			return
		}

		// 立即返回taskId
		httpx.OkJson(w, &types.OnlineImportTaskSubmitResp{
			Code:   0,
			Msg:    "导入任务已提交，后台处理中",
			TaskId: state.TaskId,
		})

		go state.Run(func() (int, string, error) {
			l := logic.NewOnlineAPILogic(context.Background(), svcCtx)
			resp, err := l.ImportAll(&req, state)
			if err != nil {
				return 500, "", err
			}
			return resp.Code, resp.Msg, nil
		})
	}
}
