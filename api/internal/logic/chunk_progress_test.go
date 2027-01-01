package logic

import (
	"encoding/json"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestChunkProgressReceipts(t *testing.T) {
	const info = `{"chunkCount":1,"chunks":[{"chunkId":"A"}]}`
	const success = `{"chunkId":"A","status":"SUCCESS"}`
	for _, tc := range []struct {
		name, meta, status string
	}{
		{"wrong owner", info, `{"chunkId":"B","status":"SUCCESS","errorMsg":"private-text","workerName":"private-worker"}`},
		{"missing id", info, `{"status":"SUCCESS"}`},
		{"contradiction", info, `{"chunkId":"A","status":"SUCCESS","errorMsg":"private-text"}`},
		{"negative count", info, `{"chunkId":"A","status":"SUCCESS","assetCount":-1}`},
		{"unknown state", info, `{"chunkId":"A","status":"private-status"}`},
		{"bad status", info, "{"},
		{"bad metadata", `{"chunkCount": "private-count"}`, success},
		{"inconsistent count", `{"chunkCount":1,"chunks":[{"chunkId":"A"},{"chunkId":"B"}]}`, success},
		{"duplicate", `{"chunkCount":2,"chunks":[{"chunkId":"A"},{"chunkId":"A"}]}`, success},
		{"blank", `{"chunkCount":1,"chunks":[{"chunkId":" "}]}`, success},
		{"negative total", `{"chunkCount":-1}`, success},
		{"missing", "", success},
		{"unavailable", "redis-error", success},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := miniredis.RunT(t)
			client := redis.NewClient(&redis.Options{Addr: server.Addr()})
			defer client.Close()
			if tc.meta == "redis-error" {
				server.SetError("ERR private-backend")
			} else if tc.meta != "" {
				require.NoError(t, server.Set("cscan:chunk:info:T", tc.meta))
			}
			require.NoError(t, server.Set("cscan:chunk:status:A", tc.status))
			query := NewChunkProgressLogic(t.Context(), &svc.ServiceContext{RedisClient: client})
			resp, err := query.ChunkProgress(&types.ChunkProgressReq{TaskId: "T"})
			require.NoError(t, err)
			require.Zero(t, resp.CompletedChunks)
			require.Zero(t, resp.CompletionRate)
			require.NotZero(t, resp.Code)
			require.NotEmpty(t, resp.Msg)
			data, err := json.Marshal(resp)
			require.NoError(t, err)
			require.NotContains(t, string(data), "private-")
		})
	}
}

func TestProgressIdentifierPrivacy(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	query := NewChunkProgressLogic(t.Context(), &svc.ServiceContext{RedisClient: client})
	for _, id := range []string{"cscan_pat_private-fixture", "line\nprivate-fixture"} {
		view, err := query.ChunkProgress(&types.ChunkProgressReq{TaskId: id})
		require.NoError(t, err)
		require.Equal(t, 400, view.Code)
		require.Empty(t, view.TaskId)
		require.NotContains(t, view.Msg, "private-fixture")
	}
	require.NoError(t, server.Set("cscan:chunk:info:T", `{"chunkCount":1,"chunks":[{"chunkId":"token=private-fixture"}]}`))
	view, err := query.ChunkProgress(&types.ChunkProgressReq{TaskId: "T"})
	require.NoError(t, err)
	require.Equal(t, 500, view.Code)
	require.Empty(t, view.Chunks)
	require.NotContains(t, view.Msg, "private-fixture")
}

func TestChunkProgressConfirmed(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	query := NewChunkProgressLogic(t.Context(), &svc.ServiceContext{RedisClient: client})
	req := &types.ChunkProgressReq{TaskId: "T"}
	const key = "cscan:chunk:info:T"
	require.NoError(t, server.Set(key, `{"chunkCount":1,"chunks":[{"chunkId":"A"}]}`))
	require.NoError(t, server.Set("cscan:chunk:status:A", `{"chunkId":"A","status":"SUCCESS","assetCount":2}`))
	resp, err := query.ChunkProgress(req)
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	require.Equal(t, 100.0, resp.CompletionRate)
	require.Equal(t, 2, resp.Chunks[0].AssetCount)
	require.NoError(t, server.Set(key, `{"chunkCount":4,"chunks":[{"chunkId":"A"},{"chunkId":"B"},{"chunkId":"C"},{"chunkId":"D"}]}`))
	require.NoError(t, server.Set("cscan:chunk:status:B", `{"chunkId":"B","status":"FAILURE","errorMsg":"private-detail"}`))
	require.NoError(t, server.Set("cscan:chunk:status:C", `{"chunkId":"C","status":"STARTED"}`))
	resp, err = query.ChunkProgress(req)
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	require.Equal(t, []int{4, 1, 1, 1}, []int{resp.TotalChunks, resp.CompletedChunks, resp.RunningChunks, resp.FailedChunks})
	require.Equal(t, 25.0, resp.CompletionRate)
	require.Equal(t, "PENDING", resp.Chunks[3].Status)
	require.NotEmpty(t, resp.Chunks[1].ErrorMsg)
	require.NotContains(t, resp.Chunks[1].ErrorMsg, "private-detail")
	require.NoError(t, server.Set("cscan:chunk:status:B", `{"chunkId":"B","status":"PARTIAL","errorMsg":"private-detail"}`))
	resp, err = query.ChunkProgress(req)
	require.NoError(t, err)
	require.Equal(t, 25.0, resp.CompletionRate)
	require.Equal(t, "PARTIAL", resp.Chunks[1].Status)
	require.Equal(t, "分片仅部分完成", resp.Chunks[1].ErrorMsg)
	require.NoError(t, server.Set("cscan:chunk:status:B", `{"chunkId":"other","status":"SUCCESS","workerName":"private-worker"}`))
	resp, err = query.ChunkProgress(req)
	require.NoError(t, err)
	require.Equal(t, 206, resp.Code)
	require.Equal(t, 25.0, resp.CompletionRate)
	require.Equal(t, "B", resp.Chunks[1].ChunkId)
	require.Equal(t, "UNKNOWN", resp.Chunks[1].Status)
	require.Empty(t, resp.Chunks[1].WorkerName)
	require.NotEmpty(t, resp.Chunks[1].ErrorMsg)
}
