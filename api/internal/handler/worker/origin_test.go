package worker

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// Stop at the HTTP upgrade boundary without opening a socket or starting a worker.
type upgradeRecorder struct {
	*httptest.ResponseRecorder
	attempted bool
}

func (w *upgradeRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.attempted = true
	return nil, nil, errors.New("test upgrade stopped")
}

func TestWorkerOriginBeforeUpgrade(t *testing.T) {
	handler := WorkerWSEndpointHandler(nil, nil)
	for _, tc := range []struct {
		name, origin string
		allowed      bool
	}{
		{"native", "", true},
		{"same host", "https://console.test:8443", true},
		{"other host", "https://other.test:8443", false},
		{"other port", "https://console.test:8080", false},
		{"opaque origin", "null", false},
		{"malformed", "://", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "https://console.test:8443/api/v1/worker/ws", nil)
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			r.Header.Set("Connection", "Upgrade")
			r.Header.Set("Upgrade", "websocket")
			r.Header.Set("Sec-WebSocket-Version", "13")
			r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			w := &upgradeRecorder{ResponseRecorder: httptest.NewRecorder()}
			handler(w, r)
			require.Equal(t, tc.allowed, w.attempted)
			if !tc.allowed {
				require.Equal(t, http.StatusForbidden, w.Code)
			}
		})
	}
}
