package brute

import (
	"golang.org/x/crypto/ssh"
	"net"
	"testing"
	"time"
)

// A server that accepts the TCP connection and never speaks SSH must not pin the
// attempt until the OS-level timeout: the handshake deadline bounds it.
func TestSSHHandshakeTimesOutOnSilentServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback listen unavailable: %v", err)
	}
	defer listener.Close()
	release := make(chan struct{})
	defer close(release)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		<-release // hold the connection open without sending a banner
	}()

	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ClientConfig{
		User: "root", Auth: []ssh.AuthMethod{ssh.Password("x")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 30 * time.Second,
	}
	start := time.Now()
	if sshHandshake(conn, listener.Addr().String(), cfg, 300*time.Millisecond) {
		t.Fatal("a silent server must never authenticate")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("handshake took %v; the deadline was not applied", elapsed)
	}
}
