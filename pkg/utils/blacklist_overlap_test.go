package utils

import "testing"

func TestBlacklistCIDRAndRangeOverlap(t *testing.T) {
	testCases := []struct {
		name    string
		rule    string
		target  string
		blocked bool
	}{
		{"target CIDR contains blacklisted CIDR", "10.1.0.0/16", "10.0.0.0/8", true},
		{"target CIDR inside blacklisted CIDR", "10.0.0.0/8", "10.1.2.0/24", true},
		{"disjoint CIDRs", "10.1.0.0/16", "10.2.0.0/16", false},
		{"blacklisted single IP inside target CIDR", "192.168.1.5", "192.168.1.0/24", true},
		{"single IP inside blacklisted CIDR", "10.0.0.0/8", "10.5.5.5", true},
		{"target range contains blacklisted CIDR", "10.1.0.0/16", "10.0.0.0-10.9.255.255", true},
		{"target range disjoint from blacklisted CIDR", "10.1.0.0/16", "10.2.0.0-10.2.255.255", false},
		{"blacklisted CIDR covers whole target range", "10.0.0.0/8", "10.1.0.0-10.1.0.255", true},
		{"blacklisted single IP inside target range", "10.1.2.3", "10.1.0.0-10.1.255.255", true},
		{"IPv6 CIDR overlap", "2001:db8::/32", "2001:db8:1::/48", true},
		{"IPv6 CIDRs disjoint", "2001:db8::/32", "2001:db9::/48", false},
		{"address family mismatch", "10.1.0.0/16", "2001:db8::/32", false},
		{"URL target still matches network", "10.0.0.0/8", "http://10.1.2.3:8080/path", true},
		{"domain rule ignores CIDR target", "*.gov.cn", "10.0.0.0/8", false},
		{"domain target unaffected by CIDR rule", "10.0.0.0/8", "example.com", false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			matcher := NewBlacklistMatcher([]string{tc.rule})
			if got := matcher.IsBlacklisted(tc.target); got != tc.blocked {
				t.Fatalf("IsBlacklisted(%q) with rule %q = %v, want %v", tc.target, tc.rule, got, tc.blocked)
			}
		})
	}
}

func TestFilterTargetsDropsOverlappingCIDR(t *testing.T) {
	matcher := NewBlacklistMatcher([]string{"10.1.0.0/16", "172.16.0.0/12"})
	kept := matcher.FilterTargets([]string{"10.0.0.0/8", "10.2.0.0/16", "192.168.1.0/24", "example.com"})

	want := []string{"10.2.0.0/16", "192.168.1.0/24", "example.com"}
	if len(kept) != len(want) {
		t.Fatalf("FilterTargets kept %v, want %v", kept, want)
	}
	for i := range want {
		if kept[i] != want[i] {
			t.Fatalf("FilterTargets kept %v, want %v", kept, want)
		}
	}
}
