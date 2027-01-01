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

func TestAsyncNotificationAfterRequestEnds(t *testing.T) {
	delivered := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			TaskID string `json:"taskId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("invalid notification JSON: %v", err)
		}
		delivered <- body.TaskID
	}))
	defer server.Close()
	config, err := json.Marshal(map[string]string{"url": server.URL})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	SendNotificationAsync(ctx, []ConfigItem{
		{Status: "enable", Provider: "webhook", Config: string(config)},
	}, &NotifyResult{TaskId: "fixture"})
	select {
	case id := <-delivered:
		require.Equal(t, "fixture", id)
	case <-time.After(5 * time.Second):
		t.Fatal("finished request cancelled asynchronous delivery")
	}
}
