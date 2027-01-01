package handler

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"cscan/api/internal/handler/report"
	"cscan/api/internal/middleware"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestTaskReportBrowserMongo(t *testing.T) {
	if os.Getenv("CSCAN_TEST_WEB_UI") != "1" {
		t.Skip("requires production UI build and Chromium")
	}
	s := isolatedConsoleDB(t)
	db := s.MongoDB
	s.RoleModel = model.NewRoleModel(db)
	ctx := t.Context()
	user, id := primitive.NewObjectID(), primitive.NewObjectID()
	_, err := db.Collection(model.UserCollection).InsertOne(ctx, model.User{
		Id: user, Role: "reviewer", Status: model.StatusEnable,
	})
	require.NoError(t, err)
	require.NoError(t, s.RoleModel.Insert(ctx, &model.Role{Name: "reviewer", MenuPaths: []string{"/task", "/report"}}))

	start := time.Now().UTC().Truncate(time.Millisecond)
	end := start.Add(time.Minute)
	_, err = db.Collection("maintask").InsertMany(ctx, []any{
		model.MainTask{Id: id, TaskId: "log-a", Name: "样例任务", Target: "first.invalid",
			CreateTime: start, StartTime: &start, EndTime: &end, Status: "SUCCESS", DispatchGeneration: "one",
			ScanSummary: &model.TaskScanSummary{Complete: true, Outcome: "SUCCESS", Assets: 1, Vulnerabilities: 1,
				VulnerabilityConclusion: model.VulnerabilityConclusionFindings}},
		model.MainTask{Id: primitive.NewObjectID(), TaskId: "log-b", Name: "样例任务", Target: "next.invalid",
			CreateTime: end, Status: "STARTED"},
	})
	require.NoError(t, err)
	_, err = db.Collection("asset").InsertOne(ctx, bson.M{
		"taskId": id.Hex(), "authority": "first.invalid", "create_time": start,
	})
	require.NoError(t, err)
	_, err = db.Collection("vul").InsertOne(ctx, bson.M{
		"task_id": id.Hex(), "authority": "first.invalid", "severity": "high", "create_time": start,
	})
	require.NoError(t, err)
	_, err = db.Collection("dirscan_result").InsertOne(ctx, bson.M{
		"main_task_id": id.Hex(), "authority": "first.invalid", "path": "/sample", "status_code": 200, "create_time": start,
	})
	require.NoError(t, err)
	require.NoError(t, model.CaptureTaskReportEvidence(ctx, db, id.Hex(), "one"))

	mux := http.NewServeMux()
	for path, handler := range map[string]http.HandlerFunc{
		"history": report.ReportHistoryHandler(s),
		"detail":  report.ReportDetailHandler(s),
		"export":  report.ReportExportHandler(s),
	} {
		mux.HandleFunc("POST /api/v1/report/"+path, func(w http.ResponseWriter, r *http.Request) {
			handler(w, r.WithContext(context.WithValue(r.Context(), middleware.UserIdKey, user.Hex())))
		})
	}
	runConsoleBrowser(t, mux, "/report", "task-report.mjs")
	versions, total, err := model.NewReportVersionModel(db, user.Hex()).History(ctx, "", "", 1, 10)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, id.Hex(), versions[0].TaskID)
	require.Equal(t, "execution", versions[0].Source)
}
