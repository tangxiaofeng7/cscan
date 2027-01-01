package worker

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/gobwas/ws/wsutil"
	"github.com/zeromicro/go-zero/core/logx"
)

func TestWorkerConnectionAuthErrorPrivacy(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errors.New("private transport details"), "authentication failed"},
		{&WSError{Code: 1004, Message: "private diagnostic"}, "authentication failed"},
		{ErrInvalidMessage, "invalid message"},
		{errAuthUnavailable, "认证服务暂时不可用"},
	} {
		var buf bytes.Buffer
		sendAuthFail(&buf, tc.err)
		data, _, err := wsutil.ReadServerData(&buf)
		if err != nil {
			t.Fatal(err)
		}
		var msg WSMessage
		var payload map[string]string
		if json.Unmarshal(data, &msg) != nil || msg.Type != WSTypeAuthFail ||
			json.Unmarshal(msg.Payload, &payload) != nil || len(payload) != 1 || payload["reason"] != tc.want {
			t.Fatal("unexpected authentication failure response")
		}
	}
}

// Use only the in-memory registry. In particular, no socket, Redis
// subscription or authentication service is needed to reproduce D-224.
func TestWorkerConnectionOwnership(t *testing.T) {
	for _, renamed := range []bool{false, true} {
		name := "same name"
		if renamed {
			name = "renamed"
		}
		t.Run(name, func(t *testing.T) {
			h := &WorkerWSHandler{}
			old := NewWorkerConnection(nil, "alpha", nil)
			h.registerConnection(old)
			if renamed {
				h.RenameConnection("alpha", "beta")
				if _, ok := h.GetConnection("alpha"); ok {
					t.Fatal("rename kept the previous key")
				}
			}
			key := old.GetWorkerName()
			if renamed && key != "beta" {
				t.Fatal("connection name did not follow the renamed key")
			}
			next := NewWorkerConnection(nil, key, nil)
			h.registerConnection(next)
			if !old.isClosed() {
				t.Fatal("replacement did not retire the old connection")
			}
			if err := old.Send(&WSMessage{Type: WSTypePong}); err != ErrConnectionClosed || len(old.sendChan) != 0 {
				t.Fatal("a retired connection accepted a message")
			}
			h.unregisterConnection(old)
			h.unregisterConnection(old)
			if current, ok := h.GetConnection(key); !ok || current != next || next.isClosed() {
				t.Fatal("late cleanup removed the replacement")
			}
			h.RenameConnection(key, "gamma")
			if current, ok := h.GetConnection("gamma"); !ok || current != next {
				t.Fatal("renamed connection not found")
			}
			h.unregisterConnection(next)
			if _, ok := h.GetConnection("gamma"); ok || !next.isClosed() {
				t.Fatal("cleanup left a renamed connection behind")
			}
		})
	}
	t.Run("conflicts", func(t *testing.T) {
		h := &WorkerWSHandler{}
		old := NewWorkerConnection(nil, "alpha", nil)
		a := NewWorkerConnection(nil, "alpha", nil)
		b := NewWorkerConnection(nil, "beta", nil)
		for _, wc := range []*WorkerConnection{old, a, b} {
			h.registerConnection(wc)
		}
		if h.renameConnection("alpha", "new", old, nil) || h.renameConnection("alpha", "beta", a, nil) {
			t.Fatal("accepted a stale rename or an occupied destination")
		}
		for name, wc := range map[string]*WorkerConnection{"alpha": a, "beta": b} {
			if got, ok := h.GetConnection(name); !ok || got != wc || wc.GetWorkerName() != name || wc.isClosed() {
				t.Fatal("conflicting rename changed a live entry")
			}
			h.unregisterConnection(wc)
		}
	})
}

func TestWorkerConnectionConcurrentReplacement(t *testing.T) {
	h := &WorkerWSHandler{}
	var group sync.WaitGroup
	entries := make([]*WorkerConnection, 16)
	for i := range entries {
		wc := NewWorkerConnection(nil, "alpha", nil)
		entries[i] = wc
		group.Go(func() { h.registerConnection(wc) })
	}
	group.Wait()
	current, ok := h.GetConnection("alpha")
	if !ok || current.isClosed() {
		t.Fatal("expected a live entry")
	}
	for _, wc := range entries {
		if wc != current {
			if !wc.isClosed() {
				t.Fatal("a superseded entry was left open")
			}
			group.Go(func() { h.unregisterConnection(wc) })
		}
	}
	group.Wait()
	if got, ok := h.GetConnection("alpha"); !ok || got != current {
		t.Fatal("concurrent cleanup lost the active entry")
	}
	h.unregisterConnection(current)
}

