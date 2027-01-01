package notify

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEmptyNotificationFilter(t *testing.T) {
	base := ConfigItem{Status: "enable", Provider: "webhook"}
	unrestricted := base
	unrestricted.HighRiskFilter = &HighRiskFilter{Enabled: true}
	restricted := base
	restricted.HighRiskFilter = &HighRiskFilter{Enabled: true, HighRiskPorts: []int{443}}
	for _, info := range []*HighRiskInfo{nil, {}, {HighRiskPorts: []int{80}}} {
		allowed := filterConfigsByHighRisk([]ConfigItem{base, unrestricted, restricted}, &NotifyResult{HighRiskInfo: info})
		require.Equal(t, []ConfigItem{base, unrestricted}, allowed)
	}
}

func TestNotificationClock(t *testing.T) {
	start := time.Date(2026, 12, 31, 15, 59, 59, 0, time.UTC)
	end := start.Add(time.Second).In(time.FixedZone("other", -5*3600))
	message := FormatMessage(&NotifyResult{StartTime: start, EndTime: end}, "{{startTime}} / {{endTime}}")
	require.Equal(t, "2026-12-31 23:59:59 / 2027-01-01 00:00:00", message)
}

// Capture all requests in memory, including unexpected destinations.
func captureWebhook(t *testing.T) <-chan *http.Request {
	t.Helper()
	requests := make(chan *http.Request, 8)
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = privacyTransport(func(req *http.Request) (*http.Response, error) {
		requests <- req
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
	})
	return requests
}

func TestNotificationReportIsolation(t *testing.T) {
	requests := captureWebhook(t)
	manager := NewNotifyManager()
	var configs []ConfigItem
	for _, name := range []string{"first", "second", "empty"} {
		item := ConfigItem{Provider: "webhook", Status: "enable", Config: `{"url":"https://` + name + `.invalid"}`}
		if name != "empty" {
			item.WebURL = "https://" + name + ".example/app/"
		}
		configs = append(configs, item)
	}
	require.NoError(t, manager.LoadConfigs(configs))
	result := &NotifyResult{TaskId: "fixture"}
	require.NoError(t, manager.Send(t.Context(), result))
	require.Empty(t, result.ReportURL)
	require.Len(t, requests, 3)
	links := map[string]string{}
	for range 3 {
		req := <-requests
		var data struct {
			ReportURL string `json:"reportUrl"`
		}
		require.NoError(t, json.NewDecoder(req.Body).Decode(&data))
		links[req.URL.Host] = data.ReportURL
	}
	require.Equal(t, map[string]string{
		"first.invalid":  "https://first.example/app/report?taskId=fixture",
		"second.invalid": "https://second.example/app/report?taskId=fixture",
		"empty.invalid":  "",
	}, links)
}

func TestWebhookBodySubstitutions(t *testing.T) {
	requests := captureWebhook(t)
	result := &NotifyResult{TaskName: "line\n\t\"quoted\" \\ {{assetCount}}", AssetCount: 42}
	provider := NewWebhookProvider(WebhookConfig{
		URL: "https://fixture.invalid", BodyTemplate: `{"name":"{{taskName}}","count":{{assetCount}}}`,
	})
	require.NoError(t, provider.Send(t.Context(), result))
	require.Len(t, requests, 1)
	body, err := io.ReadAll((<-requests).Body)
	require.NoError(t, err)
	var data map[string]any
	require.NoError(t, json.Unmarshal(body, &data))
	require.Equal(t, map[string]any{"name": result.TaskName, "count": float64(42)}, data)

	provider.config.BodyTemplate = `{"private":{{taskName}}}`
	result.TaskName = `1,"injected":true`
	err = provider.Send(t.Context(), result)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private")
	require.Empty(t, requests)
}
