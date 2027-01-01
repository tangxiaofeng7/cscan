package svc

import (
	"testing"
	"time"

	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
)

func TestTaskLogCursorAndIsolation(t *testing.T) {
	db := testdb.Open(t)
	reader := NewWorkerLogReader(db)
	const task = "record.1"
	now := time.Now()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	require.NoError(t, model.NewWorkerLogModel(db).InsertMany(t.Context(), []any{
		model.WorkerLog{TaskId: task, Seq: 91, Msg: "old", CreateTime: midnight.Add(-time.Second)},
		model.WorkerLog{TaskId: task + "0", Seq: 92, Msg: "different parent", CreateTime: midnight},
		model.WorkerLog{TaskId: "recordX1", Seq: 93, Msg: "regex lookalike", CreateTime: midnight},
		model.WorkerLog{TaskId: task + "-0", Seq: 1, Msg: "restart", CreateTime: midnight},
		model.WorkerLog{TaskId: task, Seq: 2, Msg: "same millisecond", CreateTime: midnight},
	}))
	query := model.TaskLogQuery{TaskID: task, Limit: 10}
	all, total, err := reader.ReadTaskLogPage(t.Context(), query)
	require.NoError(t, err)
	require.EqualValues(t, 3, total)
	require.Len(t, all, 3)
	require.Equal(t, "old", all[0].Msg)
	after := func(entry WorkerLogEntry, limit int) []WorkerLogEntry {
		t.Helper()
		query.AfterSeq, query.AfterTime, query.AfterID = entry.Seq, entry.Ts, entry.ID
		query.Limit = limit
		page, _, err := reader.ReadTaskLogPage(t.Context(), query)
		require.NoError(t, err)
		return page
	}
	first := after(all[0], 1)
	require.Len(t, first, 1)
	require.Equal(t, "restart", first[0].Msg)
	require.EqualValues(t, 1, first[0].Seq)
	second := after(first[0], 10)
	require.Len(t, second, 1)
	require.Equal(t, "same millisecond", second[0].Msg)
	require.EqualValues(t, 2, second[0].Seq)
	require.Empty(t, after(second[0], 10))
}
