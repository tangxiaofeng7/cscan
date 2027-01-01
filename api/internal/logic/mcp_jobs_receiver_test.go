//go:build linux && artexlab

package logic_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/mcpbridge"
	"cscan/api/internal/middleware"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// A deterministic protocol fixture for the unmodified receiver. It requests
// only the five named reads, never supplies their results, and records what
// ARTEX actually brings back in the next turn. No external model is used.
type personalScript struct {
	mu       sync.Mutex
	task     string
	check    string
	batch    string
	preview  bson.M
	received []string
	problem  string
}

func (s *personalScript) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var req struct {
		Tools []struct {
			Function struct{ Name string }
		}
		Messages []struct {
			Role    string
			Content json.RawMessage
		}
		Stream bool
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req) != nil || req.Stream {
		s.problem = "unexpected input or stream"
		http.Error(w, "invalid request", 400)
		return
	}
	var names []string
	for _, tool := range req.Tools {
		names = append(names, tool.Function.Name)
	}
	expected := model.MCPPersonalTools()
	for i := range expected {
		expected[i] = "mcp__cscanlab__" + expected[i]
	}
	// ARTEX advertises MCP tools via the deferred-tool registry.
	if !slices.Contains(names, "SearchExtraTools") || !slices.Contains(names, "ExecuteExtraTool") {
		s.problem = "ARTEX deferred tools unavailable"
	}
	var results []string
	for _, m := range req.Messages {
		if m.Role == "tool" {
			var content string
			if json.Unmarshal(m.Content, &content) != nil {
				s.problem = "invalid tool result"
			}
			results = append(results, content)
		}
	}
	i := len(results)
	if i > 0 {
		for _, marker := range append(expected, "taskId", "batchId", "platform", "target") {
			if !strings.Contains(results[0], marker) {
				s.problem = "missing deferred tool descriptor " + marker
				break
			}
		}
		s.received = results[1:]
	}
	msg := bson.M{"role": "assistant", "content": "personal-check-complete"}
	reason := "stop"
	if i <= 6 && s.problem == "" {
		tool := "SearchExtraTools"
		input := bson.M{"query": "select:" + strings.Join(expected, ",")}
		if i >= 1 {
			tool = "ExecuteExtraTool"
			switch i {
			case 1:
				input = bson.M{"tool_name": expected[0], "params": bson.M{"taskId": s.task}}
			case 2:
				input = bson.M{"tool_name": expected[1], "params": bson.M{"taskId": s.task}}
			case 3:
				input = bson.M{"tool_name": expected[2], "params": bson.M{"taskId": s.check}}
			case 4:
				input = bson.M{"tool_name": expected[2], "params": bson.M{"batchId": s.batch}}
			case 5:
				input = bson.M{"tool_name": expected[3], "params": bson.M{"platform": "fofa", "query": "domain=\"example.test\""}}
			case 6:
				input = bson.M{"tool_name": expected[4], "params": s.preview}
			}
		}
		args, _ := json.Marshal(input)
		call := bson.M{"id": fmt.Sprintf("call_%d", i), "type": "function",
			"function": bson.M{"name": tool, "arguments": string(args)}}
		msg = bson.M{"role": "assistant", "content": "", "tool_calls": []bson.M{call}}
		reason = "tool_calls"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(bson.M{
		"id": "local-personal-test", "object": "chat.completion", "model": "fixture", "created": time.Now().Unix(),
		"choices": []bson.M{{"index": 0, "message": msg, "finish_reason": reason}},
		"usage":   bson.M{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
	})
}

func (s *personalScript) verify(t *testing.T, status string, done int, validation, batch string, count int, preview bson.M) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	require.Empty(t, s.problem)
	require.Len(t, s.received, 6)
	const target = "https://target.example.test"
	fingerprint := bson.M{"id": "fp-1", "name": "Example Product", "isBuiltin": true, "isActive": false, "matchedConditions": "title == Example"}
	rules := func(n int) []bson.M {
		if n == 0 {
			return nil // The native RUNNING response carries a null list.
		}
		out := make([]bson.M, n)
		for i := range out {
			out[i] = bson.M{"pocId": "", "pocName": "", "templateId": "", "severity": "", "matched": false,
				"matchedUrl": "", "details": "", "output": "", "pocType": "", "tags": nil}
		}
		return out
	}
	taskRule := rules(count)
	if count == 1 {
		taskRule = []bson.M{{"pocId": "", "pocName": "example-rule", "templateId": "", "severity": "high", "matched": true,
			"matchedUrl": "", "details": "title matched", "output": "", "pocType": "", "tags": nil}}
	}
	taskMessage := "查询成功"
	if count == 0 {
		taskMessage = "任务执行中"
	}
	for i, want := range []bson.M{
		{"code": 0, "msg": "", "taskId": s.task, "status": status, "total": 8, "completed": done, "matched": 1, "url": target},
		{"code": 0, "msg": "", "taskId": s.task, "status": status, "total": 8, "matched": 1, "url": target, "results": []bson.M{fingerprint}},
		{"code": 0, "msg": taskMessage, "status": validation, "completedCount": count, "totalCount": count, "results": taskRule, "createTime": "", "updateTime": ""},
		{"code": 0, "msg": "查询成功", "status": batch, "completedCount": count, "totalCount": 2 * count, "results": rules(count), "createTime": "", "updateTime": ""},
		{"code": 404, "msg": "没有已启用的平台配置", "total": 0, "list": nil},
		preview,
	} {
		raw, err := json.Marshal(bson.M{"scope": "owner", "data": want})
		require.NoError(t, err)
		require.JSONEq(t, string(raw), s.received[i], "result %d", i)
	}
	s.received = nil
	t.Logf("ARTEX binary returned progress=%d/8 result=%s validation=%s (%d/%d) batch=%s (%d/%d) search=no platform config preview=%v targets",
		done, status, validation, count, count, batch, count, 2*count, preview["totalTargets"])
}

