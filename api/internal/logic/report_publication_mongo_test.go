package logic

import (
	"context"
	"sync"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// A synthetic report bypasses all task execution and inventory dependencies.
// The only database used is a disposable localhost database created for this test.
func TestReportPublicationMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	_, sample := taskVersionFixture()
	sample.VersionId = ""
	sample.Revision = "revision-A"
	s := &svc.ServiceContext{MongoDB: db}
	type result struct {
		data *types.ReportData
		err  error
	}
	publish := func(owner, revision string, refresh bool) result {
		data := sample
		data.Revision = revision
		reader := NewReportDetailLogic(context.WithValue(ctx, middleware.UserIdKey, owner), s)
		saved, err := reader.publishTaskReport(&data, refresh)
		return result{saved, err}
	}
	const readers = 8
	start := make(chan struct{})
	results := make(chan result, readers)
	var ready sync.WaitGroup
	ready.Add(readers)
	for range readers {
		go func() {
			ready.Done()
			<-start
			results <- publish("alice", sample.Revision, false)
		}()
	}
	ready.Wait()
	close(start)
	received := make([]result, readers)
	for i := range received {
		received[i] = <-results
	}
	versions := make(map[string]bool)
	for _, r := range received {
		require.NoError(t, r.err)
		require.NotNil(t, r.data)
		require.Empty(t, r.data.Unavailable)
		require.NotEmpty(t, r.data.VersionId)
		versions[r.data.VersionId] = true
	}
	require.Len(t, versions, 1)
	checkUploads := func(expected int) {
		t.Helper()
		for _, collection := range []string{"report_versions.files", "report_versions.chunks"} {
			// Every synthetic body fits in one chunk. Extra chunks indicate a losing upload was not cleaned up.
			n, err := db.Collection(collection).CountDocuments(ctx, bson.M{})
			require.NoError(t, err)
			require.EqualValues(t, expected, n, collection)
		}
	}
	checkUploads(1)
	checkNew := func(r result) {
		t.Helper()
		require.NoError(t, r.err)
		require.NotNil(t, r.data)
		require.NotEmpty(t, r.data.VersionId)
		require.False(t, versions[r.data.VersionId])
		versions[r.data.VersionId] = true
	}
	checkNew(publish("alice", sample.Revision, true))
	checkNew(publish("alice", sample.Revision, true))
	checkNew(publish("bob", sample.Revision, false))
	checkNew(publish("alice", "revision-B", false))
	back := publish("alice", sample.Revision, false)
	require.NoError(t, back.err)
	require.NotNil(t, back.data)
	require.Equal(t, received[0].data.VersionId, back.data.VersionId)
	checkUploads(5)
}

func TestReportCertificateRenewalMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	coll := db.Collection("cert")
	reader := model.NewCertModel(db)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, reportLocation)
	before, after := now.Add(-time.Hour), now.Add(time.Millisecond)
	recentlyExpired := now.Add(-time.Millisecond)
	boundary := now.AddDate(0, 0, 7)
	later := boundary.Add(time.Millisecond)
	record := func(host string, port int, observed, expires time.Time) bson.M {
		return bson.M{"host": host, "port": port, "update_time": observed, "not_after": expires}
	}
	legacy := func(authority string, observed, expires time.Time) bson.M {
		return bson.M{"authority": authority, "update_time": observed, "not_after": expires}
	}
	old := legacy("RENEW.example:443", before, recentlyExpired)
	_, err := coll.InsertOne(ctx, old)
	require.NoError(t, err)
	initial, err := reader.ReportAlerts(ctx, now)
	require.NoError(t, err)
	require.Len(t, initial, 1)
	require.Equal(t, "RENEW.example:443", initial[0].Authority)

	first := record("tie.example", 443, now, recentlyExpired)
	second := record("tie.example", 443, now, now.Add(time.Hour))
	first["_id"] = primitive.ObjectID{11: 1}
	second["_id"] = primitive.ObjectID{11: 2}
	rows := []any{
		// A renewal beyond the window replaces the expired authority-only row.
		record("renew.example", 443, now, later),
		record("renew.example", 8443, now, recentlyExpired),
		record("exact.example", 443, now, now),
		record("boundary.example", 443, now, boundary),
		record("outside.example", 443, now, later),
		record("unknown.example", 443, now, time.Time{}),
		record("future.example", 443, after, recentlyExpired),
		legacy("legacy.example:443", before, now.Add(2*time.Hour)),
		legacy("legacy.example:443", after, later),
		legacy("[2001:db8::1]:443", before, recentlyExpired),
		record("2001:db8::1", 443, now, later),
		// Insert the larger ID first to make collection order irrelevant.
		second, first,
	}
	_, err = coll.InsertMany(ctx, rows)
	require.NoError(t, err)
	for range 2 {
		alerts, err := reader.ReportAlerts(ctx, now)
		require.NoError(t, err)
		items := certAlertItems(alerts, now)
		keys, states := []string{}, []string{}
		for _, item := range items {
			keys = append(keys, item.Key)
			states = append(states, item.Status)
		}
		require.Equal(t, []string{"renew.example:8443", "exact.example:443", "tie.example:443", "legacy.example:443", "boundary.example:443"}, keys)
		require.Equal(t, []string{"expired", "expired", "expiring", "expiring", "expiring"}, states)
		require.Equal(t, second["_id"], alerts[2].Id)
	}
	total, err := coll.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 1+len(rows), total)
	count, err := coll.CountDocuments(ctx, old)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}
