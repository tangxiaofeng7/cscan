package worker

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

// The caller already schedules these requests. A retry in the HTTP layer
// would multiply the number of requests and consume the caller's deadline.
type failingTransport struct{ calls int }

func (rt *failingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.calls++
	if req.Body != nil {
		req.Body.Close()
	}
	return nil, io.EOF
}

func TestWorkerPeriodicRequestsDoNotRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := NewWorkerHTTPClient("http://worker.invalid", "", "fixture")
		rt := &failingTransport{}
		client.httpClient.Transport = rt
		if _, err := client.Heartbeat(t.Context(), &HeartbeatReq{}); !errors.Is(err, io.EOF) || rt.calls != 1 {
			t.Fatalf("heartbeat: calls=%d err=%v, want one attempt and EOF", rt.calls, err)
		}
		rt.calls = 0
		if _, err := client.GetTaskControlSignals(t.Context(), nil); !errors.Is(err, io.EOF) || rt.calls != 1 {
			t.Fatalf("control poll: calls=%d err=%v, want one attempt and EOF", rt.calls, err)
		}
	})
}

func TestWSAuthenticationAfterClose(t *testing.T) {
	client := NewWorkerWSClient(DefaultWSClientConfig("ws://%zz", "fixture", ""))
	client.Close()
	if err := client.authenticate(); err == nil {
		t.Error("authentication succeeded after the connection was cleared")
	}
	if err := client.sendPingDirect(); err == nil {
		t.Error("heartbeat succeeded after the connection was cleared")
	}
}

// Use a pipe and virtual time. No socket is opened and all reconnects are
// cancelled before the first dial. Close the peer first to unblock any read.
func pipeClient(t *testing.T) (*WorkerWSClient, net.Conn) {
	t.Helper()
	client := NewWorkerWSClient(DefaultWSClientConfig("ws://%zz", "fixture", ""))
	local, peer := net.Pipe()
	client.conn = local
	client.connected.Store(true)
	client.authenticated.Store(true)
	t.Cleanup(client.Close)
	t.Cleanup(func() { peer.Close() })
	return client, peer
}

func TestWSReadPumpYieldsDuringAuthentication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, peer := pipeClient(t)
		resume := client.pauseRead()
		client.wg.Add(1)
		go client.readPump(context.Background())

		// A frame sent during authentication must not be consumed by readPump.
		written := make(chan error, 1)
		go func() {
			_, err := peer.Write([]byte{0x81, 2, '{', '}'})
			written <- err
		}()
		synctest.Wait()
		if len(written) != 0 {
			t.Fatal("read pump stole the authentication reply")
		}
		resume()
		synctest.Wait()
		select {
		case err := <-written:
			if err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("read pump never resumed")
		}
	})
}

// 等待消息时不能占着连接锁，否则停机与重连都要等到读超时：前者会使容器在任务收尾之前被强制终止，
// 后者期间收不到控制信号。
func TestWSBlockedReadLeavesConnectionFree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, _ := pipeClient(t)
		client.wg.Add(1)
		go client.readPump(context.Background())
		synctest.Wait()
		if !client.connMu.TryLock() {
			t.Fatal("a blocked read holds the connection lock")
		}
		client.connMu.Unlock()
		client.Close()
	})
}

func TestWSQueueBackpressure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := NewWorkerWSClient(DefaultWSClientConfig("ws://%zz", "fixture", ""))
		defer client.Close()
		message := &WSMessage{Type: WSTypePong}
		// A burst of 257 frames exhausted the old queue before the writer
		// ran. Keep the boundary without prescribing the new capacity.
		for i := 0; i < 257; i++ {
			if err := client.sendMessage(message); err != nil {
				t.Fatalf("burst rejected at frame %d: %v", i+1, err)
			}
		}
		for len(client.sendChan) < cap(client.sendChan) {
			client.sendChan <- nil
		}
		if err := client.sendMessage(message); err == nil {
			t.Fatal("full queue silently accepted a message")
		}
		<-client.sendChan
		if err := client.sendMessage(message); err != nil {
			t.Fatalf("queue remained blocked after draining one frame: %v", err)
		}
	})
}

func TestWSWritesAreSerialized(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, peer := pipeClient(t)
		client.wg.Add(1)
		go client.writePump(context.Background())
		if err := client.sendMessage(&WSMessage{Type: WSTypePong}); err != nil {
			t.Fatal(err)
		}
		// Block each writer inside net.Pipe.Write, then verify both hold
		// the same mutex for the entire write, including a direct ping.
		readFrame := func() {
			t.Helper()
			synctest.Wait()
			if client.writeMu.TryLock() {
				client.writeMu.Unlock()
				t.Fatal("writer did not hold the shared lock")
			}
			// Drain a short masked client frame (header, mask, payload).
			var header [2]byte
			if _, err := io.ReadFull(peer, header[:]); err != nil {
				t.Fatal(err)
			}
			if header[1] < 128 || header[1]&127 >= 126 {
				t.Fatal("expected a short masked WebSocket frame")
			}
			if _, err := io.CopyN(io.Discard, peer, 4+int64(header[1]&127)); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		readFrame()
		time.Sleep(client.config.WriteTimeout + time.Second)
		go func() {
			if err := client.sendPingDirect(); err != nil {
				t.Errorf("ping reused an expired write deadline: %v", err)
			}
		}()
		readFrame()
	})
}

type brokenWriter struct{ net.Conn }

func (brokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestWSWriteFailureStartsReconnect(t *testing.T) {
	for _, source := range []string{"deadline", "queued", "ping"} {
		t.Run(source, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, peer := pipeClient(t)
				if source == "deadline" {
					peer.Close()
				} else {
					client.conn = brokenWriter{client.conn}
				}
				client.wg.Add(1)
				if source != "ping" {
					go client.writePump(context.Background())
					if err := client.sendMessage(&WSMessage{Type: WSTypePong}); err != nil {
						t.Fatal(err)
					}
				} else {
					go client.pingPump(context.Background())
					synctest.Wait()
					time.Sleep(client.config.PingInterval)
				}
				synctest.Wait()
				if !client.reconnecting.Load() || client.IsConnected() || client.conn != nil {
					t.Error("write failure must discard the broken connection and start reconnecting")
				}
			})
		})
	}
}
