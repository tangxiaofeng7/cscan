package logic

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFetchFingerprintDataRefusesLoopbackTargets(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("<html><title>internal</title></html>"))
	}))
	defer server.Close()

	_, err := fetchFingerprintData(server.URL + "/admin")
	require.ErrorIs(t, err, errFingerprintTargetBlocked)
	require.Equal(t, int32(0), hits.Load(), "a blocked request must not reach the server")
}

func TestFetchFingerprintDataRejectsNonHTTPTargets(t *testing.T) {
	for _, raw := range []string{"", "file:///etc/passwd", "gopher://192.0.2.1/", "http://", "ftp://192.0.2.1/"} {
		_, err := fetchFingerprintData(raw)
		require.ErrorIs(t, err, errFingerprintTargetBlocked, raw)
	}
}

func TestResolveFingerprintImportPathStaysInsideRoot(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "fps")
	require.NoError(t, os.MkdirAll(inside, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(inside, "a.json"), []byte("{}"), 0o644))
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.json")
	require.NoError(t, os.WriteFile(secret, []byte("{}"), 0o644))

	for _, requested := range []string{"fps", inside} {
		got, ok := resolveFingerprintImportPath(root, requested)
		require.True(t, ok, requested)
		require.Equal(t, inside, got, requested)
	}

	for _, requested := range []string{
		secret,
		filepath.Join("..", filepath.Base(outside), "secret.json"),
		filepath.Join(root, "..", ".."),
		"missing.json",
	} {
		_, ok := resolveFingerprintImportPath(root, requested)
		if requested == "missing.json" {
			require.True(t, ok, "a not-yet-existing name inside the root stays in scope")
			continue
		}
		require.False(t, ok, requested)
	}
}
