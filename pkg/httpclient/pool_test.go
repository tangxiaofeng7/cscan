package httpclient

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/net/http2"
)

// 服务端只读取首个 SETTINGS 帧，核对客户端声明的帧上限。
func TestPooledClientAdvertisesSmallHTTP2Frames(t *testing.T) {
	certificate := httptest.NewTLSServer(http.NotFoundHandler())
	defer certificate.Close()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: certificate.TLS.Certificates,
		NextProtos:   []string{"h2"},
	})
	require.NoError(t, err)
	defer listener.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	sizes := make(chan uint32, 1)
	go func() {
		defer cancel()
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := io.CopyN(io.Discard, conn, int64(len(http2.ClientPreface))); err != nil {
			return
		}
		frame, err := http2.NewFramer(io.Discard, conn).ReadFrame()
		if settings, ok := frame.(*http2.SettingsFrame); err == nil && ok {
			size, _ := settings.Value(http2.SettingMaxFrameSize)
			sizes <- size
		}
	}()

	cfg := DefaultPoolConfig()
	cfg.SkipVerify = true
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+listener.Addr().String(), nil)
	require.NoError(t, err)
	if response, err := NewPooledClient(cfg).Do(request); err == nil {
		response.Body.Close()
	}
	select {
	case size := <-sizes:
		require.EqualValues(t, 16<<10, size)
	default:
		t.Fatal("client sent no HTTP/2 settings")
	}
}
