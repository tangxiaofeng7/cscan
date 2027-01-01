package container

import (
	"net/http"
	"strconv"
	"time"

	"cscan/api/internal/svc"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

type logHistorySource interface {
	ListDates() ([]string, error)
	ListContainersForDate(string) ([]svc.LogFileInfo, error)
	ReadLog(string, string, int) ([]string, int, error)
}

func withLogCollector(svcCtx *svc.ServiceContext, handle func(http.ResponseWriter, *http.Request, logHistorySource)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svcCtx.LogCollector == nil {
			response.ErrorWithCode(w, 503, "log collector unavailable")
			return
		}
		handle(w, r, svcCtx.LogCollector)
	}
}

// ContainerLogDatesHandler 返回有日志的日期列表(降序)
// GET /api/v1/container/logs/dates
func ContainerLogDatesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return withLogCollector(svcCtx, serveLogDates)
}

func serveLogDates(w http.ResponseWriter, _ *http.Request, source logHistorySource) {
	dates, err := source.ListDates()
	if err != nil || dates == nil {
		response.ErrorWithCode(w, 500, "log dates unavailable")
		return
	}
	httpx.OkJson(w, map[string]interface{}{"code": 0, "msg": "success", "dates": dates})
}

// ContainerLogFilesHandler 返回某天有日志的容器文件列表
// GET /api/v1/container/logs/files?date=2026-07-28
func ContainerLogFilesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return withLogCollector(svcCtx, serveLogFiles)
}

func serveLogFiles(w http.ResponseWriter, r *http.Request, source logHistorySource) {
	date := r.URL.Query().Get("date")
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		response.ParamError(w, "date param required (YYYY-MM-DD)")
		return
	}
	files, err := source.ListContainersForDate(date)
	if err != nil || files == nil {
		response.ErrorWithCode(w, 500, "log files unavailable")
		return
	}
	httpx.OkJson(w, map[string]interface{}{"code": 0, "msg": "success", "files": files})
}

// ContainerLogHistoryHandler 读取指定日期+容器的历史日志
// GET /api/v1/container/logs/history?date=2026-07-28&name=cscan_api&tail=500
func ContainerLogHistoryHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return withLogCollector(svcCtx, serveLogHistory)
}

func serveLogHistory(w http.ResponseWriter, r *http.Request, source logHistorySource) {
	q := r.URL.Query()
	date := q.Get("date")
	name := q.Get("name")
	if _, err := time.Parse(time.DateOnly, date); err != nil || name == "" {
		response.ParamError(w, "date and name params required")
		return
	}
	tail := 500
	if ts := q.Get("tail"); ts != "" {
		if v, err := strconv.Atoi(ts); err == nil && v > 0 {
			tail = v
		}
	}
	lines, total, err := source.ReadLog(date, name, tail)
	if err != nil || lines == nil || total < len(lines) || (total > 0 && len(lines) == 0) {
		response.ErrorWithCode(w, 500, "log history unavailable")
		return
	}
	httpx.OkJson(w, map[string]interface{}{
		"code":      0,
		"msg":       "success",
		"lines":     lines,
		"total":     total,
		"returned":  len(lines),
		"truncated": total > len(lines),
	})
}
