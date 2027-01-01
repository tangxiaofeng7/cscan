package model

import (
	"context"
	"math"
	"testing"
	"time"

	"cscan/internal/logprivacy"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestTaskLogQueryBeforePagination(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("without a keyword the database counts and pages by level", func(mt *mtest.T) {
		model := &WorkerLogModel{coll: mt.Coll}
		mt.AddMockResponses(
			mtest.CreateCursorResponse(0, "test.worker_log", mtest.FirstBatch, bson.D{{Key: "n", Value: 501}}),
			mtest.CreateCursorResponse(0, "test.worker_log", mtest.FirstBatch, bson.D{{Key: "msg", Value: "apiKey=hidden"}}),
		)
		page, total, err := model.ReadTaskLogPage(context.Background(), TaskLogQuery{
			TaskID: "task", Level: "ERROR", Page: 2, Limit: 500, Worker: "node1",
		})
		require.NoError(mt, err)
		require.EqualValues(mt, 501, total)
		require.Equal(mt, []WorkerLog{{Msg: logprivacy.Omitted}}, page)
		events := mt.GetAllStartedEvents()
		find := events[1].Command
		require.EqualValues(mt, 500, find.Lookup("skip").AsInt64())
		require.EqualValues(mt, 500, find.Lookup("limit").AsInt64())
		for _, filter := range []bson.Raw{
			events[0].Command.Lookup("pipeline", "0", "$match").Document(), find.Lookup("filter").Document(),
		} {
			level, _ := filter.Lookup("level").Regex()
			require.Equal(mt, `^ERROR\z`, level)
			require.Equal(mt, "node1", filter.Lookup("worker").StringValue())
		}
	})
}

func TestTaskLogVisibleSearch(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	const ns = "test.worker_log"
	doc := func(msg string) bson.D { return bson.D{{Key: "msg", Value: msg}} }
	mt.Run("literal keyword and level apply before visible count and pagination", func(mt *mtest.T) {
		model := &WorkerLogModel{coll: mt.Coll}
		mt.AddMockResponses(
			mtest.CreateCursorResponse(1, ns, mtest.FirstBatch, doc("apiKey=first.private"), doc("first.4"), doc("FIRST.3")),
			mtest.CreateCursorResponse(0, ns, mtest.NextBatch, doc("first.2"), doc("first.1"), doc("first.0")),
		)
		page, total, err := model.ReadTaskLogPage(mt.Context(), TaskLogQuery{
			TaskID: "task", Level: "ERROR", Search: "first.", Worker: "node1", Page: 2, Limit: 2,
		})
		require.NoError(mt, err)
		require.EqualValues(mt, 5, total)
		require.Equal(mt, []WorkerLog{{Msg: "first.1"}, {Msg: "first.2"}}, page)
		find := mt.GetStartedEvent().Command
		require.Zero(mt, find.Lookup("skip").Type)
		require.Zero(mt, find.Lookup("limit").Type)
		require.Positive(mt, find.Lookup("batchSize").AsInt64())
		filter := find.Lookup("filter").Document()
		pattern, flags := filter.Lookup("$or", "0", "msg").Regex()
		require.Equal(mt, `first\.`, pattern)
		require.Equal(mt, "i", flags)
		level, _ := filter.Lookup("level").Regex()
		require.Equal(mt, `^ERROR\z`, level)
		require.Equal(mt, "node1", filter.Lookup("worker").StringValue())
	})
	mt.Run("hidden text never affects count", func(mt *mtest.T) {
		model := &WorkerLogModel{coll: mt.Coll}
		mt.AddMockResponses(mtest.CreateCursorResponse(0, ns, mtest.FirstBatch, doc("apiKey=hidden")))
		page, total, err := model.ReadTaskLogPage(mt.Context(), TaskLogQuery{TaskID: "task", Search: "hidden"})
		require.NoError(mt, err)
		require.Zero(mt, total)
		require.Empty(mt, page)
	})
	mt.Run("literal metacharacters and NUL", func(mt *mtest.T) {
		model := &WorkerLogModel{coll: mt.Coll}
		const text = "event\x00.*[a]"
		mt.AddMockResponses(mtest.CreateCursorResponse(0, ns, mtest.FirstBatch, doc(text), doc("event\x00extraa")))
		page, total, err := model.ReadTaskLogPage(mt.Context(), TaskLogQuery{TaskID: "task", Search: text})
		require.NoError(mt, err)
		require.EqualValues(mt, 1, total)
		require.Equal(mt, []WorkerLog{{Msg: text}}, page)
		filter := mt.GetStartedEvent().Command.Lookup("filter").Document()
		pattern, _ := filter.Lookup("$or", "0", "msg").Regex()
		require.Equal(mt, `event\x00\.\*\[a\]`, pattern)
	})
	mt.Run("redaction marker and incremental ordering", func(mt *mtest.T) {
		model := &WorkerLogModel{coll: mt.Coll}
		mt.AddMockResponses(mtest.CreateCursorResponse(0, ns, mtest.FirstBatch, doc("apiKey=hidden"), doc("unrelated"), doc("redacted value")))
		page, total, err := model.ReadTaskLogPage(mt.Context(), TaskLogQuery{
			TaskID: "task", Search: "REDACTED", AfterTime: "2026-01-01T00:00:00Z",
		})
		require.NoError(mt, err)
		require.EqualValues(mt, 2, total)
		require.Equal(mt, []WorkerLog{{Msg: logprivacy.Omitted}, {Msg: "redacted value"}}, page)
		find := mt.GetStartedEvent().Command
		require.Zero(mt, find.Lookup("filter", "$or").Type)
		require.EqualValues(mt, 1, find.Lookup("sort", "create_time").AsInt64())
	})
	mt.Run("worker and level remain searchable", func(mt *mtest.T) {
		model := &WorkerLogModel{coll: mt.Coll}
		mt.AddMockResponses(mtest.CreateCursorResponse(0, ns, mtest.FirstBatch,
			append(doc("password=hidden"), bson.E{Key: "worker", Value: "Node-Error"}),
			append(doc("public"), bson.E{Key: "level", Value: "ERROR"})))
		page, total, err := model.ReadTaskLogPage(mt.Context(), TaskLogQuery{
			TaskID: "task", Search: "error", Limit: 1,
		})
		require.NoError(mt, err)
		require.EqualValues(mt, 2, total)
		require.Equal(mt, []WorkerLog{{Worker: "Node-Error", Msg: logprivacy.Omitted}}, page)
	})
	mt.Run("overflowing page offset", func(mt *mtest.T) {
		model := &WorkerLogModel{coll: mt.Coll}
		mt.AddMockResponses(mtest.CreateCursorResponse(0, ns, mtest.FirstBatch, doc("entry")))
		page, total, err := model.ReadTaskLogPage(mt.Context(), TaskLogQuery{
			TaskID: "task", Search: "entry", Page: math.MaxInt, Limit: 10000,
		})
		require.NoError(mt, err)
		require.EqualValues(mt, 1, total)
		require.Empty(mt, page)
	})
	mt.Run("cursor failure never returns partial totals", func(mt *mtest.T) {
		model := &WorkerLogModel{coll: mt.Coll}
		mt.AddMockResponses(mtest.CreateCursorResponse(1, ns, mtest.FirstBatch, doc("entry")),
			mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 43, Message: "cursor error"}))
		page, total, err := model.ReadTaskLogPage(mt.Context(), TaskLogQuery{TaskID: "task", Search: "entry"})
		require.Error(mt, err)
		require.Zero(mt, total)
		require.Empty(mt, page)
	})
	mt.Run("cancelled requests never start counting", func(mt *mtest.T) {
		model := &WorkerLogModel{coll: mt.Coll}
		ctx, cancel := context.WithCancel(mt.Context())
		cancel()
		page, total, err := model.ReadTaskLogPage(ctx, TaskLogQuery{TaskID: "task", Search: "entry"})
		require.ErrorIs(mt, err, context.Canceled)
		require.Zero(mt, total)
		require.Empty(mt, page)
		require.Empty(mt, mt.GetAllStartedEvents())
	})
}