func TestMCPOriginalARTEXReceipts(t *testing.T) {
	require.Equal(t, "1", os.Getenv("CSCAN_ARTEX_JOB_LAB"))
	require.True(t, mcpbridge.InventoryTransportAvailable(), "requires isolated network")
	const origin = "http://artex:8787/api"
	const provider = "http://fixture:8181"
	f := newJobFixture(t, "redis:6379")
	previewArgs := bson.M{"target": "192.0.2.0/29\n198.51.100.1"}
	native, err := logic.NewChunkPreviewLogic(t.Context(), f.s).ChunkPreview(&types.ChunkPreviewReq{Target: previewArgs["target"].(string)})
	require.NoError(t, err)
	previewBody, err := json.Marshal(native)
	require.NoError(t, err)
	var previewWant bson.M
	require.NoError(t, json.Unmarshal(previewBody, &previewWant))
	script := &personalScript{task: f.task, check: f.check, batch: uuid.NewString(), preview: previewArgs}
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, f.owner.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
	logic.BindMCPJob(ctx, f.s, logic.ValidationBatch, script.batch)
	batchKey := "cscan:task:status:" + script.batch
	require.NoError(t, f.s.RedisClient.Set(ctx, batchKey, `{"state":"PENDING"}`, time.Hour).Err())
	mux := http.NewServeMux()
	endpoint, stopMCP := mcpbridge.New(f.s)
	t.Cleanup(stopMCP)
	mux.HandleFunc("POST /api/mcp", endpoint)
	mux.Handle("POST /v1/chat/completions", script)
	listener, err := net.Listen("tcp4", ":8181")
	require.NoError(t, err)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(listener) }()
	defer srv.Close()

	client := http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	require.Eventually(t, func() bool {
		resp, err := client.Get(origin + "/auth/status")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == 200
	}, time.Minute, time.Second)

	var token string
	request := func(method, path string, data bson.M, status int) bson.M {
		t.Helper()
		var body io.Reader
		if data != nil {
			raw, err := json.Marshal(data)
			require.NoError(t, err)
			body = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, origin+path, body)
		require.NoError(t, err)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		require.Equal(t, status, resp.StatusCode, path)
		if status != 200 {
			return nil
		}
		var out bson.M
		require.NoError(t, json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&out), path)
		return out
	}
	post := func(path string, data bson.M) bson.M {
		t.Helper()
		return request("POST", path, data, 200)
	}
	login := post("/auth/init", bson.M{"password": "Qt4!" + uuid.NewString()})
	token, _ = login["token"].(string)
	require.NotEmpty(t, token)
	reg := post("/mcp", bson.M{"name": "cscanlab", "transport": "http", "enabled": true,
		"url": provider + "/api/mcp", "env": bson.M{"X-API-Key": f.key}})
	refresh := fmt.Sprintf("/mcp/%.0f/refresh", reg["id"])
	require.Len(t, post(refresh, bson.M{})["tools"], 5)
	profile := post("/llm/profiles", bson.M{"name": "local-fixture", "model": "fixture", "format": "openai",
		"base_url": provider + "/v1", "api_key": "fixture", "streaming": false})
	post("/agents", bson.M{"key": "personaltest", "name": "Personal tools test"})
	request("PUT", "/agents/personaltest/visibility", bson.M{"mcp": []any{reg["id"]}, "skill": []string{}}, 200)
	run := func() {
		t.Helper()
		conv := post("/conversations", bson.M{"agent_key": "personaltest", "llm_profile_id": profile["id"]})
		path := fmt.Sprintf("/conversations/%.0f/messages", conv["id"])
		request("POST", path, bson.M{"message": "Check the five synthetic personal tool fixtures."}, 202)
		deadline := time.Now().Add(45 * time.Second)
		for time.Now().Before(deadline) {
			res := request("GET", path, nil, 200)
			if res["running"] == false {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatal("ARTEX personal tool round timed out")
	}
	run()
	script.verify(t, "running", 3, "RUNNING", "PENDING", 0, previewWant)
	f.complete(t)
	partial, err := json.Marshal(bson.M{"state": "COMPLETED", "result": `{"totalCount":2,"results":[{"matched":false}]}`})
	require.NoError(t, err)
	require.NoError(t, f.s.RedisClient.Set(ctx, batchKey, partial, time.Hour).Err())
	run()
	script.verify(t, "completed", 8, "SUCCESS", "PARTIAL", 1, previewWant)
	for _, name := range model.MCPPersonalTools() {
		n, err := f.s.MongoDB.Collection("mcp_audit").CountDocuments(t.Context(),
			bson.M{"actor_id": f.owner.Hex(), "action": name, "outcome": "success"})
		require.NoError(t, err)
		want := int64(2)
		if name == model.MCPValidationResult {
			want = 4
		}
		require.Equal(t, want, n, name)
	}
	f.revoke(t)
	request("POST", refresh, bson.M{}, 502)
	t.Log("ARTEX binary passed twelve audited personal tool reads and rejected the revoked credential")
}
