package scanner

import (
	"context"
	"strings"
	"testing"
)

func TestValidatePositionalTargets(t *testing.T) {
	if err := ValidatePositionalTargets([]string{"192.0.2.10", "example.com", "10.0.0.0/24", "[2001:db8::1]:443"}); err != nil {
		t.Fatalf("plain targets rejected: %v", err)
	}
	for _, bad := range []string{"-oN /tmp/x", "--script=vuln", "  -iL /etc/passwd", "--"} {
		if err := ValidatePositionalTargets([]string{"192.0.2.10", bad}); err == nil {
			t.Fatalf("target %q accepted, want rejected", bad)
		}
	}
}

func TestNmapArgsKeepTargetsAfterSeparator(t *testing.T) {
	var got []string
	scanner := NewNmapScanner()
	scanner.commandRunner = func(_ context.Context, args []string) nmapCommandResult {
		got = append([]string(nil), args...)
		return nmapCommandResult{}
	}

	scanNmapTestPort(t, scanner, context.Background(), []string{"--script=vuln", "192.0.2.10", "-oN", "/tmp/x"}, 443)

	sep := -1
	for i, arg := range got {
		if arg == "--" {
			sep = i
			break
		}
	}
	if sep < 0 {
		t.Fatalf("nmap args %v lack the -- separator", got)
	}
	for _, arg := range got[:sep] {
		if strings.Contains(arg, "script") || arg == "-oN" || arg == "/tmp/x" {
			t.Fatalf("option position holds %q in %v", arg, got)
		}
	}
	hosts := got[sep+1:]
	if len(hosts) != 2 || hosts[0] != "192.0.2.10" || hosts[1] != "/tmp/x" {
		t.Fatalf("hosts after -- = %v, want the two non-option tokens only", hosts)
	}
}

func TestValidateNmapArgsRejectsPositionalTokens(t *testing.T) {
	cases := []struct {
		args string
		ok   bool
	}{
		{"", true},
		{"-sV --version-intensity 5", true},
		{"-sV --version-intensity=5", true},
		{"-p80,443 -Pn", true},
		{"--top-ports 100", true},
		{"-sV 6.6.6.6", false},
		{"--top-ports 100 10.0.0.1", false},
		{"-Pn example.com", false},
	}
	for _, tc := range cases {
		err := ValidateNmapArgs(tc.args)
		if tc.ok && err != nil {
			t.Fatalf("ValidateNmapArgs(%q) = %v, want nil", tc.args, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("ValidateNmapArgs(%q) accepted a positional host", tc.args)
		}
	}
}

func TestMasscanRefusesOptionLikeTargets(t *testing.T) {
	scanner := NewMasscanScanner()
	config := &ScanConfig{
		Options: &MasscanOptions{Ports: "80", Rate: 100},
		Targets: []string{"192.0.2.10", "--echo"},
	}

	if _, err := scanner.Scan(context.Background(), config); err == nil {
		t.Fatal("masscan accepted a target that reads as an option")
	}
}

func TestDnsxSingleDomainPassesTargetThroughListFile(t *testing.T) {
	got := dnsxSingleDomainArgs("/tmp/dnsx-list.txt", &DnsxOptions{Timeout: 1, Retries: 1, Resolvers: []string{"1.1.1.1"}})

	listIdx := -1
	for i, arg := range got {
		if arg == "-l" {
			listIdx = i
		}
		if strings.HasPrefix(arg, "-o") {
			t.Fatalf("dnsx args %v contain an output flag", got)
		}
	}
	if listIdx < 0 || listIdx+1 >= len(got) || got[listIdx+1] != "/tmp/dnsx-list.txt" {
		t.Fatalf("dnsx args %v do not carry the list file via -l", got)
	}
}
