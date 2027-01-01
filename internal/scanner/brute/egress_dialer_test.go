package brute

import (
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"cscan/internal/egress"
	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

// Dial 与 DialTimeout 是为 lib/pq 等驱动的接口保留的入口，同样必须沿用构造时捕获的出口。
func TestEgressDialerLegacyMethods(t *testing.T) {
	echo := egresstest.NewEcho(t)
	proxy := egresstest.NewHTTP(t, "", "")
	host, service, _ := net.SplitHostPort(proxy.Address())
	port, _ := strconv.Atoi(service)
	route := egress.NewRoute(egress.Candidate{NodeID: "node", Protocol: "http", Host: host, Port: port})
	echoOnce := func(conn net.Conn, err error) {
		t.Helper()
		require.NoError(t, err)
		defer conn.Close()
		require.NoError(t, conn.SetDeadline(time.Now().Add(3*time.Second)))
		_, err = conn.Write([]byte("ping"))
		require.NoError(t, err)
		buffer := make([]byte, 4)
		_, err = io.ReadFull(conn, buffer)
		require.NoError(t, err)
		require.Equal(t, "ping", string(buffer))
	}

	captured := egressDialer{route: route, timeout: 3 * time.Second}
	echoOnce(captured.Dial("tcp", echo))
	echoOnce(captured.DialTimeout("tcp", echo, 2*time.Second))
	require.Equal(t, []egresstest.Request{
		egresstest.Seen("CONNECT", echo, ""),
		egresstest.Seen("CONNECT", echo, ""),
	}, proxy.Requests())

	// 代理拒绝转发时不能退回直连。
	proxy.DenyConnect()
	_, err := captured.Dial("tcp", echo)
	require.Error(t, err)
	_, err = captured.DialTimeout("tcp", echo, 2*time.Second)
	require.Error(t, err)

	// 既未捕获出口、ctx 里也没有出口时保持直连。
	echoOnce(egressDialer{}.Dial("tcp", echo))
	echoOnce(egressDialer{}.DialTimeout("tcp", echo, 2*time.Second))
}
