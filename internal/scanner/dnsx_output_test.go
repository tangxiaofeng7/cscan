package scanner

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// dnsx -json emits a/aaaa/cname arrays and a resolver array (verified against
// dnsx v1.3.1, which marshals retryabledns.DNSData). A parser that models any of
// them differently resolves nothing, so brute-force subdomain discovery and
// wildcard filtering silently come back empty on the CLI path.
func TestParseDnsxLineReadsRecordArrays(t *testing.T) {
	host, answer, ok := parseDnsxLine(`{"host":"a.example.com","ttl":300,"resolver":["1.1.1.1:53"],"a":["192.0.2.1","192.0.2.9"],"aaaa":["2001:db8::1"],"cname":["edge.example.net."]}`)
	require.True(t, ok)
	require.Equal(t, "a.example.com", host)
	require.Equal(t, []string{"192.0.2.1", "192.0.2.9", "2001:db8::1"}, answer.IPs)
	require.Equal(t, "edge.example.net", answer.CNAME, "trailing dot is stripped")

	_, answer, ok = parseDnsxLine(`{"host":"dangling.example.com","resolver":["1.1.1.1:53"],"cname":["gone.s3.amazonaws.com"]}`)
	require.True(t, ok, "a CNAME-only host is still an answer")
	require.Empty(t, answer.IPs)
	require.Equal(t, "gone.s3.amazonaws.com", answer.CNAME)

	for _, line := range []string{``, `not json`, `{"host":"nx.example.com"}`, `{"a":["192.0.2.1"]}`} {
		_, _, ok = parseDnsxLine(line)
		require.False(t, ok, line)
	}
}

func TestApplyResolvedAnswersFillsAssetsFromOneBatch(t *testing.T) {
	answers := map[string]resolvedHost{
		"a.example.com":   {IPs: []string{"192.0.2.1", "2001:db8::1"}, CNAME: "edge.example.net"},
		"bad.example.com": {IPs: []string{"not-an-ip"}},
	}
	results := []SubfinderResult{{Host: "a.example.com"}, {Host: "bad.example.com"}, {Host: "nx.example.com"}}

	assets := applyResolvedAnswers(answers, results)
	require.Len(t, assets, 3, "unresolved hosts stay as domain assets")

	a := assets[0]
	require.Equal(t, "a.example.com", a.Host)
	require.Equal(t, "domain", a.Category)
	require.Len(t, a.IPV4, 1)
	require.Equal(t, "192.0.2.1", a.IPV4[0].IP)
	require.Len(t, a.IPV6, 1)
	require.Equal(t, "2001:db8::1", a.IPV6[0].IP)
	require.Equal(t, "edge.example.net", a.CName)

	require.Empty(t, assets[1].IPV4, "an unparseable address is ignored")
	require.Empty(t, assets[1].CName)

	require.Empty(t, assets[2].IPV4)
	require.Empty(t, assets[2].IPV6)
	require.Equal(t, "nx.example.com", assets[2].Authority)
}

// A worker image without subfinder must surface the failure: the phase status is
// derived from the Scan error, and the task log must say what happened.
func TestSubfinderScanReportsTotalFailure(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	var logs []string
	s := NewSubfinderScanner()
	config := &ScanConfig{
		Target:  "example.com",
		Options: &SubfinderOptions{Timeout: 1, MaxEnumerationTime: 1, Threads: 1},
		TaskLogger: func(level, format string, args ...interface{}) {
			logs = append(logs, level+" "+fmt.Sprintf(format, args...))
		},
	}

	result, err := s.Scan(context.Background(), config)
	require.Error(t, err)
	require.NotNil(t, result)
	require.Empty(t, result.Assets)
	require.Contains(t, strings.Join(logs, "\n"), "WARN [Subfinder] enumeration failed for example.com")
}

func TestSubfinderScanReturnsContextError(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := NewSubfinderScanner().Scan(ctx, &ScanConfig{
		Target:  "example.com",
		Options: &SubfinderOptions{Timeout: 1, MaxEnumerationTime: 1, Threads: 1},
		TaskLogger: func(string, string, ...interface{}) {
		},
	})
	require.ErrorIs(t, err, context.Canceled, "a canceled scan must not report the domain as covered")
}
