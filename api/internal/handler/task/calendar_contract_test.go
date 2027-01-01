package task

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/pkg/response"
	"cscan/pkg/testdb"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func TestCalendarOptionalFields(t *testing.T) {
	for _, body := range []string{
		`{"name":"first","taskType":"scan","scheduleType":"cron","cronSpec":"0 8 * * *"}`,
		`{"name":"second","taskType":"scan","scheduleType":"once","scheduleTime":"2030-01-01 08:30:00"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		var value CronTaskSaveReq
		require.NoError(t, httpx.Parse(req, &value))
		require.Empty(t, value.Id)
		require.NotEmpty(t, value.Name)
		require.NotEqual(t, value.CronSpec == "", value.ScheduleTime == "")
	}
}

func TestCalendarRejectsInvalidStoredSchedules(t *testing.T) {
	m := model.NewCronTaskModel(testdb.Open(t))
	handler := CronTaskToggleHandler(&svc.ServiceContext{CronTaskModel: m})
	for _, schedule := range []model.CronTask{
		{CronTaskId: "empty", ScheduleType: "cron"},
		{CronTaskId: "invalid", ScheduleType: "cron", CronSpec: "bad"},
		{CronTaskId: "format", ScheduleType: "once", ScheduleTime: "bad"},
		{CronTaskId: "past", ScheduleType: "once", ScheduleTime: "2001-01-01 00:00:00"},
	} {
		schedule.Status = "disable"
		require.NoError(t, m.Insert(t.Context(), &schedule))
		body := `{"id":"` + schedule.CronTaskId + `","status":"enable"}`
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler(w, req)
		var got response.Response
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		require.Equal(t, xerr.ParamError, got.Code)
		current, err := m.FindByCronTaskId(t.Context(), schedule.CronTaskId)
		require.NoError(t, err)
		require.Equal(t, "disable", current.Status)
		require.Empty(t, current.NextRunTime)
	}
}
