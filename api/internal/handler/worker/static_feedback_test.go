package worker

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Inspect the response in memory. Never run the returned program or contact a host.
func TestWindowsFailureFeedback(t *testing.T) {
	w := httptest.NewRecorder()
	WorkerTunePsHandler(nil)(w, httptest.NewRequest(http.MethodGet, "/", nil))
	body := w.Body.String()
	if w.Code != http.StatusOK || body == "" {
		t.Fatal("missing response")
	}
	for _, line := range strings.Split(body, "\n") {
		if _, message, ok := strings.Cut(line, "Write-Error "); ok &&
			(strings.Contains(message, "$a") || strings.Contains(message, "$env:")) {
			t.Error("failure message interpolates private input")
		}
		if strings.Contains(line, "Write-Host \"") && strings.Contains(line, "$env:") {
			t.Error("progress message interpolates private input")
		}
	}
	last := strings.LastIndex(body, "Invoke-Expression ")
	if last < 0 {
		t.Fatal("missing status boundary")
	}
	status := body[last:]
	if !strings.Contains(status, "if (-not $? -or $LASTEXITCODE -ne 0)") ||
		!strings.Contains(status, "exit 1") || strings.Contains(status, "完成") {
		t.Error("missing failure exit or unverified completion message")
	}
}
