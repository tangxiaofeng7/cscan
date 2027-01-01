package worker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/internal/scheduler"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestHeartbeatDirectResources(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer rdb.Close()
	instance := uuid.NewString()
	w := &Worker{
		config: WorkerConfig{Concurrency: 8},
		schedClient: &SchedulerClient{
			rdb: rdb, workerName: "w1", instanceID: instance, taskProtocol: scheduler.TaskProtocolV1,
		},
	}
	require.NoError(t, w.doSendHeartbeat(t.Context()))
	record, err := mr.Get("cscan:worker:w1")
	require.NoError(t, err)
	byInstance, err := mr.Get("cscan:worker:instance:" + instance)
	require.NoError(t, err)
	require.Equal(t, record, byInstance)
	var data struct {
		HeartbeatReq
		SampledAt string `json:"sampledAt"`
	}
	require.NoError(t, json.Unmarshal([]byte(record), &data))
	require.Equal(t, 8, data.Concurrency)
	require.Equal(t, instance, data.InstanceID)
	_, err = time.Parse(time.RFC3339, data.SampledAt)
	require.NoError(t, err)
	require.NotNil(t, data.Resources)
	require.Positive(t, data.Resources.CPUCores)
	if data.Resources.CPUPercent != nil {
		require.Equal(t, *data.Resources.CPUPercent, data.CpuLoad)
	}
	if data.Resources.MemoryPercent != nil {
		require.Equal(t, *data.Resources.MemoryPercent, data.MemUsed)
	}
}

func TestHeartbeatHTTPDrainResources(t *testing.T) {
	received := make(chan HeartbeatReq, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req HeartbeatReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		received <- req
		_, _ = w.Write([]byte(`{"code":0}`))
	}))
	defer server.Close()
	w := &Worker{
		config:     WorkerConfig{Concurrency: 3},
		httpClient: NewWorkerHTTPClient(server.URL, "", "w2"),
	}
	stop := make(chan struct{})
	close(stop)
	w.maintainDrainHeartbeat(stop)

	require.Len(t, received, 1)
	req := <-received
	require.Equal(t, "w2", req.WorkerName)
	require.Equal(t, 3, req.Concurrency)
	require.NotNil(t, req.Resources)
	require.Positive(t, req.Resources.CPUCores)
}
