package logic

import (
	"bytes"
	"context"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestDashboardTaskCount(t *testing.T) {
	var summary types.DashboardSummaryResp
	for status, count := range map[string]int{
		model.TaskStatusCreated: 3,
		model.TaskStatusPending: 2,
		model.TaskStatusStarted: 4,
		model.TaskStatusSuccess: 9,
		model.TaskStatusPartial: 2,
		model.TaskStatusFailure: 1,
		model.TaskStatusPaused:  5,
		model.TaskStatusStopped: 6,
		model.TaskStatusRevoked: 7,
		"legacy-other":          8,
	} {
		addDashboardTaskCount(&summary, status, count)
	}
	if summary.TaskTotal != 47 || summary.TaskPartial != 2 || summary.TaskPending != 5 || summary.TaskRunning != 4 ||
		summary.TaskPaused != 5 || summary.TaskStopped != 6 || summary.TaskRevoked != 7 || summary.TaskUnverified != 8 ||
		summary.TaskCompleted != 9 || summary.TaskFailed != 1 {
		t.Fatalf("unexpected dashboard counts: %+v", summary)
	}
}

func TestDashboardSummaryPartialResults(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("only complete summaries are cached", func(mt *mtest.T) {
		mr := miniredis.RunT(mt.T)
		store := &svc.ServiceContext{
			MongoDB:     mt.DB,
			RedisClient: redis.NewClient(&redis.Options{Addr: mr.Addr()}),
			QueryCache:  cache.NewLocalCache(time.Minute),
		}
		defer store.RedisClient.Close()
		defer store.QueryCache.Stop()

		// 模型按集合首次创建索引，先消耗这些请求，避免影响后续模拟聚合的顺序。
		for range 4 {
			mt.AddMockResponses(mtest.CreateSuccessResponse())
		}
		store.GetAssetModel()
		store.GetVulModel()
		store.GetMainTaskModel()
		store.GetDirScanResultModel()
		mt.ClearMockResponses()

		logic := NewDashboardSummaryLogic(context.Background(), store)
		cursor := func(coll string, rows ...bson.D) bson.D {
			return mtest.CreateCursorResponse(0, "test."+coll, mtest.FirstBatch, rows...)
		}
		const privateDetail = "internal-aggregation-fixture"
		failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: privateDetail})
		var logs bytes.Buffer
		prior := logx.Reset()
		defer logx.SetWriter(prior)
		logx.SetWriter(logx.NewWriter(&logs))
		load := func(vuln bson.D, failedDay int) *types.DashboardSummaryResp {
			count := cursor("asset", bson.D{{Key: "n", Value: 7}})
			mt.AddMockResponses(
				cursor("asset", bson.D{{Key: "totalAsset", Value: 7}}), cursor("asset"),
				cursor("asset", bson.D{{Key: "n", Value: 4}}), count, count, vuln,
				cursor("maintask",
					bson.D{{Key: "_id", Value: model.TaskStatusSuccess}, {Key: "count", Value: 3}, {Key: "evaluated", Value: true}},
					bson.D{{Key: "_id", Value: model.TaskStatusPartial}, {Key: "count", Value: 2}}),
			)
			for day := range 7 {
				if day == failedDay {
					mt.AddMockResponses(failure)
				} else if day == 6 {
					mt.AddMockResponses(cursor("maintask",
						bson.D{{Key: "_id", Value: model.TaskStatusPartial}, {Key: "count", Value: 2}}))
				} else {
					mt.AddMockResponses(cursor("maintask"))
				}
			}
			mt.AddMockResponses(
				cursor("asset"), cursor("asset"), cursor("asset"), // Top 端口、服务、应用
				cursor("dirscan_result"), count, cursor("asset"), cursor("vul"), count,
			)
			summary, err := logic.DashboardSummary()
			require.NoError(mt, err)
			require.Zero(mt, summary.Code)
			require.Equal(mt, 7, summary.AssetTotal)
			require.Equal(mt, 4, summary.IPCount)
			require.True(mt, summary.Evaluated)
			require.Equal(mt, 7, summary.EvaluatedAssets)
			_, err = time.Parse(time.RFC3339, summary.GeneratedAt)
			require.NoError(mt, err)
			require.Equal(mt, 3, summary.TaskCompleted)
			require.Equal(mt, 2, summary.TaskPartial)
			require.Equal(mt, 5, summary.TaskTotal)
			require.Equal(mt, 2, *summary.TaskTrendPartial[6])
			require.Zero(mt, *summary.TaskTrendCompleted[6])
			require.Zero(mt, *summary.TaskTrendFailed[6])
			return summary
		}

		partial := load(failure, -1)
		require.Equal(mt, []string{"vuln"}, partial.Unavailable)
		require.False(mt, store.QueryCache.Exists("dashboard_summary"))
		require.Contains(mt, logs.String(), "dashboard summary vuln")
		require.NotContains(mt, logs.String(), privateDetail)

		// 合法的非心跳键不能导致节点统计失败，损坏的心跳也不能算作零台在线。
		require.NoError(mt, mr.Set("cscan:worker:desired_concurrency:test", "2"))
		require.NoError(mt, mr.Set("cscan:worker:test", "{"))
		workers := load(cursor("vul"), -1)
		require.Equal(mt, []string{"workers"}, workers.Unavailable)
		require.False(mt, store.QueryCache.Exists("dashboard_summary"))
		require.NoError(mt, mr.Set("cscan:worker:test", `{"updateTime":"2000-01-01 00:00:00"}`))

		recovered := load(cursor("vul"), -1)
		require.Empty(mt, recovered.Unavailable)
		require.Zero(mt, recovered.VulnTotal)
		require.Equal(mt, 1, recovered.WorkerOffline)
		require.True(mt, store.QueryCache.Exists("dashboard_summary"))
		cached, err := logic.DashboardSummary()
		require.NoError(mt, err)
		require.Same(mt, recovered, cached)

		store.QueryCache.Delete("dashboard_summary")
		trend := load(cursor("vul", bson.D{{Key: "open", Value: 5}, {Key: "openHigh", Value: 2}}), 3)
		require.Equal(mt, 3, trend.VulnOpenUnknown)
		require.Equal(mt, []string{"trend"}, trend.Unavailable)
		require.Contains(mt, logs.String(), "dashboard summary trend")
		require.NotContains(mt, logs.String(), privateDetail)
		require.Nil(mt, trend.TaskTrendPartial[3])
		require.False(mt, store.QueryCache.Exists("dashboard_summary"))
		for _, series := range [][]*int{trend.TaskTrendCompleted, trend.TaskTrendFailed} {
			require.Len(mt, series, 7)
			for day, value := range series {
				if day == 3 {
					require.Nil(mt, value)
				} else {
					require.NotNil(mt, value)
					require.Zero(mt, *value)
				}
			}
		}
	})
}

