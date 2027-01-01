package scanner

import "testing"

// masscan only reports IPs. Each result must be attributed to the domain that
// actually resolved to that IP; unrelated IPs keep their own identity instead of
// being lumped under the first domain target.
func TestAttributeMasscanHostUsesResolutionMap(t *testing.T) {
	ipToDomain := map[string]string{
		"192.0.2.10": "a.example.com",
		"192.0.2.11": "b.example.com",
	}

	a := attributeMasscanHost(ipToDomain, "192.0.2.10", 443)
	if a.Host != "a.example.com" || a.Authority != "a.example.com:443" || a.Category != "domain" {
		t.Fatalf("wrong attribution: %+v", a)
	}
	if len(a.IPV4) != 1 || a.IPV4[0].IP != "192.0.2.10" {
		t.Fatalf("resolved IPv4 must be kept on the asset: %+v", a.IPV4)
	}

	b := attributeMasscanHost(ipToDomain, "192.0.2.11", 22)
	if b.Host != "b.example.com" {
		t.Fatalf("second domain must keep its own identity: %+v", b)
	}

	plain := attributeMasscanHost(ipToDomain, "198.51.100.7", 80)
	if plain.Host != "198.51.100.7" || plain.Authority != "198.51.100.7:80" || plain.Category != "ipv4" {
		t.Fatalf("unmapped IP must be recorded as itself: %+v", plain)
	}
	if plain.IPV4 != nil {
		t.Fatalf("IP targets resolve their geolocation later; no pre-filled IPv4 expected: %+v", plain.IPV4)
	}
}
