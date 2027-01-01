package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/logic"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
)

func TestChunkProgressPrivacyMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	const path = "/api/v1/task/chunk/progress"
	const body = `{"taskId":"T"}`
	const name = "fixture-node"
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: "progress-reader", MenuPaths: []string{model.MenuTask}}))
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: "progress-other", MenuPaths: []string{"/dashboard"}}))
	_, admin := a.account(t, "progress-admin", model.RoleSuperadmin)
	_, reader := a.account(t, "progress-reader", "progress-reader")
	_, other := a.account(t, "progress-other", "progress-other")

	// Seed only read-side receipts in the boundary server's in-memory Redis.
	const info = `{"chunkCount":1,"chunks":[{"chunkId":"A"}]}`
	require.NoError(t, a.s.RedisClient.Set(ctx, "cscan:chunk:info:T", info, 0).Err())
	setName := func(t *testing.T, value string) {
		t.Helper()
		data, err := json.Marshal(map[string]string{"chunkId": "A", "status": "SUCCESS", "workerName": value})
		require.NoError(t, err)
		require.NoError(t, a.s.RedisClient.Set(ctx, "cscan:chunk:status:A", data, 0).Err())
	}
	setName(t, name)
	check := func(t *testing.T, token, query, input string, status, code int, visible bool) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path+query, strings.NewReader(input))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		a.app.Serve(w, req)
		require.Equal(t, status, w.Code)
		require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		raw := w.Body.Bytes()
		require.False(t, bytes.Contains(raw, []byte("private-fixture")), "response exposed private metadata")
		if !visible {
			require.False(t, bytes.Contains(raw, []byte(name)), "response exposed a restricted node name")
		}
		var reply types.ChunkProgressResp
		require.NoError(t, json.Unmarshal(raw, &reply))
		require.Equal(t, code, reply.Code)
		require.NotEmpty(t, reply.Msg)
		if code == 0 {
			require.Equal(t, "T", reply.TaskId)
			require.Equal(t, 1, reply.CompletedChunks)
			require.Equal(t, 100.0, reply.CompletionRate)
			require.Len(t, reply.Chunks, 1)
			require.Equal(t, "SUCCESS", reply.Chunks[0].Status)
			if visible {
				require.Equal(t, name, reply.Chunks[0].WorkerName)
			} else {
				require.Empty(t, reply.Chunks[0].WorkerName)
			}
		} else {
			require.Empty(t, reply.TaskId)
			require.Empty(t, reply.Chunks)
		}
		t.Logf("POST %s http=%d business=%d", path, w.Code, reply.Code)
	}

	check(t, "", "", body, 401, 401, false)
	check(t, other, "", body, 403, 403, false)
	check(t, admin, "", body, 200, 0, true)
	t.Run("task menu only", func(t *testing.T) {
		check(t, reader, "", body, 200, 0, false)
	})
	t.Run("task-only token of an administrator", func(t *testing.T) {
		grant := types.UserTokenCreateReq{
			Kind: "api", Name: "progress only", ResourceMode: "account",
			Scopes: []string{"task:read"}, ExpiresType: "permanent",
		}
		var preview logic.TokenPreview
		a.post(t, admin, "user/token/preview", grant, 0, &preview)
		require.Contains(t, preview.Routes, "POST "+path)
		grant.ReviewedRoutes = preview.Routes
		var limited types.UserTokenCreateResp
		a.post(t, admin, "user/token/issue", grant, 0, &limited)
		require.NotEmpty(t, limited.Token)
		check(t, limited.Token, "", body, 200, 0, false)
	})
	for _, tc := range []struct{ label, query, input string }{
		{"query", "?taskId=private-fixture", body},
		{"empty query", "?", body},
		{"malformed query", "?taskId=%", body},
		{"extra selector", "", `{"taskId":"T","id":"private-fixture"}`},
		{"duplicate selector", "", `{"taskId":"private-fixture","taskId":"T"}`},
		{"escaped duplicate", "", `{"taskId":"T","task\u0049d":"private-fixture"}`},
		{"trailing value", "", body + ` {"taskId":"private-fixture"}`},
	} {
		t.Run(tc.label, func(t *testing.T) {
			check(t, admin, tc.query, tc.input, 200, 400, false)
		})
	}
	for _, tc := range []struct{ label, value string }{
		{"credential", "token=private-fixture"},
		{"control character", "node\nprivate-fixture"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			setName(t, tc.value)
			check(t, admin, "", body, 200, 0, false)
		})
	}
}
