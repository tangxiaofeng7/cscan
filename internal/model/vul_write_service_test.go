package model

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestBatchWriteFailureReceiptMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	// Reject only the middle record at the data store. A successful prefix
	// must not cause the caller to acknowledge the whole batch.
	require.NoError(t, db.CreateCollection(ctx, "vul", options.CreateCollection().SetValidator(
		bson.M{"vul_name": bson.M{"$ne": "rejected"}},
	)))
	rows := []*ScannerVulnerability{
		{Host: "fixture.invalid", Port: 80, VulName: "first", PocFile: "first"},
		{Host: "fixture.invalid", Port: 80, VulName: "rejected", PocFile: "second"},
		{Host: "fixture.invalid", Port: 80, VulName: "last", PocFile: "third"},
	}
	service := NewVulWriteService(db)
	result, err := service.SaveVuls(ctx, "fixture", rows)
	var rejected mongo.ServerError
	require.ErrorAs(t, err, &rejected)
	require.True(t, rejected.HasErrorCode(121), "expected document validation failure")
	require.NotNil(t, result)
	require.EqualValues(t, 1, result.SavedCount)
	count := func(filter bson.M, expected int64) {
		t.Helper()
		n, err := db.Collection("vul").CountDocuments(ctx, filter)
		require.NoError(t, err)
		require.Equal(t, expected, n)
	}
	count(bson.M{}, 1)
	count(bson.M{"vul_name": "first"}, 1)

	// Retrying a corrected batch updates the prefix and inserts only two rows.
	rows[1].VulName = "corrected"
	result, err = service.SaveVuls(ctx, "fixture", rows)
	require.NoError(t, err)
	require.EqualValues(t, 3, result.SavedCount)
	require.EqualValues(t, 2, result.NewVulCount)
	count(bson.M{}, 3)
}
