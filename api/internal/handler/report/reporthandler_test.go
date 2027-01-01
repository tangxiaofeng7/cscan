package report

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestReportExportStatus(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("route scopes, current role, required version and not found", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB, UserModel: model.NewUserModel(mt.DB), RoleModel: model.NewRoleModel(mt.DB)}
		userID := primitive.NewObjectID()
		user := mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch, bson.D{
			{Key: "_id", Value: userID}, {Key: "role", Value: "analyst"}, {Key: "status", Value: model.StatusEnable},
		})
		role := func(menu string) bson.D {
			return mtest.CreateCursorResponse(0, "test.role", mtest.FirstBatch, bson.D{
				{Key: "name", Value: "analyst"}, {Key: "menu_paths", Value: bson.A{menu}},
			})
		}
		for _, handler := range []http.HandlerFunc{ReportExportHandler(s), ReportPeriodicExportHandler(s)} {
			for _, tc := range []struct {
				menu, body string
				status     int
			}{
				{"/task", "{}", 403},
				{"/report", "{", 400},
				{"/report", "{}", 400},
				{"/report", `{"versionId":"000000000000000000000000"}`, 400},
				{"/report", `{"versionId":"65b0a66b8f0012ed03827afe"}`, 404},
			} {
				mt.AddMockResponses(user, role(tc.menu))
				if tc.status == 404 {
					mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.report_versions.files", mtest.FirstBatch))
				}
				ctx := context.WithValue(mt.Context(), middleware.UserIdKey, userID.Hex())
				req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", strings.NewReader(tc.body))
				rec := httptest.NewRecorder()
				handler(rec, req)
				require.Equal(mt, tc.status, rec.Code)
				require.Equal(mt, "application/json", rec.Header().Get("Content-Type"))
				require.Empty(mt, rec.Header().Get("Content-Disposition"))
				var result types.BaseResp
				require.NoError(mt, json.Unmarshal(rec.Body.Bytes(), &result))
				require.Equal(mt, tc.status, result.Code)
			}
		}
	})
}

func TestReportExportFileHeaders(t *testing.T) {
	ok := httptest.NewRecorder()
	writeExport(ok, []byte("file"), "report.xlsx", nil)
	require.Equal(t, 200, ok.Code)
	require.Contains(t, ok.Header().Get("Content-Type"), "spreadsheetml.sheet")
	require.Contains(t, ok.Header().Get("Content-Disposition"), "attachment")
	for _, err := range []error{nil, errors.New("private database details")} {
		rec := httptest.NewRecorder()
		writeExport(rec, nil, "report.xlsx", err)
		require.Equal(t, 500, rec.Code)
		require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		require.NotContains(t, rec.Body.String(), "private database details")
		require.Empty(t, rec.Header().Get("Content-Disposition"))
	}
}

func TestReportFailsClosedOnUnreadableRecord(t *testing.T) {
	db := testdb.Open(t)
	service := &svc.ServiceContext{MongoDB: db, UserModel: model.NewUserModel(db), RoleModel: model.NewRoleModel(db)}
	userID, versionID := primitive.NewObjectID(), primitive.NewObjectID()
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, userID.Hex())
	_, err := db.Collection(model.UserCollection).InsertOne(ctx, model.User{
		Id: userID, Role: "analyst", Status: model.StatusEnable,
	})
	require.NoError(t, err)
	require.NoError(t, service.RoleModel.Insert(ctx, &model.Role{Name: "analyst", MenuPaths: []string{"/report"}}))
	// Both handlers must fail closed on a corrupt saved version after authenticating its owner.
	_, err = db.Collection("report_versions.files").InsertOne(ctx, bson.M{
		"_id": versionID, "metadata": bson.M{
			"owner": userID.Hex(), "kind": "task", "version_id": versionID, "asset_count": "internal-only",
		},
	})
	require.NoError(t, err)
	for _, handler := range []http.HandlerFunc{ReportDetailHandler(service), ReportExportHandler(service)} {
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", strings.NewReader(`{"versionId":"`+versionID.Hex()+`"}`))
		w := httptest.NewRecorder()
		handler(w, req)
		require.Empty(t, w.Header().Get("Content-Disposition"))
		var result types.BaseResp
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, http.StatusConflict, result.Code)
		require.NotEmpty(t, result.Msg)
		for _, private := range []string{"internal-only", "asset_count", "decode", "cannot"} {
			require.NotContains(t, w.Body.String(), private)
		}
	}
}

func TestReportIndexUsesCurrentMenuGrants(t *testing.T) {
	db := testdb.Open(t)
	s := &svc.ServiceContext{MongoDB: db, UserModel: model.NewUserModel(db), RoleModel: model.NewRoleModel(db)}
	user, task := primitive.NewObjectID(), primitive.NewObjectID()
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, user.Hex())
	_, err := db.Collection(model.UserCollection).InsertOne(ctx, model.User{
		Id: user, Role: "reviewer", Status: model.StatusEnable,
	})
	require.NoError(t, err)
	require.NoError(t, s.RoleModel.Insert(ctx, &model.Role{Name: "reviewer", MenuPaths: []string{"/report"}}))
	_, err = db.Collection("maintask").InsertOne(ctx, model.MainTask{
		Id: task, Name: "internal", Status: "STARTED", Config: "never-return", Target: "example.test",
	})
	require.NoError(t, err)
	handler := ReportHistoryHandler(s)
	request := func(ctx context.Context, status int, body string) string {
		t.Helper()
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequestWithContext(ctx, http.MethodPost, "/", strings.NewReader(body)))
		require.Equal(t, status, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.NotContains(t, w.Body.String(), "never-return")
		return w.Body.String()
	}
	grant := func(paths ...string) {
		t.Helper()
		_, err := db.Collection(model.RoleCollection).UpdateOne(ctx, bson.M{"name": "reviewer"}, bson.M{"$set": bson.M{"menu_paths": paths}})
		require.NoError(t, err)
	}
	const body = `{"byTask":true,"kind":"task","includeTasks":true,"scope":"tasks"}`
	const personal = `{"code":0,"msg":"success","scope":"saved","list":[],"total":0}`
	require.JSONEq(t, personal, request(ctx, http.StatusOK, body))
	grant("/report", "/task")
	active := request(ctx, http.StatusOK, body)
	require.Contains(t, active, `"scope":"tasks"`)
	require.Contains(t, active, task.Hex())
	require.Contains(t, active, "internal")
	require.JSONEq(t, `{"code":0,"msg":"success","list":[],"total":0}`, request(ctx, http.StatusOK, "{}"))
	require.JSONEq(t, personal, request(context.WithValue(ctx, middleware.TokenIdKey, "reports-only"), http.StatusOK, body))
	grant("/report")
	require.JSONEq(t, personal, request(ctx, http.StatusOK, body))
	grant("/task")
	require.NotContains(t, request(ctx, http.StatusForbidden, body), "internal")
}
