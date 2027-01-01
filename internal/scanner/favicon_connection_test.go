package scanner

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 站点常以带正文的 404 页面应答不存在的图标，查找结束后不应留下连接。
func TestFaviconLookupLeavesNoConnection(t *testing.T) {
	var opened, closed atomic.Int64
	site := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "<html><body>not found</body></html>")
	}))
	site.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			opened.Add(1)
		case http.StateClosed:
			closed.Add(1)
		}
	}
	site.Start()
	defer site.Close()

	hash, icon := NewFingerprintScanner().getIconHashWithData(t.Context(), site.URL, "")
	require.Empty(t, hash)
	require.Empty(t, icon)
	require.Positive(t, opened.Load())
	require.Eventually(t, func() bool { return closed.Load() == opened.Load() }, 2*time.Second, 10*time.Millisecond)
}
