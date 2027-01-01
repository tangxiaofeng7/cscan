package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLoadConfigsReportsFailureAndClearsOldChannels(t *testing.T) {
	manager := NewNotifyManager()
	good := ConfigItem{Status: "enable", Provider: "webhook", Config: "{}"}
	bad := ConfigItem{Status: "enable", Provider: "webhook", Config: "{"}
	disabled := ConfigItem{Status: "disable", Provider: "webhook", Config: "{}"}
	require.NoError(t, manager.LoadConfigs([]ConfigItem{good, bad}))
	require.Equal(t, []string{"webhook"}, manager.ChannelNames())
	require.Error(t, manager.LoadConfigs([]ConfigItem{disabled, bad}))
	require.Empty(t, manager.ChannelNames())
	require.NoError(t, manager.LoadConfigs([]ConfigItem{disabled}))
	require.Empty(t, manager.ChannelNames())
}

func TestNotificationOutlivesRequest(t *testing.T) {
	deliveries := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload NotifyResult
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" ||
			json.NewDecoder(r.Body).Decode(&payload) != nil {
			t.Error("invalid webhook request")
		}
		w.WriteHeader(http.StatusNoContent)
		deliveries <- payload.TaskName
	}))
	defer server.Close()
	config, err := json.Marshal(map[string]string{"url": server.URL})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result := &NotifyResult{TaskName: "daily \"summary\"\n报表"}
	SendNotificationAsync(ctx, []ConfigItem{{Status: "enable", Provider: "webhook", Config: string(config)}}, result)
	select {
	case got := <-deliveries:
		require.Equal(t, result.TaskName, got)
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled request prevented delivery")
	}
}

func TestDeliveryErrorsDoNotEchoPrivateResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "sensitive diagnostic", http.StatusBadGateway)
	}))
	defer server.Close()
	provider := NewWebhookProvider(WebhookConfig{URL: server.URL})
	for _, err := range []error{
		provider.Send(t.Context(), &NotifyResult{}),
		postJSON(t.Context(), server.URL, struct{}{}),
	} {
		require.ErrorContains(t, err, "502")
		require.NotContains(t, err.Error(), "sensitive diagnostic")
	}
}
