package logic

import (
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
)

func workerStatusFixture(t *testing.T) (*miniredis.Miniredis, *svc.ServiceContext) {
	t.Helper()
	db := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: db.Addr()})
	t.Cleanup(func() { client.Close() })
	return db, &svc.ServiceContext{RedisClient: client}
}

type refreshLogger struct {
	logx.Logger
	entries int
}

func (l *refreshLogger) Infof(string, ...any)           { l.entries++ }
func (l *refreshLogger) Info(...any)                    { l.entries++ }
func (l *refreshLogger) Infow(string, ...logx.LogField) { l.entries++ }

func TestWorkerStatusOrder(t *testing.T) {
	db, s := workerStatusFixture(t)
	// Use different key and display orders to avoid depending on the fake's SCAN order.
	require.NoError(t, db.Set("cscan:worker:a", `{"workerName":"zulu"}`))
	require.NoError(t, db.Set("cscan:worker:b", `{"workerName":"alpha"}`))
	lookup := NewWorkerListLogic(t.Context(), s)
	logger := &refreshLogger{Logger: lookup.Logger}
	lookup.Logger = logger
	res, err := lookup.StoredWorkerList()
	require.NoError(t, err)
	require.Zero(t, res.Code)
	require.Len(t, res.List, 2)
	require.Equal(t, "alpha", res.List[0].Name)
	require.Equal(t, "zulu", res.List[1].Name)
	require.Zero(t, logger.entries, "a regular refresh must not log each node")
}

func TestWorkerStatusFailures(t *testing.T) {
	db, s := workerStatusFixture(t)
	for _, code := range []int{404, 503} {
		if code == 503 {
			db.SetError("ERR private-storage")
		}
		restart, err := NewWorkerRestartLogic(t.Context(), s).WorkerRestart(&types.WorkerRestartReq{Name: "fixture"})
		require.NoError(t, err)
		require.Equal(t, code, restart.Code)
		require.NotContains(t, restart.Msg, "private-storage")
		change, err := NewWorkerSetConcurrencyLogic(t.Context(), s).WorkerSetConcurrency(&types.WorkerSetConcurrencyReq{Name: "fixture", Concurrency: 1})
		require.NoError(t, err)
		require.Equal(t, code, change.Code)
		require.NotContains(t, change.Msg, "private-storage")
		require.Empty(t, db.Keys())
	}
}
