package worker

import (
	"bytes"
	"context"
	"errors"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"cscan/internal/scanner"
	"cscan/internal/scheduler"
	"cscan/pkg/testdb"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Use a virtual clock. There is no work queue, network connection or job.
// Merely storing a STOP without cancelling its context is a regression.
func TestOwnedControlCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newTestWorker(1)
		task := &scheduler.TaskInfo{
			MainTaskId: "parent", TaskId: "child", DispatchGeneration: "current", LeaseToken: "fixture",
		}
		if !w.registerOwnedTask(task) {
			t.Fatal("could not register fixture")
		}
		defer w.releaseOwnedTask(task)
		ctx, cancel := w.createTaskContext(t.Context(), task)
		defer cancel()
		synctest.Wait()
		stop := scheduler.TaskControlEnvelope{
			IntentID: "stop", MainTaskID: task.MainTaskId, TaskID: task.TaskId, Action: "STOP",
			DispatchGeneration: "previous", Timestamp: time.Now(),
		}
		w.handleControlSignal(&stop)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if ctx.Err() != nil {
			t.Fatal("a previous generation cancelled this context")
		}
		stop.DispatchGeneration = task.DispatchGeneration
		w.handleControlSignal(&stop)
		select {
		case <-ctx.Done():
			if !errors.Is(ctx.Err(), context.Canceled) || t.Context().Err() != nil {
				t.Fatal("STOP must cancel only the owned context")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("STOP did not cancel the owned context")
		}
	})
}

// Exercise the driver's real client lifecycle without opening any sockets.
type offlineMongoDialer struct{}

func (offlineMongoDialer) DialContext(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("network disabled in shutdown test")
}

func TestDatabasePoolIsolationMongo(t *testing.T) {
	data := testdb.Open(t)
	// Use the same database name and server with an independent pool.
	// Distinct database handles backed by the same client would still
	// compete for the same connections.
	status := testdb.Open(t).Client().Database(data.Name())
	for _, separate := range []bool{true, false} {
		w := newTestWorker(1)
		w.workerName, w.instanceID, w.taskProtocol = "fixture", uuid.NewString(), scheduler.TaskProtocolV1
		w.mongoDB, w.mongoClient = data, data.Client()
		want := data.Client()
		if separate {
			w.SetStatusMongoDB(status.Client(), status)
			want = status.Client()
		} else {
			w.SetStatusMongoDB(nil, nil)
		}
		// Only constructor wiring and index setup run. No Redis connection,
		// background worker or external request is needed.
		if err := w.SetRedis(nil); err != nil {
			t.Fatal(err)
		}
		if w.mongoDB.Client() != data.Client() || w.schedClient.mongoDB.Client() != want {
			t.Fatalf("unexpected storage pool assignment (separate=%t)", separate)
		}
	}
}

func TestWorkerClosesDatabasePools(t *testing.T) {
	newPool := func() *mongo.Client {
		t.Helper()
		opts := options.Client().SetHosts([]string{"127.0.0.1:1"}).SetDirect(true).
			SetDialer(offlineMongoDialer{}).SetServerSelectionTimeout(200 * time.Millisecond)
		client, err := mongo.Connect(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = client.Disconnect(context.Background()) })
		return client
	}
	w := newTestWorker(1)
	w.ctx, w.cancel = context.WithCancel(t.Context())
	w.shutdownDone = make(chan struct{})
	direct, status := newPool(), newPool()
	w.mongoClient, w.statusClient = direct, status
	// A graceful shutdown must wait for accepted writes before closing
	// their clients. Two callers must observe the same completed shutdown.
	w.taskAsyncWG.Add(1)
	done := make(chan struct{}, 2)
	for range cap(done) {
		go func() {
			w.Stop()
			done <- struct{}{}
		}()
	}
	select {
	case <-w.stopChan:
	case <-time.After(5 * time.Second):
		w.taskAsyncWG.Done()
		t.Fatal("shutdown did not stop acquisition")
	}
	if len(done) != 0 {
		t.Error("shutdown returned while a writer was still active")
	}
	w.taskAsyncWG.Done()
	for range cap(done) {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("shutdown did not finish")
		}
	}
	for name, client := range map[string]*mongo.Client{"direct": direct, "status": status} {
		if err := client.Ping(t.Context(), nil); !errors.Is(err, mongo.ErrClientDisconnected) {
			t.Errorf("%s pool still live after shutdown: %v", name, err)
		}
	}
}

