//go:build logacceptance

package model

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"cscan/internal/logprivacy"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Run with -tags logacceptance and a disposable loopback CSCAN_TEST_MONGO_URI.
// Write historical messages directly to the fixture so reads, counts, and
// continuation cursors are checked against the real MongoDB query planner.
func TestTaskLogMongoVisibleSearch(t *testing.T) {
	m := NewWorkerLogModel(testdb.Open(t))
	now := time.Now().UTC().Truncate(time.Millisecond)
	const task = "job.1"
	const literal = "entry\x00.*[a]"
	rows := []any{}
	add := func(taskID, worker, level, message string) {
		rows = append(rows, WorkerLog{
			Id: primitive.NewObjectID(), TaskId: taskID, Worker: worker, Level: level,
			Msg: message, CreateTime: now, Seq: 1,
		})
	}
	add(task, "node", "INFO", "entry.1")
	add(task+"-0", "node", "INFO", "apiKey=entry.hidden")
	add(task+"-1", "node", "INFO", "ENTRY.2")
	add(task, "node", "ERROR", "entry.3")
	add(task, "other", "INFO", literal)
	add(task, "node", "DEBUG", "entry.4")
	add("jobX1", "node", "INFO", "entry.5")
	add(task+"0", "node", "INFO", "entry.6")
	require.NoError(t, m.InsertMany(t.Context(), rows))
	check := func(q TaskLogQuery, total int64, want ...string) []WorkerLog {
		t.Helper()
		q.TaskID = task
		logs, n, err := m.ReadTaskLogPage(t.Context(), q)
		require.NoError(t, err)
		require.Equal(t, total, n)
		require.Len(t, logs, len(want))
		for i, msg := range want {
			require.Equal(t, msg, logs[i].Msg)
		}
		return logs
	}
	check(TaskLogQuery{}, 5, "entry.1", logprivacy.Omitted, "ENTRY.2", "entry.3", literal)
	check(TaskLogQuery{Search: "hidden"}, 0)
	check(TaskLogQuery{Search: "REDACTED"}, 1, logprivacy.Omitted)
	check(TaskLogQuery{Search: literal}, 1, literal)
	check(TaskLogQuery{Search: "entry.", Limit: 2}, 3, "ENTRY.2", "entry.3")
	check(TaskLogQuery{Search: "entry.", Limit: 2, Page: 2}, 3, "entry.1")
	check(TaskLogQuery{Search: "entry.", Page: math.MaxInt}, 3)
	check(TaskLogQuery{Search: "entry.", Level: "error"}, 1, "entry.3")
	check(TaskLogQuery{Search: "entry.", IncludeDebug: true}, 4, "entry.1", "ENTRY.2", "entry.3", "entry.4")
	check(TaskLogQuery{Search: "node", Worker: "node"}, 4, "entry.1", logprivacy.Omitted, "ENTRY.2", "entry.3")

	// All timestamps and sequence numbers coincide. Only the ObjectID can
	// distinguish the next visible row from its predecessor.
	q := TaskLogQuery{Search: "entry.", Limit: 1, AfterTime: now.Format(time.RFC3339Nano), AfterSeq: 1, AfterID: rows[0].(WorkerLog).Id.Hex()}
	q.AfterID = check(q, 2, "ENTRY.2")[0].Id.Hex()
	q.AfterID = check(q, 1, "entry.3")[0].Id.Hex()
	check(q, 0)
}

