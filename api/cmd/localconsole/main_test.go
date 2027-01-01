//go:build localconsole

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	"cscan/api/internal/svc"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestLocalConsoleMenuAccess(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("protected menu reads and absent write routes", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB, UserModel: model.NewUserModel(mt.DB)}
		// Some console models start asynchronous initialization. Keep all
		// their mock sessions inside this test, even on slow CI runners.
		var serve http.Handler
		synctest.Test(mt.T, func(t *testing.T) {
			serve = console(s)
		})
		for _, tc := range []struct {
			method, path string
			want         int
		}{
			{"POST", "role/list", http.StatusUnauthorized},
			{"POST", "user/scanConfig/get", http.StatusUnauthorized},
			{"POST", "proxy/config/get", http.StatusUnauthorized},
			{"POST", "organization/list", http.StatusUnauthorized},
			{"POST", "report/history", http.StatusUnauthorized},
			{"POST", "user/token/list", http.StatusUnauthorized},
			{"POST", "user/token/scopes", http.StatusUnauthorized},
			{"POST", "mcp/config/get", http.StatusUnauthorized},
			{"POST", "mcp/clients", http.StatusUnauthorized},
			{"POST", "mcp/scope/list", http.StatusUnauthorized},
			{"POST", "mcp/audit/list", http.StatusUnauthorized},
			{"GET", "container/logs/dates", http.StatusUnauthorized},
			{"GET", "role/list", http.StatusNotFound},
			{"POST", "organization/save", http.StatusNotFound},
			{"POST", "user/delete", http.StatusNotFound},
			{"POST", "user/scanConfig/save", http.StatusNotFound},
			{"POST", "proxy/config/save", http.StatusNotFound},
			{"POST", "proxy/import", http.StatusNotFound},
			{"POST", "proxy/status/check", http.StatusNotFound},
			{"POST", "task/create", http.StatusNotFound},
			{"POST", "user/token/create", http.StatusNotFound},
			{"POST", "user/token/setStatus", http.StatusNotFound},
			{"POST", "mcp/config/save", http.StatusNotFound},
			{"POST", "mcp/client/create", http.StatusNotFound},
			{"POST", "mcp/client/status", http.StatusNotFound},
			{"POST", "mcp/client/scope", http.StatusNotFound},
		} {
			req := httptest.NewRequest(tc.method, "http://127.0.0.1:8080/api/v1/"+tc.path, nil)
			w := httptest.NewRecorder()
			serve.ServeHTTP(w, req)
			require.Equal(mt, tc.want, w.Code, "%s %s", tc.method, tc.path)
		}
	})
}
