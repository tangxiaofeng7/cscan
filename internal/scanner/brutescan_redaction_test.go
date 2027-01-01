package scanner

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"cscan/internal/scanner/brute"
)

type fixedBrutePlugin struct{ password string }

func (p *fixedBrutePlugin) Name() string                            { return "fake" }
func (p *fixedBrutePlugin) DefaultPort() int                        { return 6379 }
func (p *fixedBrutePlugin) Probe(context.Context, string, int) bool { return true }
func (p *fixedBrutePlugin) Brute(_ context.Context, host string, port int, usernames, _ []string, _ int) *brute.BruteResult {
	return &brute.BruteResult{Host: host, Port: port, Username: usernames[0], Password: p.password, Success: true}
}

// The task log is readable by every scanner operator; the weak password itself only
// belongs in the vulnerability record.
func TestBruteServiceKeepsPasswordsOutOfTaskLog(t *testing.T) {
	const secret = "S3cretPassw0rd"
	var logs []string
	logger := func(level, format string, args ...interface{}) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	scanner := NewBruteScanScanner()
	config := &BruteScanConfig{Threads: 1, Timeout: 1, ServiceDicts: map[string][]ServiceDictEntry{
		"fake": {{Username: "admin", Password: secret}},
	}}

	result := scanner.bruteService(context.Background(), &fixedBrutePlugin{password: secret}, "192.0.2.10", 6379, []string{"admin"}, []string{secret}, config, "fake", logger)
	if result == nil || !result.Success || result.Password != secret {
		t.Fatalf("bruteService result = %#v, want the weak password in the result record", result)
	}

	joined := strings.Join(logs, "\n")
	if strings.Contains(joined, secret) {
		t.Fatalf("task log contains the password:\n%s", joined)
	}
	if !strings.Contains(joined, "admin") || !strings.Contains(joined, "口令见漏洞详情") {
		t.Fatalf("task log should name the user and point to the vulnerability record:\n%s", joined)
	}
}