func TestWorkerConnectionCloseStopsEnqueue(t *testing.T) {
	conn := NewWorkerConnection(nil, "fixture", nil)
	// Leave the queue undrained. The number of accepted messages may vary,
	// but no sender may add an entry after Close has returned.
	msg := &WSMessage{Type: WSTypeControl, Payload: bytes.Repeat([]byte(" "), 128<<10)}
	msg.Payload[0] = '1'
	var ready, senders sync.WaitGroup
	const count = 24
	ready.Add(count)
	for range count {
		senders.Go(func() {
			ready.Done()
			if err := conn.Send(msg); err != nil && err != ErrConnectionClosed {
				t.Errorf("unexpected send error: %v", err)
			}
		})
	}
	ready.Wait()
	conn.Close()
	atClose := len(conn.sendChan)
	senders.Wait()
	if n := len(conn.sendChan); n != atClose {
		t.Fatalf("queue grew after close: %d -> %d", atClose, n)
	}
}

func TestWorkerConnectionRenameDelivery(t *testing.T) {
	const rename = `{"action":"rename","workerName":"alpha","newName":"beta"}`
	for _, state := range []string{"ready", "full", "closed", "occupied"} {
		t.Run(state, func(t *testing.T) {
			h := &WorkerWSHandler{}
			conn := NewWorkerConnection(nil, "alpha", nil)
			conn.sendChan = make(chan []byte, 1)
			h.registerConnection(conn)
			defer h.unregisterConnection(conn)
			var other *WorkerConnection
			switch state {
			case "full":
				conn.sendChan <- []byte("earlier")
			case "closed":
				conn.Close()
			case "occupied":
				other = NewWorkerConnection(nil, "beta", nil)
				h.registerConnection(other)
				defer h.unregisterConnection(other)
			}
			h.handleWorkerControlMessage(rename)
			old, oldOK := h.GetConnection("alpha")
			next, nextOK := h.GetConnection("beta")
			if state == "ready" {
				if oldOK || !nextOK || next != conn || conn.GetWorkerName() != "beta" {
					t.Fatal("successful rename did not update the registry and name together")
				}
				if len(conn.sendChan) != 1 || !bytes.Contains(<-conn.sendChan, []byte("WORKER_RENAME")) {
					t.Fatal("successful rename must enqueue exactly one notification")
				}
				return
			}
			if !oldOK || old != conn || conn.GetWorkerName() != "alpha" || nextOK != (other != nil) || next != other {
				t.Fatal("rejected rename changed the registry")
			}
			if state == "full" {
				if len(conn.sendChan) != 1 || string(<-conn.sendChan) != "earlier" {
					t.Fatal("full queue lost a previously accepted message")
				}
			} else if len(conn.sendChan) != 0 {
				t.Fatal("rejected rename enqueued a notification")
			}
		})
	}
}

func TestWorkerConnectionMessagePrivacy(t *testing.T) {
	var logs bytes.Buffer
	original := logx.Reset()
	defer logx.SetWriter(original)
	logx.SetWriter(logx.NewWriter(&logs))
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	wc := NewWorkerConnection(server, "fixture", nil)
	defer wc.Close()
	if err := client.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	// Read the actual wire frames, including a broken payload and an
	// unknown type. Neither is safe to interpolate into a diagnostic.
	written := make(chan error, 1)
	go func() {
		defer client.Close()
		for _, body := range []string{
			`{"payload":"private-invalid",`,
			`{"type":"private-type","payload":"private-body"}`,
			`{"type":"LOG","payload":{"worker":"private-claim","message":"private-legacy"}}`,
			`{"type":"PING"}`,
		} {
			if err := wsutil.WriteClientText(client, []byte(body)); err != nil {
				written <- err
				return
			}
		}
		written <- nil
	}()
	readPump(t.Context(), server, wc, nil)
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	if len(wc.sendChan) != 1 || !bytes.Contains(<-wc.sendChan, []byte(WSTypePong)) {
		t.Fatal("expected only the heartbeat reply after discarded frames")
	}
	if logs.Len() == 0 {
		t.Fatal("missing error diagnostics")
	}
	for _, marker := range []string{"private-invalid", "private-type", "private-body", "private-claim", "private-legacy"} {
		if bytes.Contains(logs.Bytes(), []byte(marker)) {
			t.Errorf("logged untrusted input from %s", marker)
		}
	}
}
