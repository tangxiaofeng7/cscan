package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Exercise the real entry point without opening a network connection.
func TestInitializationFailureExitsNonzero(t *testing.T) {
	if os.Getenv("CSCAN_TEST_BAD_CONFIG_CHILD") == "1" {
		t.Setenv("CSCAN_JWT_SECRET", "test-only")
		t.Setenv("CSCAN_MONGO_URI", "invalid-scheme://")
		main()
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInitializationFailureExitsNonzero$")
	cmd.Env = append(os.Environ(), "CSCAN_TEST_BAD_CONFIG_CHILD=1")
	output, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 ||
		!bytes.Contains(output, []byte("Failed to initialize service")) {
		t.Fatalf("service initialization did not report failure and exit 1 (%v)", err)
	}
}
