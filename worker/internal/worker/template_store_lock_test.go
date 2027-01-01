package worker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cscan/pkg/testdb"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// A full sync pulls every template from Mongo. Callers that arrive while it is
// running must wait for its result and give up as soon as their own task is cancelled.
func TestTemplateStoreEnsureSyncedWaitIsContextAware(t *testing.T) {
	s := NewTemplateStore(t.TempDir(), nil)
	done := make(chan struct{})
	s.syncing = done // simulate a full sync already in flight

	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	if err := s.EnsureSynced(ctx, new(mongo.Client).Database("unused")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter must return ctx error, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("cancelled waiter blocked for %v", elapsed)
	}
	select {
	case <-done:
		t.Fatal("waiter must not close a channel owned by another goroutine")
	default:
	}
}

// Files referenced only by the previous index survive the swap: tasks that already
// resolved paths from it are still running. The next sync drops them.
func TestTemplateStoreCleanupKeepsPreviousIndexFiles(t *testing.T) {
	s := newTestStore(t)

	next := map[string]*TemplateEntry{"n:cve-2024-0001": s.entries["n:cve-2024-0001"]}
	if removed := s.cleanupOrphans(next, s.entries); removed != 0 {
		t.Fatalf("swap must keep every file of the previous index, removed %d", removed)
	}
	for key, entry := range s.entries {
		if _, err := os.Stat(filepath.Join(s.baseDir, fileNameOfHash(entry.Hash))); err != nil {
			t.Fatalf("file for %s removed during swap: %v", key, err)
		}
	}

	if removed := s.cleanupOrphans(next); removed != 2 {
		t.Fatalf("next sync must remove files referenced by neither index, removed %d", removed)
	}
	if _, err := os.Stat(s.entryPath(next["n:cve-2024-0001"])); err != nil {
		t.Fatalf("referenced file must remain: %v", err)
	}
}

// Readers keep answering from the old index while a sync is in progress, and the
// swapped index is visible to every reader afterwards.
func TestTemplateStoreSyncDoesNotBlockReaders(t *testing.T) {
	db := testdb.Open(t)
	ctx := t.Context()

	seed := func(templateID string) {
		t.Helper()
		_, err := db.Collection("nuclei_template").InsertOne(ctx, bson.M{
			"template_id": templateID, "severity": "high", "tags": []string{"cscan"}, "enabled": true,
			"sync_time": time.Now(), "content": validTemplate(templateID),
		})
		if err != nil {
			t.Fatalf("seed %s: %v", templateID, err)
		}
	}
	seed("cve-sync-a")
	s := NewTemplateStore(t.TempDir(), nil)
	if err := s.EnsureSynced(ctx, db); err != nil {
		t.Fatalf("initial sync: %v", err)
	}

	seed("cve-sync-b")
	s.lastCheck = time.Time{}
	blocked := make(chan struct{})
	go func() {
		defer close(blocked)
		for i := 0; i < 200; i++ {
			paths, ok := s.MaterializeByTags([]string{"cscan"}, nil)
			if !ok || len(paths) == 0 {
				t.Errorf("reader must resolve from the old index during sync: ok=%v len=%d", ok, len(paths))
				return
			}
		}
	}()
	if err := s.EnsureSynced(ctx, db); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	<-blocked

	paths, ok := s.MaterializeByTags([]string{"cscan"}, nil)
	if !ok || len(paths) != 2 {
		t.Fatalf("swapped index must expose both templates: ok=%v paths=%v", ok, paths)
	}
}
