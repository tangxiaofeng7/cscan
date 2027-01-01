package task

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCronCalendarValidation(t *testing.T) {
	for _, tc := range []struct {
		spec  string
		valid bool
	}{{"0 0 12 31 2 *", false}, {"0 0 12 28 2 *", true}} {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{\"cronSpec\":\""+tc.spec+"\"}"))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		ValidateCronSpecHandler(nil)(w, r)
		var response struct {
			Code int
			Data struct{ NextTimes []string }
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		if !tc.valid {
			require.NotZero(t, response.Code)
			require.Empty(t, response.Data.NextTimes)
			w = httptest.NewRecorder()
			savePlan(w, r, nil, CronTaskSaveReq{Name: "calendar", CronSpec: tc.spec}, nil, false, nil)
			require.Contains(t, w.Body.String(), "无法计算下一次执行时间")
			continue
		}
		require.Zero(t, response.Code)
		require.Len(t, response.Data.NextTimes, 5)
		last := time.Now()
		for _, value := range response.Data.NextTimes {
			parsed, err := time.ParseInLocation(time.DateTime, value, time.Local)
			require.NoError(t, err)
			require.True(t, parsed.After(last))
			last = parsed
		}
	}
}
