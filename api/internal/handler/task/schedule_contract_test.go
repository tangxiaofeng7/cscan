package task

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/types"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestScheduleOptionalFields(t *testing.T) {
	for _, body := range []string{
		`{"name":"daily","taskType":"space_engine","scheduleType":"cron","cronSpec":"0 0 1 * * *"}`,
		`{"name":"once","taskType":"space_engine","scheduleType":"once","scheduleTime":"2030-01-01 12:00:00"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		var plan CronTaskSaveReq
		require.NoError(t, httpx.Parse(req, &plan))
		require.NotEmpty(t, plan.Name)
		require.NotEqual(t, plan.ScheduleTime == "", plan.CronSpec == "")
	}
}

func TestCannotEnableInvalidSchedule(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, item := range []struct{ key, kind, spec, at string }{
		{"empty", "cron", "", ""},
		{"malformed", "cron", "not a schedule", ""},
		{"expired", "once", "", "2000-01-01 12:00:00"},
	} {
		mt.Run(item.key, func(mt *mtest.T) {
			store := cronNameMock(mt)
			mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".cron_task", mtest.FirstBatch, bson.D{
				{Key: "cron_task_id", Value: "example"}, {Key: "status", Value: "disable"},
				{Key: "schedule_type", Value: item.kind}, {Key: "cron_spec", Value: item.spec},
				{Key: "schedule_time", Value: item.at},
			}))
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"id":"example","status":"enable"}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			CronTaskToggleHandler(store)(w, req)
			var resp types.BaseResp
			require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &resp))
			require.Equal(mt, xerr.ParamError, resp.Code)
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, 1, "invalid schedule must not be persisted")
			require.Equal(mt, "find", events[0].CommandName)
		})
	}
}
