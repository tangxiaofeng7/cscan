package worker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/svc"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func logRequest(mt *mtest.T, export bool, body string, replies ...bson.D) *httptest.ResponseRecorder {
	mt.Helper()
	mt.AddMockResponses(mtest.CreateSuccessResponse(), mtest.CreateSuccessResponse()) // 建索引、移除旧 TTL
	s := &svc.ServiceContext{WorkerLogReader: svc.NewWorkerLogReader(mt.DB)}
	mt.ClearEvents()
	mt.AddMockResponses(replies...)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	w := httptest.NewRecorder()
	if export {
		WorkerLogsExportHandler(s)(w, req)
	} else {
		WorkerLogsHistoryHandler(s)(w, req)
	}
	return w
}

func TestWorkerLogReadFailures(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private-storage-detail"})
	for name, export := range map[string]bool{"history": false, "export": true} {
		for _, tc := range []struct {
			name, body string
			replies    []bson.D
		}{
			{"latest", `{}`, []bson.D{failure}},
			{"list", `{"date":"2026-01-01"}`, []bson.D{failure}},
			{"worker", `{"worker":"one"}`, []bson.D{failure}},
			{"paged", `{"paged":true}`, []bson.D{failure}},
			{"paged_partial", `{"paged":true}`, []bson.D{
				mtest.CreateCursorResponse(7, "fixture.worker_log", mtest.FirstBatch,
					bson.D{{Key: "msg", Value: "partial-result"}}), failure,
			}},
			{"partial", `{"date":"2026-01-01"}`, []bson.D{
				mtest.CreateCursorResponse(7, "fixture.worker_log", mtest.FirstBatch,
					bson.D{{Key: "msg", Value: "partial-result"}}), failure,
			}},
		} {
			mt.Run(name+"_"+tc.name, func(mt *mtest.T) {
				w := logRequest(mt, export, tc.body, tc.replies...)
				require.Empty(mt, w.Header().Get("Content-Disposition"))
				var out struct{ Code int }
				require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &out))
				require.NotZero(mt, out.Code)
				require.NotContains(mt, w.Body.String(), "partial-result")
				require.NotContains(mt, w.Body.String(), "private-storage-detail")
			})
		}
	}
}

func TestWorkerLogPageCancellation(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("export", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateSuccessResponse(), mtest.CreateSuccessResponse())
		s := &svc.ServiceContext{WorkerLogReader: svc.NewWorkerLogReader(mt.DB)}
		mt.ClearEvents()
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "fixture.worker_log", mtest.FirstBatch))
		ctx, cancel := context.WithCancel(mt.Context())
		cancel()
		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", strings.NewReader(`{"paged":true}`))
		WorkerLogsExportHandler(s)(w, req)
		require.Empty(mt, mt.GetAllStartedEvents())
		require.Empty(mt, w.Header().Get("Content-Disposition"))
		require.Empty(mt, w.Body.String())
	})
}

func TestWorkerLogPageMetadataOptIn(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	id := primitive.NewObjectID()
	for _, tc := range []struct{ name, body string }{
		{"legacy", `{"worker":"one"}`},
		{"paged", `{"worker":"one","paged":true}`},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			w := logRequest(mt, false, tc.body, mtest.CreateCursorResponse(0, "fixture.worker_log", mtest.FirstBatch,
				bson.D{{Key: "_id", Value: id}, {Key: "worker", Value: "one"}, {Key: "level", Value: "ERROR"},
					{Key: "incident", Value: "crash"}, {Key: "seq", Value: 9}, {Key: "msg", Value: "password=private-fixture"}}))
			require.NotContains(mt, w.Body.String(), "private-fixture")
			var result struct{ List []map[string]any }
			require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &result))
			require.Len(mt, result.List, 1)
			entry := result.List[0]
			require.NotContains(mt, entry, "seq")
			if tc.name == "paged" {
				require.Equal(mt, id.Hex(), entry["id"])
				require.Equal(mt, "crash", entry["incident"])
			} else {
				require.NotContains(mt, entry, "id")
				require.NotContains(mt, entry, "incident")
			}
		})
	}
}

