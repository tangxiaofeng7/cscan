package notify

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestNotificationLabelDelivery(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	result := &NotifyResult{HighRiskInfo: &HighRiskInfo{HighRiskFingerprints: []string{"Nginx", "Legacy"}}}
	for _, tc := range []struct {
		name, label, provider, want string
	}{
		{"fpPlain", "nginx", "slack", "Nginx"},
		{"fpExact", "nginx[httpx]", "feishu", "Nginx"},
		{"legacy", "Legacy", "wecom", "Legacy"},
		{"card", "Nginx", "dingtalk", "Nginx"},
		{"noMatch", "ginx", "slack", ""},
		{"blank", "[empty]", "slack", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filter := &HighRiskFilter{Enabled: true, HighRiskFingerprints: []string{tc.label}}
			cfg := ConfigItem{Status: "enable", Provider: tc.provider, Config: receiptConfig, HighRiskFilter: filter}
			var bodies []string
			http.DefaultTransport = privacyTransport(func(req *http.Request) (*http.Response, error) {
				body, err := io.ReadAll(req.Body)
				bodies = append(bodies, string(body))
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":0,"errcode":0}`))}, err
			})
			m := NewNotifyManager()
			if err := m.LoadConfigs(filterConfigsByHighRisk([]ConfigItem{cfg}, result)); err != nil {
				t.Fatal(err)
			}
			if err := m.Send(t.Context(), result); err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(bodies) != 0 {
					t.Fatalf("unexpected deliveries: %d", len(bodies))
				}
				return
			}
			if len(bodies) != 1 || strings.Count(bodies[0], tc.want) != 1 || strings.Contains(bodies[0], "Legacy") != (tc.want == "Legacy") || strings.Contains(bodies[0], "Nginx") != (tc.want == "Nginx") {
				t.Errorf("expected just the matched label %q in one delivery, got %q", tc.want, bodies)
			}
			if len(result.HighRiskInfo.HighRiskFingerprints) != 2 {
				t.Error("shared notification mutated")
			}
		})
	}
}
