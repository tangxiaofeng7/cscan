package scheduler

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func newLeaderFixture(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	cache := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })
	return cache, rdb
}

// Every API instance runs its own timers. Only the lease holder may fire them,
// and the lease moves on when the holder stops.
func TestCronManagerLeadershipIsExclusiveAndFailsOver(t *testing.T) {
	cache, rdb := newLeaderFixture(t)
	ctx := context.Background()
	a := NewCronManager(NewScheduler(rdb), rdb, nil)
	b := NewCronManager(NewScheduler(rdb), rdb, nil)
	t.Cleanup(b.Stop)

	a.StartLeadership(ctx)
	b.StartLeadership(ctx)
	require.True(t, a.IsLeader(), "first instance acquires synchronously")
	require.False(t, b.IsLeader())

	// The lease outlives several ticks and the holder keeps renewing it.
	a.refreshLeadership(ctx)
	require.Equal(t, cronLeaderTTL, cache.TTL(cronLeaderKey))
	b.refreshLeadership(ctx)
	require.False(t, b.IsLeader())

	a.Stop()
	require.False(t, a.IsLeader(), "graceful stop releases the lease")
	b.refreshLeadership(ctx)
	require.True(t, b.IsLeader(), "the remaining instance takes over on its next tick")
}

// A leader that lost the key (Redis flushed, or a takeover after TTL) must stop
// acting as one instead of renewing someone else's lease.
func TestCronManagerLeaderStopsAfterLosingLease(t *testing.T) {
	cache, rdb := newLeaderFixture(t)
	ctx := context.Background()
	a := NewCronManager(NewScheduler(rdb), rdb, nil)
	a.StartLeadership(ctx)
	require.True(t, a.IsLeader())

	require.NoError(t, cache.Set(cronLeaderKey, "other-instance"))
	a.refreshLeadership(ctx)
	require.False(t, a.IsLeader())
	holder, err := cache.Get(cronLeaderKey)
	require.NoError(t, err)
	require.Equal(t, "other-instance", holder, "a lost leader must not touch the new holder's lease")
}

func TestCronManagerOnlyLeaderPublishesExecution(t *testing.T) {
	_, rdb := newLeaderFixture(t)
	ctx := context.Background()
	leader := NewCronManager(NewScheduler(rdb), rdb, nil)
	follower := NewCronManager(NewScheduler(rdb), rdb, nil)
	t.Cleanup(follower.Stop)
	leader.StartLeadership(ctx)
	follower.StartLeadership(ctx)
	for _, m := range []*CronManager{leader, follower} {
		m.mu.Lock()
		m.tasks["plan-1"] = &CronTask{Id: "plan-1", TaskType: "scan", Status: "enable", Target: "192.0.2.1"}
		m.mu.Unlock()
	}

	sub := rdb.Subscribe(ctx, "cscan:cron:execute_scan")
	defer sub.Close()
	messages := sub.Channel()

	follower.executeTask(&CronTask{Id: "plan-1"})
	select {
	case msg := <-messages:
		t.Fatalf("non-leader published an execution: %s", msg.Payload)
	case <-time.After(150 * time.Millisecond):
	}

	leader.executeTask(&CronTask{Id: "plan-1"})
	var msg struct {
		CronTaskId string `json:"cronTaskId"`
		RunId      string `json:"runId"`
	}
	select {
	case raw := <-messages:
		require.NoError(t, json.Unmarshal([]byte(raw.Payload), &msg))
	case <-time.After(2 * time.Second):
		t.Fatal("leader did not publish the execution")
	}
	require.Equal(t, "plan-1", msg.CronTaskId)
	require.NotEmpty(t, msg.RunId, "executions carry a run id for subscriber-side de-duplication")
}
