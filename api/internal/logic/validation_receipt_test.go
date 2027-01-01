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

func TestValidationReceiptReadFailure(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	query := NewPocValidationResultQueryLogic(t.Context(), &svc.ServiceContext{RedisClient: client})
	read := func(id string, code int, status string) {
		t.Helper()
		resp, err := query.PocValidationResultQuery(&types.PocValidationResultQueryReq{BatchId: id})
		require.NoError(t, err)
		require.Equal(t, code, resp.Code)
		require.Equal(t, status, resp.Status)
		require.NotContains(t, resp.Msg, "private-")
	}
	read("fixture", 500, "NOT_FOUND")
	require.NoError(t, server.Set("cscan:task:info:fixture", "{}"))
	read("fixture", 0, "RUNNING")
	server.HSet("cscan:task:status:fixture", "state", "private-data")
	read("fixture", 500, "ERROR")
	server.SetError("ERR private-cache")
	read("unavailable", 500, "ERROR")
}

func TestValidationReceipt(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	query := NewPocValidationResultQueryLogic(t.Context(), &svc.ServiceContext{RedisClient: client})
	const complete = `{"status":"SUCCESS","results":[{"matched":false}]}`
	for _, tc := range []struct {
		name, outer, result, expected string
	}{
		{"rejected", "FAILURE", complete, "FAILURE"},
		{"expired", "TIMEOUT", complete, "TIMEOUT"},
		{"partial", "PARTIAL", complete, "PARTIAL"},
		{"inner partial", "SUCCESS", `{"status":"PARTIAL","results":[{"matched":false}]}`, "PARTIAL"},
		{"inner invalid", "SUCCESS", `{"status":"private-state","results":[{"matched":false}]}`, "ERROR"},
		{"inner failure", "COMPLETED", `{"status":"FAILURE","results":[]}`, "FAILURE"},
		{"unknown state", "private-state", complete, "ERROR"},
		{"empty", "SUCCESS", "", "ERROR"},
		{"truncated", "COMPLETED", "{", "ERROR"},
		{"no rows", "SUCCESS", `{"status":"SUCCESS","results":[]}`, "ERROR"},
		{"missing flag", "SUCCESS", `{"results":[{"details":"private-raw"}]}`, "ERROR"},
		{"null flag", "SUCCESS", `{"results":[{"matched":null}]}`, "ERROR"},
		{"string flag", "SUCCESS", `{"results":[{"matched":"false"}]}`, "ERROR"},
		{"error detail", "SUCCESS", `{"results":[{"matched":false,"error":"private-raw"}]}`, "ERROR"},
		{"incomplete", "SUCCESS", `{"status":"SUCCESS","totalCount":2,"completedCount":1,"results":[{"matched":false}]}`, "PARTIAL"},
		{"mixed", "SUCCESS", `{"results":[{"matched":true},null]}`, "PARTIAL"},
		{"confirmed", "COMPLETED", complete, "SUCCESS"},
		{"pending", "RUNNING", "", "RUNNING"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(map[string]any{"state": tc.outer, "result": tc.result})
			require.NoError(t, err)
			require.NoError(t, server.Set("cscan:task:status:fixture", string(data)))
			resp, err := query.PocValidationResultQuery(&types.PocValidationResultQueryReq{TaskId: "fixture"})
			require.NoError(t, err)
			require.Equal(t, tc.expected, resp.Status)
			body, err := json.Marshal(resp)
			require.NoError(t, err)
			require.NotContains(t, string(body), "private-")
			switch tc.expected {
			case "SUCCESS":
				require.Zero(t, resp.Code)
				require.Len(t, resp.Results, 1)
				require.False(t, resp.Results[0].Matched)
			case "ERROR":
				require.NotZero(t, resp.Code)
				require.Empty(t, resp.Results)
			case "PARTIAL":
				require.Len(t, resp.Results, 1)
				if tc.name == "mixed" {
					require.True(t, resp.Results[0].Matched)
				}
				if tc.name == "incomplete" || tc.name == "mixed" {
					require.Equal(t, 2, resp.TotalCount)
					require.Equal(t, 1, resp.CompletedCount)
				}
			}
		})
	}
}
