package cert

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/svc"
	"cscan/pkg/response"
	"cscan/pkg/testdb"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/handler"
)

func TestCertQueryStopsReadingAtLimit(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{"list": CertListHandler(nil), "detail": CertDetailHandler(nil)} {
		t.Run(name, func(t *testing.T) {
			body := strings.NewReader(strings.Repeat(" ", 128<<10) + "!")
			r := httptest.NewRequest(http.MethodPost, "/api/v1/cert/"+name, body)
			r.ContentLength = -1
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			require.LessOrEqual(t, int(body.Size())-body.Len(), (64<<10)+1)
			var result response.Response
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.Equal(t, xerr.ParamError, result.Code)
		})
	}
}

func TestCertQueryBodyLimitMongo(t *testing.T) {
	s := &svc.ServiceContext{MongoDB: testdb.Open(t)}
	for _, endpoint := range []struct {
		name string
		h    http.HandlerFunc
		body string
		want int
	}{
		{"list", CertListHandler(s), `{"page":1}`, xerr.OK},
		{"detail", CertDetailHandler(s), `{"id":"0123456789abcdef01234567"}`, xerr.CertNotFound},
	} {
		atLimit := endpoint.body + strings.Repeat(" ", (64<<10)-len(endpoint.body))
		for _, tc := range []struct {
			name string
			body string
			gzip bool
			want int
		}{
			{"plain", endpoint.body, false, endpoint.want},
			{"exact gzip limit", atLimit, true, endpoint.want},
			{"trailing whitespace over limit", atLimit + " ", true, xerr.ParamError},
			{"oversized value", `{"id":"0123456789abcdef01234567","query":"` + strings.Repeat("x", 128<<10) + `"}`, true, xerr.ParamError},
			{"plain over limit", atLimit + " ", false, xerr.ParamError},
			{"second object", endpoint.body + "{}", false, xerr.ParamError},
		} {
			t.Run(endpoint.name+"/"+tc.name, func(t *testing.T) {
				var body bytes.Buffer
				if tc.gzip {
					z := gzip.NewWriter(&body)
					_, err := z.Write([]byte(tc.body))
					require.NoError(t, err)
					require.NoError(t, z.Close())
					require.Less(t, body.Len(), 64<<10)
				} else {
					body.WriteString(tc.body)
				}
				r := httptest.NewRequest(http.MethodPost, "/api/v1/cert/"+endpoint.name, &body)
				if tc.gzip {
					r.Header.Set("Content-Encoding", "gzip")
				}
				w := httptest.NewRecorder()
				handler.GunzipHandler(endpoint.h).ServeHTTP(w, r)
				require.Equal(t, http.StatusOK, w.Code)
				var result response.Response
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
				require.Equal(t, tc.want, result.Code)
			})
		}
	}
}
