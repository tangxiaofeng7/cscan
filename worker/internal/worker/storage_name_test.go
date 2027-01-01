package worker

import (
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestDirectWorkerStorageNameIsolation(t *testing.T) {
	for _, name := range []string{"install_key", "load", "instance:other", "control:other"} {
		t.Run(name, func(t *testing.T) {
			db := miniredis.RunT(t)
			require.NoError(t, db.Set("cscan:worker:install_key", "fixture-credential"))
			client := redis.NewClient(&redis.Options{Addr: db.Addr()})
			defer client.Close()
			c := &SchedulerClient{rdb: client, workerName: name, instanceID: "fixture"}
			for _, err := range []error{c.KeepAlive(t.Context(), &HeartbeatReq{}), c.NotifyOffline(t.Context())} {
				require.Error(t, err)
				require.False(t, strings.Contains(err.Error(), name))
			}
			require.Zero(t, db.CommandCount(), "a rejected name reached storage")
		})
	}
}
