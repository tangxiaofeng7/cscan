package notification

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/internal/model"
	"cscan/pkg/notify"
	"cscan/pkg/testdb"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestNotificationCredentialDeliveryMongo(t *testing.T) {
	const shared = "fixture-notification-service"
	ctx, db := t.Context(), testdb.Open(t)
	cache := miniredis.RunT(t)
	cache.RequireAuth(shared)
	rdb := redis.NewClient(&redis.Options{Addr: cache.Addr(), Password: shared})
	t.Cleanup(func() { rdb.Close() })
	require.NoError(t, rdb.Ping(ctx).Err())
	service := NewService(db, rdb)
	received := make(chan string, 8)
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			TaskID string `json:"taskId"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/active" || r.Header.Get("X-Fixture") != "synthetic" ||
			json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("unexpected channel, headers or payload")
		}
		w.WriteHeader(http.StatusNoContent)
		received <- body.TaskID
	}))
	t.Cleanup(sink.Close)
	add := func(key, path string) *model.NotifyConfig {
		t.Helper()
		config, err := json.Marshal(notify.WebhookConfig{
			URL: sink.URL + path, Headers: map[string]string{"X-Fixture": "synthetic"},
		})
		require.NoError(t, err)
		doc := &model.NotifyConfig{Provider: "webhook", Config: string(config)}
		require.NoError(t, model.NewNotifyConfigStore(db, key).Insert(ctx, doc))
		return doc
	}
	send := func() (string, error) {
		t.Helper()
		id := primitive.NewObjectID()
		_, err := db.Collection("maintask").InsertOne(ctx, model.MainTask{
			Id: id, TaskId: id.Hex(), Name: "fixture", Status: "SUCCESS",
		})
		require.NoError(t, err)
		return id.Hex(), service.NotifyTaskCompleted(ctx, id.Hex(), "SUCCESS")
	}

	locked := add("fixture-other-service", "/locked")
	id, err := send()
	require.ErrorIs(t, err, model.ErrNotifyCredentialsUnavailable)
	require.False(t, cache.Exists("cscan:task:notified:"+id))

	active := add(shared, "/active")
	require.NoError(t, service.NotifyTaskCompleted(ctx, id, "SUCCESS"))
	select {
	case got := <-received:
		require.Equal(t, id, got)
	case <-time.After(5 * time.Second):
		t.Fatal("readable channel did not receive the local notification")
	}
	require.NoError(t, service.NotifyTaskCompleted(ctx, id, "SUCCESS"))
	key := "cscan:task:notified:" + id
	// A delayed cleanup from an earlier attempt must leave this owner alone.
	deleted, err := releaseNotification.Run(ctx, rdb, []string{key}, "expired-owner").Int()
	require.NoError(t, err)
	require.Zero(t, deleted)
	require.Equal(t, 24*time.Hour, cache.TTL(key))
	store := model.NewNotifyConfigStore(db, shared)
	for _, doc := range []*model.NotifyConfig{active, locked} {
		row, err := store.FindById(ctx, doc.Id.Hex())
		require.NoError(t, err)
		require.NotNil(t, row)
		require.NoError(t, store.UpdateChannel(ctx, row, bson.M{"status": model.StatusDisable}))
	}
	_, err = send()
	require.NoError(t, err)
	select {
	case <-received:
		t.Fatal("duplicate, disabled or unreadable delivery")
	case <-time.After(200 * time.Millisecond):
	}
}
