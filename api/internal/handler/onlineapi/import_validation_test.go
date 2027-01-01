package onlineapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
)

func TestRejectInvalidImportBeforeSubmission(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*types.OnlineImportReq)
	}{
		{"zero", func(r *types.OnlineImportReq) { r.Assets[1].Port = 0 }},
		{"negative", func(r *types.OnlineImportReq) { r.Assets[1].Port = -1 }},
		{"overflow", func(r *types.OnlineImportReq) { r.Assets[1].Port = 70000 }},
		{"malformedAddress", func(r *types.OnlineImportReq) { r.Assets[1].IP = "not an address" }},
		{"invalidHost", func(r *types.OnlineImportReq) { r.Assets[1].Host = "invalid host !" }},
		{"unknownSource", func(r *types.OnlineImportReq) { r.Platform = "unrecognized" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := types.OnlineSearchResult{Host: "private-fixture.invalid", Port: 1}
			body := types.OnlineImportReq{Platform: "hunter", Assets: []types.OnlineSearchResult{row, row}}
			tc.change(&body)
			raw, err := json.Marshal(body)
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			OnlineImportHandler(&svc.ServiceContext{})(w, req)
			var result types.OnlineImportTaskSubmitResp
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.EqualValues(t, 400, result.Code)
			require.Empty(t, result.TaskId)
			require.NotContains(t, result.Msg, "private-fixture")
			if tc.name == "unknownSource" {
				require.Contains(t, result.Msg, "平台")
			} else {
				require.Contains(t, result.Msg, "第 2 条")
			}
		})
	}
}
