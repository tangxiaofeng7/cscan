package template

import (
	"strings"
	"testing"
)

// code templates execute arbitrary code on the worker; dos/fuzz templates can
// take the target service down. Both are imported disabled by default.
func TestUnsafeClass(t *testing.T) {
	cases := []struct {
		name     string
		protocol string
		tags     string
		want     string
	}{
		{"plain http", "http", "cve,rce", ""},
		{"no tags", "http", "", ""},
		{"code protocol wins over tags", "code", "dos", "code"},
		{"dos tag", "http", "cve,dos", "dos"},
		{"fuzz tag", "network", "Fuzz", "fuzz"},
		{"padded tag", "network", " fuzz ", "fuzz"},
		{"headless stays enabled", "headless", "headless", ""},
		{"unknown protocol", "", "intrusive", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var tags []string
			for _, tag := range strings.Split(c.tags, ",") {
				if tag != "" {
					tags = append(tags, tag)
				}
			}
			if got := UnsafeClass(c.protocol, tags); got != c.want {
				t.Fatalf("UnsafeClass(%q, %v) = %q, want %q", c.protocol, tags, got, c.want)
			}
		})
	}
}

// The classification consumes the same parsing the sync path uses.
func TestUnsafeClassFromTemplateContent(t *testing.T) {
	code := "id: x\ninfo:\n  name: y\n  tags: cve\ncode:\n  - engine:\n      - sh\n    source: echo hi\n"
	info, err := ParseTemplateInfo(code)
	if err != nil {
		t.Fatal(err)
	}
	if got := UnsafeClass(ParseProtocol(code), []string{info.Tags}); got != "code" {
		t.Fatalf("code protocol must be reported, got %q", got)
	}

	safe := "id: z\ninfo:\n  name: w\n  tags: cve,rce\nhttp:\n  - method: GET\n    path:\n      - \"{{BaseURL}}\"\n"
	info, err = ParseTemplateInfo(safe)
	if err != nil {
		t.Fatal(err)
	}
	if got := UnsafeClass(ParseProtocol(safe), []string{info.Tags}); got != "" {
		t.Fatalf("ordinary http template must stay enabled, got %q", got)
	}
}
