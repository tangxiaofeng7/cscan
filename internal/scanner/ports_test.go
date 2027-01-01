package scanner

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParsePortsStaysInRange(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  []int
	}{
		{"80, 443 ,22", []int{80, 443, 22}},
		{"0-3", []int{1, 2, 3}},
		{"80,79-81,80", []int{80, 79, 81}},
		{"65530-65540", []int{65530, 65531, 65532, 65533, 65534, 65535}},
		{"65534-6553565535", []int{65534, 65535}},
		{"65535-99999999999999999999", []int{65535}},
		{"70000,abc,22,0,-1", []int{22}},
		{"abc-5,80-,1-2-3", nil},
		{"90-80", nil},
	} {
		require.Equal(t, tc.want, parsePorts(tc.input), tc.input)
	}
	require.Len(t, parsePorts("1-6553565535,1-65535"), maxPort)
	require.Len(t, parsePorts("top1000"), len(GetTop1000Ports()))
}

// naabu exits with an error for any expression that contains port 0, and a fully
// expanded 1-65535 exceeds the length limit of a single command-line argument.
func TestOptimizePortsForNaabu(t *testing.T) {
	for input, want := range map[string]string{
		"80, 443 ,22":   "22,80,443",
		"80,79-81,8000": "79-81,8000",
		"1-65535":       "1-65535",
		"0-65535":       "1-65535",
		"0-1000":        "1-1000",
		"0,1-65535":     "1-65535",
		"":              "",
		"90-80":         "90-80",
	} {
		require.Equal(t, want, optimizePortsForNaabu(input), input)
	}
	// 目标自带端口时，全端口范围会先被展开成逐个列出的形式。
	require.Equal(t, "1-65535", optimizePortsForNaabu(portsToString(parsePorts("1-65535"))))
}

func TestValidatePorts(t *testing.T) {
	for _, valid := range []string{"", "top100", "top1000", "80,443,8000-9000", "1-65535"} {
		require.NoError(t, ValidatePorts(valid), valid)
	}
	for _, invalid := range []string{"1-6553565535", "80,65536", "99999999999999999999"} {
		require.ErrorContains(t, ValidatePorts(invalid), "超出范围", invalid)
	}
}

// A zero probe timeout means "wait forever" to net.Dial; the TCP scanner must
// fall back to a bounded default without mutating the caller's options.
func TestPortScannerScanNormalizesZeroTimeout(t *testing.T) {
	opts := &PortScanOptions{Tool: "tcp", Ports: "1", Timeout: 0, Concurrent: 1}
	config := &ScanConfig{Target: "192.0.2.1:1", Options: opts, TaskLogger: func(string, string, ...interface{}) {}}
	start := time.Now()
	if _, err := NewPortScanner().Scan(context.Background(), config); err != nil {
		t.Fatalf("zero timeout must be normalized, not rejected: %v", err)
	}
	// 192.0.2.1:1 is a blackholed TEST-NET address; the dial must give up at the default.
	if elapsed := time.Since(start); elapsed > 2*defaultPortProbeTimeoutSeconds*time.Second {
		t.Fatalf("scan took %v; the probe timeout was not applied", elapsed)
	}
	if opts.Timeout != 0 {
		t.Fatalf("caller options mutated: %+v", opts)
	}

	invalid := &PortScanOptions{Tool: "tcp", Ports: "1", Rate: -1}
	if _, err := NewPortScanner().Scan(context.Background(), &ScanConfig{Target: "192.0.2.1:1", Options: invalid}); err == nil {
		t.Fatal("invalid options must be rejected before scanning")
	}
}
