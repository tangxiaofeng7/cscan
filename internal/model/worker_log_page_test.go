package model

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"cscan/internal/logprivacy"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestWorkerLogPageValidation(t *testing.T) {
	l := WorkerLog{Id: primitive.NewObjectID(), Seq: math.MaxInt64, CreateTime: time.Now().UTC().Truncate(time.Millisecond)}
	got, err := decodeWorkerLogCursor(l.cursor())
	require.NoError(t, err)
	require.Equal(t, l, got)
	const ts = "2026-01-02T09:00:00+08:00"
	require.NoError(t, (WorkerLogFilter{StartTime: ts, EndTime: "2026-01-02T01:00:00.000001Z", Before: l.cursor()}).ValidatePage())
	require.NoError(t, (WorkerLogFilter{Date: "2026-01-02", Search: strings.Repeat("字", 1024)}).ValidatePage())
	for _, q := range []WorkerLogFilter{
		{Before: "bad"}, {Before: strings.Repeat("!", 38)}, {Before: strings.Repeat("A", 38)},
		{Before: (WorkerLog{Id: l.Id, Seq: -1, CreateTime: l.CreateTime}).cursor()},
		{StartTime: "2026-01-02T09:00:00"}, {EndTime: "2026-01-02T09:00:00+24:00"},
		{StartTime: ts, EndTime: "2026-01-02T01:00:00Z"}, {StartTime: ts, EndTime: "2026-01-01T23:59:59Z"},
		{Date: "2026-02-29"}, {Date: "2026-01-02", EndTime: ts}, {Incident: "ERROR"},
		{Search: strings.Repeat("字", 1025)},
	} {
		require.Error(t, q.ValidatePage())
	}
}

func TestWorkerLogLegacyIncidentKinds(t *testing.T) {
	for _, tc := range []struct{ level, msg, want string }{
		{"ERROR", "节点上次运行异常退出：进程中止", "crash"},
		{"ERROR", "崩溃输出：\ntrace", "crash"},
		{"ERROR", "[Sub-17] 执行节点异常退出，本次执行中断，任务将重新派发。原因：panic", "crash"},
		{"ERROR", "本地有日志损坏，部分日志无法恢复", "gap"},
		{"WARN", "13:59:23 至 14:00:26 之间缺少 247 条日志：本地日志空间不足，未能保存", "gap"},
		{"WARN", "节点上次运行异常退出：进程中止", ""},
		{"ERROR", "示例：节点上次运行异常退出：进程中止", ""},
		{"ERROR", "普通错误", ""},
	} {
		require.Equal(t, tc.want, (WorkerLog{Level: tc.level, Msg: tc.msg}).IncidentKind(), tc.msg)
	}
}

func TestWorkerLogSearchOnlyVisibleText(t *testing.T) {
	q := WorkerLogFilter{}
	l := WorkerLog{Msg: "apiKey=private-value", Worker: "Node-A", TaskId: "Job-23", Level: "ERROR", Incident: "crash"}
	require.False(t, q.matchEntry(&l, "private-value"))
	require.Equal(t, logprivacy.Omitted, l.Msg)
	for _, term := range []string{"redacted", "node-a", "job-23", "error"} {
		require.True(t, q.matchEntry(&l, term))
	}
	require.False(t, q.matchEntry(&l, "job.23"))
	q.Incident = "crash"
	require.True(t, q.matchEntry(&l, ""))
	require.False(t, q.matchEntry(&WorkerLog{Level: "ERROR", Msg: "节点上次运行异常退出：apiKey=private-value"}, ""))
	q.Incident = "gap"
	require.False(t, q.matchEntry(&l, ""))
}

