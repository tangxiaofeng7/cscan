package worker

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/pkg/testdb"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
)

func TestWorkerLogExportHasOneGlobalLimit(t *testing.T) {
	db := testdb.Open(t)
	logs := model.NewWorkerLogModel(db)
	now := time.Now()
	records := make([]any, 10003)
	for i := range records {
		records[i] = model.WorkerLog{
			Worker: "node-" + strconv.Itoa(i%2), Level: "INFO",
			Seq: int64(i), CreateTime: now, Msg: "sample." + strconv.Itoa(i),
		}
	}
	records[10002] = model.WorkerLog{Worker: "node-0", Level: "DEBUG", Seq: 10002, CreateTime: now, Msg: "sampleX0"}
	require.NoError(t, logs.InsertMany(t.Context(), records))
	handler := WorkerLogsExportHandler(&svc.ServiceContext{WorkerLogReader: svc.NewWorkerLogReader(db)})
	for _, tc := range []struct {
		query       string
		want        int
		first, last string
	}{
		{`{}`, 10000, "sample.2", "sample.10001"},
		{`{"worker":"node-1"}`, 5001, "sample.1", "sample.10001"},
		{`{"search":"sample.0","includeDebug":true}`, 1, "sample.0", "sample.0"},
		{`{"level":"debug"}`, 1, "sampleX0", "sampleX0"},
	} {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.query)))
		var result struct {
			Total int                  `json:"total"`
			Logs  []svc.WorkerLogEntry `json:"logs"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
		require.Equal(t, tc.want, result.Total)
		require.Len(t, result.Logs, tc.want)
		require.Equal(t, tc.first, result.Logs[0].Msg)
		require.Equal(t, tc.last, result.Logs[len(result.Logs)-1].Msg)
	}

	// 分页导出保留全局上限，并可继续读取其余记录。
	page := readLogPage(t, handler, map[string]any{"paged": true, "includeDebug": true, "limit": 500})
	require.Equal(t, 10000, len(page.Logs))
	require.True(t, page.HasMore)
	require.Equal(t, "sample.3", page.Logs[0].Msg)
	tail := readLogPage(t, handler, map[string]any{"paged": true, "includeDebug": true, "before": page.NextBefore})
	require.Len(t, tail.Logs, 3)
	require.False(t, tail.HasMore)
	require.Equal(t, "sample.2", tail.Logs[2].Msg)

	history := WorkerLogsHistoryHandler(&svc.ServiceContext{WorkerLogReader: svc.NewWorkerLogReader(db)})
	require.Equal(t, 500, len(readLogPage(t, history, map[string]any{"paged": true}).List))
	require.Equal(t, 1000, len(readLogPage(t, history, map[string]any{"paged": true, "limit": 9000}).List))

	// 没有匹配项的预算窗口仍须返回续查游标，避免把更早的命中误报为空。
	for _, read := range []http.HandlerFunc{history, handler} {
		query := map[string]any{"paged": true, "search": "sample.0"}
		window := readLogPage(t, read, query)
		require.Zero(t, window.Total)
		require.True(t, window.Partial)
		require.True(t, window.HasMore)
		query["before"] = window.NextBefore
		last := readLogPage(t, read, query)
		require.Equal(t, 1, last.Total)
		require.False(t, last.HasMore)
		require.False(t, last.Partial)
	}
}

type logPageResult struct {
	Code, Total      int
	Logs, List       []svc.WorkerLogEntry
	HasMore, Partial bool
	NextBefore       string
}

func readLogPage(t *testing.T, handler http.HandlerFunc, query map[string]any) logPageResult {
	t.Helper()
	data, err := json.Marshal(query)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(data)))
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, rec.Body.String(), "private-fixture")
	var result logPageResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.Zero(t, result.Code)
	require.Equal(t, len(result.List)+len(result.Logs), result.Total)
	require.Equal(t, result.HasMore, result.NextBefore != "")
	return result
}

func TestWorkerLogPageAndExportShareVisibleFilters(t *testing.T) {
	db := testdb.Open(t)
	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(-25 * time.Hour)
	require.NoError(t, model.NewWorkerLogModel(db).InsertMany(t.Context(), []any{
		model.WorkerLog{Worker: "one", Level: "ERROR", CreateTime: start.Add(-time.Millisecond), Msg: "too early", Incident: "crash"},
		model.WorkerLog{Worker: "one", Level: "ERROR", CreateTime: start, Msg: "节点上次运行异常退出：旧记录"},
		model.WorkerLog{Worker: "one", Level: "ERROR", CreateTime: now.Add(-time.Second), Msg: "apiKey=private-fixture", TaskId: "task", Incident: "crash"},
		model.WorkerLog{Worker: "two", Level: "ERROR", CreateTime: now.Add(-time.Second), Msg: "other", Incident: "crash"},
		model.WorkerLog{Worker: "one", Level: "WARN", CreateTime: now.Add(-time.Second), Msg: "gap", Incident: "gap"},
		model.WorkerLog{Worker: "one", Level: "ERROR", CreateTime: now, Msg: "at end", Incident: "crash"},
	}))
	ctx := &svc.ServiceContext{WorkerLogReader: svc.NewWorkerLogReader(db)}
	history, export := WorkerLogsHistoryHandler(ctx), WorkerLogsExportHandler(ctx)
	query := map[string]any{
		"paged": true, "worker": "one", "format": "json", "limit": 1,
		"startTime": start.In(time.FixedZone("east", 8*3600)).Format(time.RFC3339),
		"endTime":   now.Format(time.RFC3339), "incident": "crash", "search": "error",
	}
	all := readLogPage(t, export, query)
	require.Len(t, all.Logs, 2)
	require.False(t, all.HasMore)
	require.False(t, all.Partial)
	require.Contains(t, all.Logs[0].Msg, "旧记录")
	require.Equal(t, "task", all.Logs[1].TaskId)
	for _, entry := range all.Logs {
		require.Equal(t, "crash", entry.Incident)
		require.Len(t, entry.ID, 24)
	}
	first := readLogPage(t, history, query)
	require.True(t, first.HasMore)
	require.Equal(t, all.Logs[1:], first.List)
	query["before"] = first.NextBefore
	older := readLogPage(t, history, query)
	require.False(t, older.HasMore)
	require.Equal(t, all.Logs[:1], older.List)
	delete(query, "before")
	query["search"] = "private-fixture"
	for _, handler := range []http.HandlerFunc{history, export} {
		require.Zero(t, readLogPage(t, handler, query).Total)
	}
	query["search"], query["incident"] = "", "gap"
	gap := readLogPage(t, history, query)
	require.Len(t, gap.List, 1)
	require.Equal(t, "gap", gap.List[0].Incident)
}

func TestWorkerLogFiltersBeforeLimit(t *testing.T) {
	db := testdb.Open(t)
	now := time.Now()
	require.NoError(t, model.NewWorkerLogModel(db).InsertMany(t.Context(), []any{
		model.WorkerLog{Worker: "node-a", Level: "WARN", Seq: 1, CreateTime: now, Msg: "old"},
		model.WorkerLog{Worker: "node-b", Level: "WARN", Seq: 2, CreateTime: now, Msg: "target"},
		model.WorkerLog{Worker: "node-b", Level: "INFO", Seq: 3, CreateTime: now, Msg: "new"},
		model.WorkerLog{Worker: "node-b", Level: "INFO", Seq: 4, CreateTime: now, Msg: "apiKey=private-fixture"},
	}))
	ctx := &svc.ServiceContext{WorkerLogReader: svc.NewWorkerLogReader(db)}
	history, export := WorkerLogsHistoryHandler(ctx), WorkerLogsExportHandler(ctx)
	lookup := func(handler http.HandlerFunc, query string) []svc.WorkerLogEntry {
		t.Helper()
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(query)))
		var result struct {
			Code int                  `json:"code"`
			List []svc.WorkerLogEntry `json:"list"`
			Logs []svc.WorkerLogEntry `json:"logs"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
		require.Zero(t, result.Code)
		return append(result.List, result.Logs...)
	}
	found := lookup(history, `{"worker":"node-b","search":"warn","limit":1}`)
	require.Len(t, found, 1)
	require.Equal(t, "target", found[0].Msg)
	require.Empty(t, lookup(export, `{"search":"warn"}`))
	require.Empty(t, lookup(history, `{"search":" target "}`))

	for _, handler := range []http.HandlerFunc{history, export} {
		require.Empty(t, lookup(handler, `{"search":"private-fixture"}`))
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"date":"2025-02-29"}`)))
		require.Empty(t, rec.Header().Get("Content-Disposition"))
		var result struct {
			Code int `json:"code"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
		require.Equal(t, xerr.ParamError, result.Code)
	}
}
