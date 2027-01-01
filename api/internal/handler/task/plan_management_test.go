package task

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestPlanReceipt(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("two removed, one absent, one unconfirmed", func(mt *mtest.T) {
		s := cronNameMock(mt)
		var rows []bson.D
		for _, id := range []string{"1", "2", "4"} {
			rows = append(rows, bson.D{
				{Key: "_id", Value: primitive.NewObjectID()}, {Key: "cron_task_id", Value: id},
				{Key: "task_type", Value: "scan"}, {Key: "status", Value: model.StatusDisable},
			})
		}
		ok := mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1})
		failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "unconfirmed"})
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.cron_task", mtest.FirstBatch, rows...), ok, ok, failure)
		const path = "/api/v1/task/cron/batchDelete"
		ctx := context.WithValue(mt.Context(), middleware.UserIdKey, "fixture")
		ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
		handler := middleware.ConsoleAccess(http.MethodPost, path, s.ConsoleRole, false, CronTaskBatchDeleteHandler(s))
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(`{"ids":["1","2","3","4"]}`))
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		handler(recorder, req)
		require.NotContains(mt, recorder.Body.String(), "unconfirmed")
		var result struct {
			Code int               `json:"code"`
			Data planDeleteReceipt `json:"data"`
		}
		require.NoError(mt, json.Unmarshal(recorder.Body.Bytes(), &result))
		require.Equal(mt, 409, result.Code)
		require.Equal(mt, planDeleteReceipt{Requested: 4, Deleted: 2, Missing: 1, Failed: 1}, result.Data)
		mt.ClearEvents()
		deletePlanRecords(httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil), s, []string{"same", "same"})
		require.Empty(mt, mt.GetAllStartedEvents())
	})
}

func TestSpacePlanNameLimit(t *testing.T) {
	// 只检查请求元数据，不保存或启动计划。
	for _, tc := range []struct {
		label, name string
		valid       bool
	}{
		{"historical", strings.Repeat("a", 5006), false},
		{"limit", strings.Repeat("中", 64), true},
		{"over", strings.Repeat("中", 65), false},
		{"emoji", strings.Repeat("😀", 32), true},
		{"surrogate", strings.Repeat("😀", 32) + "x", false},
		{"literal", "名称😀<b>文字</b>", true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			body, err := json.Marshal(map[string]string{"name": tc.name, "taskType": "space_engine", "scheduleType": "once"})
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/task/cron/save", strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			parsed, _, ok := prepareCronSave(w, req, nil, false)
			require.Equal(t, tc.valid, ok)
			if ok {
				require.Equal(t, tc.name, parsed.Name)
				return
			}
			var result struct {
				Code int    `json:"code"`
				Msg  string `json:"msg"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.Equal(t, 400, result.Code)
			require.Contains(t, result.Msg, "64")
			require.NotContains(t, result.Msg, tc.name)
		})
	}
}

func TestSpacePlanMetadata(t *testing.T) {
	const path = "/api/v1/task/cron/space/update"
	require.Equal(t, "task:update", string(middleware.RouteToScope(path)))
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("only changed fields, stale version rejected", func(mt *mtest.T) {
		s := cronNameMock(mt)
		id := primitive.NewObjectID()
		uid := primitive.NewObjectID().Hex()
		doc := func(name string) bson.D {
			return mtest.CreateCursorResponse(0, "test.cron_task", mtest.FirstBatch, bson.D{
				{Key: "_id", Value: id}, {Key: "cron_task_id", Value: "demo"}, {Key: "name", Value: name},
				{Key: "task_type", Value: "space_engine"}, {Key: "status", Value: "disable"}, {Key: "max_results", Value: 17},
			})
		}
		mt.AddMockResponses(doc("before"))
		before, err := s.CronTaskModel.FindRecordForEdit(mt.Context(), "demo")
		require.NoError(mt, err)
		require.NotEmpty(mt, before.EditRevision())
		patch := `{"id":"demo","name":"after","editRevision":"` + before.EditRevision() + `"}`
		account, role := cronNameAccount(model.StatusEnable), cronNameRole("/space-engine/cron-task")
		mt.ClearEvents()
		mt.AddMockResponses(account, role)
		checkRecordRejection(mt.T, SpacePlanUpdateHandler(s), path, uid, strings.Replace(patch, "after", strings.Repeat("名", 65), 1), 200, 400)
		require.Len(mt, mt.GetAllStartedEvents(), 2)
		mt.ClearEvents()
		mt.AddMockResponses(account, role, doc("before"), mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}, bson.E{Key: "nModified", Value: 1}))
		ctx := context.WithValue(mt.Context(), middleware.UserIdKey, uid)
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(patch))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		SpacePlanUpdateHandler(s)(w, req)
		var result struct {
			Code int `json:"code"`
		}
		require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(mt, 0, result.Code, w.Body.String())
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 4)
		write := events[3].Command.Lookup("updates").Array().Index(0).Value().Document()
		require.NotEmpty(mt, write.Lookup("q", "$expr"))
		set := write.Lookup("u", "$set").Document()
		require.Equal(mt, "after", set.Lookup("name").StringValue())
		for _, key := range []string{"status", "max_results", "next_run_time", "platform", "query", "cron_spec"} {
			_, err := set.LookupErr(key)
			require.Error(mt, err)
		}
		mt.ClearEvents()
		mt.AddMockResponses(account, role, doc("changed"))
		checkRecordRejection(mt.T, SpacePlanUpdateHandler(s), path, uid, patch, 200, 409)
		require.Len(mt, mt.GetAllStartedEvents(), 3)
		mt.ClearEvents()
		mt.AddMockResponses(account, role)
		checkRecordRejection(mt.T, SpacePlanUpdateHandler(s), path, uid, strings.TrimSuffix(patch, "}")+`,"maxResults":100}`, 200, 400)
		require.Len(mt, mt.GetAllStartedEvents(), 2)
	})
}
