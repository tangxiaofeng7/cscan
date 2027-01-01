package logic

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestPeriodicReadCapability(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name     string
		response bson.D
		code     int
	}{
		{"missing capabilities", mtest.CreateSuccessResponse(), 503},
		{"missing server type", mtest.CreateSuccessResponse(bson.E{Key: "maxWireVersion", Value: 17}), 503},
		{"failed capability check", mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 13, Message: "denied"}), 500},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, s := setupReportMock(mt)
			mt.AddMockResponses(tc.response)
			resp, err := NewReportPeriodicGenerateLogic(ctx, s).PeriodicGenerate(&types.ReportPeriodicGenerateReq{})
			require.NoError(mt, err)
			require.Equal(mt, tc.code, resp.Code)
			require.Nil(mt, resp.Data)
			require.Len(mt, mt.GetAllStartedEvents(), 1)
		})
	}
	mt.Run("snapshot unavailable", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		hello := mtest.CreateSuccessResponse(bson.E{Key: "maxWireVersion", Value: 17}, bson.E{Key: "setName", Value: "rs"})
		fail := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 286, Message: "snapshot too old"})
		mt.AddMockResponses(hello, fail, fail, fail)
		resp, err := NewReportPeriodicGenerateLogic(ctx, s).PeriodicGenerate(&types.ReportPeriodicGenerateReq{})
		require.NoError(mt, err)
		require.Empty(mt, resp.Data.VersionId)
		require.Empty(mt, resp.Data.ReadConsistency)
		require.NotEmpty(mt, resp.Data.Unavailable)
		require.Len(mt, mt.GetAllStartedEvents(), 4)
		for _, started := range mt.GetAllStartedEvents()[1:] {
			require.Equal(mt, "aggregate", started.CommandName)
			level, ok := started.Command.Lookup("readConcern", "level").StringValueOK()
			require.True(mt, ok)
			require.Equal(mt, "snapshot", level)
		}
	})
}

// A second client commits between the report's asset count and its next
// query. Test against a disposable standalone and a single-member replica set.
func TestPeriodicConcurrentReadMongo(t *testing.T) {
	db, uri := testdb.OpenPort(t)
	ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), middleware.UserIdKey, "reader"), 40*time.Second)
	defer cancel()
	var hello bson.M
	require.NoError(t, db.RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&hello))
	replica := hello["setName"] != nil
	if os.Getenv("CSCAN_TEST_REPORT_REPLICA") == "1" {
		require.True(t, replica, "replica test must have a real replica set")
	}

	at := time.Date(2026, 2, 24, 12, 0, 0, 0, reportLocation)
	assets, risks := db.Collection("asset"), db.Collection("vul")
	_, err := assets.InsertOne(ctx, bson.M{"first_seen_time": at})
	require.NoError(t, err)
	existing, err := risks.InsertOne(ctx, bson.M{"create_time": at, "severity": "high", "authority": "example.invalid", "status": "open"})
	require.NoError(t, err)
	var once sync.Once
	var changed bool
	var writeErr error
	var reads []bson.Raw
	monitor := &event.CommandMonitor{
		Started: func(_ context.Context, e *event.CommandStartedEvent) {
			if e.DatabaseName == db.Name() && e.CommandName == "aggregate" {
				reads = append(reads, append(bson.Raw(nil), e.Command...))
			}
		},
		Succeeded: func(_ context.Context, e *event.CommandSucceededEvent) {
			if e.DatabaseName != db.Name() || e.CommandName != "aggregate" {
				return
			}
			once.Do(func() {
				_, writeErr = assets.InsertMany(ctx, []any{bson.M{"first_seen_time": at}, bson.M{"first_seen_time": at.AddDate(0, 0, -1)}})
				if writeErr != nil {
					return
				}
				_, writeErr = risks.UpdateByID(ctx, existing.InsertedID, bson.M{"$set": bson.M{
					"status": "fixed", "severity": "critical", "resolution_events": bson.A{bson.M{"at": at, "status": "fixed"}},
				}})
				changed = writeErr == nil
			})
		},
	}
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri).SetMonitor(monitor))
	require.NoError(t, err)
	defer client.Disconnect(ctx)
	s := &svc.ServiceContext{MongoDB: client.Database(db.Name()), MongoClient: client}
	reader := NewReportPeriodicGenerateLogic(ctx, s)
	req := &types.ReportPeriodicGenerateReq{Period: "daily", End: "2026-02-24"}
	first, err := reader.PeriodicGenerate(req)
	require.NoError(t, err)
	require.NoError(t, writeErr)
	require.True(t, changed)
	if replica {
		require.Zero(t, first.Code)
		require.Len(t, reads, 6)
		var cutoff primitive.Timestamp
		for i, command := range reads {
			level, ok := command.Lookup("readConcern", "level").StringValueOK()
			require.True(t, ok, "missing snapshot read concern")
			require.Equal(t, "snapshot", level)
			if i == 0 {
				continue
			}
			ts, inc, ok := command.Lookup("readConcern", "atClusterTime").TimestampOK()
			require.True(t, ok)
			if i == 1 {
				cutoff = primitive.Timestamp{T: ts, I: inc}
			}
			require.Equal(t, cutoff, primitive.Timestamp{T: ts, I: inc})
		}
		require.EqualValues(t, 1, first.Data.NewAssets)
		require.EqualValues(t, 1, first.Data.Trend.NewAssetsDelta)
		require.Zero(t, first.Data.Fixed)
		require.EqualValues(t, 1, first.Data.NewVulnsBySeverity.High)
		require.Equal(t, "open", first.Data.TopItems[0].Status)
		require.NotEmpty(t, first.Data.VersionId)
		t.Log("all six snapshot reads used one point in time")
	} else {
		require.Equal(t, 409, first.Code, "must not publish a mixed report")
		require.Equal(t, "period_changed", first.Reason)
		require.Nil(t, first.Data)
		n, err := db.Collection("report_versions.files").CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.Zero(t, n)
		t.Log("standalone refused a changed second read without persisting a version")
	}
	stable, err := reader.PeriodicGenerate(req)
	require.NoError(t, err)
	require.Zero(t, stable.Code)
	require.NotEmpty(t, stable.Data.VersionId)
	require.EqualValues(t, 2, stable.Data.NewAssets)
	require.EqualValues(t, 1, stable.Data.Trend.NewAssetsDelta)
	require.EqualValues(t, 1, stable.Data.Fixed)
	require.EqualValues(t, 1, stable.Data.NewVulnsBySeverity.Critical)
	require.Equal(t, "fixed", stable.Data.TopItems[0].Status)
	method, text := "rechecked", "两次读取结果一致，无法保证同一时点"
	if replica {
		method, text = "snapshot", "同一数据库快照"
	}
	before := len(reads)
	version, err := reader.preview(&types.ReportPeriodicGenerateReq{VersionId: stable.Data.VersionId})
	require.NoError(t, err)
	raw, err := json.Marshal(version)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"readConsistency":"`+method+`"`)
	require.Equal(t, before, len(reads), "history must not query live counters")
	if replica {
		original, err := reader.preview(&types.ReportPeriodicGenerateReq{VersionId: first.Data.VersionId})
		require.NoError(t, err)
		require.EqualValues(t, 1, original.NewAssets)
		require.Zero(t, original.Fixed)
		require.Equal(t, "open", original.TopItems[0].Status)
	}
	book, err := buildPeriodicXLSX(version)
	require.NoError(t, err)
	checkReportCell(t, book, "概览", "B20", text)
}
