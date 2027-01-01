package handler

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestReportSelectionMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: "reportreader", MenuPaths: []string{"/report"}}))
	_, owner := a.account(t, "report-owner", "reportreader")
	_, other := a.account(t, "report-other", "reportreader")
	task := model.MainTask{Name: "synthetic report", TaskId: "history-fixture"}
	require.NoError(t, a.s.GetMainTaskModel().Insert(ctx, &task))
	require.NoError(t, a.s.GetMainTaskModel().Update(ctx, task.Id.Hex(), bson.M{"status": model.TaskStatusSuccess}))
	files := a.s.MongoDB.Collection("report_versions.files")
	count := func(t *testing.T) int64 {
		t.Helper()
		n, err := files.CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		return n
	}
	call := func(t *testing.T, token, route, query, body string, code int, out any) {
		t.Helper()
		path := "/api/v1/report/" + route
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, path+query, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.ContentLength = -1
		w := httptest.NewRecorder()
		a.app.Serve(w, r)
		require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		download := strings.HasSuffix(route, "export")
		if code == 0 && download {
			require.Equal(t, http.StatusOK, w.Code)
			require.Contains(t, w.Header().Get("Content-Disposition"), "attachment")
			require.Contains(t, w.Header().Get("Content-Type"), "spreadsheetml.sheet")
			book, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
			require.NoError(t, err)
			workbook, err := book.Open("xl/workbook.xml")
			require.NoError(t, err)
			require.NoError(t, workbook.Close())
			t.Logf("POST %s http=%d workbook=valid", path, w.Code)
			return
		}
		status := http.StatusOK
		if download {
			status = code
		}
		require.Equal(t, status, w.Code)
		require.Empty(t, w.Header().Get("Content-Disposition"))
		require.Contains(t, w.Header().Get("Content-Type"), "application/json")
		var result struct{ Code *int }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.NotNil(t, result.Code)
		require.Equal(t, code, *result.Code)
		if code != 0 {
			require.NotContains(t, w.Body.String(), "private-fixture")
			require.NotContains(t, w.Body.String(), "synthetic report")
			require.NotContains(t, w.Body.String(), task.Id.Hex())
		}
		if out != nil {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), out))
		}
		t.Logf("POST %s http=%d business=%d", path, w.Code, *result.Code)
	}
	var detail types.ReportDetailResp
	taskBody := `{"taskId":"` + task.Id.Hex() + `"}`
	call(t, owner, "detail", "", taskBody, 0, &detail)
	require.NotNil(t, detail.Data)
	require.NotEmpty(t, detail.Data.VersionId)
	taskVersion := `{"versionId":"` + detail.Data.VersionId + `"}`
	var period types.ReportPeriodicGenerateResp
	periodBody := `{"period":"daily","end":"2024-02-10"}`
	call(t, owner, "periodic/generate", "", periodBody, 0, &period)
	require.NotNil(t, period.Data)
	require.NotEmpty(t, period.Data.VersionId)
	periodVersion := `{"versionId":"` + period.Data.VersionId + `"}`
	require.EqualValues(t, 2, count(t))
	for _, tc := range []struct{ path, valid, conflict string }{
		{"history", `{"page":1,"pageSize":10}`, `"page":2`},
		{"detail", taskVersion, `"version\u0049d":"private-fixture"`},
		{"export", taskVersion, `"versionId":"private-fixture"`},
		{"periodic/generate", periodVersion, `"versionId":"private-fixture"`},
		{"periodic/export", periodVersion, `"VersionId":"private-fixture"`},
		{"cert-alerts", "{}", `"owner":"private-fixture"`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			call(t, owner, tc.path, "", tc.valid, 0, nil)
			if strings.Contains(tc.valid, "versionId") {
				call(t, other, tc.path, "", tc.valid, 404, nil)
			}
			ambiguous := "{" + tc.conflict
			if tc.valid != "{}" {
				ambiguous += ","
			}
			ambiguous += tc.valid[1:]
			for _, bad := range []struct{ name, query, input string }{
				{"ambiguous", "", ambiguous},
				{"trailing object", "", tc.valid + " {}"},
				{"unknown selector", "", `{"accountId":"private-fixture"}`},
				{"query", "?versionId=private-fixture", tc.valid},
				{"empty query", "?", tc.valid},
				{"null", "", "null"},
			} {
				t.Run(bad.name, func(t *testing.T) {
					before := count(t)
					call(t, owner, tc.path, bad.query, bad.input, 400, nil)
					require.Equal(t, before, count(t))
				})
			}
		})
	}
	for _, tc := range []struct{ path, body string }{
		{"periodic/generate", `{"versionId":null}`},
		{"periodic/generate", periodBody + " []"},
		{"detail", `{"taskId":"` + task.Id.Hex() + `","refresh":true,"versionId":null}`},
		{"history", `{"page":"1"}`},
		{"history", `{"pageSize":1.5}`},
		{"history", `{"page":999999999999999999999}`},
	} {
		t.Run(tc.path+"/bad field", func(t *testing.T) {
			before := count(t)
			call(t, owner, tc.path, "", tc.body, 400, nil)
			require.Equal(t, before, count(t))
		})
	}
	require.EqualValues(t, 2, count(t))
}
