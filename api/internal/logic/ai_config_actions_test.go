package logic

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestAIConfigProviderRequests(t *testing.T) {
	const zhipu = "https://open.bigmodel.cn"
	for _, tc := range []struct {
		protocol, base, modelsURL, chatURL string
		bearerList                         bool
	}{
		{"anthropic", zhipu + "/api/anthropic/", zhipu + "/api/paas/v4/models", zhipu + "/api/anthropic/v1/messages", true},
		{"openai", zhipu + "/api/paas/v4", zhipu + "/api/paas/v4/models", zhipu + "/api/paas/v4/chat/completions", true},
		{"openai", "https://example.org/gateway/v1/", "https://example.org/gateway/v1/models", "https://example.org/gateway/v1/chat/completions", true},
		{"anthropic", "https://example.org/api/anthropic", "https://example.org/api/anthropic/v1/models", "https://example.org/api/anthropic/v1/messages", false},
	} {
		t.Run(tc.base, func(t *testing.T) {
			c := AIClient{protocol: tc.protocol, baseUrl: tc.base, apiKey: "fixture", model: "selected"}
			req, err := c.configRequest(t.Context(), true)
			require.NoError(t, err)
			require.Equal(t, tc.modelsURL, req.URL.String())
			require.Equal(t, http.MethodGet, req.Method)
			require.Equal(t, tc.bearerList, req.Header.Get("Authorization") == "Bearer fixture")
			require.Equal(t, !tc.bearerList, req.Header.Get("x-api-key") == "fixture")
			req, err = c.configRequest(t.Context(), false)
			require.NoError(t, err)
			defer req.Body.Close()
			require.Equal(t, tc.chatURL, req.URL.String())
			require.Equal(t, http.MethodPost, req.Method)
			if tc.protocol == "anthropic" {
				require.Equal(t, "fixture", req.Header.Get("x-api-key"))
				require.Equal(t, "2023-06-01", req.Header.Get("anthropic-version"))
				require.Empty(t, req.Header.Get("Authorization"))
			}
			var body openAIRequest
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			require.Equal(t, "selected", body.Model)
			require.Equal(t, 10, body.MaxTokens)
			require.Equal(t, []chatMessage{{Role: "user", Content: "Hi"}}, body.Messages)
		})
	}
}

func TestSavedAIActionIsolation(t *testing.T) {
	t.Setenv("CSCAN_DEV", "1")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/redirect/v1/models":
			http.Redirect(w, r, "/unexpected", http.StatusFound)
		case "/denied/v1/models":
			http.Error(w, "fixture-private", http.StatusUnauthorized)
		case "/v1/messages":
			var payload anthropicRequest
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Model != "selected" ||
				r.Header.Get("x-api-key") != "fixture-private" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"fixture-private"}]}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("saved target and secret", func(mt *mtest.T) {
		l := NewAIConfigLogic(mt.Context(), &svc.ServiceContext{MongoDB: mt.DB})
		id, rev := primitive.NewObjectID(), primitive.NewObjectID().Hex()
		stored := func(path, key string) bson.D {
			return reportCursor("api_config", bson.D{
				{Key: "_id", Value: id}, {Key: "revision", Value: rev},
				{Key: "platform", Value: "ai"}, {Key: "status", Value: "enable"},
				{Key: "key", Value: "anthropic|" + server.URL + path + "|old"},
				{Key: "secret", Value: key},
			})
		}
		const key = "fixture-private"
		input := types.AIConfigActionReq{Id: id.Hex(), Revision: rev, Protocol: "anthropic", BaseUrl: server.URL, Model: "selected"}
		for _, tc := range []struct {
			doc    bson.D
			target types.AIConfigActionReq
			reason string
		}{
			{reportCursor("api_config"), input, "CHANGED"},
			{stored("", ""), input, "CHANGED"},
			{stored("/changed", key), input, "CHANGED"},
			{stored("", key), types.AIConfigActionReq{Id: id.Hex(), Revision: rev, BaseUrl: server.URL, Protocol: "openai", Model: "selected"}, "CHANGED"},
			{stored("", key), types.AIConfigActionReq{Id: id.Hex(), Revision: rev, BaseUrl: server.URL, Protocol: "anthropic"}, "NO_MODEL"},
		} {
			mt.AddMockResponses(tc.doc)
			result, err := l.TestConnection(&tc.target)
			require.NoError(mt, err)
			require.Equal(mt, tc.reason, result.Reason)
		}
		require.Zero(mt, calls.Load())
		mt.AddMockResponses(stored("", key))
		result, err := l.TestConnection(&input)
		require.NoError(mt, err)
		require.Equal(mt, &types.AIConfigActionResp{Msg: "success"}, result)
		for path, status := range map[string]int{"/redirect": 302, "/denied": 401} {
			input.BaseUrl = server.URL + path
			mt.AddMockResponses(stored(path, key))
			result, err := l.FetchModels(&input)
			require.NoError(mt, err)
			require.Equal(mt, 502, result.Code)
			require.Equal(mt, status, result.Status)
			require.Equal(mt, "HTTP", result.Reason)
			require.NotContains(mt, result.Msg, key)
		}
		require.EqualValues(mt, 3, calls.Load())
		mt.Setenv("CSCAN_DEV", "0")
		mt.AddMockResponses(stored("", key))
		input.BaseUrl = server.URL
		result, err = l.FetchModels(&input)
		require.NoError(mt, err)
		require.Equal(mt, "BLOCKED_TARGET", result.Reason)
		require.EqualValues(mt, 3, calls.Load())
	})
}

func TestAIConfigProviderResponse(t *testing.T) {
	c := AIClient{protocol: "anthropic", apiKey: "private-key"}
	reply := c.configResponse([]byte(`{"data":[{"id":"z"},{"id":"a"},{"id":"echo-private-key"}]}`), true)
	require.Equal(t, []string{"a", "z"}, reply.Models)
	require.Equal(t, "EMPTY", c.configResponse([]byte(`{"data":[]}`), true).Reason)
	for _, content := range []string{"<html>", "{}", `{"error":{"message":"private-key"}}`} {
		for _, list := range []bool{true, false} {
			r := c.configResponse([]byte(content), list)
			require.Equal(t, "INVALID_RESPONSE", r.Reason)
			require.NotContains(t, r.Msg, c.apiKey)
		}
	}
}
