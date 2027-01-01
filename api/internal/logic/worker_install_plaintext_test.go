package logic

import (
	"strings"
	"testing"

	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
)

// The worker refuses plaintext addresses unless CSCAN_ALLOW_PLAINTEXT=1, so every
// generated command for a plaintext address has to carry the opt-in.
func TestWorkerInstallCommandsCarryPlaintextOptIn(t *testing.T) {
	l, _ := installStore(t)

	resp, err := l.GetInstallCommand(&types.WorkerInstallCommandReq{ServerAddr: "cscan.example.com"})
	require.NoError(t, err)
	require.Equal(t, 0, resp.Code)
	require.True(t, resp.AllowPlaintext)
	require.Equal(t, "cscan.example.com:8888", resp.ServerAddr)
	require.Len(t, resp.Commands, 4)
	for platform, cmd := range resp.Commands {
		require.Contains(t, cmd, "http://cscan.example.com:8888/api/v1/worker/download", platform)
		require.Contains(t, cmd, resp.InstallKey, platform)
	}
	require.True(t, strings.HasPrefix(resp.Commands["linux"], "curl -fsSL http://") &&
		strings.Contains(resp.Commands["linux"], "&& CSCAN_ALLOW_PLAINTEXT=1 ./cscan-worker -k "), resp.Commands["linux"])
	require.Contains(t, resp.Commands["linux_daemon"], "&& CSCAN_ALLOW_PLAINTEXT=1 nohup ./cscan-worker -k ")
	require.Contains(t, resp.Commands["windows"], `-OutFile cscan-worker.exe; $env:CSCAN_ALLOW_PLAINTEXT="1"; .\cscan-worker.exe -k `)
	require.Contains(t, resp.Commands["windows_cmd"], "cscan-worker.exe && set CSCAN_ALLOW_PLAINTEXT=1 && cscan-worker.exe -k ")
}

// A TLS entry point (reverse proxy) needs no opt-in and downloads over https.
func TestWorkerInstallCommandsOverTLSNeedNoOptIn(t *testing.T) {
	l, _ := installStore(t)

	resp, err := l.GetInstallCommand(&types.WorkerInstallCommandReq{ServerAddr: "https://cscan.example.com"})
	require.NoError(t, err)
	require.False(t, resp.AllowPlaintext)
	for platform, cmd := range resp.Commands {
		require.Contains(t, cmd, "https://cscan.example.com:8888/api/v1/worker/download", platform)
		require.NotContains(t, cmd, "CSCAN_ALLOW_PLAINTEXT", platform)
		require.NotContains(t, cmd, "http://", platform)
	}
}
