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

// Exercise the actual publisher and both readers without starting a worker.
// Checking the JSON parser alone missed a publisher that sent plain text.
func TestControlMessageCompatibility(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	s := &Scheduler{rdb: client}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	sub := client.PSubscribe(ctx, TaskControlChannelPattern())
	defer sub.Close()
	_, err := sub.Receive(ctx)
	require.NoError(t, err)

	control := TaskControlEnvelope{
		IntentID: "first", MainTaskID: "parent", TaskID: "child", DispatchGeneration: "current",
		Action: "PAUSE", Timestamp: time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC),
	}
	key, err := control.Key()
	require.NoError(t, err)
	check := func(want TaskControlEnvelope) {
		t.Helper()
		require.NoError(t, s.PublishTaskControl(ctx, want))
		message, err := sub.ReceiveTimeout(ctx, 2*time.Second)
		require.NoError(t, err)
		pub, ok := message.(*redis.Message)
		require.True(t, ok)
		require.Equal(t, key, pub.Channel)
		stored, err := server.Get(key)
		require.NoError(t, err)
		require.Equal(t, stored, pub.Payload)
		var fields map[string]string
		require.NoError(t, json.Unmarshal([]byte(pub.Payload), &fields))
		require.Equal(t, want.Action, fields["action"])
		require.Equal(t, want.DispatchGeneration, fields["dispatchGeneration"])
		parsed, err := ParseTaskControlEnvelope([]byte(pub.Payload))
		require.NoError(t, err)
		require.Equal(t, &want, parsed)
		read, err := s.GetTaskControl(ctx, want.Target())
		require.NoError(t, err)
		require.Equal(t, &want, read)
	}
	check(control)
	stop := control
	stop.IntentID, stop.Action = "second", "STOP"
	check(stop)
	require.ErrorIs(t, s.PublishTaskControl(ctx, control), ErrTaskControlSuperseded)
	removed, err := s.DeleteTaskControlExact(ctx, control)
	require.NoError(t, err)
	require.False(t, removed)
	actual, err := s.GetTaskControl(ctx, stop.Target())
	require.NoError(t, err)
	require.Equal(t, &stop, actual)
	for _, legacy := range []string{"STOP", "PAUSE", `{"taskId":"child","action":"STOP"}`} {
		_, err := ParseTaskControlEnvelope([]byte(legacy))
		require.Error(t, err)
	}
}
