package task

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

const cronUpdatePath = "/api/v1/task/cron/update"

func checkRecordRejection(t *testing.T, handler http.HandlerFunc, path, uid, body string, status, code int) {
	t.Helper()
	ctx := context.WithValue(context.Background(), middleware.UserIdKey, uid)
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler(w, req)
	require.Equal(t, status, w.Code)
	var resp types.BaseResp
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Equal(t, code, resp.Code, resp.Msg)
	require.NotEmpty(t, resp.Msg)
	require.NotContains(t, resp.Msg, "private database error")
}

func TestCronEditAccess(t *testing.T) {
	require.Equal(t, "task:update", string(middleware.RouteToScope(cronUpdatePath)))
	require.True(t, middleware.ScopeAllowed([]string{"task:update"}, cronUpdatePath))
	require.False(t, middleware.ScopeAllowed([]string{"task:create", "task:read"}, cronUpdatePath))
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	uid := primitive.NewObjectID().Hex()
	for _, tc := range []struct {
		name  string
		user  string
		code  int
		reads []bson.D
	}{
		{"anonymous", "", 403, nil},
		{"disabled", uid, 403, []bson.D{cronNameAccount(model.StatusDisable)}},
		{"create only", uid, 403, []bson.D{cronNameAccount(model.StatusEnable), cronNameRole("/cron-task/create", "/task/edit/:id")}},
		{"role unavailable", uid, 500, []bson.D{cronNameAccount(model.StatusEnable), mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private database error"})}},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			s := cronNameMock(mt)
			mt.AddMockResponses(tc.reads...)
			checkRecordRejection(mt.T, CronTaskUpdateHandler(s), cronUpdatePath, tc.user, "{}", tc.code, tc.code)
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, len(tc.reads))
			for i, e := range events {
				require.Equal(mt, []string{"user", "role"}[i], e.Command.Lookup("find").StringValue())
			}
		})
	}
}

