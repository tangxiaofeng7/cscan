package main

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// The execution channel is a broadcast: exactly one instance may act on a run.
func TestClaimCronExecutionIsExclusivePerRun(t *testing.T) {
	cache := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx := context.Background()

	require.True(t, claimCronExecution(ctx, rdb, "run-1"))
	require.False(t, claimCronExecution(ctx, rdb, "run-1"), "a second instance must skip the same run")
	require.True(t, claimCronExecution(ctx, rdb, "run-2"))
	require.True(t, claimCronExecution(ctx, rdb, ""), "messages from older publishers carry no run id")

	cache.Close()
	require.False(t, claimCronExecution(ctx, rdb, "run-3"), "an unverifiable claim must not start work")
}
