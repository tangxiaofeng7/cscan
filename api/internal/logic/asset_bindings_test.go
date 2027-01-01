package logic

import (
	"cscan/api/internal/types"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestImportAddressBindings(t *testing.T) {
	const host = "https://Portal.example/path"
	const other = "portal.example:8080"
	const ip = "192.0.2.100"
	req := &types.AssetImportReq{Targets: []string{host, other, ip}}
	bindings, err := importAddressBindings(req)
	require.NoError(t, err)
	require.Nil(t, bindings)
	req.AddressBindings = []types.AssetAddressBinding{{Target: host, IP: ip}}
	bindings, err = importAddressBindings(req)
	require.NoError(t, err)
	require.Len(t, bindings, 1)
	require.Equal(t, ip, bindings[host].IPName)
	require.Equal(t, uint32(0xc0000264), bindings[host].IPInt)
	for _, binding := range []types.AssetAddressBinding{
		{Target: other, IP: "192.0.2.101"}, {Target: ip, IP: ip}, {Target: "unknown.example", IP: ip},
		{Target: other, IP: "192.0.2.08"}, {Target: other, IP: "::1"}, {Target: other, IP: ""},
	} {
		req.AddressBindings = append(req.AddressBindings[:1], binding)
		bindings, err = importAddressBindings(req)
		require.Error(t, err)
		require.Nil(t, bindings)
	}
}