func TestWorkerLogMongoCalendar(t *testing.T) {
	m := NewWorkerLogModel(testdb.Open(t))
	ctx := t.Context()
	today := time.Now().Local()
	start := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 0, 1)
	date := start.Format(time.DateOnly)
	dates, err := m.ListDates(ctx)
	require.NoError(t, err)
	require.Empty(t, dates)
	require.NoError(t, m.InsertMany(ctx, []any{
		WorkerLog{CreateTime: start, Worker: "node", TaskId: "job", Msg: "apiKey=hidden"},
		WorkerLog{CreateTime: end.Add(-time.Millisecond), Worker: "node", TaskId: "job", Msg: "last"},
	}))
	dates, err = m.ListDates(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{date}, dates)
	require.NoError(t, m.InsertMany(ctx, []any{
		WorkerLog{CreateTime: start.Add(-time.Millisecond), Worker: "before", TaskId: "job", Msg: "before"},
		WorkerLog{CreateTime: end, Worker: "after", TaskId: "job", Msg: "after"},
	}))
	dates, err = m.ListDates(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{end.Format(time.DateOnly), date, start.AddDate(0, 0, -1).Format(time.DateOnly)}, dates)
	latest, err := m.FindLatestDate(ctx)
	require.NoError(t, err)
	require.Equal(t, dates[0], latest)
	workers, err := m.ListWorkers(ctx, date)
	require.NoError(t, err)
	require.Equal(t, []string{"node"}, workers)
	logs, err := m.ReadFilteredTail(ctx, WorkerLogFilter{Date: date}, 5)
	require.NoError(t, err)
	require.Len(t, logs, 2)
	require.Equal(t, logprivacy.Omitted, logs[0].Msg)
	require.Equal(t, "last", logs[1].Msg)
	logs, err = m.ReadByTaskId(ctx, "node", "job", date, 5)
	require.NoError(t, err)
	require.Len(t, logs, 2)
	require.Equal(t, logprivacy.Omitted, logs[0].Msg)
	logs, err = m.ReadFilteredTail(ctx, WorkerLogFilter{Date: date, Search: "hidden"}, 5)
	require.NoError(t, err)
	require.Empty(t, logs)
	page, err := m.ReadWorkerLogPage(ctx, WorkerLogFilter{Date: date, Search: "redacted"}, 5)
	require.NoError(t, err)
	require.Len(t, page.Logs, 1)
	require.Equal(t, logprivacy.Omitted, page.Logs[0].Msg)
}

func TestTaskLogMongoVolume(t *testing.T) {
	db := testdb.Open(t)
	m := NewWorkerLogModel(db)
	const rows = 20000
	now := time.Now().UTC().Truncate(time.Millisecond)
	for batch := range rows / 1000 {
		records := make([]any, 1000)
		for i := range records {
			n := batch*1000 + i
			msg := fmt.Sprintf("entry.%05d", n)
			if n%4 == 0 {
				msg = "apiKey=" + msg
			}
			records[i] = WorkerLog{CreateTime: now, TaskId: "job-0", Worker: "node", Level: "INFO", Seq: int64(n), Msg: msg}
		}
		require.NoError(t, m.InsertMany(t.Context(), records))
	}
	for _, tc := range []struct {
		name, term string
		count      int64
	}{
		{"unfiltered", "", rows},
		{"common", "entry.", rows * 3 / 4},
		{"sparse", "entry.00001", 1},
		{"masked", "REDACTED", rows / 4},
		{"missing", "absent", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			start := time.Now()
			logs, total, err := m.ReadTaskLogPage(ctx, TaskLogQuery{TaskID: "job", Search: tc.term, Limit: 100})
			elapsed := time.Since(start)
			require.NoError(t, err)
			require.Equal(t, tc.count, total)
			require.Len(t, logs, min(int(tc.count), 100))
			t.Logf("case=%s rows=%d total=%d returned=%d elapsed_us=%d", tc.name, rows, total, len(logs), elapsed.Microseconds())
		})
	}
	// Cancel precisely when Mongo returns the next batch. This exercises an
	// in-flight search without depending on a particular server speed.
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		monitor := &event.CommandMonitor{Succeeded: func(_ context.Context, e *event.CommandSucceededEvent) {
			if e.CommandName == "getMore" {
				cancel()
			}
		}}
		client, err := mongo.Connect(t.Context(), options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
		require.NoError(t, err)
		defer func() { require.NoError(t, client.Disconnect(context.Background())) }()
		reader := &WorkerLogModel{coll: client.Database(db.Name()).Collection(m.coll.Name())}
		logs, total, err := reader.ReadTaskLogPage(ctx, TaskLogQuery{TaskID: "job", Search: "entry.", Limit: 100})
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, logs)
		require.Zero(t, total)
	})
}
