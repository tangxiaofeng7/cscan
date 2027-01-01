package worker

import (
	"encoding/json"
	"strings"
	"testing"
)

// The install key rides on every request and the WebSocket handshake, so a
// plaintext server address needs an explicit opt-in.
func TestResolveServerAddrPlaintextPolicy(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		optIn   bool
		want    string
		wantErr string
	}{
		{name: "https is always allowed", raw: " https://cscan.example.com:8443 ", want: "https://cscan.example.com:8443"},
		{name: "wss is always allowed", raw: "wss://cscan.example.com", want: "wss://cscan.example.com"},
		{name: "http refused by default", raw: "http://cscan.example.com:8888", wantErr: "refusing plaintext http://"},
		{name: "ws refused by default", raw: "ws://cscan.example.com", wantErr: "refusing plaintext ws://"},
		{name: "bare host is plaintext and refused", raw: "cscan.example.com:8888", wantErr: "refusing plaintext http://"},
		{name: "http allowed with opt-in", raw: "http://127.0.0.1:8888", optIn: true, want: "http://127.0.0.1:8888"},
		{name: "bare host allowed with opt-in", raw: "cscan.example.com:8888", optIn: true, want: "http://cscan.example.com:8888"},
		{name: "other scheme rejected", raw: "ftp://cscan.example.com", optIn: true, wantErr: "unsupported server address scheme"},
		{name: "empty address rejected", raw: "   ", optIn: true, wantErr: "server address is required"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(plaintextTransportOptIn, "")
			if c.optIn {
				t.Setenv(plaintextTransportOptIn, "1")
			}
			got, err := ResolveServerAddr(c.raw)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("want error containing %q, got %v (addr %q)", c.wantErr, err, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

// A dumped worker configuration must not carry the install key.
func TestWorkerConfigJSONOmitsInstallKey(t *testing.T) {
	data, err := json.Marshal(WorkerConfig{Name: "node", InstallKey: "fixture-install-key"})
	if err != nil || strings.Contains(string(data), "fixture-install-key") {
		t.Fatalf("serialized config = %s, err=%v", data, err)
	}
}

// Only the literal "1" opts in; a stray value must not silently enable plaintext.
func TestPlaintextTransportOptInIsExact(t *testing.T) {
	for _, value := range []string{"true", "yes", "0", ""} {
		t.Setenv(plaintextTransportOptIn, value)
		if _, err := ResolveServerAddr("http://127.0.0.1:8888"); err == nil {
			t.Fatalf("%s=%q must not allow plaintext", plaintextTransportOptIn, value)
		}
	}
}
