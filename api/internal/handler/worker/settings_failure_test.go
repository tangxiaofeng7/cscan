package worker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"cscan/api/internal/svc"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestSettingsReadFailures(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("storage unavailable", func(mt *mtest.T) {
		okConfig := mtest.CreateCursorResponse(0, "test.http_service_config", mtest.FirstBatch, bson.D{})
		okMappings := mtest.CreateCursorResponse(0, "test.http_service_mapping", mtest.FirstBatch)
		bad := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 13, Message: "private storage detail"})
		mt.AddMockResponses(mtest.CreateSuccessResponse(), okConfig, okMappings)
		s := &svc.ServiceContext{HttpServiceModel: model.NewHttpServiceModel(mt.DB)}
		for _, tc := range []struct {
			name      string
			responses []bson.D
			code      int
		}{
			{"config", []bson.D{bad}, 500}, {"mappings", []bson.D{okConfig, bad}, 500}, {"recovered", []bson.D{okConfig, okMappings}, 0},
		} {
			mt.ClearMockResponses()
			mt.AddMockResponses(tc.responses...)
			rec := httptest.NewRecorder()
			WorkerConfigHttpServiceSettingsHandler(s)(rec, httptest.NewRequest(http.MethodPost, "/", nil))
			var out WorkerHttpServiceSettingsResp
			require.NoError(mt, json.Unmarshal(rec.Body.Bytes(), &out))
			require.NotContains(mt, rec.Body.String(), "private storage detail")
			require.Equal(mt, tc.code, out.Code, tc.name)
			require.Equal(mt, tc.code == 0, out.Success)
		}
	})
}
