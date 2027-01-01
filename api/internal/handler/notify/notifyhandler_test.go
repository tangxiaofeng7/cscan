package notify

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/svc"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
)

func TestNotifyRequestPrivacy(t *testing.T) {
	const body = `{"id":"item","provider":"mock","config":"fixture-private-config","revision":{"value":"fixture-private-revision"}}`
	for name, handler := range map[string]http.HandlerFunc{
		"save": NotifyConfigSaveHandler(nil), "delete": NotifyConfigDeleteHandler(nil), "test": NotifyConfigTestHandler(nil),
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/api/v1/notify/config/"+name, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			handler(w, r)
			var result struct {
				Code int    `json:"code"`
				Msg  string `json:"msg"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.EqualValues(t, xerr.ParamError, result.Code)
			require.Equal(t, "通知配置参数格式错误", result.Msg)
			require.NotContains(t, w.Body.String(), "fixture-private")
		})
	}
}

func TestNotificationHandlersReturnBusinessStatus(t *testing.T) {
	s := &svc.ServiceContext{}
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		body    string
		code    int
	}{
		{"save", NotifyConfigSaveHandler(s), `{"provider":"","config":"{}"}`, 400},
		{"test", NotifyConfigTestHandler(s), `{"provider":"smtp","config":""}`, 400},
		{"delete", NotifyConfigDeleteHandler(s), `{"id":""}`, 400},
		{"providers", NotifyProviderListHandler(s), `{}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			tc.handler(w, r)
			var result struct {
				Code int
				Data *struct {
					Code int
					List []json.RawMessage
				}
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.Zero(t, result.Code, w.Body.String())
			require.NotNil(t, result.Data)
			require.Equal(t, tc.code, result.Data.Code, w.Body.String())
			if tc.code == 0 {
				require.NotEmpty(t, result.Data.List)
			}
		})
	}
}
