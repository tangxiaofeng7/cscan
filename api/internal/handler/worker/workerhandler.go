package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/response"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// WorkerListHandler Worker列表
func WorkerListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewWorkerListLogic(r.Context(), svcCtx)
		resp, err := l.WorkerList()
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// WorkerRenameHandler Worker重命名
func WorkerRenameHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.WorkerRenameReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			httpx.OkJson(w, &types.WorkerRenameResp{Code: 400, Msg: "参数解析失败"})
			return
		}

		l := logic.NewWorkerRenameLogic(r.Context(), svcCtx)
		resp, err := l.WorkerRename(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// WorkerRestartHandler Worker重启
func WorkerRestartHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.WorkerRestartReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			httpx.OkJson(w, &types.WorkerRestartResp{Code: 400, Msg: "参数解析失败"})
			return
		}

		l := logic.NewWorkerRestartLogic(r.Context(), svcCtx)
		resp, err := l.WorkerRestart(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// WorkerSetConcurrencyHandler Worker设置并发数
func WorkerSetConcurrencyHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.WorkerSetConcurrencyReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			httpx.OkJson(w, &types.WorkerSetConcurrencyResp{Code: 400, Msg: "参数解析失败"})
			return
		}

		l := logic.NewWorkerSetConcurrencyLogic(r.Context(), svcCtx)
		resp, err := l.WorkerSetConcurrency(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// WorkerLogsClearHandler 清空历史日志
func WorkerLogsClearHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svcCtx.WorkerLogReader == nil {
			response.Error(w, xerr.NewServerError("worker log reader not initialized"))
			return
		}
		if err := svcCtx.WorkerLogReader.Clear(); err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, &types.BaseResp{Code: 0, Msg: "日志已清空"})
	}
}

type workerLogRequest struct {
	Limit  int    `json:"limit"`
	Format string `json:"format"`
	model.WorkerLogFilter
}

const maxExportCount = 10000

func readLogRequest(r *http.Request) (*workerLogRequest, error) {
	var req *workerLogRequest
	dec := json.NewDecoder(r.Body)
	if dec.Decode(&req) != nil || req == nil || dec.Decode(new(any)) != io.EOF || req.Limit < 0 {
		return nil, xerr.NewParamError("日志查询参数无效")
	}
	if req.Date != "" {
		if _, err := time.Parse(time.DateOnly, req.Date); err != nil {
			return nil, xerr.NewParamError("日志日期无效")
		}
	}
	if req.Paged {
		// 分页需要 JSON 中的续查游标。旧版文本和 CSV 下载仍走原有路径。
		if (req.Format != "" && req.Format != "json") || req.ValidatePage() != nil {
			return nil, xerr.NewParamError("日志分页或筛选参数无效")
		}
	} else if req.Before != "" || req.StartTime != "" || req.EndTime != "" || req.Incident != "" {
		return nil, xerr.NewParamError("请启用日志分页查询")
	}
	return req, nil
}

// serveWorkerLogPage 查询整个保留期。历史页和导出使用相同筛选条件，total 仅表示本次返回条数。
func serveWorkerLogPage(w http.ResponseWriter, r *http.Request, reader *svc.WorkerLogReader, req *workerLogRequest, export bool) {
	if reader == nil {
		response.Error(w, xerr.NewServerError("日志服务暂不可用"))
		return
	}
	limit := min(req.Limit, 1000)
	if export {
		limit = maxExportCount
	} else if limit == 0 {
		limit = 500
	}
	page, err := reader.ReadWorkerLogPage(r.Context(), req.WorkerLogFilter, limit)
	if r.Context().Err() == context.Canceled {
		return // 切换节点或取消追踪属于正常操作，避免写入错误日志。
	}
	if err != nil {
		response.Error(w, err)
		return
	}
	body := map[string]any{
		"code": 0, "total": len(page.Entries), "hasMore": page.HasMore,
		"nextBefore": page.NextBefore, "partial": page.Partial,
	}
	if export {
		now := time.Now()
		w.Header().Set("Content-Disposition", "attachment; filename=worker-logs-"+now.Format("20060102-150405")+".json")
		body["exportTime"] = now.Format("2006-01-02 15:04:05")
		body["logs"] = page.Entries
	} else {
		body["list"] = page.Entries
	}
	httpx.OkJson(w, body)
}

func workerLogEntries(ctx context.Context, reader *svc.WorkerLogReader, req *workerLogRequest, limit int) ([]svc.WorkerLogEntry, error) {
	if reader == nil {
		return nil, xerr.NewServerError("日志服务暂不可用")
	}
	query := req.WorkerLogFilter
	if query.Worker == "" && query.Date == "" {
		latest, err := reader.FindLatestDate()
		if err != nil || latest == "" {
			return []svc.WorkerLogEntry{}, err
		}
		query.Date = latest
	}
	return reader.ReadFilteredTail(ctx, query, limit)
}

// WorkerLogsHistoryHandler 获取 Worker 历史日志
func WorkerLogsHistoryHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, err := readLogRequest(r)
		if err != nil {
			response.Error(w, err)
			return
		}
		if req.Paged {
			serveWorkerLogPage(w, r, svcCtx.WorkerLogReader, req, false)
			return
		}
		if req.Limit <= 0 {
			req.Limit = 500
		}
		if req.Limit > 10000 {
			req.Limit = 10000
		}

		req.SearchLevel = true
		result, err := workerLogEntries(r.Context(), svcCtx.WorkerLogReader, req, req.Limit)
		if err != nil {
			response.Error(w, err)
			return
		}

		httpx.OkJson(w, map[string]interface{}{
			"code":  0,
			"list":  result,
			"total": len(result),
		})
	}
}

// WorkerLogsExportHandler 导出日志
func WorkerLogsExportHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, err := readLogRequest(r)
		if err != nil {
			response.Error(w, err)
			return
		}
		if req.Paged {
			serveWorkerLogPage(w, r, svcCtx.WorkerLogReader, req, true)
			return
		}
		if req.Format == "" {
			req.Format = "json"
		}

		result, err := workerLogEntries(r.Context(), svcCtx.WorkerLogReader, req, maxExportCount)
		if err != nil {
			response.Error(w, err)
			return
		}

		filename := fmt.Sprintf("worker-logs-%s", time.Now().Format("20060102-150405"))

		switch req.Format {
		case "txt":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s.txt", filename))
			for _, log := range result {
				fmt.Fprintf(w, "%s [%s] [%s] %s\n", log.Ts, log.Level, log.Worker, log.Msg)
			}
		case "csv":
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s.csv", filename))
			w.Write([]byte{0xEF, 0xBB, 0xBF})
			fmt.Fprintln(w, "Timestamp,Level,Worker,Message")
			for _, log := range result {
				msg := strings.ReplaceAll(log.Msg, "\"", "\"\"")
				fmt.Fprintf(w, "\"%s\",\"%s\",\"%s\",\"%s\"\n", log.Ts, log.Level, log.Worker, msg)
			}
		default: // json
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s.json", filename))
			json.NewEncoder(w).Encode(map[string]interface{}{
				"exportTime": time.Now().Format("2006-01-02 15:04:05"),
				"total":      len(result),
				"logs":       result,
			})
		}
	}
}
