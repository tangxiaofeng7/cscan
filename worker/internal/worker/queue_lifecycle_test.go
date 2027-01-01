package worker

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
)

func TestIdleQueueWakesWithoutPolling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := NewTaskQueueManager(1, 0)
		done := make(chan bool, 2)
		for range cap(done) {
			go func() {
				task, _, ok := q.DequeueWait(context.Background())
				done <- task == nil && !ok
			}()
		}
		synctest.Wait()
		if len(done) != 0 {
			t.Fatal("empty queue must block until signalled")
		}
		q.Stop()
		q.Stop()
		// Wait does not advance virtual time. A polling sleep or a missed
		// broadcast would leave at least one of the two readers blocked.
		synctest.Wait()
		if len(done) != cap(done) || !<-done || !<-done {
			t.Fatal("stop must release every idle reader immediately")
		}
	})
}

func TestResultQueueSurvivesReplacement(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if err := os.Mkdir("log", 0755); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		q := newWorkerResultQueue(func(context.Context, *TaskResultReq) error { return errors.New("offline") })
		if err := q.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		defer q.Stop()
		if err := q.Enqueue(&TaskResultReq{MainTaskId: "pending"}); err != nil {
			t.Fatal(err)
		}
	})
	// Recreate the working directory with only the Compose volume attached.
	replacement := t.TempDir()
	if err := os.CopyFS(filepath.Join(replacement, "log"), os.DirFS("log")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(replacement)
	// Use the same virtual clock epoch so the record has not expired.
	synctest.Test(t, func(t *testing.T) {
		var got []string
		reopened := newWorkerResultQueue(func(_ context.Context, req *TaskResultReq) error {
			got = append(got, req.MainTaskId)
			return nil
		})
		if n := reopened.Size(); n != 1 {
			t.Fatalf("persistent volume retained %d records, want one", n)
		}
		reopened.replayAll(t.Context())
		reopened.replayAll(t.Context())
		if !slices.Equal(got, []string{"pending"}) || reopened.Size() != 0 {
			t.Fatalf("replayed %v, remaining=%d, want one confirmed record", got, reopened.Size())
		}
	})
}

func TestResultQueueBoundsStoredFields(t *testing.T) {
	// Exercise the disk round trip. Calling the truncation helper directly
	// would pass even if a queue writer stopped using it.
	body := strings.Repeat("x", 128*1024)
	media := strings.Repeat("a", 2*1024*1024)
	req := &TaskResultReq{MainTaskId: "sample", Assets: []AssetDocument{
		{HttpBody: body, Screenshot: media, IconData: []byte(media)},
		{HttpBody: "short", Screenshot: "small", IconData: []byte("icon")},
	}}
	rows := []VulDocument{{Result: body, Extra: body, Request: &body, Response: &body}}
	var got *TaskResultReq
	var details *VulResultReq
	q := NewResultQueue(t.TempDir(), 8, func(_ context.Context, r *TaskResultReq) error {
		got = r
		return nil
	})
	q.SetVulReplayFn(func(_ context.Context, r *VulResultReq) error {
		details = r
		return nil
	})
	if err := q.Enqueue(req); err != nil {
		t.Fatal(err)
	}
	if err := q.EnqueueVul(req, rows); err != nil {
		t.Fatal(err)
	}
	q.replayAll(t.Context())
	if got == nil || len(got.Assets) != 2 || details == nil || len(details.Vuls) != 1 || q.Size() != 0 {
		t.Fatal("missing records after disk round trip")
	}
	large, small, detail := got.Assets[0], got.Assets[1], details.Vuls[0]
	if detail.Request == nil || detail.Response == nil {
		t.Fatal("lost non-empty text fields")
	}
	for _, value := range []string{large.HttpBody, detail.Result, detail.Extra, *detail.Request, *detail.Response} {
		if !strings.HasPrefix(value, body[:4096]) || len(value) > 4096+64 {
			t.Fatal("expected a bounded 4 KiB text preview and optional truncation note")
		}
	}
	if !strings.HasPrefix(large.Screenshot, media[:1<<20]) || len(large.Screenshot) > (1<<20)+64 ||
		!bytes.Equal(large.IconData, []byte(media[:1<<20])) {
		t.Fatal("expected a bounded 1 MiB media preview")
	}
	if small.HttpBody != "short" || small.Screenshot != "small" || string(small.IconData) != "icon" {
		t.Fatal("small fields changed")
	}
	original := req.Assets[0]
	if len(body) != 128*1024 || original.HttpBody != body || original.Screenshot != media ||
		!bytes.Equal(original.IconData, []byte(media)) || rows[0].Result != body || rows[0].Extra != body ||
		rows[0].Request != &body || rows[0].Response != &body {
		t.Fatal("queue modified caller-owned data")
	}
}

