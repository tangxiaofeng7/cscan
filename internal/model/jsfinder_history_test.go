package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRepeatedJSRecordMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	service := NewJSFinderWriteService(db)
	store := NewJSFinderResultModel(db)
	record := &ScannerJSFinderResult{
		Host: "fixture.invalid", Authority: "fixture.invalid", Port: 0,
		URL: "https://fixture.invalid/page", VulName: "Sample", Result: "A", Severity: "info",
	}
	save := func() {
		t.Helper()
		require.NoError(t, service.SaveResults(ctx, "task", []*ScannerJSFinderResult{record}))
	}
	save()
	rows, err := store.Find(ctx, bson.M{}, options.Find())
	require.NoError(t, err)
	require.Len(t, rows, 1)
	first := rows[0]
	_, err = store.coll.UpdateByID(ctx, first.Id, bson.M{"$set": bson.M{
		"legacy_note": "keep",
	}})
	require.NoError(t, err)
	record.Severity = "low"
	save()
	updated, err := store.FindByID(ctx, first.Id.Hex())
	require.NoError(t, err)
	require.Equal(t, first.CreateTime, updated.CreateTime)
	require.Equal(t, "low", updated.Severity)
	require.NoError(t, store.coll.FindOne(ctx, bson.M{"_id": first.Id, "legacy_note": "keep"}).Err())

	// A different observation with the same labels and unknown port must coexist.
	record.Result = "B"
	save()
	save()
	rows, err = store.Find(ctx, bson.M{}, options.Find())
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.ElementsMatch(t, []string{"A", "B"}, []string{rows[0].Result, rows[1].Result})
}