func TestWorkerLogPageTiesAndRange(t *testing.T) {
	m := NewWorkerLogModel(testdb.Open(t))
	ctx := t.Context()
	base := time.Now().UTC().Truncate(time.Millisecond)
	records := make([]any, 0, 8)
	for i, msg := range []string{"too old", "a", "b", "different", "c", "d", "e", "too new"} {
		row := WorkerLog{Id: primitive.NewObjectID(), Worker: "w", CreateTime: base, Seq: 1, Level: "INFO", Msg: msg}
		switch i {
		case 0:
			row.CreateTime = base.Add(-time.Millisecond)
		case 3:
			row.Worker = "other"
		case 5:
			row.Seq = 2
		case 6:
			row.CreateTime = base.Add(time.Millisecond)
		case 7:
			row.CreateTime = base.Add(2 * time.Millisecond)
		}
		records = append(records, row)
	}
	require.NoError(t, m.InsertMany(ctx, records))
	q := WorkerLogFilter{
		Worker: "w", StartTime: base.Add(-time.Microsecond).Format(time.RFC3339Nano),
		EndTime: base.Add(2 * time.Millisecond).Format(time.RFC3339Nano),
	}
	for i, want := range [][]string{{"d", "e"}, {"b", "c"}, {"a"}} {
		page, err := m.ReadWorkerLogPage(ctx, q, 2)
		require.NoError(t, err)
		var got []string
		for _, row := range page.Logs {
			got = append(got, row.Msg)
		}
		require.Equal(t, want, got)
		require.False(t, page.Partial)
		require.Equal(t, i < 2, page.HasMore)
		require.Equal(t, page.HasMore, page.NextBefore != "")
		q.Before = page.NextBefore
		if i == 0 {
			// 读第一页后同一毫秒又插入新记录，翻页时不应重读上一页。
			require.NoError(t, m.InsertMany(ctx, []any{WorkerLog{Worker: "w", CreateTime: base, Seq: 2, Msg: "new"}}))
		}
	}
}

func TestWorkerLogPageScanBudgets(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		bytes int
	}{
		{"count", workerLogScanLimit + 1, 4},
		{"bytes", workerLogPageBytes/(64<<10) + 1, 64 << 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewWorkerLogModel(testdb.Open(t))
			records := make([]any, tc.count)
			ts := time.Now()
			records[0] = WorkerLog{CreateTime: ts, Level: "WARN", Msg: "find.me"}
			msg := strings.Repeat("x", tc.bytes)
			for i := 1; i < len(records); i++ {
				records[i] = WorkerLog{CreateTime: ts, Seq: int64(i), Level: "DEBUG", Msg: msg}
			}
			require.NoError(t, m.InsertMany(t.Context(), records))
			q := WorkerLogFilter{Search: "FIND.ME"}
			page, err := m.ReadWorkerLogPage(t.Context(), q, 1)
			require.NoError(t, err)
			require.Empty(t, page.Logs)
			require.True(t, page.Partial)
			require.True(t, page.HasMore)
			require.NotEmpty(t, page.NextBefore)
			q.Before = page.NextBefore
			page, err = m.ReadWorkerLogPage(t.Context(), q, 1)
			require.NoError(t, err)
			require.Len(t, page.Logs, 1)
			require.Equal(t, "find.me", page.Logs[0].Msg)
			require.False(t, page.Partial)
			require.False(t, page.HasMore)
			require.Empty(t, page.NextBefore)
		})
	}
}

