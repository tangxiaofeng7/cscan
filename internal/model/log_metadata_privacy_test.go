package model

import (
	"strings"
	"testing"
	"time"
	"unicode"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestStoredLogMetadataPrivacyMongo(t *testing.T) {
	ctx := t.Context()
	m := NewWorkerLogModel(testdb.Open(t))
	stamp := time.Now().UTC().Truncate(time.Millisecond)
	const task = "job-A"
	const private = "token=private-fixture"
	const control = "private-control\r\nline"
	rows := []WorkerLog{
		{Worker: "east-01", TaskId: task, Level: "INFO", Msg: "ordinary event"},
		{Worker: private, TaskId: task, Level: "WARN", Incident: WorkerLogIncidentGap, Msg: "visible gap"},
		{Worker: control, TaskId: task, Level: "ERROR", Msg: "节点上次运行异常退出：本地测试"},
		{Worker: "west-01", TaskId: task, Level: private, Msg: "first level"},
		{Worker: "west-01", TaskId: task, Level: control, Msg: "second level"},
		{Worker: "west-01", TaskId: task, Level: "INFO", Incident: private, Msg: "first incident"},
		{Worker: "west-01", TaskId: task, Level: "INFO", Incident: control, Msg: "second incident"},
		{Worker: "west-01", TaskId: private, Level: "INFO", Msg: "first task"},
		{Worker: "west-01", TaskId: control, Level: "INFO", Msg: "second task"},
	}
	// Seed historical records directly. Reads must not change the stored metadata.
	docs := make([]any, len(rows))
	for i := range rows {
		rows[i].Id = primitive.NewObjectID()
		rows[i].CreateTime = stamp
		rows[i].Seq = int64(i + 1)
		docs[i] = rows[i]
	}
	_, err := m.coll.InsertMany(ctx, docs)
	require.NoError(t, err)
	check := func(t *testing.T, logs []WorkerLog) {
		t.Helper()
		for _, entry := range logs {
			for _, value := range []string{entry.Worker, entry.Level, entry.TaskId, entry.Incident, entry.Msg} {
				require.NotContains(t, value, "private-fixture")
				require.NotContains(t, value, "private-control")
				require.Equal(t, -1, strings.IndexFunc(value, unicode.IsControl))
			}
		}
	}

	t.Run("tail", func(t *testing.T) {
		logs, err := m.ReadFilteredTail(ctx, WorkerLogFilter{}, 20)
		require.NoError(t, err)
		require.Len(t, logs, len(rows))
		require.Equal(t, rows[0], logs[0])
		check(t, logs)
	})
	t.Run("paged history", func(t *testing.T) {
		page, err := m.ReadWorkerLogPage(ctx, WorkerLogFilter{}, 20)
		require.NoError(t, err)
		require.Len(t, page.Logs, len(rows))
		require.Equal(t, rows[0], page.Logs[0])
		check(t, page.Logs)
	})
	t.Run("task history", func(t *testing.T) {
		logs, total, err := m.ReadTaskLogPage(ctx, TaskLogQuery{TaskID: task})
		require.NoError(t, err)
		require.EqualValues(t, 7, total)
		require.Len(t, logs, 7)
		require.Equal(t, rows[0], logs[0])
		check(t, logs)
	})
	t.Run("worker directory", func(t *testing.T) {
		workers, err := m.ListWorkers(ctx, stamp.Local().Format(time.DateOnly))
		require.NoError(t, err)
		require.Equal(t, []string{"east-01", "west-01"}, workers)
	})
	t.Run("hidden selectors", func(t *testing.T) {
		for _, value := range []string{control, private} {
			for _, filter := range []WorkerLogFilter{{Worker: value}, {LogLevelFilter: LogLevelFilter{Level: value}}} {
				tail, err := m.ReadFilteredTail(ctx, filter, 20)
				require.NoError(t, err)
				require.Empty(t, tail)
				page, err := m.ReadWorkerLogPage(ctx, filter, 20)
				require.NoError(t, err)
				require.Empty(t, page.Logs)
				require.False(t, page.HasMore)
				require.Empty(t, page.NextBefore)
			}
			for _, filter := range []TaskLogQuery{{TaskID: value}, {TaskID: task, Worker: value}, {TaskID: task, Level: value}} {
				logs, total, err := m.ReadTaskLogPage(ctx, filter)
				require.NoError(t, err)
				require.Zero(t, total)
				require.Empty(t, logs)
			}
		}
	})
	t.Run("legacy task selectors", func(t *testing.T) {
		for _, value := range []string{control, private} {
			logs, err := m.ReadByTaskId(ctx, value, task, "", 20)
			require.NoError(t, err)
			require.Empty(t, logs)
			logs, err = m.ReadByTaskId(ctx, "west-01", value, "", 20)
			require.NoError(t, err)
			require.Empty(t, logs)
			logs, err = m.ReadByTaskIdAll(ctx, value, 20)
			require.NoError(t, err)
			require.Empty(t, logs)
		}
	})
	for _, tc := range []struct {
		term string
		want int
	}{
		{"private-fixture", 0}, {"private-control", 0}, {"EAST-01", 1}, {"visible gap", 1},
	} {
		t.Run("search/"+tc.term, func(t *testing.T) {
			filter := WorkerLogFilter{Search: tc.term, SearchLevel: true}
			tail, err := m.ReadFilteredTail(ctx, filter, 20)
			require.NoError(t, err)
			require.Len(t, tail, tc.want)
			check(t, tail)
			page, err := m.ReadWorkerLogPage(ctx, filter, 20)
			require.NoError(t, err)
			require.Len(t, page.Logs, tc.want)
			require.False(t, page.HasMore)
			require.Empty(t, page.NextBefore)
			check(t, page.Logs)
			logs, total, err := m.ReadTaskLogPage(ctx, TaskLogQuery{TaskID: task, Search: tc.term})
			require.NoError(t, err)
			require.EqualValues(t, tc.want, total)
			require.Len(t, logs, tc.want)
			check(t, logs)
		})
	}
	for kind, index := range map[string]int{WorkerLogIncidentGap: 1, WorkerLogIncidentCrash: 2} {
		t.Run("incident/"+kind, func(t *testing.T) {
			page, err := m.ReadWorkerLogPage(ctx, WorkerLogFilter{Incident: kind}, 20)
			require.NoError(t, err)
			require.Len(t, page.Logs, 1)
			require.Equal(t, kind, page.Logs[0].Incident)
			require.Equal(t, rows[index].Msg, page.Logs[0].Msg)
			check(t, page.Logs)
		})
	}
	for _, original := range rows {
		var stored WorkerLog
		require.NoError(t, m.coll.FindOne(ctx, bson.M{"_id": original.Id}).Decode(&stored))
		require.Equal(t, original, stored)
	}
	t.Run("trailing line break is not an exact match", func(t *testing.T) {
		_, err := m.coll.InsertMany(ctx, []any{
			WorkerLog{TaskId: "other\n", Level: "INFO", CreateTime: stamp},
			WorkerLog{TaskId: task, Level: "CUSTOM\n", CreateTime: stamp},
		})
		require.NoError(t, err)
		byTask, err := m.ReadByTaskIdAll(ctx, "other", 20)
		require.NoError(t, err)
		require.Empty(t, byTask)
		byLevel, err := m.ReadFilteredTail(ctx, WorkerLogFilter{LogLevelFilter: LogLevelFilter{Level: "CUSTOM"}}, 20)
		require.NoError(t, err)
		require.Empty(t, byLevel)
		for _, filter := range []TaskLogQuery{{TaskID: "other"}, {TaskID: task, Level: "CUSTOM"}} {
			logs, total, err := m.ReadTaskLogPage(ctx, filter)
			require.NoError(t, err)
			require.Zero(t, total)
			require.Empty(t, logs)
		}
	})
}
