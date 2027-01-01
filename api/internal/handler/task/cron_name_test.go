package task

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

const cronNamePath = "/api/v1/task/cron/rename"

func cronNameMock(mt *mtest.T) *svc.ServiceContext {
	mt.Helper()
	mt.AddMockResponses(mtest.CreateSuccessResponse())
	s := &svc.ServiceContext{
		MongoDB: mt.DB, CronTaskModel: model.NewCronTaskModel(mt.DB),
		UserModel: model.NewUserModel(mt.DB), RoleModel: model.NewRoleModel(mt.DB),
	}
	mt.ClearMockResponses()
	mt.ClearEvents()
	return s
}

func requestCronName(mt *mtest.T, s *svc.ServiceContext, uid, body string, httpStatus, code int) {
	mt.Helper()
	ctx := context.WithValue(mt.Context(), middleware.UserIdKey, uid)
	// A role from an earlier session cannot replace a fresh account lookup.
	ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, cronNamePath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	CronTaskRenameHandler(s)(w, req)
	require.Equal(mt, httpStatus, w.Code, w.Body.String())
	var resp types.BaseResp
	require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Equal(mt, code, resp.Code, resp.Msg)
	require.NotEmpty(mt, resp.Msg)
	require.NotContains(mt, resp.Msg, "private database error")
}

func cronNameAccount(status string) bson.D {
	return mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch,
		bson.D{{Key: "status", Value: status}, {Key: "role", Value: "reviewer"}})
}

func cronNameRole(paths ...string) bson.D {
	return mtest.CreateCursorResponse(0, "test.role", mtest.FirstBatch,
		bson.D{{Key: "name", Value: "reviewer"}, {Key: "menu_paths", Value: paths}})
}

func TestCronNameAccess(t *testing.T) {
	require.Equal(t, "task:update", string(middleware.RouteToScope(cronNamePath)))
	require.True(t, middleware.ScopeAllowed([]string{"task:update"}, cronNamePath))
	for _, scope := range []string{"task:read", "task:create", "task:delete", "asset:update"} {
		require.False(t, middleware.ScopeAllowed([]string{scope}, cronNamePath), scope)
	}
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	uid := primitive.NewObjectID().Hex()
	enabled := cronNameAccount(model.StatusEnable)
	failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private database error"})
	for _, tc := range []struct {
		name  string
		user  string
		code  int
		reads []bson.D
	}{
		{"anonymous", "", 403, nil},
		{"missing account", uid, 403, []bson.D{mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch)}},
		{"disabled account", uid, 403, []bson.D{cronNameAccount(model.StatusDisable)}},
		{"account unavailable", uid, 500, []bson.D{failure}},
		{"missing role", uid, 403, []bson.D{enabled, mtest.CreateCursorResponse(0, "test.role", mtest.FirstBatch)}},
		{"role unavailable", uid, 500, []bson.D{enabled, failure}},
		{"empty menu", uid, 403, []bson.D{enabled, cronNameRole()}},
		{"other edit or create permission", uid, 403, []bson.D{enabled, cronNameRole("/task/edit/:id", "/cron-task", "/cron-task/create")}},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			s := cronNameMock(mt)
			mt.AddMockResponses(tc.reads...)
			body := `{"id":"fixture","name":"renamed","nameRevision":"` + strings.Repeat("a", 64) + `"}`
			requestCronName(mt, s, tc.user, body, tc.code, tc.code)
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, len(tc.reads))
			for i, event := range events {
				require.Equal(mt, "find", event.CommandName)
				require.Equal(mt, []string{"user", "role"}[i], event.Command.Lookup("find").StringValue())
			}
			if len(events) == 2 {
				require.Equal(mt, "reviewer", events[1].Command.Lookup("filter", "name").StringValue())
			}
		})
	}
}

func TestCronNameRequestValidation(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("reject malformed or unrelated fields before record lookup", func(mt *mtest.T) {
		s := cronNameMock(mt)
		uid := primitive.NewObjectID().Hex()
		revision := strings.Repeat("a", 64)
		valid := `{"id":"fixture","name":"new","nameRevision":"` + revision + `"}`
		for _, body := range []string{
			`{`, `{}`, `{"id":"fixture","name":"new"}`, valid + ` {}`,
			strings.Replace(valid, "fixture", " fixture ", 1),
			strings.Replace(valid, "fixture", "", 1),
			strings.Replace(valid, "new", " 　 ", 1),
			strings.Replace(valid, `"new"`, "null", 1),
			strings.Replace(valid, revision, "1234", 1),
			strings.Replace(valid, revision, strings.Repeat("z", 64), 1),
			strings.Replace(valid, revision, strings.ToUpper(revision), 1),
			strings.TrimSuffix(valid, "}") + `,"status":"disable"}`,
			strings.TrimSuffix(valid, "}") + `,"id":"other"}`,
			strings.TrimSuffix(valid, "}") + `,"name":"new"}`,
			strings.TrimSuffix(valid, "}") + `,"Name":"other"}`,
			strings.TrimSuffix(valid, "}") + `,"NAMEREVISION":"` + revision + `"}`,
			strings.TrimSuffix(valid, "}") + `,"n\u0061me":"other"}`,
			strings.TrimSuffix(valid, "}") + `,"\u0069d":"other"}`,
		} {
			mt.ClearEvents()
			mt.AddMockResponses(cronNameAccount(model.StatusEnable), cronNameRole("/cron-task/edit/:id"))
			requestCronName(mt, s, uid, body, http.StatusOK, 400)
			require.Len(mt, mt.GetAllStartedEvents(), 2, body)
		}
		mt.ClearEvents()
		mt.AddMockResponses(cronNameAccount(model.StatusEnable), cronNameRole("/cron-task/edit/:id"))
		s.CronTaskModel = nil
		requestCronName(mt, s, uid, valid, http.StatusOK, 500)
		require.Len(mt, mt.GetAllStartedEvents(), 2)
	})
}

