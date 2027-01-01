package worker

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"cscan/internal/egress"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

const (
	trafficTestTask = "018d9213-cd9f-7e0a-8dc2-59f17f9b2d7a-13"
	trafficTestNode = "0123456789abcdef01234567"
)

func TestProxyTrafficShutdownAndPrivacy(t *testing.T) {
	var disabled *proxyTrafficLogger
	disabled.close()
	require.Nil(t, disabled.observer(trafficTestTask, trafficTestNode, "Office"))
	var saved []model.ProxyTrafficRecord
	logger := newProxyTrafficLogger(func(rows []model.ProxyTrafficRecord) error {
		saved = append(saved, rows...)
		return nil
	})
	t.Cleanup(logger.close)
	require.Nil(t, logger.observer(trafficTestTask, "https://fixture-private", "Office"))
	event := egress.HTTPAuditEvent{At: time.Now(), Method: "POST", Status: 0, DurationMS: 14}
	logger.observer(trafficTestTask, trafficTestNode, "办公室 · 1")(event)
	for _, name := range []string{"password:fixture-private", "https://fixture-private", "fixture-private@host:443"} {
		logger.observer("https://fixture-private", trafficTestNode, name)(event)
	}
	logger.close()
	logger.observer(trafficTestTask, trafficTestNode, "Office")(event)
	logger.close()
	require.Len(t, saved, 4)
	require.Equal(t, model.ProxyTrafficRecord{At: event.At, TaskID: trafficTestTask, NodeID: trafficTestNode,
		NodeName: "办公室 · 1", Method: "POST", DurationMS: 14}, saved[0])
	for _, row := range saved[1:] {
		require.Empty(t, row.TaskID)
		require.Equal(t, trafficTestNode, row.NodeName)
	}
}

func TestProxyTrafficBoundedDuringStoreFailure(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var saved []model.ProxyTrafficRecord
	first := true
	logger := newProxyTrafficLogger(func(rows []model.ProxyTrafficRecord) error {
		if first {
			first = false
			close(started)
			<-release
			return errors.New("fixture-private")
		}
		saved = append(saved, rows...)
		return nil
	})
	t.Cleanup(logger.close)
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	record := logger.observer(trafficTestTask, trafficTestNode, "Office")
	record(egress.HTTPAuditEvent{Method: "GET"})
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("background write did not start")
	}
	ready := make(chan struct{})
	go func() {
		defer close(ready)
		for i := range model.ProxyRequestLimit + 10 {
			record(egress.HTTPAuditEvent{Method: "GET", Status: 200, DurationMS: int64(i)})
		}
	}()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("the store blocked a request")
	}
	unblock()
	logger.close()
	require.Len(t, saved, model.ProxyRequestLimit)
	for _, row := range saved {
		require.GreaterOrEqual(t, row.DurationMS, int64(10))
	}
}

func TestProxyTrafficMongo(t *testing.T) {
	db := egressDatabase(t)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(proxy.Close)
	node := egressNode(t, proxy.Listener.Addr().String(), "http", "")
	logger := newProxyTrafficLogger(func(rows []model.ProxyTrafficRecord) error {
		return model.RecordProxyTraffic(context.Background(), db, rows)
	})
	t.Cleanup(logger.close)
	route := egress.NewRoute(egress.Candidate{NodeID: node.ID, Name: node.Name, Protocol: node.Protocol,
		Host: node.Host, Port: node.Port, Username: "fixture-private", Password: "fixture-private"})
	t.Cleanup(route.Close)
	route.AuditHTTP = logger.observer(trafficTestTask, route.NodeID, route.Name)
	req, err := http.NewRequestWithContext(t.Context(), "POST", proxy.URL+"/fixture-private?key=fixture-private",
		strings.NewReader("fixture-private"))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer fixture-private")
	resp, err := route.Client(proxy.Client()).Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	logger.close()
	logs, err := model.ReadProxyTraffic(t.Context(), db)
	require.NoError(t, err)
	require.Len(t, logs.Items, 1)
	record := logs.Items[0]
	require.Equal(t, trafficTestTask, record.TaskID)
	require.Equal(t, node.ID, record.NodeID)
	require.Equal(t, node.Name, record.NodeName)
	require.Equal(t, "POST", record.Method)
	require.Equal(t, 202, record.Status)
	require.False(t, record.At.IsZero())
	raw, err := db.Collection("proxy_request_log").FindOne(t.Context(), bson.M{"_id": "traffic"}).Raw()
	require.NoError(t, err)
	require.NotContains(t, string(raw), "fixture-private")
	require.NotContains(t, string(raw), "127.0.0.1")
}
