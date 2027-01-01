package task

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

const draftUpdatePath = "/api/v1/task/update"

func requestDraftRename(mt *mtest.T, s *svc.ServiceContext, uid string, id primitive.ObjectID, httpCode, code int) {
	mt.Helper()
	ctx := context.WithValue(mt.Context(), middleware.UserIdKey, uid)
	// A stale session role cannot replace the current database role.
	ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
	body := `{"id":"` + id.Hex() + `","name":"renamed","tags":[],"draftRevision":0}`
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, draftUpdatePath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	MainTaskUpdateHandler(s)(w, req)
	require.Equal(mt, httpCode, w.Code, w.Body.String())
	var resp types.BaseResp
	require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Equal(mt, code, resp.Code, resp.Msg)
	require.NotEmpty(mt, resp.Msg)
}

func TestMainTaskUpdateAccess(t *testing.T) {
	require.False(t, middleware.ScopeAllowed([]string{"task:read"}, draftUpdatePath))
	require.True(t, middleware.ScopeAllowed([]string{"task:update"}, draftUpdatePath))
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("deny before draft lookup", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB, UserModel: model.NewUserModel(mt.DB), RoleModel: model.NewRoleModel(mt.DB)}
		uid := primitive.NewObjectID().Hex()
		account := func(status string) bson.D {
			return mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch,
				bson.D{{Key: "status", Value: status}, {Key: "role", Value: "reviewer"}})
		}
		enabled := account(model.StatusEnable)
		noEdit := mtest.CreateCursorResponse(0, "test.role", mtest.FirstBatch,
			bson.D{{Key: "name", Value: "reviewer"}, {Key: "menu_paths", Value: bson.A{"/task", "/task/create"}}})
		failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "read failure"})
		for _, tc := range []struct {
			userID string
			code   int
			reads  []bson.D
		}{
			{"", 403, nil},
			{uid, 500, []bson.D{failure}},
			{uid, 403, []bson.D{mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch)}},
			{uid, 403, []bson.D{account(model.StatusDisable)}},
			{uid, 500, []bson.D{enabled, failure}},
			{uid, 403, []bson.D{enabled, mtest.CreateCursorResponse(0, "test.role", mtest.FirstBatch)}},
			{uid, 403, []bson.D{enabled, noEdit}},
		} {
			mt.ClearEvents()
			mt.AddMockResponses(tc.reads...)
			requestDraftRename(mt, s, tc.userID, primitive.NewObjectID(), tc.code, tc.code)
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, len(tc.reads))
			for _, event := range events {
				require.Equal(mt, "find", event.CommandName)
			}
			if len(events) == 2 {
				require.Equal(mt, "reviewer", events[1].Command.Lookup("filter", "name").StringValue())
			}
		}
	})
}

func TestDraftUpdateRequiresOriginalRevision(t *testing.T) {
	t.Run("preserve the supplied version and omitted tags", func(t *testing.T) {
		body := `{"id":"` + primitive.NewObjectID().Hex() + `","name":"原名","draftRevision":17}`
		r := httptest.NewRequest(http.MethodPost, draftUpdatePath, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		var req types.MainTaskUpdateReq
		require.True(t, readRecordRequest(httptest.NewRecorder(), r, &req))
		require.NotNil(t, req.DraftRevision)
		require.EqualValues(t, 17, *req.DraftRevision)
		require.Nil(t, req.Tags)
	})
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("missing or ambiguous revision never reaches the record", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB, UserModel: model.NewUserModel(mt.DB), RoleModel: model.NewRoleModel(mt.DB)}
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s.GetMainTaskModel()
		mt.ClearMockResponses()
		uid, id := primitive.NewObjectID().Hex(), primitive.NewObjectID().Hex()
		for _, tc := range []struct {
			suffix string
			code   int
		}{
			{"", 409},
			{`,"draftRevision":null`, 400},
			{`,"draftRevision":"0"`, 400},
			{`,"draftRevision":-1`, 400},
			{`,"draftRevision":0.5`, 400},
			{`,"draftRevision":1,"draftRevision":0`, 400},
			{`,"draftRevision":0,"draft_revision":1`, 400},
			{`,"draftRevision":0,"id":"another"`, 400},
			{`,"draftRevision":0,"editRevision":"other"`, 400},
		} {
			mt.ClearEvents()
			mt.AddMockResponses(cronNameAccount(model.StatusEnable), cronNameRole("/task/edit/:id"))
			body := `{"id":"` + id + `","name":"renamed"` + tc.suffix + `}`
			checkRecordRejection(mt.T, MainTaskUpdateHandler(s), draftUpdatePath, uid, body, 200, tc.code)
			require.Len(mt, mt.GetAllStartedEvents(), 2, tc.suffix)
		}
	})
}

