package logic

import (
	"context"
	"strconv"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"
	"cscan/pkg/testdb"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func dashboardService(t *testing.T) *svc.ServiceContext {
	t.Helper()
	db := testdb.Open(t)
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr(), MaxRetries: -1})
	local := cache.NewLocalCache(time.Minute)
	t.Cleanup(func() {
		local.Stop()
		_ = rdb.Close()
	})
	return &svc.ServiceContext{MongoDB: db, MongoClient: db.Client(), RedisClient: rdb, QueryCache: local}
}

func TestDashboardCountsNewTaskBeforeCacheExpiry(t *testing.T) {
	ctx := t.Context()
	s := dashboardService(t)
	dashboard := NewDashboardSummaryLogic(ctx, s)
	before, err := dashboard.DashboardSummary()
	require.NoError(t, err)
	require.Empty(t, before.Unavailable)
	require.Zero(t, before.TaskTotal)
	require.True(t, s.QueryCache.Exists("dashboard_summary"))
	s.QueryCache.Set("dashboard_resources", "cached")

	// A saved draft must count before any worker claims it.
	draft, err := NewMainTaskCreateLogic(ctx, s).MainTaskCreate(&types.MainTaskCreateReq{
		Name: "dashboard fixture", Target: "example.invalid", SaveAsDraft: true,
		Config: `{"domainscan":{"enable":true}}`,
	})
	require.NoError(t, err)
	require.Zero(t, draft.Code, draft.Msg)
	after, err := dashboard.DashboardSummary()
	require.NoError(t, err)
	require.Empty(t, after.Unavailable)
	require.Equal(t, 1, after.TaskTotal)
	require.Equal(t, 1, after.TaskPending)
	require.Zero(t, after.TaskRunning)
	require.Zero(t, before.TaskTotal)
	require.True(t, s.QueryCache.Exists("dashboard_resources"))
}

func TestDashboardTaskTotals(t *testing.T) {
	ctx := t.Context()
	s := dashboardService(t)
	now := time.Now()
	statuses := []string{
		model.TaskStatusCreated, model.TaskStatusPending, model.TaskStatusPending, model.TaskStatusStarted,
		model.TaskStatusFailure, model.TaskStatusSuccess, model.TaskStatusLegacyCompleted, model.TaskStatusStopped,
		model.TaskStatusSuccess,
	}
	for i, status := range statuses {
		_, err := s.MongoDB.Collection("maintask").InsertOne(ctx, bson.M{
			"task_id": strconv.Itoa(i), "status": status, "update_time": now.AddDate(0, 0, -i),
		})
		require.NoError(t, err)
	}
	summary, err := NewDashboardSummaryLogic(ctx, s).DashboardSummary()
	require.NoError(t, err)
	require.Equal(t, len(statuses), summary.TaskTotal)
	require.Equal(t, 3, summary.TaskPending)
	require.Equal(t, 3, summary.TaskCompleted)
	require.Equal(t, 1, summary.TaskRunning)
	require.Equal(t, 1, summary.TaskFailed)
	values := func(series []*int) []int {
		t.Helper()
		result := make([]int, len(series))
		for i, value := range series {
			require.NotNil(t, value)
			result[i] = *value
		}
		return result
	}
	require.Equal(t, []int{1, 1, 0, 0, 0, 0, 0}, values(summary.TaskTrendCompleted))
	require.Equal(t, []int{0, 0, 1, 0, 0, 0, 0}, values(summary.TaskTrendFailed))
	stats, err := NewTaskStatLogic(ctx, s).TaskStat()
	require.NoError(t, err)
	require.Equal(t, summary.TaskTotal, stats.Total)
	require.Equal(t, summary.TaskPending, stats.Pending)
	require.Equal(t, summary.TaskCompleted, stats.Completed)
	require.Equal(t, summary.TaskTrendDays, stats.TrendDays)
	require.Equal(t, summary.TaskTrendCompleted, stats.TrendCompleted)
}

func TestDashboardCountsStoredRecords(t *testing.T) {
	ctx := t.Context()
	s := dashboardService(t)
	now := time.Now()
	_, err := s.MongoDB.Collection("asset").InsertMany(ctx, []any{
		bson.M{"category": "domain", "create_time": now},
		bson.M{"category": "ip", "first_seen_time": now.AddDate(0, 0, -9)},
		bson.M{"category": "ip", "first_seen_time": now},
	})
	require.NoError(t, err)
	_, err = s.MongoDB.Collection("asset_target_meta").InsertMany(ctx, []any{
		bson.M{"_id": "domain:example.test"}, bson.M{"_id": "domain:archived.test", "archived": true},
	})
	require.NoError(t, err)
	_, err = s.MongoDB.Collection("vul").InsertMany(ctx, []any{
		bson.M{"severity": "low", "first_seen_time": now},
		bson.M{"severity": "info", "status": "open"},
		bson.M{"severity": "unknown", "status": "open"},
		bson.M{"severity": "critical", "status": "ignored"},
		bson.M{"severity": "high", "status": "fixed", "fixed_at": now},
	})
	require.NoError(t, err)
	summary, err := NewDashboardSummaryLogic(ctx, s).DashboardSummary()
	require.NoError(t, err)
	require.Equal(t, 3, summary.AssetTotal)
	require.Equal(t, 1, summary.Groups)
	require.Equal(t, 3, summary.VulnOpen)
	require.Equal(t, 1, summary.VulnOpenInfo)
	require.Equal(t, 1, summary.VulnOpenLow)
	require.Zero(t, summary.VulnOpenCritical)
	require.Equal(t, int64(3), summary.RiskChanges.Open)
	require.Equal(t, int64(2), summary.AssetChanges.NewInWindow)
	require.InDelta(t, 200.0/3.0, summary.AssetChanges.GrowthRate, 0.001)
}

func TestDashboardFailureIsNotCachedAsEmpty(t *testing.T) {
	s := dashboardService(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	summary, err := NewDashboardSummaryLogic(ctx, s).DashboardSummary()
	require.NoError(t, err)
	require.NotEmpty(t, summary.Unavailable)
	require.False(t, s.QueryCache.Exists("dashboard_summary"))
}

func TestDashboardHeartbeatFailuresLeaveHistoryAvailable(t *testing.T) {
	ctx := t.Context()
	s := dashboardService(t)
	l := NewDashboardSummaryLogic(ctx, s)
	recent := time.Now().Format(time.DateTime)
	require.NoError(t, s.RedisClient.MSet(ctx, map[string]any{
		"cscan:worker:one":         `{"workerName":"one","updateTime":"` + recent + `"}`,
		"cscan:worker:two":         `{"workerName":"two","updateTime":"2020-01-01 00:00:00"}`,
		"cscan:worker:control:one": `{"workerName":"one"}`,
		"cscan:worker:invalid":     `{}`,
	}).Err())
	first, err := l.DashboardSummary()
	require.NoError(t, err)
	require.Equal(t, 1, first.WorkerOnline)
	require.Equal(t, 1, first.WorkerOffline)
	require.NotContains(t, first.Unavailable, "workers")
	require.NotEmpty(t, first.GeneratedAt)

	s.QueryCache.Delete("dashboard_summary")
	require.NoError(t, s.RedisClient.Close())
	next, err := l.DashboardSummary()
	require.NoError(t, err)
	require.Contains(t, next.Unavailable, "workers")
	require.NotNil(t, first.AssetChanges)
	require.Equal(t, first.AssetChanges, next.AssetChanges)
	require.NotContains(t, first.Unavailable, "workers")
	require.False(t, s.QueryCache.Exists("dashboard_summary"))
}
