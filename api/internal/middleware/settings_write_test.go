package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
)

func TestManagementWriteForm(t *testing.T) {
	request := func(body string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json; charset=utf-8")
		r.ContentLength = -1
		return r
	}
	t.Run("profile selection", func(t *testing.T) {
		const body = `{"name":"Original","config":"{}"}`
		for _, query := range []string{"profileId=other", "profile_id=other", "id=other", "id=%"} {
			r := request(body)
			r.URL.RawQuery = query
			require.False(t, ReadTaskProfileWrite(httptest.NewRecorder(), r, new(types.TaskProfileSaveReq)))
		}
		for _, data := range []string{body + " {}", `{"name":"Missing config"}`, `{"name":"One","config":{}}`} {
			require.False(t, ReadTaskProfileWrite(httptest.NewRecorder(), request(data), new(types.TaskProfileSaveReq)))
		}
		for _, data := range []string{`{}`, `{"Id":"x"}`, `{"id":1}`, `{"id":"x","other":1}`} {
			require.False(t, ReadTaskProfileWrite(httptest.NewRecorder(), request(data), new(types.TaskProfileDeleteReq)))
		}
	})
	t.Run("archive selection", func(t *testing.T) {
		var single types.MainTaskDeleteReq
		require.True(t, ReadTaskArchive(httptest.NewRecorder(), request(`{"id":"first"}`), &single))
		require.Equal(t, "first", single.Id)
		var batch types.MainTaskBatchDeleteReq
		const selection = `{"ids":["first","second"]}`
		require.True(t, ReadTaskArchive(httptest.NewRecorder(), request(selection), &batch))
		require.Equal(t, []string{"first", "second"}, batch.Ids)
		for _, query := range []string{"id=other", "IDS=other", "%69ds%5B%5D=other", "taskId=other", "id=%"} {
			r := request(selection)
			r.URL.RawQuery = query
			require.False(t, ReadTaskArchive(httptest.NewRecorder(), r, new(types.MainTaskBatchDeleteReq)))
		}
		for _, mediaType := range []string{"", "text/plain", "application/json;invalid"} {
			r := request(selection)
			r.Header.Set("Content-Type", mediaType)
			require.False(t, ReadTaskArchive(httptest.NewRecorder(), r, new(types.MainTaskBatchDeleteReq)))
		}
		for _, body := range []string{`{"id":"first","i\u0064":"second"}`, `{"ID":"first"}`, `{"id":null}`} {
			require.False(t, ReadTaskArchive(httptest.NewRecorder(), request(body), new(types.MainTaskDeleteReq)))
		}
	})
	t.Run("reset selection", func(t *testing.T) {
		const body = `{"id":"selected","newPassword":"fixture"}`
		require.True(t, ReadManagementWrite(httptest.NewRecorder(), request(body), new(types.UserResetPasswordReq)))
		for _, query := range []string{"?", "?id=other", "?ID=other"} {
			r := request(body)
			r.URL.RawQuery, r.URL.ForceQuery = query[1:], query == "?"
			require.False(t, ReadManagementWrite(httptest.NewRecorder(), r, new(types.UserResetPasswordReq)))
		}
		other := request(`{"id":"selected","ID":"other","newPassword":"fixture"}`)
		require.False(t, ReadManagementWrite(httptest.NewRecorder(), other, new(types.UserResetPasswordReq)))
	})
	t.Run("optional fields", func(t *testing.T) {
		var req types.RoleUpdateReq
		body := `{"name":"review","description":null,"isSuperadmin":false,"menuPaths":[]}`
		require.True(t, ReadManagementWrite(httptest.NewRecorder(), request(body), &req))
		require.Nil(t, req.Description)
		require.Equal(t, new(false), req.IsSuperadmin)
		require.Equal(t, []string{}, req.MenuPaths)
	})
	t.Run("credential form fields", func(t *testing.T) {
		var req types.APIConfigSaveReq
		body := `{"platform":"fixture","status":"disable","queries":["saved"],"autoPullEnabled":false,"maxResultsPerPull":5,"dailyCallLimit":8}`
		require.True(t, ReadManagementWrite(httptest.NewRecorder(), request(body), &req))
		require.Equal(t, []string{"saved"}, req.Queries)
		require.Equal(t, 5, req.MaxResultsPerPull)
		require.Equal(t, 8, req.DailyCallLimit)
		require.False(t, ReadManagementWrite(httptest.NewRecorder(), request("{}"), &struct{}{}))
	})
	t.Run("optional lists", func(t *testing.T) {
		for _, body := range []string{`{"name":"review"}`, `{"name":"review","menuPaths":null}`} {
			var req types.RoleUpdateReq
			require.True(t, ReadManagementWrite(httptest.NewRecorder(), request(body), &req))
			require.Nil(t, req.MenuPaths)
		}
	})
	t.Run("numeric filter lists", func(t *testing.T) {
		var req types.HighRiskFilterConfigSaveReq
		body := `{"enabled":false,"highRiskPorts":[443,"8443"]}`
		require.True(t, ReadNotificationWrite(httptest.NewRecorder(), request(body), &req))
		require.Equal(t, []int{443, 8443}, req.HighRiskPorts)
	})
	for _, tc := range []struct {
		name, body string
		req        any
	}{
		{"role update", `{"name":"review","menuPaths":"null"}`, new(types.RoleUpdateReq)},
		{"role create", `{"name":"review","displayName":"Review","menuPaths":"[]"}`, new(types.RoleCreateReq)},
		{"organization", `{"name":"review","businessApps":"[] {}"}`, new(types.OrganizationSaveReq)},
		{"token", `{"name":"review","expiresAt":0,"scopes":"[]"}`, new(types.UserTokenCreateReq)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.False(t, ReadManagementWrite(httptest.NewRecorder(), request(tc.body), tc.req))
		})
	}
	for _, tc := range []struct {
		name, body string
		req        any
	}{
		{"clear secrets", `{"provider":"smtp","config":"{}","clearSecrets":"[\"password\"]"}`, new(types.NotifyConfigSaveReq)},
		{"clear test", `{"provider":"smtp","config":"{}","clearSecrets":"null"}`, new(types.NotifyConfigTestReq)},
		{"filter ports", `{"enabled":false,"highRiskPorts":"[443]"}`, new(types.HighRiskFilterConfigSaveReq)},
		{"filter labels", `{"enabled":false,"highRiskFingerprints":[1]}`, new(types.HighRiskFilterConfigSaveReq)},
		{"filter null item", `{"enabled":false,"highRiskPocSeverities":[null]}`, new(types.HighRiskFilterConfigSaveReq)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.False(t, ReadNotificationWrite(httptest.NewRecorder(), request(tc.body), tc.req))
		})
	}
	t.Run("invalid management fields", func(t *testing.T) {
		for _, body := range []string{
			`{}`, `[]`, `null`, `{"name":null}`, `{"name":1}`, `{"name":"x"}[]`,
			`{"name":"x","n\u0061me":"y"}`, `{"name":"x","menuPaths":[null]}`,
			`{"name":"x","menuPaths":[["bad"]]}`, `{"name":"x","isSuperadmin":"true"}`,
		} {
			require.False(t, ReadManagementWrite(httptest.NewRecorder(), request(body), new(types.RoleUpdateReq)), body)
		}
		r := request(`{"name":"x"}`)
		r.Header.Del("Content-Type")
		require.False(t, ReadManagementWrite(httptest.NewRecorder(), r, new(types.RoleUpdateReq)))
	})
	t.Run("grant contract", func(t *testing.T) {
		body := `{"resourceMode":"organizations","expiresType":"permanent","reviewedRevision":9007199254740993}`
		var req types.UserTokenCreateReq
		atLimit := body + strings.Repeat(" ", (32<<10)-len(body))
		require.True(t, ReadTokenGrant(httptest.NewRecorder(), request(atLimit), &req))
		require.Equal(t, new(int64(9007199254740993)), req.ReviewedRevision)
		require.Zero(t, req.ExpiresAt)
		for i, invalid := range []string{
			atLimit + " ", body + "{}", `{"kind":"api","kind":"mcp"}`, `{"kind":"api","Kind":"mcp"}`,
			`{"resourceMode":"account","resource\u004dode":"organizations"}`, `{"scopes":[null]}`,
			`{"reviewedRevision":1.5}`, `{"expiresAt":9223372036854775808}`, `{"other":1}`,
		} {
			require.False(t, ReadTokenGrant(httptest.NewRecorder(), request(invalid), new(types.UserTokenCreateReq)), "input %d", i)
		}
	})
}
