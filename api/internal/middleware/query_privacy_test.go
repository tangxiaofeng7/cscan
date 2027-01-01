package middleware

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"cscan/internal/model"
	"cscan/pkg"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/handler"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestBearerCredentialsStayOutOfURLsAndLogs(t *testing.T) {
	const fixture = "cscan_pat_private_fixture_17319"
	mw := buildMW(map[string]lookupResult{
		fixture: {userId: primitive.NewObjectID(), tokenId: primitive.NewObjectID(), status: model.StatusEnable},
	})
	var logs bytes.Buffer
	previous := logx.Reset()
	defer logx.SetWriter(previous)
	logx.SetWriter(pkg.NewFilteredLogWriter(logx.NewWriter(&logs), nil))
	for _, tc := range []struct {
		name, query, auth string
		want              int
	}{
		{"header", "", "Bearer " + fixture, http.StatusOK},
		{"query", "&token=" + fixture, "", http.StatusUnauthorized},
		{"escaped key", "&%74oken=" + fixture, "", http.StatusUnauthorized},
		{"bad header", "&token=" + fixture, "Basic invalid", http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serve := handler.LogHandler(mw.Handle(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "1", r.URL.Query().Get("pageSize"))
				w.WriteHeader(http.StatusOK)
			}))
			logs.Reset()
			req := httptest.NewRequest(http.MethodGet, "/api/open/v1/assets?pageSize=1"+tc.query, nil)
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			rec := httptest.NewRecorder()
			serve.ServeHTTP(rec, req)
			require.Equal(t, tc.want, rec.Code)
			require.NotContains(t, rec.Body.String(), fixture)
			require.NotEmpty(t, logs.String())
			require.NotContains(t, logs.String(), fixture)
		})
	}
}
