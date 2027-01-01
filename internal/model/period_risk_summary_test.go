package model

import (
	"context"
	"testing"
	"time"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// Test the same database stream for counts and highlights at both boundaries.
func TestPeriodRiskSummaryMongo(t *testing.T) {
	m := NewVulModel(testdb.Open(t))
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	start := time.Date(2026, 2, 21, 16, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	groups, top, err := m.PeriodRiskSummary(ctx, start, end)
	require.NoError(t, err)
	require.Empty(t, groups)
	require.Empty(t, top)
	rows := []any{
		bson.M{"severity": "critical", "create_time": start.Add(-time.Millisecond)},
		bson.M{"severity": "critical", "create_time": end},
		bson.M{"severity": " CRITICAL ", "create_time": start},
		bson.M{"severity": "low", "create_time": start},
		bson.M{"severity": nil, "create_time": start},
	}
	for i := range 11 {
		rows = append(rows, bson.M{"severity": "High", "create_time": end.Add(-time.Duration(i+1) * time.Minute)})
	}
	_, err = m.coll.InsertMany(ctx, rows)
	require.NoError(t, err)
	groups, top, err = m.PeriodRiskSummary(ctx, start, end)
	require.NoError(t, err)
	require.Equal(t, map[string]int64{"critical": 1, "high": 11, "low": 1, "unknown": 1}, groups)
	require.Len(t, top, 10)
	require.Equal(t, "critical", top[0].Severity)
	require.True(t, start.Equal(top[0].CreateTime))
	for i, row := range top[1:] {
		require.Equal(t, "high", row.Severity)
		require.True(t, end.Add(-time.Duration(i+1)*time.Minute).Equal(row.CreateTime))
	}
	cancel()
	groups, top, err = m.PeriodRiskSummary(ctx, start, end)
	require.Error(t, err)
	require.Nil(t, groups)
	require.Nil(t, top)
}