func TestCronNameVersionedUpdate(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	uid := primitive.NewObjectID().Hex()
	record := model.CronTask{
		Id: primitive.NewObjectID(), CronTaskId: "fixture", TaskType: "scan", Status: "disable",
		Name: "原名称", UpdateTime: time.Date(2024, 3, 2, 10, 0, 0, 0, time.UTC),
	}
	found := func(r model.CronTask) bson.D {
		return mtest.CreateCursorResponse(0, "test.cron_task", mtest.FirstBatch, bson.D{
			{Key: "_id", Value: r.Id}, {Key: "cron_task_id", Value: r.CronTaskId},
			{Key: "name", Value: r.Name}, {Key: "status", Value: r.Status},
			{Key: "task_type", Value: r.TaskType}, {Key: "update_time", Value: r.UpdateTime},
		})
	}
	write := func(matched, modified int) bson.D {
		return mtest.CreateSuccessResponse(bson.E{Key: "n", Value: matched}, bson.E{Key: "nModified", Value: modified})
	}
	failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private database error"})
	changed, replaced := record, record
	changed.UpdateTime = changed.UpdateTime.Add(time.Millisecond)
	replaced.Id = primitive.NewObjectID()
	invalidStatus, invalidType := record, record
	invalidStatus.Status = "unknown"
	invalidType.TaskType = "unknown"
	require.Empty(t, invalidStatus.NameRevision())
	require.Empty(t, invalidType.NameRevision())
	for _, tc := range []struct {
		name  string
		next  string
		read  bson.D
		write bson.D
		code  int
	}{
		{"read failed", "新名称", failure, nil, 500},
		{"deleted", "新名称", mtest.CreateCursorResponse(0, "test.cron_task", mtest.FirstBatch), nil, 409},
		{"stale revision", "新名称", found(changed), nil, 409},
		{"replaced record", "新名称", found(replaced), nil, 409},
		{"invalid status", "新名称", found(invalidStatus), nil, 409},
		{"invalid record type", "新名称", found(invalidType), nil, 409},
		{"unchanged name", " 原名称 ", found(record), nil, 409},
		{"lost concurrent update", "新名称", found(record), write(0, 0), 409},
		{"matched without modification", "新名称", found(record), write(1, 0), 409},
		{"write failed", "新名称", found(record), failure, 500},
		{"only the name and timestamp change", "　新名称 ", found(record), write(1, 1), 0},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			s := cronNameMock(mt)
			mt.AddMockResponses(cronNameAccount(model.StatusEnable), cronNameRole("/cron-task/edit/:id"), tc.read)
			if tc.write != nil {
				mt.AddMockResponses(tc.write)
			}
			body, err := json.Marshal(cronNameRequest{ID: record.CronTaskId, Name: tc.next, NameRevision: record.NameRevision()})
			require.NoError(mt, err)
			requestCronName(mt, s, uid, string(body), http.StatusOK, tc.code)
			events := mt.GetAllStartedEvents()
			require.GreaterOrEqual(mt, len(events), 3)
			require.Equal(mt, "find", events[2].CommandName)
			query := events[2].Command
			require.Equal(mt, "cron_task", query.Lookup("find").StringValue())
			require.Equal(mt, record.CronTaskId, query.Lookup("filter", "cron_task_id").StringValue())
			projection := query.Lookup("projection").Document()
			fields, err := projection.Elements()
			require.NoError(mt, err)
			require.Len(mt, fields, 6)
			for _, key := range []string{"_id", "cron_task_id", "task_type", "status", "name", "update_time"} {
				require.EqualValues(mt, 1, projection.Lookup(key).AsInt64(), key)
			}
			if tc.write == nil {
				require.Len(mt, events, 3)
				return
			}
			require.Len(mt, events, 4)
			require.Equal(mt, "update", events[3].CommandName)
			command := events[3].Command
			require.Equal(mt, "cron_task", command.Lookup("update").StringValue())
			ops, err := command.Lookup("updates").Array().Values()
			require.NoError(mt, err)
			require.Len(mt, ops, 1)
			op := ops[0].Document()
			for _, flag := range []string{"upsert", "multi"} {
				require.True(mt, op.Lookup(flag).Type == 0 || !op.Lookup(flag).Boolean(), flag)
			}
			filter := op.Lookup("q").Document()
			require.Equal(mt, bson.TypeEmbeddedDocument, filter.Lookup("$expr").Type)
			require.Equal(mt, record.Id, filter.Lookup("_id").ObjectID())
			require.Equal(mt, record.CronTaskId, filter.Lookup("cron_task_id").StringValue())
			require.Equal(mt, record.TaskType, filter.Lookup("task_type").StringValue())
			require.Equal(mt, record.Name, filter.Lookup("name").StringValue())
			require.Equal(mt, record.Status, filter.Lookup("status").StringValue())
			require.True(mt, record.UpdateTime.Equal(filter.Lookup("update_time").Time()))
			operators, err := op.Lookup("u").Document().Elements()
			require.NoError(mt, err)
			require.Len(mt, operators, 1)
			set := op.Lookup("u", "$set").Document()
			updated, err := set.Elements()
			require.NoError(mt, err)
			require.Len(mt, updated, 2)
			require.Equal(mt, "新名称", set.Lookup("name").StringValue())
			require.NotZero(mt, set.Lookup("update_time").DateTime())
		})
	}
}
