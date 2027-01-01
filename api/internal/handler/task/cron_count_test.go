package task

import (
	"context"
	"testing"

	"cscan/api/internal/svc"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestCronRunCount(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer client.Close()
	store := &svc.ServiceContext{RedisClient: client}
	count := func() *int64 { return readCronRunCount(context.Background(), store, "test") }
	require.Nil(t, count())
	const key = "cscan:cron:runcount:test"
	require.NoError(t, mr.Set(key, "0"))
	require.NotNil(t, count())
	require.Zero(t, *count())
	require.NoError(t, mr.Set(key, "not-a-number"))
	require.Nil(t, count())
}
