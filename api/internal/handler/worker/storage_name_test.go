package worker

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
)

func TestWorkerStorageNameIsolation(t *testing.T) {
	const (
		key      = "cscan:worker:install_key"
		original = "fixture-credential"
		instance = "f71a1464-e429-48f5-8761-4cdf3eedaab7"
	)
	t.Run("credential", func(t *testing.T) {
		s, db := newHeartbeatTestContext(t)
		defer s.RedisClient.Close()
		require.NoError(t, db.Set(key, original))
		valid, unavailable := s.ValidateWorkerKey(t.Context(), original)
		require.True(t, valid && !unavailable)

		resp := doHeartbeat(t, s, "install_key")
		valid, unavailable = s.ValidateWorkerKey(t.Context(), original)
		if !valid || unavailable || db.TTL(key) != 0 {
			t.Errorf("original credential invalidated or assigned a TTL of %s", db.TTL(key))
		}
		cmd, err := logic.NewWorkerInstallLogic(t.Context(), s).GetInstallCommand(&types.WorkerInstallCommandReq{})
		require.NoError(t, err)
		require.True(t, cmd.Code == 0 && cmd.InstallKey == original, "install dialog lost the original credential")
		require.Equal(t, http.StatusBadRequest, resp.Code)
	})

	for _, name := range []string{
		"install_key", "load", "instance:" + instance, "register:other", "desired_concurrency:other",
		"x:control:y", "x:instance:y", "control:other", "future:other", " install_key ", "  ",
	} {
		t.Run("heartbeat/"+name, func(t *testing.T) {
			s, db := newHeartbeatTestContext(t)
			defer s.RedisClient.Close()
			db.HSet("cscan:worker:load", "other", "1")
			resp := doHeartbeat(t, s, name)
			require.Zero(t, db.CommandCount(), "a rejected name reached storage")
			require.Equal(t, http.StatusBadRequest, resp.Code)
			require.False(t, strings.Contains(resp.Msg, name))
		})
	}

	for _, tc := range []struct {
		action  string
		handler func(*svc.ServiceContext) http.HandlerFunc
		body    any
	}{
		{"restart", WorkerRestartHandler, types.WorkerRestartReq{Name: "install_key"}},
		{"settings", WorkerSetConcurrencyHandler, types.WorkerSetConcurrencyReq{Name: "install_key", Concurrency: 1}},
		{"offline", WorkerOfflineHandler, WorkerOfflineReq{WorkerName: "install_key", InstanceID: instance, TaskProtocol: 1}},
		{"register", WorkerValidateKeyHandler, types.WorkerValidateKeyReq{WorkerName: "install_key", InstallKey: original}},
	} {
		t.Run("management/"+tc.action, func(t *testing.T) {
			s, db := newHeartbeatTestContext(t)
			defer s.RedisClient.Close()
			s.WorkerDefaultKey = original // Authenticate locally so rejected names need no storage access.
			require.NoError(t, db.Set(key, original))
			require.NoError(t, db.Set("cscan:worker:instance:"+instance, `{"workerName":"other"}`))
			body, err := json.Marshal(tc.body)
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			tc.handler(s)(rec, req)
			require.Zero(t, db.CommandCount(), "a rejected name reached storage")
			var resp types.BaseResp
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			require.Equal(t, http.StatusBadRequest, resp.Code)
			require.False(t, strings.Contains(rec.Body.String(), original))
		})
	}

	t.Run("legacy", func(t *testing.T) {
		s, db := newHeartbeatTestContext(t)
		defer s.RedisClient.Close()
		for _, name := range []string{"node-123.local", "上海 节点_1", "install_key-backup", "offload"} {
			require.Zero(t, doHeartbeat(t, s, name).Code)
			require.True(t, db.Exists("cscan:worker:"+name))
		}
	})
}
