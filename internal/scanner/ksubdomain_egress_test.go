package scanner

import (
	"context"
	"os"
	"strings"
	"testing"

	"cscan/internal/egress"

	"github.com/stretchr/testify/require"
)

func TestBruteForceNeverLaunchesKsubdomainUnderEgress(t *testing.T) {
	route := proxyRoute("http", "proxy.example:8080", "", "")
	t.Cleanup(route.Close)
	ctx := egress.WithRoute(context.Background(), route)

	require.True(t, route.Substitutes("ksubdomain"), "ksubdomain has no proxy support and must be substituted")
	require.False(t, egress.CanLaunch(ctx, "ksubdomain"))
	require.False(t, bruteForceUsesKsubdomain(ctx, ""), "default engine under egress")
	require.False(t, bruteForceUsesKsubdomain(ctx, "ksubdomain"))

	require.True(t, bruteForceUsesKsubdomain(context.Background(), ""), "direct connection keeps the default engine")
	require.True(t, bruteForceUsesKsubdomain(context.Background(), "ksubdomain"))
	require.False(t, bruteForceUsesKsubdomain(context.Background(), "dnsx"))
}

func TestKsubdomainRejectsNonHostnameDomains(t *testing.T) {
	s := NewSubdomainBruteforceScanner()
	for _, domain := range []string{"../evil", "a/b", "example.com --help", "example.com\x00"} {
		_, err := s.bruteforceWithKSubdomainAndParseIP(context.Background(), domain, []string{"www"},
			&SubdomainBruteforceOptions{}, func(string, string, ...interface{}) {})
		require.Error(t, err, domain)
	}
}

func TestBruteforceReportsTotalFailure(t *testing.T) {
	// An empty PATH guarantees ksubdomain cannot start, standing in for a worker image
	// without the binary.
	t.Setenv("PATH", t.TempDir())
	var logs []string
	s := NewSubdomainBruteforceScanner()
	config := &ScanConfig{
		Target:  "example.com",
		Options: &SubdomainBruteforceOptions{Wordlist: "www\napi", Timeout: 1},
		TaskLogger: func(level, format string, args ...interface{}) {
			logs = append(logs, level+" "+format)
		},
	}

	_, err := s.Scan(context.Background(), config)
	require.Error(t, err, "every failed domain must surface as an error instead of 0 subdomains")
	require.False(t, strings.Contains(strings.Join(logs, "\n"), "ksubdomain execution completed"))

	entries, readErr := os.ReadDir("output")
	if readErr == nil {
		for _, entry := range entries {
			require.False(t, strings.HasPrefix(entry.Name(), "ksubdomain-"), "temporary file %s was not cleaned up", entry.Name())
		}
	}
}
