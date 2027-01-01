package worker

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/api/internal/svc"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newHeartbeatTestContext(t *testing.T) (*svc.ServiceContext, *miniredis.Miniredis) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	return &svc.ServiceContext{
		RedisClient: rdb,
	}, mr
}

func doHeartbeat(t *testing.T, svcCtx *svc.ServiceContext, workerName string) *WorkerHeartbeatResp {
	body, err := json.Marshal(&WorkerHeartbeatReq{WorkerName: workerName, Concurrency: 5})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/worker/heartbeat", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	WorkerHeartbeatHandler(svcCtx)(rec, req)

	var resp WorkerHeartbeatResp
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return &resp
}

func TestHeartbeatReturnsDesiredConcurrency(t *testing.T) {
	svcCtx, mr := newHeartbeatTestContext(t)

	require.NoError(t, mr.Set("cscan:worker:desired_concurrency:w1", "20"))

	resp := doHeartbeat(t, svcCtx, "w1")
	assert.Equal(t, 0, resp.Code)
	assert.Equal(t, 20, resp.DesiredConcurrency)
}

func TestHeartbeatWithoutDesiredConcurrency(t *testing.T) {
	svcCtx, mr := newHeartbeatTestContext(t)

	resp := doHeartbeat(t, svcCtx, "w1")
	assert.Equal(t, 0, resp.Code)
	assert.Equal(t, 0, resp.DesiredConcurrency)
	record, err := mr.Get("cscan:worker:w1")
	require.NoError(t, err)
	assert.NotContains(t, record, `"resources"`)
}

func TestHeartbeatStoresResourceSnapshot(t *testing.T) {
	svcCtx, mr := newHeartbeatTestContext(t)
	const instance = "f71a1464-e429-48f5-8761-4cdf3eedaab7"
	body := `{
		"workerName":"w1", "instanceId":"` + instance + `", "taskProtocol":1,
		"cpuLoad":0, "memUsed":25, "resources":{
			"cpuPercent":0, "cpuCores":4, "memoryPercent":25, "memoryUsed":1073741824,
			"memoryTotal":4294967296, "diskPercent":50, "diskFree":8589934592,
			"diskTotal":17179869184, "uptimeSeconds":3600
		}
	}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/worker/heartbeat", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	WorkerHeartbeatHandler(svcCtx)(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var resp WorkerHeartbeatResp
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Zero(t, resp.Code)

	byName, err := mr.Get("cscan:worker:w1")
	require.NoError(t, err)
	byInstance, err := mr.Get("cscan:worker:instance:" + instance)
	require.NoError(t, err)
	require.Equal(t, byName, byInstance)
	var data struct {
		WorkerHeartbeatReq
		SampledAt string `json:"sampledAt"`
	}
	require.NoError(t, json.Unmarshal([]byte(byName), &data))
	require.NotNil(t, data.Resources)
	require.NotNil(t, data.Resources.CPUPercent)
	assert.Zero(t, *data.Resources.CPUPercent)
	assert.Equal(t, 25.0, data.MemUsed)
	assert.Equal(t, uint64(17179869184), data.Resources.DiskTotal)
	_, err = time.Parse(time.RFC3339, data.SampledAt)
	require.NoError(t, err)
}

func TestHeartbeatIgnoresInvalidDesiredConcurrency(t *testing.T) {
	svcCtx, mr := newHeartbeatTestContext(t)

	require.NoError(t, mr.Set("cscan:worker:desired_concurrency:w1", "not-a-number"))

	resp := doHeartbeat(t, svcCtx, "w1")
	assert.Equal(t, 0, resp.Code)
	assert.Equal(t, 0, resp.DesiredConcurrency)
}
