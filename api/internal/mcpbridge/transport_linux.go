package mcpbridge

import (
	"encoding/binary"
	"syscall"

	"golang.org/x/sys/unix"
)

// Linux containers on a Docker internal bridge have independent interfaces,
// with kernel-created on-link routes and no gateway. Check the namespace on
// every disclosure, without resolving or examining any inventory address.
func localInventoryTransport() bool {
	raw, err := syscall.NetlinkRIB(unix.RTM_GETROUTE, unix.AF_UNSPEC)
	if err != nil {
		return false
	}
	messages, err := syscall.ParseNetlinkMessage(raw)
	return err == nil && localRoutes(messages)
}

func localRoutes(messages []syscall.NetlinkMessage) bool {
	local := false
	for i, msg := range messages {
		if msg.Header.Flags&unix.NLM_F_DUMP_INTR != 0 {
			return false
		}
		switch msg.Header.Type {
		case unix.NLMSG_DONE:
			return local && i == len(messages)-1 &&
				(len(msg.Data) == 0 || len(msg.Data) >= 4 && binary.NativeEndian.Uint32(msg.Data) == 0)
		case unix.RTM_NEWROUTE:
			var route unix.RtMsg
			if _, err := binary.Decode(msg.Data, binary.NativeEndian, &route); err != nil {
				return false
			}
			switch route.Type {
			case unix.RTN_LOCAL:
				local = true
			case unix.RTN_BROADCAST, unix.RTN_UNREACHABLE, unix.RTN_BLACKHOLE, unix.RTN_PROHIBIT:
				// Local broadcasts and negative routes do not forward traffic.
			case unix.RTN_UNICAST:
				if route.Dst_len == 0 || route.Scope != unix.RT_SCOPE_LINK || route.Protocol != unix.RTPROT_KERNEL {
					return false
				}
				attrs, err := syscall.ParseNetlinkRouteAttr(&msg)
				if err != nil {
					return false
				}
				for _, attr := range attrs {
					switch attr.Attr.Type {
					case unix.RTA_GATEWAY, unix.RTA_VIA, unix.RTA_MULTIPATH, unix.RTA_ENCAP:
						return false
					}
				}
			default:
				return false
			}
		default:
			return false
		}
	}
	return false // An incomplete dump cannot establish the network boundary.
}