func TestWorkerLogPageSortIndexes(t *testing.T) {
	db := testdb.Open(t)
	m := NewWorkerLogModel(db)
	ts := time.Now()
	records := make([]any, 1000)
	for i := range records {
		worker := "a"
		if i%2 == 0 {
			worker = "b"
		}
		records[i] = WorkerLog{Id: primitive.NewObjectID(), CreateTime: ts, Worker: worker, Seq: int64(i)}
	}
	require.NoError(t, m.InsertMany(t.Context(), records))
	for _, worker := range []string{"", "a"} {
		for _, before := range []string{"", records[900].(WorkerLog).cursor(), records[100].(WorkerLog).cursor()} {
			q := WorkerLogFilter{Worker: worker, Before: before, LogLevelFilter: LogLevelFilter{IncludeDebug: true}}
			filter, err := q.pageFilter()
			require.NoError(t, err)
			opts := m.pageOptions(q, 9)
			var plan struct {
				Planner struct {
					Winning bson.M `bson:"winningPlan"`
				} `bson:"queryPlanner"`
				Stats struct {
					Keys int `bson:"totalKeysExamined"`
					Docs int `bson:"totalDocsExamined"`
				} `bson:"executionStats"`
			}
			cmd := bson.D{{Key: "explain", Value: bson.D{
				{Key: "find", Value: "worker_log"}, {Key: "filter", Value: filter},
				{Key: "sort", Value: opts.Sort}, {Key: "hint", Value: opts.Hint},
				{Key: "limit", Value: *opts.Limit}, {Key: "projection", Value: opts.Projection},
			}}, {Key: "verbosity", Value: "executionStats"}}
			require.NoError(t, db.RunCommand(t.Context(), cmd).Decode(&plan))
			raw, err := bson.MarshalExtJSON(plan.Planner.Winning, false, false)
			require.NoError(t, err)
			require.NotContains(t, string(raw), `"stage":"SORT"`)
			require.Contains(t, string(raw), `"stage":"IXSCAN"`)
			index := "create_time_-1_seq_-1__id_-1"
			if worker != "" {
				index = "worker_1_" + index
			}
			require.Contains(t, string(raw), `"indexName":"`+index+`"`)
			t.Logf("worker=%q before=%q keys=%d docs=%d", worker, before, plan.Stats.Keys, plan.Stats.Docs)
			require.LessOrEqual(t, plan.Stats.Keys, 16)
			require.Equal(t, 10, plan.Stats.Docs)
		}
	}
}

func TestWorkerLogPageEscapedPayload(t *testing.T) {
	m := NewWorkerLogModel(testdb.Open(t))
	ts := time.Now()
	records := make([]any, 24)
	for i := range records {
		records[i] = WorkerLog{CreateTime: ts, Seq: int64(i), Msg: strings.Repeat("<", 64<<10)}
	}
	require.NoError(t, m.InsertMany(t.Context(), records))
	page, err := m.ReadWorkerLogPage(t.Context(), WorkerLogFilter{}, 100)
	require.NoError(t, err)
	require.True(t, page.Partial)
	require.True(t, page.HasMore)
	data, err := json.Marshal(page.Logs)
	require.NoError(t, err)
	require.Less(t, len(data), workerLogPageBytes)
	older, err := m.ReadWorkerLogPage(t.Context(), WorkerLogFilter{Before: page.NextBefore}, 100)
	require.NoError(t, err)
	require.False(t, older.HasMore)
	require.Equal(t, len(records), len(page.Logs)+len(older.Logs))
	require.Equal(t, page.Logs[0].Seq-1, older.Logs[len(older.Logs)-1].Seq)
}

func TestWorkerLogPageWithoutIndex(t *testing.T) {
	db := testdb.Open(t)
	// 模拟索引冲突，启动建索引失败时不应发送依赖缺失索引的 hint。
	_, err := db.Collection("worker_log").Indexes().CreateOne(t.Context(), mongo.IndexModel{
		Keys: bson.D{{Key: "other", Value: 1}}, Options: options.Index().SetName("ttl_all"),
	})
	require.NoError(t, err)
	m := NewWorkerLogModel(db)
	require.False(t, m.pageIndexesOK)
	require.NoError(t, m.InsertMany(t.Context(), []any{WorkerLog{Worker: "node", Msg: "available", CreateTime: time.Now()}}))
	for _, worker := range []string{"", "node"} {
		page, err := m.ReadWorkerLogPage(t.Context(), WorkerLogFilter{Worker: worker}, 10)
		require.NoError(t, err)
		require.Len(t, page.Logs, 1)
		require.Equal(t, "available", page.Logs[0].Msg)
	}
}
