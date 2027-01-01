package utils

import "testing"

func TestIsSubdomainPublicSuffix(t *testing.T) {
	for _, root := range []string{"example.com.cn", "example.co.uk"} {
		for _, name := range []string{root, "https://" + root + ":8443/page"} {
			if IsSubdomain(name) {
				t.Errorf("registrable domain %q classified as a child", name)
			}
		}
		child := "edge." + root
		if !IsSubdomain(child) || GetRootDomain(child) != root {
			t.Errorf("%q should belong to %q", child, root)
		}
	}
}