func TestWorkerLogHistoryBoundary(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for name, export := range map[string]bool{"history": false, "export": true} {
		mt.Run(name+"_invalid", func(mt *mtest.T) {
			for _, body := range []string{
				`{bad`, `null`, `{}{}`, `{"limit":-1}`, `{"worker":"one","date":"2026-99-99"}`,
				`{"before":"bad"}`, `{"incident":"crash"}`, `{"startTime":"2026-01-01T00:00:00Z"}`,
				`{"paged":true,"incident":"invalid"}`, `{"paged":true,"before":"bad"}`,
				`{"paged":true,"format":"csv"}`, `{"paged":true,"startTime":"2026-01-01T01:00:00"}`,
				`{"paged":true,"date":"2026-01-01","endTime":"2026-01-02T00:00:00Z"}`,
				`{"paged":true,"startTime":"2026-01-01T00:00:00Z","endTime":"2026-01-01T00:00:00+08:00"}`,
			} {
				w := logRequest(mt, export, body)
				require.Empty(mt, mt.GetAllStartedEvents())
				require.Empty(mt, w.Header().Get("Content-Disposition"))
				var out struct{ Code int }
				require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &out))
				require.Equal(mt, 400, out.Code, body)
			}
		})
		mt.Run(name+"_empty_page", func(mt *mtest.T) {
			w := logRequest(mt, export, `{"paged":true}`,
				mtest.CreateCursorResponse(0, "fixture.worker_log", mtest.FirstBatch))
			// 即使未指定节点，分页也不应先查最新日期或只取当天。
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, 1)
			require.Equal(mt, "find", events[0].CommandName)
			require.Zero(mt, events[0].Command.Lookup("filter", "create_time").Type)
			var body map[string]any
			require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &body))
			require.Equal(mt, float64(0), body["code"])
			require.Equal(mt, float64(0), body["total"])
			require.Equal(mt, false, body["hasMore"])
			require.Equal(mt, false, body["partial"])
			require.Equal(mt, "", body["nextBefore"])
			if export {
				require.Equal(mt, []any{}, body["logs"])
				require.NotEmpty(mt, body["exportTime"])
				require.Contains(mt, w.Header().Get("Content-Disposition"), ".json")
			} else {
				require.Equal(mt, []any{}, body["list"])
				require.Empty(mt, w.Header().Get("Content-Disposition"))
			}
		})
		mt.Run(name+"_all_workers", func(mt *mtest.T) {
			w := logRequest(mt, export, `{"date":"2026-01-01","limit":50}`,
				mtest.CreateCursorResponse(0, "fixture.worker_log", mtest.FirstBatch))
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, 1)
			require.Equal(mt, "find", events[0].CommandName)
			cmd := events[0].Command
			require.Zero(mt, cmd.Lookup("filter", "worker").Type)
			require.NotZero(mt, cmd.Lookup("filter", "create_time").Type)
			require.Equal(mt, int64(-1), cmd.Lookup("sort", "create_time").AsInt64())
			limit := int64(50)
			if export {
				limit = 10000
			}
			require.Equal(mt, limit, cmd.Lookup("limit").AsInt64())
			require.Equal(mt, export, w.Header().Get("Content-Disposition") != "")
		})
	}
}

func TestWorkerLogReadLimit(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for name, export := range map[string]bool{"history": false, "export": true} {
		mt.Run(name, func(mt *mtest.T) {
			w := logRequest(mt, export, `{"worker":"one","limit":9999999}`,
				mtest.CreateCursorResponse(0, "fixture.worker_log", mtest.FirstBatch))
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, 1)
			require.Equal(mt, "find", events[0].CommandName)
			limit := events[0].Command.Lookup("limit").AsInt64()
			require.Positive(mt, limit)
			require.LessOrEqual(mt, limit, int64(10000))
			var response map[string]any
			require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &response))
			require.Equal(mt, float64(0), response["total"])
			require.Equal(mt, export, w.Header().Get("Content-Disposition") != "")
		})
	}
}
