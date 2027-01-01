package types

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"
)

func TestOpenDetailPathBinding(t *testing.T) {
	for resource, dst := range map[string]any{
		"assets": &OpenAssetDetailReq{}, "vulns": &OpenVulnDetailReq{}, "certs": &OpenCertDetailReq{},
	} {
		t.Run(resource, func(t *testing.T) {
			for _, query := range []string{"", "?id=other"} {
				r := httptest.NewRequest(http.MethodGet, "/api/open/v1/"+resource+"/record"+query, nil)
				r = pathvar.WithVars(r, map[string]string{"id": "record"})
				require.NoError(t, httpx.Parse(r, dst))
				switch value := dst.(type) {
				case *OpenAssetDetailReq:
					require.Equal(t, "record", value.Id)
				case *OpenVulnDetailReq:
					require.Equal(t, "record", value.Id)
				case *OpenCertDetailReq:
					require.Equal(t, "record", value.Id)
				}
			}
		})
	}
}