// 排空超时后，在途任务应被中断并留给其他节点，已产生的结果仍要入库。
func TestForcedShutdownInterruptsTasksAndKeepsResults(t *testing.T) {
	w := newTestWorker(1)
	w.ctx, w.cancel = context.WithCancel(t.Context())
	w.shutdownDone = make(chan struct{})
	saved := make(chan int, 1)
	w.asyncWriter = NewAsyncResultWriter(AsyncWriterConfig{FlushInterval: time.Hour}, AsyncWriteCallbacks{
		SaveAssets: func(_ context.Context, _, _ string, assets []*scanner.Asset) error {
			saved <- len(assets)
			return nil
		},
	})
	w.asyncWriter.Start()

	task := &scheduler.TaskInfo{TaskId: "task", DispatchGeneration: "current", LeaseToken: "fixture"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.registerTaskLeaseState(task, cancel)
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		<-ctx.Done()
		_ = w.saveAssetResultWithFallback(context.Background(), "task", "", []*scanner.Asset{{Host: "192.0.2.1", Port: 80}})
	}()

	exited := make(chan struct{})
	go w.drainAndExit(20*time.Millisecond, func() { close(exited) })
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not interrupt the running task")
	}
	if !w.taskLeaseLost(task) {
		t.Error("an interrupted task must not report a result")
	}
	select {
	case n := <-saved:
		if n != 1 {
			t.Errorf("saved %d assets, want 1", n)
		}
	default:
		t.Error("buffered results were lost on forced shutdown")
	}
}

// Logging starts before a persistent sink is ready. Both logger types must
// still emit a single formatted diagnostic when that sink is unavailable.
func TestTaskLoggerLifetimeWithoutDatabase(t *testing.T) {
	previous, writer := globalMongoLogger, logx.Reset()
	t.Cleanup(func() {
		globalMongoLogger = previous
		logx.SetWriter(writer)
	})
	globalMongoLogger = nil
	var out bytes.Buffer
	logx.SetWriter(logx.NewWriter(&out))
	NewWorkerLoggerWS("fixture").Error("offline worker %d", 312)
	NewTaskLoggerWS("fixture", "fixture-task-id").Error("offline task %d", 418)
	for _, marker := range []string{"offline worker 312", "offline task 418", "fixture-task-id"} {
		if n := bytes.Count(out.Bytes(), []byte(marker)); n != 1 {
			t.Errorf("console fallback for %q occurred %d times, want exactly once", marker, n)
		}
	}
}

func TestTaskLoggerLifetime(t *testing.T) {
	w := newTestWorker(1)
	previous := globalMongoLogger
	t.Cleanup(func() { globalMongoLogger = previous })
	run, err := OpenRunDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spool, err := openLogSpool(run.path, defaultSpoolLimits)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { run.finish(spool.close()) })
	globalMongoLogger = &MongoLogger{run: run, spool: spool, wake: make(chan struct{}, 1)}
	w.taskLog("alpha-1", LevelInfo, "first")
	first, ok := w.taskLoggers.Load("alpha")
	if !ok {
		t.Fatal("logger must survive an individual call")
	}
	w.taskLog("other", LevelInfo, "other")
	w.taskLog("alpha-2", LevelInfo, "second")
	if second, ok := w.taskLoggers.Load("alpha"); !ok || second != first {
		t.Fatal("sibling calls replaced the shared logger")
	}
	w.cleanupTaskLogger("alpha")
	if _, ok := w.taskLoggers.Load("alpha"); ok {
		t.Fatal("completed task retained its logger")
	}
	if other, ok := w.taskLoggers.Load("other"); !ok || other == first {
		t.Fatal("cleanup crossed task boundaries")
	}
	records, err := spool.next(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 3 {
		t.Fatalf("spooled %d entries, want 3", len(records))
	}
	for index, task := range []string{"alpha", "other", "alpha"} {
		var row mongoLogDoc
		if err := bson.Unmarshal(records[index], &row); err != nil {
			t.Fatal(err)
		}
		if row.TaskId != task || row.Seq != int64(index+1) {
			t.Fatalf("log entry %d out of sequence or assigned to another task", index)
		}
	}
}
