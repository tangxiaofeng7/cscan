//go:build !linux

package mcpbridge

import "net"

// Outside Linux the bridge route check is unavailable. Preserve the local
// standalone deployment without assuming an arbitrary network is isolated.
func localInventoryTransport() bool {
	interfaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	active := false
	for _, nic := range interfaces {
		if nic.Flags&net.FlagUp == 0 {
			continue
		}
		if nic.Flags&net.FlagLoopback == 0 {
			return false
		}
		active = true
	}
	return active
}