func TestResultQueueSameTick(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		// Same time and same key prefix: a timestamp-only filename would
		// silently replace the previous record even on a slow filesystem.
		var got []string
		q := NewResultQueue(dir, 8, func(_ context.Context, req *TaskResultReq) error {
			got = append(got, "asset/"+req.MainTaskId)
			return nil
		})
		q.SetVulReplayFn(func(_ context.Context, req *VulResultReq) error {
			got = append(got, "risk/"+req.MainTaskId)
			return nil
		})
		for _, id := range []string{"12345678A", "12345678B"} {
			req := &TaskResultReq{MainTaskId: id}
			if err := q.Enqueue(req); err != nil {
				t.Fatal(err)
			}
			if err := q.EnqueueVul(req, []VulDocument{{TaskId: id}}); err != nil {
				t.Fatal(err)
			}
		}
		q.replayAll(t.Context())
		slices.Sort(got)
		want := []string{"asset/12345678A", "asset/12345678B", "risk/12345678A", "risk/12345678B"}
		if !slices.Equal(got, want) || q.Size() != 0 {
			t.Fatalf("replayed %v, remaining=%d, want each typed result exactly once", got, q.Size())
		}
	})
}

func TestResultQueueRetainsUnconfirmedRecords(t *testing.T) {
	dir := t.TempDir()
	q := NewResultQueue(dir, 8, func(context.Context, *TaskResultReq) error {
		t.Fatal("directory or risk record was treated as an asset")
		return nil
	})
	const id = "fixture"
	if err := q.EnqueueVul(&TaskResultReq{MainTaskId: id}, []VulDocument{{TaskId: id}}); err != nil {
		t.Fatal(err)
	}
	if err := q.EnqueueDirScan(&SaveDirScanResultReq{
		MainTaskId: id, Results: []DirScanResultDocument{{Title: "fixture"}},
	}); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(dir, "000.json")
	if err := os.WriteFile(broken, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	q.SetVulReplayFn(func(_ context.Context, req *VulResultReq) error {
		if req.MainTaskId != id || len(req.Vuls) != 1 || req.Vuls[0].TaskId != id {
			t.Fatal("risk record lost its identity or contents")
		}
		attempts++
		if attempts == 1 {
			return errors.New("offline")
		}
		return nil
	})
	directories := 0
	q.SetDirScanReplayFn(func(_ context.Context, req *SaveDirScanResultReq) error {
		if req.MainTaskId != id || len(req.Results) != 1 || req.Results[0].Title != "fixture" {
			t.Fatal("directory record lost its identity or contents")
		}
		directories++
		return nil
	})
	for pass := 1; pass <= 2; pass++ {
		q.replayAll(t.Context())
		if directories != 1 || attempts != pass || q.Size() != 3-pass {
			t.Fatalf("pass %d: directories=%d risk attempts=%d remaining=%d", pass, directories, attempts, q.Size())
		}
	}
	if data, err := os.ReadFile(broken); err != nil || string(data) != "{" {
		t.Error("corrupt record was deleted or overwritten")
	}
}
