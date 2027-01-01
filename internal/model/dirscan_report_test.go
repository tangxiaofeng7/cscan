package model

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestDirectoryWriteConflictMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	dirs := NewDirScanResultModel(db)
	coll := dirs.Collection()
	_, err := coll.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "url", Value: -1}}, Options: options.Index().SetName("directory_ledger_url"),
	})
	require.NoError(t, err)
	require.Error(t, dirs.Upsert(ctx, &DirScanResult{URL: "single"}))
	require.Error(t, dirs.UpsertMany(ctx, []*DirScanResult{{URL: "batch"}}))
	n, err := coll.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.Zero(t, n)
	_, err = coll.Indexes().DropOne(ctx, "directory_ledger_url")
	require.NoError(t, err)
	require.NoError(t, dirs.EnsureIndexes(ctx))
	id := primitive.NewObjectID()
	require.NoError(t, dirs.Upsert(ctx, &DirScanResult{URL: "single", Id: id}))
	require.Error(t, dirs.Upsert(ctx, &DirScanResult{URL: "different", Id: id}))
	_, err = coll.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "title", Value: 1}}, Options: options.Index().SetUnique(true),
	})
	require.NoError(t, err)
	require.Error(t, dirs.UpsertMany(ctx, []*DirScanResult{{URL: "other"}, {URL: "batch", Title: "saved"}}))
	require.NoError(t, coll.FindOne(ctx, bson.M{"url": "batch", "title": "saved"}).Err())
	n, err = coll.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
}

func TestConcurrentDirectoryReportMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	single, batch := NewDirScanResultModel(db), NewDirScanResultModel(db)
	coll := single.Collection()
	const legacy = "https://fixture.invalid/legacy"
	for _, note := range []string{"keep-A", "keep-B"} {
		_, err := coll.InsertOne(ctx, bson.M{"url": legacy, "legacy_note": note})
		require.NoError(t, err)
	}
	start := time.Now().Add(-time.Minute)
	tasks := []*MainTask{}
	for _, name := range []string{"first", "second"} {
		tasks = append(tasks, &MainTask{Id: primitive.NewObjectID(), Name: name, StartTime: &start, Status: TaskStatusSuccess,
			ScanSummary: &TaskScanSummary{Outcome: TaskStatusSuccess, Complete: true}})
	}
	const rounds, writers = 8, 20
	ids := map[string]primitive.ObjectID{}
	for r := range rounds {
		url := fmt.Sprintf("https://fixture.invalid/%d", r)
		begin := make(chan struct{})
		done := make(chan error, writers)
		var ready sync.WaitGroup
		ready.Add(writers)
		for i := range writers {
			go func() {
				task := tasks[i%2]
				doc := &DirScanResult{URL: url, MainTaskId: task.Id.Hex(), Title: task.Name}
				ready.Done()
				<-begin
				if i%4 < 2 {
					done <- single.Upsert(ctx, doc)
				} else {
					done <- batch.UpsertMany(ctx, []*DirScanResult{doc})
				}
			}()
		}
		ready.Wait()
		close(begin)
		var errs []error
		for range writers {
			if err := <-done; err != nil {
				errs = append(errs, err)
			}
		}
		require.Empty(t, errs)
		count, err := coll.CountDocuments(ctx, bson.M{"url": url})
		require.NoError(t, err)
		require.EqualValues(t, 1, count, url)
		var saved DirScanResult
		require.NoError(t, coll.FindOne(ctx, bson.M{"url": url}).Decode(&saved))
		ids[url] = saved.Id
	}
	for _, task := range tasks {
		end := time.Now().Truncate(time.Millisecond)
		task.EndTime = &end
		_, err := db.Collection("maintask").InsertOne(ctx, task)
		require.NoError(t, err)
		require.NoError(t, CaptureTaskReportEvidence(ctx, db, task.Id.Hex(), ""))
		e, err := ReadTaskReportEvidence(ctx, db, task)
		require.NoError(t, err)
		require.NotNil(t, e)
		require.True(t, e.Reconciled)
		require.Len(t, e.Dirs, rounds)
		seen := map[string]primitive.ObjectID{}
		for _, dir := range e.Dirs {
			require.Equal(t, task.Name, dir.Title)
			seen[dir.URL] = dir.Id
		}
		require.Equal(t, ids, seen)
	}
	require.NoError(t, single.Upsert(ctx, &DirScanResult{URL: legacy, Title: "new"}))
	require.NoError(t, batch.UpsertMany(ctx, []*DirScanResult{{URL: legacy, Title: "again"}}))
	marked, err := coll.CountDocuments(ctx, bson.M{"ledger_unique": true})
	require.NoError(t, err)
	require.EqualValues(t, rounds, marked)
	for _, note := range []string{"keep-A", "keep-B"} {
		require.NoError(t, coll.FindOne(ctx, bson.M{"url": legacy, "legacy_note": note, "ledger_unique": bson.M{"$exists": false}}).Err())
	}
	count, err := coll.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, rounds+2, count)
}

func TestRepeatedDirectoryReportMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := context.Background()
	service := NewDirScanWriteService(db)
	const url = "https://fixture.invalid/entry"
	read := func() DirScanResult {
		t.Helper()
		var row DirScanResult
		if err := service.dirModel.Collection().FindOne(ctx, bson.M{"url": url}).Decode(&row); err != nil {
			t.Fatal(err)
		}
		return row
	}
	record := func(title, status string, deliveries int) *MainTask {
		t.Helper()
		start := time.Now()
		id := primitive.NewObjectID()
		row := &ScannerDirScanResult{
			URL: url, Title: title, StatusCode: 200, Path: "/entry", Host: "fixture.invalid",
			Request: "omitted request", Response: "omitted response",
		}
		for i := 0; i < deliveries; i++ {
			if err := service.SaveResults(ctx, id.Hex(), []*ScannerDirScanResult{row}); err != nil {
				t.Fatal(err)
			}
		}
		end := time.Now().Truncate(time.Millisecond)
		task := &MainTask{
			Id: id, Name: title, Status: status, StartTime: &start, EndTime: &end,
			ScanSummary: &TaskScanSummary{Outcome: status, Complete: status == TaskStatusSuccess},
		}
		if _, err := db.Collection("maintask").InsertOne(ctx, task); err != nil {
			t.Fatal(err)
		}
		if err := CaptureTaskReportEvidence(ctx, db, id.Hex(), ""); err != nil {
			t.Fatal(err)
		}
		return task
	}
	check := func(task *MainTask) {
		t.Helper()
		e, err := ReadTaskReportEvidence(ctx, db, task)
		if err != nil || e == nil || !e.Reconciled {
			t.Fatalf("%s evidence unavailable: %v, %v", task.Name, e, err)
		}
		if len(e.Dirs) != 1 || e.Dirs[0].Title != task.Name || e.Dirs[0].URL != url ||
			e.Dirs[0].Request != "" || e.Dirs[0].Response != "" {
			t.Errorf("%s report directories = %+v", task.Name, e.Dirs)
		}
	}

	first := record("first", TaskStatusSuccess, 1)
	check(first)
	before := read()
	if _, err := service.dirModel.Collection().UpdateByID(ctx, before.Id, bson.M{"$set": bson.M{
		"legacy_note": "keep",
	}}); err != nil {
		t.Fatal(err)
	}
	second := record("second", TaskStatusSuccess, 2)
	check(first)
	check(second)
	if n, err := service.dirModel.Collection().CountDocuments(ctx, bson.M{}); err != nil || n != 1 {
		t.Fatalf("current rows = %d, err = %v", n, err)
	}
	after := read()
	if after.MainTaskId != second.Id.Hex() || after.Title != second.Name {
		t.Errorf("current owner = %s, want %s, title = %s", after.MainTaskId, second.Id.Hex(), after.Title)
	}
	if after.Id != before.Id || !after.CreateTime.Equal(before.CreateTime) {
		t.Errorf("lost row identity: %+v", after)
	}
	require.NoError(t, service.dirModel.Collection().FindOne(ctx, bson.M{"_id": before.Id, "legacy_note": "keep"}).Err())
	partial := record("partial", TaskStatusPartial, 1)
	check(first)
	check(second)
	check(partial)
}

func TestLateDirectoryReportMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	dirs := NewDirScanResultModel(db)
	end := time.Now().Truncate(time.Millisecond)
	start := end.Add(-time.Minute)
	observed := end.Add(-time.Second)
	task := &MainTask{Id: primitive.NewObjectID(), Status: TaskStatusSuccess, StartTime: &start, EndTime: &end,
		ScanSummary: &TaskScanSummary{Outcome: TaskStatusSuccess, Complete: true}}
	_, err := db.Collection("maintask").InsertOne(ctx, task)
	require.NoError(t, err)
	id := task.Id.Hex()
	save := func(owner, path, title string, at time.Time) {
		t.Helper()
		require.NoError(t, dirs.Upsert(ctx, &DirScanResult{
			URL: "https://fixture.invalid/" + path, MainTaskId: owner, Title: title, ScanTime: at,
		}))
	}
	pending := func(owner string, want int64) {
		t.Helper()
		count, err := dirs.Collection().CountDocuments(ctx, bson.M{"report_pending.main_task_id": owner})
		require.NoError(t, err)
		require.Equal(t, want, count)
	}
	save(id, "same", "original", observed)
	save(id, "repeated", "unchanged", observed)
	require.NoError(t, CaptureTaskReportEvidence(ctx, db, id, ""))
	pending(id, 0)
	first, err := ReadTaskReportEvidence(ctx, db, task)
	require.NoError(t, err)
	require.NotNil(t, first)
	require.Len(t, first.Dirs, 2)

	// 补写一个同毫秒但内容不同的观察和一个新 URL。另一任务已接管台账。
	save(id, "same", "changed", observed)
	save(id, "new", "late", observed)
	save(id, "repeated", "unchanged", observed)
	save("other", "same", "other", end)
	save("other", "new", "other", end)
	pending(id, 3)
	for range 2 {
		require.NoError(t, CaptureTaskReportEvidence(ctx, db, id, ""))
		saved, err := ReadTaskReportEvidence(ctx, db, task)
		require.NoError(t, err)
		require.Equal(t, first, saved)
		pending(id, 2)
		pending("other", 2)
		for _, title := range []string{"changed", "late"} {
			require.NoError(t, dirs.Collection().FindOne(ctx, bson.M{"report_pending": bson.M{
				"$elemMatch": bson.M{"main_task_id": id, "title": title},
			}}).Err())
		}
	}
}

func TestOverlappingDirectoryReportMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	service := NewDirScanWriteService(db)
	coll := service.dirModel.Collection()
	const shared = "https://fixture.invalid/overlap"
	start := time.Now().Add(-time.Second)
	task := func(name string) *MainTask {
		return &MainTask{Id: primitive.NewObjectID(), Name: name, Status: TaskStatusSuccess, StartTime: &start,
			ScanSummary: &TaskScanSummary{Outcome: TaskStatusSuccess, Complete: true}}
	}
	first, second := task("$title"), task("second")
	first.TaskId = "alias-a"
	save := func(owner, title string) {
		t.Helper()
		row := &ScannerDirScanResult{URL: shared, Title: title, Path: "/overlap", StatusCode: 200, Request: "private request", Response: "private response"}
		require.NoError(t, service.SaveResults(ctx, owner, []*ScannerDirScanResult{row}))
	}
	save(first.TaskId+"-1", "outdated")
	save(first.TaskId+"-1", first.Name)
	save(first.TaskId+"-1", first.Name)
	var row DirScanResult
	require.NoError(t, coll.FindOne(ctx, bson.M{"url": shared}).Decode(&row))
	_, seedErr := coll.UpdateByID(ctx, row.Id, bson.M{"$set": bson.M{
		"legacy_note": "private reason",
	}})
	require.NoError(t, seedErr)
	require.NoError(t, service.dirModel.Upsert(ctx, &DirScanResult{URL: shared, MainTaskId: second.Id.Hex(), Title: second.Name, Path: "/overlap", StatusCode: 201}))
	checkPending := func(n int) {
		t.Helper()
		var entry struct {
			Pending []bson.M `bson:"report_pending"`
		}
		require.NoError(t, coll.FindOne(ctx, bson.M{"url": shared}).Decode(&entry))
		require.Len(t, entry.Pending, n)
		for _, p := range entry.Pending {
			for _, field := range []string{"request", "response", "legacy_note"} {
				require.NotContains(t, p, field)
			}
		}
	}
	checkPending(2)
	for index, current := range []*MainTask{first, second} {
		end := time.Now().Truncate(time.Millisecond)
		current.EndTime = &end
		_, err := db.Collection("maintask").InsertOne(ctx, current)
		require.NoError(t, err)
		require.NoError(t, CaptureTaskReportEvidence(ctx, db, current.Id.Hex(), ""))
		checkPending(1 - index)
	}
	for _, current := range []*MainTask{second, first} {
		e, err := ReadTaskReportEvidence(ctx, db, current)
		require.NoError(t, err)
		require.NotNil(t, e)
		require.True(t, e.Reconciled)
		require.Len(t, e.Dirs, 1, current.Name)
		dir := e.Dirs[0]
		require.Equal(t, current.Name, dir.Title)
		require.Equal(t, shared, dir.URL)
		require.Equal(t, row.Id, dir.Id)
		require.Equal(t, map[string]int{"$title": 200, "second": 201}[current.Name], dir.StatusCode)
		require.Empty(t, dir.Request)
		require.Empty(t, dir.Response)
	}
	n, err := coll.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	var active DirScanResult
	require.NoError(t, coll.FindOne(ctx, bson.M{}).Decode(&active))
	require.Equal(t, second.Id.Hex(), active.MainTaskId)
	require.NoError(t, coll.FindOne(ctx, bson.M{"_id": active.Id, "legacy_note": "private reason"}).Err())
}