func TestLegacyWorkerLogDateAndPrivacy(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("invalid date cannot broaden the query", func(mt *mtest.T) {
		model := &WorkerLogModel{coll: mt.Coll}
		_, err := model.ReadByTaskId(mt.Context(), "node", "task", "2026-02-29", 1)
		require.Error(mt, err)
		_, err = model.ListWorkers(mt.Context(), "not a date")
		require.Error(mt, err)
		require.Empty(mt, mt.GetAllStartedEvents())
	})
	mt.Run("metadata match returns protected message", func(mt *mtest.T) {
		model := &WorkerLogModel{coll: mt.Coll}
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.worker_log", mtest.FirstBatch,
			bson.D{{Key: "msg", Value: "apiKey=hidden"}, {Key: "worker", Value: "node"}}))
		page, err := model.ReadFilteredTail(mt.Context(), WorkerLogFilter{Search: "node"}, 1)
		require.NoError(mt, err)
		require.Equal(mt, []WorkerLog{{Msg: logprivacy.Omitted, Worker: "node"}}, page)
	})
	mt.Run("task tails return protected messages", func(mt *mtest.T) {
		model := &WorkerLogModel{coll: mt.Coll}
		response := mtest.CreateCursorResponse(0, "test.worker_log", mtest.FirstBatch,
			bson.D{{Key: "msg", Value: "apiKey=hidden"}})
		mt.AddMockResponses(response, response)
		page, err := model.ReadByTaskId(mt.Context(), "node", "task", "2026-01-02", 1)
		require.NoError(mt, err)
		require.Equal(mt, []WorkerLog{{Msg: logprivacy.Omitted}}, page)
		page, err = model.ReadByTaskIdAll(mt.Context(), "task", 1)
		require.NoError(mt, err)
		require.Equal(mt, []WorkerLog{{Msg: logprivacy.Omitted}}, page)
	})
}

