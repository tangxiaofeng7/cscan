package fingerprint

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func checkCatalogResponse(t *testing.T, handler http.HandlerFunc, body string, code int, reason string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler(w, req)
	var result types.BaseResp
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.EqualValues(t, code, result.Code)
	require.Contains(t, result.Msg, reason)
}

func TestMissingRecordCannotReportStopped(t *testing.T) {
	checkCatalogResponse(t, FingerprintBatchStopHandler(&svc.ServiceContext{}),
		`{"taskId":"missing-fixture"}`, 404, "不存在")
}

// Use real request decoding and a mock driver that cannot reach a database.
// A generic parse error or a failed write is not an input validation success.
func TestInvalidCatalogWrites(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name         string
		handler      func(*svc.ServiceContext) http.HandlerFunc
		body, reason string
	}{
		{"name", FingerprintSaveHandler, `{"name":" \t ","rule":"fixture","enabled":false}`, "名称"},
		{"blankRule", FingerprintSaveHandler, `{"name":"fixture","rule":"  ","enabled":false}`, "规则"},
		{"missingRule", FingerprintSaveHandler, `{"name":"fixture","enabled":false}`, "规则"},
		{"emptyName", ActiveFingerprintSaveHandler, `{"name":"   ","paths":["invalid"],"enabled":false}`, "名称"},
		{"blankPath", ActiveFingerprintSaveHandler, `{"name":"fixture","paths":[" "],"enabled":false}`, "路径"},
		{"invalidPath", ActiveFingerprintSaveHandler, `{"name":"fixture","paths":["invalid"],"enabled":false}`, "路径"},
		{"malformed", ActiveFingerprintImportHandler, `{"content":"private-fixture: ["}`, "格式"},
		{"zero", HttpServiceConfigSaveHandler, `{"httpPorts":[0],"httpsPorts":[]}`, "端口"},
		{"aboveLimit", HttpServiceConfigSaveHandler, `{"httpPorts":[],"httpsPorts":[65536]}`, "端口"},
		{"negative", HttpServiceConfigSaveHandler, `{"httpPorts":[1],"httpsPorts":[],"nonHttpPorts":[-1]}`, "端口"},
		{"empty", HttpServiceConfigSaveHandler, `{"httpPorts":[],"httpsPorts":[]}`, "端口"},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			s := &svc.ServiceContext{
				FingerprintModel:       model.NewFingerprintModel(mt.DB),
				ActiveFingerprintModel: model.NewActiveFingerprintModel(mt.DB),
				HttpServiceModel:       model.NewHttpServiceModel(mt.DB),
			}
			mt.ClearEvents()
			checkCatalogResponse(mt.T, tc.handler(s), tc.body, 400, tc.reason)
			require.Empty(mt, mt.GetAllStartedEvents())
		})
	}
}
