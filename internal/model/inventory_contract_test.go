package model

import (
	"fmt"
	"testing"
	"time"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestPageParamsClampBeforeCalculatingOffset(t *testing.T) {
	for _, size := range []int{100, 101, 10000} {
		opts := (PageParams{Page: 2, PageSize: size}).ToFindOptions()
		require.NotNil(t, opts.Limit)
		require.NotNil(t, opts.Skip)
		require.EqualValues(t, 100, *opts.Limit)
		require.EqualValues(t, 100, *opts.Skip)
	}
}

func TestInventoryPagingAndAggregateProjection(t *testing.T) {
	db := testdb.Open(t)
	m := NewAssetModel(db)
	ctx := t.Context()
	// Cross the maximum UI page size so a paged implementation loses rows.
	records := make([]any, 101)
	for i := range records {
		records[i] = Asset{
			Id: primitive.NewObjectID(), Host: fmt.Sprintf("item-%03d", i), Port: 443,
			HttpBody: "detail", Screenshot: "media", UpdateTime: time.Unix(int64(i), 0),
		}
	}
	_, err := m.coll.InsertMany(ctx, records)
	require.NoError(t, err)
	page, total, err := m.FindListOptimized(ctx, bson.M{}, 1, 1000)
	require.NoError(t, err)
	require.Len(t, page, 100)
	require.EqualValues(t, 101, total)
	rest, total, err := m.FindListOptimizedWithSort(ctx, bson.M{}, 2, 1000, "host", 1)
	require.NoError(t, err)
	require.EqualValues(t, 101, total)
	require.Len(t, rest, 1)
	require.Equal(t, "item-100", rest[0].Host)
	// A zero page is an internal export sentinel. Applying (page-1)*size
	// here sends a negative skip to MongoDB.
	unpaged, _, err := m.FindListOptimized(ctx, bson.M{}, 0, 10)
	require.NoError(t, err)
	require.Len(t, unpaged, len(records))
	sorted, _, err := m.FindListOptimizedWithSort(ctx, bson.M{}, 0, 10, "host", 1)
	require.NoError(t, err)
	require.Len(t, sorted, len(records))

	all, err := m.FindAllForAgg(ctx, bson.M{})
	require.NoError(t, err)
	require.Len(t, all, 101)
	require.Empty(t, all[0].HttpBody)
	require.Empty(t, all[0].Screenshot)
	media, err := m.FindMediaByIds(ctx, []string{all[0].Id.Hex()})
	require.NoError(t, err)
	require.Len(t, media, 1)
	require.Equal(t, "media", media[0].Screenshot)
	for _, tc := range []struct{ field, want string }{{"host", "item-000"}, {"-host", "item-100"}} {
		got, err := m.FindWithOffset(ctx, bson.M{}, 0, 1, tc.field)
		require.NoError(t, err)
		require.Len(t, got, 1)
		require.Equal(t, tc.want, got[0].Host)
	}
}

func TestInventoryCountsAndTaskDeletion(t *testing.T) {
	db := testdb.Open(t)
	m := NewAssetModel(db)
	ctx := t.Context()
	for _, item := range []Asset{
		{Host: "a", Port: 0, TaskId: "removed"},
		{Host: "b", Port: 443, TaskId: "removed"},
		{Host: "c", Port: 443, TaskId: "keep"},
	} {
		require.NoError(t, m.Insert(ctx, &item))
	}
	counts, err := m.AggregatePort(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, []PortStatResult{{Port: 443, Count: 2}}, counts)
	deleted, err := m.DeleteByTaskId(ctx, "removed")
	require.NoError(t, err)
	require.EqualValues(t, 2, deleted)
	remaining, err := m.Find(ctx, bson.M{}, 0, 0)
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	require.Equal(t, "keep", remaining[0].TaskId)
}

func TestReportExportDoesNotTruncateAtPageSize(t *testing.T) {
	m := NewVulModel(testdb.Open(t))
	ctx := t.Context()
	for _, severity := range []string{"low", "high", "medium"} {
		require.NoError(t, m.Insert(ctx, &Vul{Severity: severity, Host: severity}))
	}
	for _, tc := range []struct{ page, size, count int }{
		{1, 1, 1}, {1, 0, 3}, {0, 1, 3}, {0, 0, 3},
	} {
		report, err := m.FindBySeveritySort(ctx, bson.M{}, tc.page, tc.size)
		require.NoError(t, err)
		require.Len(t, report, tc.count)
		require.Equal(t, "high", report[0].Severity)
	}
}