func TestMainTaskUpdateDraftGuard(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("save checks both status and archive flag atomically", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB, UserModel: model.NewUserModel(mt.DB), RoleModel: model.NewRoleModel(mt.DB)}
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s.GetMainTaskModel()
		mt.ClearMockResponses()
		uid, id := primitive.NewObjectID(), primitive.NewObjectID()
		account := mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch,
			bson.D{{Key: "_id", Value: uid}, {Key: "status", Value: model.StatusEnable}})
		role := mtest.CreateCursorResponse(0, "test.role", mtest.FirstBatch,
			bson.D{{Key: "name", Value: model.RoleUser}, {Key: "menu_paths", Value: bson.A{"/task/edit/:id"}}})
		write := func(matched, modified int) bson.D {
			return mtest.CreateSuccessResponse(bson.E{Key: "n", Value: matched}, bson.E{Key: "nModified", Value: modified})
		}
		for _, tc := range []struct {
			status   string
			archived bool
			write    bson.D
			code     int
		}{
			{"", false, nil, 409},
			{"UNKNOWN", false, nil, 409},
			{"SUCCESS", false, nil, 409},
			{"CREATED", true, nil, 409},
			{"CREATED", false, write(0, 0), 409},
			{"CREATED", false, mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "write failure"}), 500},
			{"CREATED", false, write(1, 0), 409},
			{"CREATED", false, write(1, 1), 0},
		} {
			mt.ClearEvents()
			doc := bson.D{{Key: "_id", Value: id}, {Key: "status", Value: tc.status}, {Key: "archived", Value: tc.archived}}
			mt.AddMockResponses(account, role, mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, doc))
			if tc.write != nil {
				mt.AddMockResponses(tc.write)
			}
			requestDraftRename(mt, s, uid.Hex(), id, http.StatusOK, tc.code)
			events := mt.GetAllStartedEvents()
			require.Equal(mt, model.RoleUser, events[1].Command.Lookup("filter", "name").StringValue())
			require.Equal(mt, "find", events[2].CommandName)
			if tc.write == nil {
				require.Len(mt, events, 3)
				continue
			}
			require.Len(mt, events, 4)
			require.Equal(mt, "update", events[3].CommandName)
			op := events[3].Command.Lookup("updates", "0").Document()
			require.Equal(mt, id, op.Lookup("q", "_id").ObjectID())
			require.Equal(mt, "CREATED", op.Lookup("q", "status").StringValue())
			require.True(mt, op.Lookup("q", "archived", "$ne").Boolean())
			set := op.Lookup("u", "$set").Document()
			require.Equal(mt, "renamed", set.Lookup("name").StringValue())
			require.NotZero(mt, set.Lookup("update_time").DateTime())
			require.Zero(mt, set.Lookup("status").Type)
			require.Zero(mt, set.Lookup("archived").Type)
			tags, err := set.Lookup("tags").Array().Values()
			require.NoError(mt, err)
			require.Empty(mt, tags)
		}
	})
}