func TestCronEditIdentity(t *testing.T) {
	uid := primitive.NewObjectID().Hex()
	rev := strings.Repeat("a", 64)
	fields := `"name":"原名","taskType":"scan","scheduleType":"cron"`
	for _, content := range []string{"", "text/plain", "application/x-www-form-urlencoded"} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{`+fields+`}`))
		req.Header.Set("Content-Type", content)
		_, _, ok := prepareCronSave(httptest.NewRecorder(), req, nil, false)
		require.False(t, ok)
	}
	for _, body := range []string{`{` + fields + `}`, `{"id":"",` + fields + `}`} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
		data, old, ok := prepareCronSave(httptest.NewRecorder(), req, nil, false)
		require.True(t, ok)
		require.Empty(t, data.Id)
		require.Nil(t, old)
	}
	for _, path := range []string{"/api/v1/task/cron/save", "/api/v1/task/cron/create"} {
		for _, query := range []string{"?id=existing", "?cron_task_id=existing", "?editRevision=invalid"} {
			checkRecordRejection(t, CronTaskSaveHandler(nil), path+query, uid, `{`+fields+`}`, 200, 400)
		}
		checkRecordRejection(t, CronTaskSaveHandler(nil), path, uid, `{`+strings.Replace(fields, "原名", "　 ", 1)+`}`, 200, 400)
		for _, prefix := range []string{`"id":"existing",`, `"editRevision":"` + rev + `",`, `"id":"existing","editRevision":"` + rev + `",`} {
			checkRecordRejection(t, CronTaskSaveHandler(nil), path, uid, `{`+prefix+fields+`}`, 200, 409)
		}
		for _, prefix := range []string{`"id":"existing","id":"",`, `"id":null,`, `"ID":"existing",`,
			`"id":"existing","\u0069d":"",`, `"nameRevision":"old",`, `"editRevision":null,`, `"id":" ",`,
			`"cronTaskId":"existing",`, `"cron_task_id":"existing",`, `"_id":"existing",`, `"edit_revision":"old",`,
			`"draftRevision":0,`, `"name_revision":"old",`} {
			checkRecordRejection(t, CronTaskSaveHandler(nil), path, uid, `{`+prefix+fields+`}`, 200, 400)
		}
	}
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("missing detail is distinguishable from a temporary read error", func(mt *mtest.T) {
		s := cronNameMock(mt)
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.cron_task", mtest.FirstBatch))
		checkRecordRejection(mt.T, CronTaskDetailHandler(s), "/api/v1/task/cron/detail", uid, `{"id":"missing"}`, 200, 404)
		require.Len(mt, mt.GetAllStartedEvents(), 1)
	})
	mt.Run("update cannot fall back to create or silently borrow a version", func(mt *mtest.T) {
		s := cronNameMock(mt)
		for _, prefix := range []string{"", `"id":"existing",`, `"id":"existing","editRevision":"bad",`, `"editRevision":"` + rev + `",`} {
			mt.ClearEvents()
			mt.AddMockResponses(cronNameAccount(model.StatusEnable), cronNameRole("/cron-task/edit/:id"))
			checkRecordRejection(mt.T, CronTaskUpdateHandler(s), cronUpdatePath, uid, `{`+prefix+fields+`}`, 200, 409)
			require.Len(mt, mt.GetAllStartedEvents(), 2)
		}
	})
	mt.Run("other type cannot overwrite a protected record", func(mt *mtest.T) {
		s := cronNameMock(mt)
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.cron_task", mtest.FirstBatch,
			bson.D{{Key: "cron_task_id", Value: "existing"}, {Key: "task_type", Value: "scan"}}))
		checkRecordRejection(mt.T, CronTaskSaveHandler(s), "/api/v1/task/cron/save", uid,
			`{"id":"existing","name":"原名","taskType":"space_engine","scheduleType":"cron"}`, 200, 409)
		require.Len(mt, mt.GetAllStartedEvents(), 1)
	})
}

func TestCronEditDoesNotWriteStatus(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("edit preserves independent toggle", func(mt *mtest.T) {
		store := cronNameMock(mt)
		uid := primitive.NewObjectID().Hex()
		failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private database error"})
		for _, status := range []string{"disable", "enable"} {
			id := primitive.NewObjectID()
			doc := bson.D{{Key: "_id", Value: id}, {Key: "cron_task_id", Value: "existing"}, {Key: "name", Value: "original"},
				{Key: "task_type", Value: "scan"}, {Key: "status", Value: status}}
			found := mtest.CreateCursorResponse(0, "test.cron_task", mtest.FirstBatch, doc)
			mt.AddMockResponses(found)
			original, err := store.CronTaskModel.FindRecordForEdit(mt.Context(), "existing")
			require.NoError(mt, err)
			require.NotEmpty(mt, original.EditRevision())
			changed := mtest.CreateCursorResponse(0, "test.cron_task", mtest.FirstBatch, append(doc, bson.E{Key: "legacy", Value: "new"}))
			body := `{"id":"existing","editRevision":"` + original.EditRevision() + `","name":"renamed","taskType":"scan","scheduleType":"cron","cronSpec":"0 0 2 * * *","target":"example.invalid","config":"{}"}`
			// 只检查数据库写入条件，所有写入均模拟失败或冲突，不触发任何后续服务。
			// 手工目标在写入前先读取全局黑名单（无配置文档即无规则），再核对第二处菜单授权。
			noBlacklist := mtest.CreateCursorResponse(0, "test.blacklist_config", mtest.FirstBatch)
			mt.ClearEvents()
			mt.AddMockResponses(cronNameAccount(model.StatusEnable), cronNameRole("/cron-task/edit/:id"), found, noBlacklist,
				cronNameAccount(model.StatusEnable), cronNameRole("/cron-task"))
			checkRecordRejection(mt.T, CronTaskUpdateHandler(store), cronUpdatePath, uid, body, 403, 403)
			require.Len(mt, mt.GetAllStartedEvents(), 6)
			for _, event := range mt.GetAllStartedEvents() {
				require.Equal(mt, "find", event.CommandName)
			}
			for _, tc := range []struct {
				read, write bson.D
				code        int
			}{
				{failure, nil, 500},
				{mtest.CreateCursorResponse(0, "test.cron_task", mtest.FirstBatch), nil, 409},
				{changed, nil, 409},
				{found, failure, 500},
				{found, mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0}, bson.E{Key: "nModified", Value: 0}), 409},
				{found, mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}, bson.E{Key: "nModified", Value: 0}), 409},
			} {
				mt.ClearEvents()
				mt.AddMockResponses(cronNameAccount(model.StatusEnable), cronNameRole("/cron-task/edit/:id"), tc.read)
				if tc.write != nil {
					mt.AddMockResponses(noBlacklist, cronNameAccount(model.StatusEnable), cronNameRole("/cron-task/edit/:id"), tc.write)
				}
				checkRecordRejection(mt.T, CronTaskUpdateHandler(store), cronUpdatePath, uid, body, 200, tc.code)
				events := mt.GetAllStartedEvents()
				if tc.write == nil {
					require.Len(mt, events, 3)
					continue
				}
				require.Len(mt, events, 7)
				require.Equal(mt, "blacklist_config", events[3].Command.Lookup("find").StringValue())
				require.Equal(mt, "update", events[6].CommandName)
				op := events[6].Command.Lookup("updates", "0").Document()
				filter := op.Lookup("q").Document()
				require.Equal(mt, id, filter.Lookup("_id").ObjectID())
				require.Equal(mt, "existing", filter.Lookup("cron_task_id").StringValue())
				require.Equal(mt, "scan", filter.Lookup("task_type").StringValue())
				require.Equal(mt, status, filter.Lookup("$expr", "$eq", "1", "$literal", "status").StringValue())
				require.True(mt, op.Lookup("upsert").Type == 0 || !op.Lookup("upsert").Boolean())
				set := op.Lookup("u", "$set").Document()
				require.Equal(mt, "renamed", set.Lookup("name").StringValue())
				require.Zero(mt, set.Lookup("status").Type)
				require.NotZero(mt, set.Lookup("update_time").DateTime())
			}
		}
	})
}