func TestWorkerLogDateBounds(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	for _, tc := range []struct {
		date, next string
		hours      int
	}{
		{"2026-03-08", "2026-03-09", 23},
		{"2026-11-01", "2026-11-02", 25},
	} {
		filter := bson.M{}
		require.NoError(t, applyLogDate(filter, tc.date, loc))
		bounds := filter["create_time"].(bson.M)
		start, end := bounds["$gte"].(time.Time), bounds["$lt"].(time.Time)
		require.Equal(t, time.Duration(tc.hours)*time.Hour, end.Sub(start))
		require.Equal(t, tc.next+" 00:00:00", end.Format(time.DateTime))
	}
}

func TestTaskLogQueryCursor(t *testing.T) {
	const ts = "2026-01-01T00:00:00Z"
	q := TaskLogQuery{AfterTime: ts}
	require.True(t, q.ValidCursor())
	require.Contains(t, q.filter(), "create_time")
	require.NotContains(t, q.filter(), "$and")
	const id = "0123456789aBcDeF01234567"
	require.True(t, (TaskLogQuery{AfterTime: ts, AfterID: id, Page: 1}).ValidCursor())
	require.True(t, (TaskLogQuery{AfterTime: ts, AfterID: id, AfterSeq: 4}).ValidCursor())
	for _, invalid := range []TaskLogQuery{
		{AfterTime: "invalid"}, {AfterSeq: 1}, {AfterTime: ts, AfterID: "bad"}, {AfterTime: ts, AfterSeq: 1},
		{AfterID: id}, {AfterTime: ts, AfterID: "Z" + id[1:]}, {AfterTime: ts, AfterID: id, AfterSeq: -1},
		{AfterTime: ts, AfterID: id, Page: 2},
	} {
		require.False(t, invalid.ValidCursor())
	}
}
