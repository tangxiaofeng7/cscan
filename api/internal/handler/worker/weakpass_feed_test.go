package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
)

// Dictionary bodies are plaintext credentials. The worker feed must be driven by
// the task's selection and must never hand out disabled entries.
func TestWeakpassDictFeedRequiresSelectionAndServesEnabledOnly(t *testing.T) {
	db := testdb.Open(t)
	dicts := model.NewWeakpassDictModel(db)
	seed := func(name, service, content string, enabled bool) string {
		t.Helper()
		d := &model.WeakpassDict{Name: name, Service: service, Content: content, Enabled: enabled, WordCount: 1}
		require.NoError(t, dicts.Insert(context.Background(), d))
		return d.Id.Hex()
	}
	ssh := seed("ssh-cred", "ssh", "root:toor", true)
	common := seed("common-cred", "common", "admin:admin", true)
	disabled := seed("retired-cred", "ssh", "oracle:oracle", false)
	seed("ftp-cred", "ftp", "ftp:ftp", true)
	svcCtx := &svc.ServiceContext{MongoDB: db}

	call := func(body WorkerWeakpassDictReq) WorkerWeakpassDictResp {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		rec := httptest.NewRecorder()
		WorkerConfigWeakpassDictHandler(svcCtx)(rec, httptest.NewRequest(http.MethodPost, "/api/v1/worker/config/weakpassdict", bytes.NewReader(raw)))
		var resp WorkerWeakpassDictResp
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		return resp
	}

	names := func(resp WorkerWeakpassDictResp) []string {
		out := make([]string, 0, len(resp.Dicts))
		for _, d := range resp.Dicts {
			out = append(out, d.Name)
		}
		return out
	}

	require.Equal(t, 400, call(WorkerWeakpassDictReq{}).Code, "no selection: refuse to dump the whole library")
	require.Equal(t, 400, call(WorkerWeakpassDictReq{Services: []string{" "}}).Code, "blank service list must not fall through to the full dump")

	byService := call(WorkerWeakpassDictReq{Services: []string{"ssh"}})
	require.Equal(t, 0, byService.Code)
	require.ElementsMatch(t, []string{"ssh-cred", "common-cred"}, names(byService))

	byID := call(WorkerWeakpassDictReq{DictIds: []string{ssh, common, disabled}})
	require.Equal(t, 0, byID.Code)
	require.ElementsMatch(t, []string{"ssh-cred", "common-cred"}, names(byID), "disabled dictionaries are not served")
}
