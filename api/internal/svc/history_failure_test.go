package svc

import (
	"bytes"
	"testing"

	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestHistoryFailureDiagnosticMongo(t *testing.T) {
	db := testdb.Open(t)
	ctx := t.Context()
	const host, title = "fixture.invalid", "private-history-value"
	// MongoDB includes the rejected field value in the validation error.
	require.NoError(t, db.CreateCollection(ctx, "asset_history", options.CreateCollection().
		SetValidator(bson.M{"title": bson.M{"$ne": title}})))
	_, err := db.Collection("asset").InsertOne(ctx, bson.M{"host": host, "port": 80, "title": title})
	require.NoError(t, err)
	var out bytes.Buffer
	previous := logx.Reset()
	defer logx.SetWriter(previous)
	logx.SetWriter(logx.NewWriter(&out))
	err = NewScanResultService(db).SaveScanResultsWithHistory(ctx, &SaveScanResultsReq{
		Host: host, Port: 80, TaskId: "fixture", VulnResults: []model.ScanResult{{}},
	})
	require.NoError(t, err)
	require.Contains(t, out.String(), "Asset history write failed")
	require.NotContains(t, out.String(), title)
	for collection, expected := range map[string]int64{"asset_history": 0, "scanresult": 1} {
		count, err := db.Collection(collection).CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.Equal(t, expected, count, collection)
	}
}
