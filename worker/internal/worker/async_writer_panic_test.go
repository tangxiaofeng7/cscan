package worker

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"cscan/internal/scanner"
)

// A panic in the consumer must not strand queued batches: new requests are rejected so
// callers write synchronously, and everything already queued is still flushed.
func TestAsyncResultWriter_PanicRejectsNewRequestsAndDrainsQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var flushed atomic.Int32
		var poisoned atomic.Bool
		poisoned.Store(true)
		w := NewAsyncResultWriter(AsyncWriterConfig{
			ChanSize: 8, MaxAssetsBatch: 1, FlushTimeout: time.Second, FlushInterval: time.Hour,
		}, AsyncWriteCallbacks{
			SaveAssets: func(_ context.Context, _ string, _ string, assets []*scanner.Asset) error {
				if poisoned.Swap(false) {
					panic("storage callback failure")
				}
				flushed.Add(int32(len(assets)))
				return nil
			},
		})
		w.Start()
		enqueue := func(host string) bool {
			return w.Enqueue(&asyncWriteRequest{
				kind: asyncWriteAssets, mainTaskID: "fixture", assets: []*scanner.Asset{{Host: host}},
			})
		}

		if !enqueue("a") || !enqueue("b") {
			t.Fatal("both requests were accepted before the consumer ran")
		}
		synctest.Wait()

		if got := flushed.Load(); got != 2 {
			t.Fatalf("flushed %d assets after recovery, want the queued request drained as well", got)
		}
		if enqueue("c") {
			t.Fatal("request accepted after the consumer goroutine died; caller must fall back to a synchronous write")
		}
		w.Stop()
	})
}

func TestAsyncResultWriter_NilRequestsAndAssetsAreIgnored(t *testing.T) {
	w := NewAsyncResultWriter(defaultAsyncWriterConfig(), AsyncWriteCallbacks{})
	batches := make(map[string]*asyncPendingBatch)
	w.appendRequest(batches, nil)
	w.appendRequest(batches, &asyncWriteRequest{
		kind: asyncWriteAssets, mainTaskID: "fixture", assets: []*scanner.Asset{nil, {Host: "a"}, nil},
	})

	if len(batches) != 1 || len(batches[asyncBatchKey("fixture", "")].assets) != 1 {
		t.Fatalf("nil request or nil asset reached the batch: %#v", batches)
	}
}
