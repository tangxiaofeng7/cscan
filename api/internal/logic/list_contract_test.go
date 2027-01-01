package logic

import (
	"fmt"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestInventoryLegacyLabels(t *testing.T) {
	s := inventoryService(t)
	ctx := t.Context()
	_, err := s.MongoDB.Collection("asset").InsertMany(ctx, []any{
		bson.M{"host": "old", "fingerprints": bson.A{"legacy"}},
		bson.M{"host": "current", "labels": bson.A{"blue"}},
	})
	require.NoError(t, err)
	var legacy model.Asset
	require.NoError(t, s.MongoDB.Collection("asset").FindOne(ctx, bson.M{"host": "old"}).Decode(&legacy))
	require.Equal(t, []string{"legacy"}, legacy.Fingerprints)
	list := NewAssetInventoryLogic(ctx, s)
	all, err := list.AssetInventory(&types.AssetInventoryReq{})
	require.NoError(t, err)
	require.Len(t, all.List, 2)
	for _, row := range all.List {
		require.NotNil(t, row.Labels, "clients expect an array, including on old records")
	}
	filtered, err := list.AssetInventory(&types.AssetInventoryReq{Labels: []string{"blue"}})
	require.NoError(t, err)
	require.Len(t, filtered.List, 1)
	require.Equal(t, "current", filtered.List[0].Host)
}

func TestReportRankings(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	task := model.MainTask{Name: "rankings"}
	require.NoError(t, s.GetMainTaskModel().Insert(ctx, &task))
	var records []any
	for count := 1; count <= 11; count++ {
		for i := range count {
			records = append(records, model.Asset{
				TaskId: task.Id.Hex(), Host: fmt.Sprintf("row-%d-%d", count, i), Port: count,
				Service: fmt.Sprintf("service-%d", count), App: []string{fmt.Sprintf("app-%d", count)},
			})
		}
	}
	_, err := s.MongoDB.Collection("asset").InsertMany(ctx, records)
	require.NoError(t, err)
	report, err := NewReportDetailLogic(ctx, s).ReportDetail(&types.ReportDetailReq{TaskId: task.Id.Hex()})
	require.NoError(t, err)
	require.NotNil(t, report.Data)
	for _, items := range [][]types.StatItem{report.Data.TopPorts, report.Data.TopApps, report.Data.TopServices} {
		require.Len(t, items, 10)
		for i, item := range items {
			require.Equal(t, 11-i, item.Count)
		}
	}
}
