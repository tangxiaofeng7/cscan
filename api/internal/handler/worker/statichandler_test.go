package worker

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// 控制台生成的命令会带上明文放行变量，下发的部署文件必须把它传进容器，否则节点拒绝连接。
func TestServedWorkerFilesForwardPlaintextOptIn(t *testing.T) {
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		line    string
	}{
		"compose":    {DockerComposeWorkerHandler(nil), "      - CSCAN_ALLOW_PLAINTEXT=${CSCAN_ALLOW_PLAINTEXT:-}\n"},
		"shell":      {WorkerTuneHandler(nil), "      - CSCAN_ALLOW_PLAINTEXT=${CSCAN_ALLOW_PLAINTEXT:-}\n"},
		"powershell": {WorkerTunePsHandler(nil), "      - CSCAN_ALLOW_PLAINTEXT=$env:CSCAN_ALLOW_PLAINTEXT\n"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handler(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			require.Contains(t, rec.Body.String(), tc.line)
		})
	}
}
