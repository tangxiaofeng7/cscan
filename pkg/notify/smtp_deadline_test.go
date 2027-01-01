package notify

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSMTPHandshakeCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	require.NoError(t, listener.(*net.TCPListener).SetDeadline(time.Now().Add(5*time.Second)))
	provider := NewSMTPProvider(SMTPConfig{
		Server: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, UseTLS: true,
		ToAddresses: []string{"local@example.invalid"},
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- provider.Send(ctx, &NotifyResult{}) }()
	conn, err := listener.Accept()
	require.NoError(t, err)
	defer conn.Close()
	// Wait until the handshake starts. Never send a reply.
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, err = conn.Read(make([]byte, 1))
	require.NoError(t, err)
	cancel()
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("silent SMTP server kept the handshake open after cancellation")
	}
}
