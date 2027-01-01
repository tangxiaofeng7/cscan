package scanner

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// Line formats below were verified against ffuf v2.3.0 (pkg/ffuf.Result JSON tags,
// printed per result by -json) and feroxbuster 2.14 (FeroxResponse, one line per
// response in --json --silent mode). A killed process leaves its last line cut.
func TestParseFFufNDJSONKeepsEveryCompleteResult(t *testing.T) {
	stdout := `{"input":{"FUZZ":"YWRtaW4="},"position":12,"status":200,"length":1234,"words":100,"lines":20,"content-type":"text/html","redirectlocation":"","url":"http://example.test/admin","duration":12345678,"scraper":null,"resultfile":"","host":"example.test"}
{"input":{"FUZZ":"YmFjawtvZmZpY2U="},"position":13,"status":301,"length":0,"words":0,"lines":0,"content-type":"","redirectlocation":"/backup/","url":"http://example.test/backup","duration":2000000,"scraper":null,"resultfile":"","host":"example.test"}
{"input":{"FUZZ":"dHJ1bmNhdGVk"},"position":14,"status":200,"length":99,"wo`

	results := parseFFufNDJSON(stdout)
	require.Len(t, results, 2, "a truncated trailing line is dropped, complete lines survive")
	require.Equal(t, "http://example.test/admin", results[0].Url)
	require.Equal(t, 200, results[0].StatusCode)
	require.Equal(t, int64(1234), results[0].ContentLength)
	require.Equal(t, int64(12345678), results[0].DurationNs)
	require.Equal(t, "/backup/", results[1].RedirectLocation)
	require.Empty(t, parseFFufNDJSON(""), "no output must not error")
}

func TestParseFeroxbusterNDJSONSkipsConfigurationRecord(t *testing.T) {
	data := `{"type":"configuration","url":"http://example.test/FUZZ","timeout":10}
{"type":"response","url":"http://example.test/admin","path":"/admin","status":200,"content_length":1234,"word_count":100,"line_count":20,"headers":{"content-type":"text/html"},"extension":"","method":"GET"}
{"type":"response","url":"http://example.test/backup","path":"/backup","status":301,"content_length":0,"word_count":0,"line_count":0,"headers":{},"extension":"","method":"GET"}
{"type":"statistics","total_expected":500,"total_scanned":499}`
	results := parseFeroxbusterNDJSON([]byte(data))
	require.Len(t, results, 2)
	require.Equal(t, "/admin", results[0].Path)
	require.Equal(t, 200, results[0].Status)
	require.Equal(t, int64(1234), results[0].ContentLength)
}

// Without the binary every target fails. The phase status is derived from the
// Scan error, so a missing tool must not look like a clean scan with zero paths.
func TestDirScannersReportTotalFailure(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	config := func() *ScanConfig {
		return &ScanConfig{
			Assets:  []*Asset{{Host: "192.0.2.10", Port: 80, IsHTTP: true, Service: "http", Category: "ipv4"}},
			Options: &FFufOptions{Paths: []string{"admin"}, Threads: 1, Timeout: 1},
			TaskLogger: func(string, string, ...interface{}) {
			},
		}
	}

	result, err := NewFFufScanner().Scan(context.Background(), config())
	require.Error(t, err)
	require.NotNil(t, result)
	require.Empty(t, result.Assets)

	result, err = NewFeroxbusterScanner().Scan(context.Background(), config())
	require.Error(t, err)
	require.NotNil(t, result)
	require.Empty(t, result.Assets)
}

func TestDirScannerScanKeepsContextError(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := NewFFufScanner().Scan(ctx, &ScanConfig{
		Assets:  []*Asset{{Host: "192.0.2.10", Port: 80, IsHTTP: true, Service: "http"}},
		Options: &FFufOptions{Paths: []string{"admin"}, Threads: 1, Timeout: 1},
		TaskLogger: func(string, string, ...interface{}) {
		},
	})
	require.ErrorIs(t, err, context.Canceled)
}

// ffuf -o is written only when the run finishes; the streamed -json form is what
// survives a timeout.
func TestFFufArgsStreamJSONLines(t *testing.T) {
	ffufArgs := buildFFufArgs("http://192.0.2.10/FUZZ", "words.txt", &FFufOptions{Threads: 5, Timeout: 3})
	require.Contains(t, ffufArgs, "-json")
	require.Contains(t, ffufArgs, "-noninteractive")
	require.NotContains(t, ffufArgs, "-o")
}
