package mcpbridge

import (
	"context"
	"strings"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestSelectionIsSingleAndAuthorized(t *testing.T) {
	org := model.Organization{Id: primitive.NewObjectID()}
	id := org.Id.Hex()
	ctx := context.WithValue(t.Context(), identityKey{}, identity{organizations: []model.Organization{org}})
	s := &service{}
	for _, f := range []map[string][]string{
		nil, {}, {"project": {""}}, {"project": {primitive.NewObjectID().Hex()}},
		{"project": {id, id}}, {"project": {id}, "task": {id}}, {"task": {"a", "b"}},
		{"task": {"a"}}, {"task": {"a [cscan:]"}}, {"task": {label("x", primitive.NilObjectID.Hex())}},
	} {
		_, _, err := s.selection(ctx, f)
		require.ErrorIs(t, err, denied)
	}
	selected, task, err := s.selection(ctx, map[string][]string{"project": {id}})
	require.NoError(t, err)
	require.Equal(t, org, selected)
	require.Empty(t, task)
}

func TestDisclosureOnlyLinksExplicitAddresses(t *testing.T) {
	orgID := primitive.NewObjectID().Hex()
	d := disclosure{orgID: orgID, bindings: map[string][]string{}}
	standalone := inventoryRow{ID: primitive.NewObjectID(), Host: "10.32.1.99", Port: 8443, Scheme: "https"}
	host := inventoryRow{ID: primitive.NewObjectID(), Host: "portal.example", Port: 80, Scheme: "http"}
	for _, row := range []inventoryRow{standalone, host} {
		_, err := d.add(row)
		require.NoError(t, err)
	}
	require.NotContains(t, d.domains()[0], "ip", "being in the same organization does not establish a binding")
	require.NotContains(t, d.services[0], "url", "a literal IP must not create a root domain")
	require.Equal(t, standalone.ID.Hex(), d.services[0]["sourceId"])
	require.Equal(t, standalone.Host, d.services[0]["ip"])
	host.IP.IpV4 = []model.IPV4{{IPName: standalone.Host}}
	for _, port := range []int{8080, 8081} {
		host.Port = port
		host.ID = primitive.NewObjectID()
		_, err := d.add(host)
		require.NoError(t, err)
	}
	domains := d.domains()
	require.Len(t, domains, 1)
	require.Equal(t, []string{standalone.Host}, domains[0]["ip"])
	require.Equal(t, host.Host, domains[0]["host"])
	require.Equal(t, "http://portal.example:8081/", d.services[3]["url"])
	require.ElementsMatch(t, []string{standalone.Host, host.Host}, strings.Split(d.scope(), "\n"))
}

func TestInvalidInventoryValuesAreRejectedAtomically(t *testing.T) {
	for _, tc := range []struct{ host, ip string }{
		{"", ""}, {"bad\nname.example", ""}, {"user@host.example", ""}, {"bad..host", ""},
		{"10.32.1.01", ""}, {"service.example", "not-an-address"}, {"service.example", "10.1.2.3/24"},
		{"service.example", "::1"}, {"service.example", "10.0.0.2\n"},
	} {
		d := disclosure{orgID: primitive.NewObjectID().Hex(), bindings: map[string][]string{}}
		rec := inventoryRow{ID: primitive.NewObjectID(), Host: tc.host, Port: 443, Scheme: "https"}
		if tc.ip != "" {
			rec.IP.IpV4 = []model.IPV4{{IPName: "10.1.2.3"}, {IPName: tc.ip}}
		}
		_, err := d.add(rec)
		require.ErrorIs(t, err, denied)
		require.Empty(t, d.services)
		require.Empty(t, d.domains())
		require.Empty(t, d.scope())
	}
}

func TestInventoryUsesOriginalValues(t *testing.T) {
	for _, tc := range []struct{ address, name, group string }{
		{"198.51.100.77", "org.invalid", "org.invalid"},
		{"10.84.21.8", "Inventory.Department.Org.test", "org.test"},
		{"172.24.6.81", "api.dev.lan", "dev.lan"},
		{"192.168.23.104", "console.private.example", "private.example"},
	} {
		address, name := tc.address, tc.name
		t.Run(name, func(t *testing.T) {
			d := disclosure{orgID: primitive.NewObjectID().Hex(), bindings: map[string][]string{}}
			domain := inventoryRow{ID: primitive.NewObjectID(), Host: name, Scheme: "https", Port: 443,
				IP: model.IP{IpV4: []model.IPV4{{IPName: address}}}}
			literal := inventoryRow{ID: primitive.NewObjectID(), Host: address, Scheme: "https", Port: 8443}
			for _, row := range []inventoryRow{domain, literal} {
				got, err := d.add(row)
				require.NoError(t, err)
				require.Equal(t, []string{address}, got)
			}
			require.Equal(t, "https://"+name+"/", d.services[0]["url"])
			require.Equal(t, address, d.services[1]["ip"])
			require.Equal(t, []map[string]any{{"host": name, "ip": []string{address}}}, d.domains())
			require.ElementsMatch(t, []string{address, tc.group}, strings.Split(d.scope(), "\n"))
		})
	}
}
