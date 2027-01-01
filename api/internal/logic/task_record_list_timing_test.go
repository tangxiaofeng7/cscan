package logic

import (
	"context"
	"encoding/json"
	"net"
	"slices"
	"strconv"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// TestTaskRecordListTimingMongo 对照同一构建、同一临时集合的两种记录大小。
// 只测列表逻辑调用，排除数据准备、预热、JSON 编码及断言。不能替代发布性能验收。
func TestTaskRecordListTimingMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://"+net.JoinHostPort("127.0.0.1", port)).SetDirect(true))
	require.NoError(t, err)
	db := client.Database("cscan_test_" + primitive.NewObjectID().Hex())
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := db.Drop(cleanup); err != nil {
			t.Errorf("drop disposable DB: %v", err)
		}
		if err := client.Disconnect(cleanup); err != nil {
			t.Errorf("disconnect disposable client: %v", err)
		}
	}()

	const total, page, size, warmup, samples = 200, 2, 20, 10, 100
	const actor = "private-fixture-operator"
	store := &svc.ServiceContext{MongoDB: db}
	coll := store.GetMainTaskModel().Collection()
	start := time.Date(2026, 1, 10, 8, 0, 0, 0, time.UTC)
	created := func(i int) time.Time { return start.Add(time.Duration(i) * time.Second) }
	ids := make([]primitive.ObjectID, total)
	docs := make([]any, total)
	for i := range ids {
		ids[i] = primitive.NewObjectID()
		docs[i] = bson.M{
			"_id": ids[i], "task_id": ids[i].Hex(), "name": "record-" + strconv.Itoa(i),
			"status": "PARTIAL", "archived": false, "create_time": created(i),
			"tags": bson.A{"sample"}, "org_id": "fixture",
		}
	}
	_, err = coll.InsertMany(ctx, docs)
	require.NoError(t, err)
	req := &types.MainTaskListReq{Page: page, PageSize: size, Status: "PARTIAL", OrgId: "fixture", Tags: []string{"sample"}}
	reader := NewMainTaskListLogic(ctx, store)
	var baseline []byte
	measure := func(retained int) {
		t.Helper()
		durations := make([]time.Duration, 0, samples)
		for i := -warmup; i < samples; i++ {
			begin := time.Now()
			resp, err := reader.MainTaskList(req)
			elapsed := time.Since(begin)
			require.NoError(t, err)
			require.Zero(t, resp.Code)
			require.Equal(t, total, resp.Total)
			require.Len(t, resp.List, size)
			require.Equal(t, []string{"sample"}, resp.AvailableTags)
			for j, row := range resp.List {
				index := total - (page-1)*size - j - 1
				require.Equal(t, ids[index].Hex(), row.Id)
				require.Equal(t, created(index).Local().Format("2006-01-02 15:04:05"), row.CreateTime)
				require.Equal(t, "PARTIAL", row.Status)
				require.Equal(t, "recorded", row.StatusSource)
				require.False(t, row.Archived)
				require.Nil(t, row.ArchiveHistory)
			}
			data, err := json.Marshal(resp)
			require.NoError(t, err)
			for _, hidden := range []string{"archiveHistory", "archive_changes", "archive_change_count", "actor_id", "operation_id", actor} {
				require.NotContains(t, string(data), hidden)
			}
			if baseline == nil {
				baseline = data
			}
			require.Equal(t, baseline, data)
			if i >= 0 {
				durations = append(durations, elapsed)
			}
		}
		slices.Sort(durations)
		median := (durations[samples/2-1] + durations[samples/2]) / 2
		p95 := durations[(samples*95+99)/100-1]
		t.Logf("same-build local list only: records=%d page=%d size=%d retained=%d warmup=%d samples=%d median=%v P95=%v",
			total, page, size, retained, warmup, samples, median, p95)
	}
	measure(0)

	// 直接填充模拟数据，只改变审计字段。计时区间内无写入，不调用任何业务变更接口。
	events := make(bson.A, 50)
	for i := range events {
		events[i] = bson.M{
			"operation_id": primitive.NewObjectID(), "actor_id": actor, "at": created(total + i),
			"from_archived": i%2 != 0, "to_archived": i%2 == 0,
		}
	}
	result, err := coll.UpdateMany(ctx, bson.M{"_id": bson.M{"$in": ids}}, bson.M{"$set": bson.M{
		"archive_change_count": int64(len(events)), "archive_changes": events,
		"archive_changed_by": actor, "archive_changed_at": created(total + len(events) - 1),
	}})
	require.NoError(t, err)
	require.EqualValues(t, total, result.ModifiedCount)
	measure(len(events))
}
