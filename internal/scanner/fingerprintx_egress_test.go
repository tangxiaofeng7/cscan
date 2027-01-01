package scanner

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

// serveEach 对每个连接执行 handle，返回监听地址与已接受的连接数。
func serveEach(t *testing.T, handle func(net.Conn)) (string, *atomic.Int64) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })
	accepted := &atomic.Int64{}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				handle(conn)
			}()
		}
	}()
	return listener.Addr().String(), accepted
}

// 目标可以用很小的应答诱使插件大量分配内存、空转或拖延读取，单个目标的内存与耗时都必须有界。
func TestFingerprintxHostileRepliesStayBounded(t *testing.T) {
	const budget = 3 * time.Second
	firstBytes := func(conn net.Conn) []byte {
		request := make([]byte, 1024)
		_ = conn.SetReadDeadline(time.Now().Add(60 * time.Millisecond))
		n, _ := conn.Read(request)
		_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		return request[:n]
	}
	for name, handle := range map[string]func(net.Conn){
		"jdwp claims a huge string": func(conn net.Conn) {
			if string(firstBytes(conn)) != "JDWP-Handshake" {
				return
			}
			_, _ = conn.Write([]byte("JDWP-Handshake"))
			if _, err := io.ReadFull(conn, make([]byte, 11)); err != nil {
				return
			}
			reply := []byte{0, 0, 0, 15, 0, 0, 0, 1, 0x80, 0, 0, 0, 0, 0, 0}
			binary.BigEndian.PutUint32(reply[11:], 256<<20)
			_, _ = conn.Write(reply)
			_, _ = io.Copy(io.Discard, conn)
		},
		"kafka host length wraps around": func(conn net.Conn) {
			request := firstBytes(conn)
			if len(request) < 19 || request[4] != 0 || request[5] != 3 || string(request[14:19]) != "admin" {
				return
			}
			reply := make([]byte, 40)
			binary.BigEndian.PutUint32(reply, uint32(len(reply)-4))
			copy(reply[4:], request[8:12])
			binary.BigEndian.PutUint32(reply[8:], 0xFFFFFFFF)
			binary.BigEndian.PutUint16(reply[16:], 0xFFF6)
			_, _ = conn.Write(reply)
			_, _ = io.Copy(io.Discard, conn)
		},
		"snpp banner one byte at a time": func(conn net.Conn) {
			if len(firstBytes(conn)) > 0 {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
			for _, char := range []byte("220 AAAAAAAAAAAAAAAAAAAA") {
				if _, err := conn.Write([]byte{char}); err != nil {
					return
				}
				time.Sleep(1800 * time.Millisecond)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			target, _ := serveEach(t, handle)
			_, port := splitTarget(target)
			proxy := egresstest.NewHTTP(t, "", "")
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			began := time.Now()
			_, err := fingerprintThroughEgress(routeTo(proxy.Address(), "http", "", ""), "127.0.0.1", port, budget, false)
			elapsed := time.Since(began)
			runtime.ReadMemStats(&after)
			require.NoError(t, err)
			require.Less(t, elapsed, budget+time.Second)
			require.Less(t, (after.TotalAlloc-before.TotalAlloc)>>20, uint64(64))
		})
	}
}

// 应答取自 fingerprintx 源码注释中的 Oracle 19c 样例：次版本号为 0 时插件会越界。
func TestFingerprintxPluginPanicDoesNotStopWorker(t *testing.T) {
	reply := append([]byte{0, 0x65, 0, 0, 4, 0, 0, 0, 0x22, 0, 0, 0x59},
		"(DESCRIPTION=(TMP=)(VSNNUM=318767104)(ERR=1189)(ERROR_STACK=(ERROR=(CODE=1189)(EMFI=4))))"...)
	target, _ := serveEach(t, func(conn net.Conn) {
		if n, _ := conn.Read(make([]byte, 4096)); n > 0 {
			_, _ = conn.Write(reply)
		}
	})
	host, port := splitTarget(target)
	proxy := egresstest.NewHTTP(t, "", "")
	logger, logs := collectLogs()

	result, err := NewFingerprintxScanner().Scan(routeTo(proxy.Address(), "http", "", ""), &ScanConfig{
		Assets:     []*Asset{{Host: host, Port: port}},
		Options:    &FingerprintxOptions{Timeout: 60, Concurrency: 1},
		TaskLogger: logger,
	})
	require.NoError(t, err)
	require.Len(t, result.Assets, 1)
	require.Contains(t, logs(), "oracle 插件无法解析响应")
}

func TestFingerprintxSSHStaysOnExit(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(key)
	require.NoError(t, err)
	var logins atomic.Int64
	config := &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
		logins.Add(1)
		return nil, errors.New("denied")
	}}
	config.AddHostKey(signer)
	target, accepted := serveEach(t, func(conn net.Conn) { _, _, _, _ = ssh.NewServerConn(conn, config) })
	_, port := splitTarget(target)
	proxy := egresstest.NewHTTP(t, "", "")

	service, err := fingerprintThroughEgress(routeTo(proxy.Address(), "http", "", ""), "127.0.0.1", port, 20*time.Second, false)
	require.NoError(t, err)
	require.NotNil(t, service)
	require.Equal(t, "ssh", service.Protocol)
	require.Contains(t, string(service.Raw), "SSH-2.0-Go")
	requireOnlyConnect(t, proxy, target)
	require.EqualValues(t, len(proxy.Requests()), accepted.Load(), "目标收到了未经出口的直连")
	require.Zero(t, logins.Load(), "识别服务时不应尝试登录")
}

func TestFingerprintxHTTPIgnoresBody(t *testing.T) {
	page := strings.Repeat("<div class=\"item\">content</div>", 4<<20/31)
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Server", "fixture/1.0")
		_, _ = w.Write([]byte(page))
	})
	for protocol, start := range map[string]func(http.Handler) *httptest.Server{
		"http": httptest.NewServer, "https": httptest.NewTLSServer,
	} {
		t.Run(protocol, func(t *testing.T) {
			srv := start(handler)
			t.Cleanup(srv.Close)
			_, port := splitTarget(srv.Listener.Addr().String())
			proxy := egresstest.NewHTTP(t, "", "")

			began := time.Now()
			service, err := fingerprintThroughEgress(routeTo(proxy.Address(), "http", "", ""), "127.0.0.1", port, 30*time.Second, false)
			require.NoError(t, err)
			require.NotNil(t, service)
			require.Equal(t, protocol, service.Protocol)
			require.Equal(t, "fixture/1.0", service.Version)
			require.Less(t, time.Since(began), 5*time.Second, "响应体不应参与服务识别")
		})
	}
}
