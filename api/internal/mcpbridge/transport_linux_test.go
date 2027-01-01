package mcpbridge

import (
	"encoding/binary"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestInventoryTransportRoutes(t *testing.T) {
	route := func(r unix.RtMsg) syscall.NetlinkMessage {
		data, err := binary.Append(nil, binary.NativeEndian, r)
		require.NoError(t, err)
		return syscall.NetlinkMessage{Header: syscall.NlMsghdr{Type: unix.RTM_NEWROUTE}, Data: data}
	}
	local := route(unix.RtMsg{Type: unix.RTN_LOCAL, Scope: unix.RT_SCOPE_HOST})
	link := route(unix.RtMsg{Type: unix.RTN_UNICAST, Protocol: unix.RTPROT_KERNEL, Scope: unix.RT_SCOPE_LINK, Dst_len: 20})
	done := syscall.NetlinkMessage{Header: syscall.NlMsghdr{Type: unix.NLMSG_DONE}}
	require.True(t, localRoutes([]syscall.NetlinkMessage{local, done}))
	require.True(t, localRoutes([]syscall.NetlinkMessage{local, link, done}))

	for _, family := range []uint8{unix.AF_INET, unix.AF_INET6} {
		def := route(unix.RtMsg{Family: family, Type: unix.RTN_UNICAST})
		external := route(unix.RtMsg{Family: family, Type: unix.RTN_UNICAST, Dst_len: 16, Scope: unix.RT_SCOPE_UNIVERSE})
		require.False(t, localRoutes([]syscall.NetlinkMessage{local, link, def, done}))
		require.False(t, localRoutes([]syscall.NetlinkMessage{external, link, local, done}))
	}
	require.False(t, localRoutes(nil))
	require.False(t, localRoutes([]syscall.NetlinkMessage{local}))
	require.False(t, localRoutes([]syscall.NetlinkMessage{local, done, link}))
	broken := link
	broken.Data = link.Data[:1]
	require.False(t, localRoutes([]syscall.NetlinkMessage{local, broken, done}))
	broken = done
	broken.Header.Flags = unix.NLM_F_DUMP_INTR
	require.False(t, localRoutes([]syscall.NetlinkMessage{local, link, broken}))
	broken = done
	broken.Data = []byte{1, 0, 0, 0}
	require.False(t, localRoutes([]syscall.NetlinkMessage{local, link, broken}))
}
