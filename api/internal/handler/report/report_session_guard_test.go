package report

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
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestReportSessionRecheckMongo(t *testing.T) {
	ctx, db := t.Context(), testdb.Open(t)
	s := &svc.ServiceContext{MongoDB: db, UserModel: model.NewUserModel(db), RoleModel: model.NewRoleModel(db)}
	owner := primitive.NewObjectID()
	users := db.Collection(model.UserCollection)
	_, err := users.InsertOne(ctx, bson.M{"_id": owner, "status": model.StatusEnable, "role": "reviewer"})
	require.NoError(t, err)
	// Both roles grant report access. A role change still invalidates the earlier session.
	for _, role := range []string{"reviewer", "auditor"} {
		require.NoError(t, s.RoleModel.Insert(ctx, &model.Role{Name: role, MenuPaths: []string{"/report"}}))
	}

	// Use only saved documents. The periodic preview reads an existing version.
	store := model.NewReportVersionModel(db, owner.Hex())
	const generated = "2026-12-24 16:30:00"
	task := model.ReportVersion{
		ID: primitive.NewObjectID(), Kind: "task", Source: "current", GeneratedAt: generated,
		TaskID: primitive.NewObjectID().Hex(), TaskName: "saved-report-fixture", Status: model.TaskStatusSuccess,
	}
	require.NoError(t, store.Insert(ctx, task, &types.ReportData{
		ReportVersionInfo: types.ReportVersionInfo{VersionId: task.ID.Hex(), Source: task.Source, GeneratedAt: generated},
		TaskId:            task.TaskID, TaskName: task.TaskName, Status: task.Status,
	}))
	period := model.ReportVersion{
		ID: primitive.NewObjectID(), Kind: "periodic", Source: "current", GeneratedAt: generated,
		Period: "daily", Start: "2026-12-23", End: "2026-12-23",
	}
	require.NoError(t, store.Insert(ctx, period, &types.ReportPeriodicData{
		ReportVersionInfo: types.ReportVersionInfo{VersionId: period.ID.Hex(), Source: period.Source, GeneratedAt: generated},
		Period:            period.Period, Start: period.Start, End: period.End,
	}))
	taskBody := `{"versionId":"` + task.ID.Hex() + `"}`
	periodBody := `{"versionId":"` + period.ID.Hex() + `"}`
	routes := []struct {
		path, body string
		handler    http.HandlerFunc
	}{
		{"history", "{}", ReportHistoryHandler(s)},
		{"cert-alerts", "{}", ReportCertAlertsHandler(s)},
		{"detail", taskBody, ReportDetailHandler(s)},
		{"export", taskBody, ReportExportHandler(s)},
		{"periodic/generate", periodBody, ReportPeriodicGenerateHandler(s)},
		{"periodic/export", periodBody, ReportPeriodicExportHandler(s)},
	}
	check := func(t *testing.T, session context.Context, status int) {
		t.Helper()
		for _, route := range routes {
			t.Run(route.path, func(t *testing.T) {
				req := httptest.NewRequestWithContext(session, http.MethodPost, "/api/v1/report/"+route.path, strings.NewReader(route.body))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				route.handler(w, req)
				require.Equal(t, status, w.Code)
				require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
				if status == http.StatusOK && strings.HasSuffix(route.path, "export") {
					require.Contains(t, w.Header().Get("Content-Disposition"), "attachment")
					require.Contains(t, w.Header().Get("Content-Type"), "spreadsheetml.sheet")
					require.NotEmpty(t, w.Body.Bytes())
					return
				}
				require.Empty(t, w.Header().Get("Content-Disposition"))
				require.Contains(t, w.Header().Get("Content-Type"), "application/json")
				require.NotContains(t, w.Body.String(), "private-profile")
				var result struct{ Code *int }
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
				require.NotNil(t, result.Code)
				if status == http.StatusForbidden {
					require.Equal(t, http.StatusForbidden, *result.Code)
					for _, private := range []string{task.TaskName, task.ID.Hex(), period.ID.Hex(), owner.Hex()} {
						require.NotContains(t, w.Body.String(), private)
					}
					return
				}
				require.Zero(t, *result.Code)
			})
		}
	}
	direct := context.WithValue(ctx, middleware.UserIdKey, owner.Hex())
	session := func(role string, version int64) context.Context {
		withRole := context.WithValue(direct, middleware.RoleKey, role)
		return context.WithValue(withRole, middleware.ContextKey("sessionVersion"), version)
	}
	t.Run("legacy direct call", func(t *testing.T) {
		check(t, direct, http.StatusOK)
	})
	_, err = users.UpdateByID(ctx, owner, bson.M{"$set": bson.M{"session_version": int64(8)}})
	require.NoError(t, err)
	t.Run("revoked version", func(t *testing.T) {
		check(t, session("reviewer", 7), http.StatusForbidden)
	})
	t.Run("revoked initial version", func(t *testing.T) {
		check(t, session("reviewer", 0), http.StatusForbidden)
	})
	t.Run("changed role", func(t *testing.T) {
		check(t, session("auditor", 8), http.StatusForbidden)
	})
	_, err = users.UpdateByID(ctx, owner, bson.M{"$set": bson.M{
		"password": bson.M{"value": "private-profile"}, "email": bson.A{"private-profile"},
		"avatar": bson.M{"url": "private-profile"}, "phone": bson.A{"private-profile"},
	}})
	require.NoError(t, err)
	t.Run("current session with unrelated malformed profile", func(t *testing.T) {
		check(t, session("reviewer", 8), http.StatusOK)
	})
	count, err := db.Collection("report_versions.files").CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
}
