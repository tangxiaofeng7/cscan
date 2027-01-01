package model

import (
	"net/netip"
	"strings"
)

// InvalidInventoryAddress prevents ambiguous numeric-only hostnames in
// manual registrations, including shortened or zero-padded IPv4 strings.
func InvalidInventoryAddress(host string) bool {
	if strings.Trim(host, ".0123456789") != "" {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err != nil || !ip.Is4()
}