func TestDashboardCompatibleTaskStat(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("legacy endpoint shares status counts and missing days", func(mt *mtest.T) {
		store := &svc.ServiceContext{MongoDB: mt.DB}
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		store.GetMainTaskModel()
		mt.ClearMockResponses()
		stat := NewTaskStatLogic(context.Background(), store)
		empty := mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch)
		row := func(status string) bson.D { return bson.D{{Key: "_id", Value: status}, {Key: "count", Value: 1}} }
		data := mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, row(model.TaskStatusPartial),
			row(model.TaskStatusSuccess), row(model.TaskStatusLegacyCompleted), row(model.TaskStatusPaused))
		fail := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "query failed"})
		mt.AddMockResponses(data, empty, fail, empty, empty, empty, empty, data)
		resp, err := stat.TaskStat()
		require.NoError(mt, err)
		require.Equal(mt, 4, resp.Total)
		require.Equal(mt, 1, resp.Paused)
		require.Equal(mt, resp.Total, resp.Completed+resp.Partial+resp.Pending+resp.Running+resp.Failed+resp.Paused+resp.Stopped+resp.Revoked+resp.Unverified)
		require.Equal(mt, 2, resp.Completed)
		require.Equal(mt, 1, resp.Partial)
		require.Nil(mt, resp.TrendPartial[1])
		require.Equal(mt, 1, *resp.TrendPartial[6])
		require.Equal(mt, 2, *resp.TrendCompleted[6])
		require.Equal(mt, []string{"trend"}, resp.Unavailable)
		for i, first := range []bson.D{empty, fail} {
			mt.AddMockResponses(first, empty, empty, empty, empty, empty, empty, empty)
			resp, err = stat.TaskStat()
			require.NoError(mt, err)
			require.Zero(mt, resp.Total)
			require.Zero(mt, *resp.TrendFailed[0])
			require.Len(mt, resp.Unavailable, i)
		}
	})
}
