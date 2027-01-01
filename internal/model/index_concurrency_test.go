package model

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestConcurrentIndexInitialization(t *testing.T) {
	db := testdb.Open(t)
	// MongoDB accepts repeated creation of the same index. Count commands
	// on this test's client so the final index list cannot hide extra calls.
	var calls atomic.Int32
	monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
		if e.DatabaseName == db.Name() && e.CommandName == "createIndexes" {
			calls.Add(1)
		}
	}}
	client, err := mongo.Connect(t.Context(), options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		require.NoError(t, client.Disconnect(ctx))
	})
	// Model constructors share one database handle via ServiceContext.
	shared := client.Database(db.Name())
	const parallel = 12
	start := make(chan struct{})
	results := make(chan error, parallel)
	var ready sync.WaitGroup
	ready.Add(parallel)
	for range parallel {
		go func() {
			collection := shared.Collection("concurrent")
			ready.Done()
			<-start
			results <- ensureIndexes(collection, []mongo.IndexModel{{Keys: bson.D{{Key: "label", Value: 1}}}})
		}()
	}
	ready.Wait()
	close(start)
	for range parallel {
		require.NoError(t, <-results)
	}
	require.EqualValues(t, 1, calls.Load())
	assertIndex(t, db.Collection("concurrent"), "label")
}
