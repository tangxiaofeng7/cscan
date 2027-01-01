package logic

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
	"go.mongodb.org/mongo-driver/bson"
)

func TestReportOwnershipAndExport(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, "fixture-owner")
	task := model.MainTask{TaskId: "legacy.1", Name: "sample"}
	require.NoError(t, s.GetMainTaskModel().Insert(ctx, &task))
	id := task.Id.Hex()
	require.NoError(t, s.GetMainTaskModel().Update(ctx, id, bson.M{"status": model.TaskStatusSuccess}))
	owners := []string{id, id + "-1", task.TaskId, task.TaskId + "-2"}
	foreign := []string{"", id + "-extra", "legacyX1-2", task.TaskId + "0"}
	// Exercise both historical identifier formats and more than one UI page.
	var rows []any
	var titles []string
	for i := range 105 {
		title := fmt.Sprintf("row-%d", i)
		titles = append(titles, title)
		rows = append(rows, bson.M{"main_task_id": owners[i%len(owners)], "title": title, "status_code": 200})
	}
	for _, owner := range foreign {
		rows = append(rows, bson.M{"main_task_id": owner, "title": "unrelated"})
	}
	_, err := s.MongoDB.Collection("dirscan_result").InsertMany(ctx, rows)
	require.NoError(t, err)
	for _, owner := range append(owners, foreign...) {
		require.NoError(t, s.GetAssetModel().Insert(ctx, &model.Asset{TaskId: owner, Host: owner}))
		require.NoError(t, s.GetVulModel().Insert(ctx, &model.Vul{TaskId: owner, Authority: owner}))
	}
	detail, err := NewReportDetailLogic(ctx, s).ReportDetail(&types.ReportDetailReq{TaskId: id})
	require.NoError(t, err)
	require.Zero(t, detail.Code)
	require.NotNil(t, detail.Data)
	data := detail.Data
	require.Equal(t, len(owners), data.AssetCount)
	require.Equal(t, len(owners), data.VulCount)
	require.Equal(t, len(titles), data.DirScanCount)
	require.Equal(t, len(titles), data.DirScanStat.Status2xx)
	var displayed []string
	for _, row := range data.DirScans {
		displayed = append(displayed, row.Title)
	}
	require.ElementsMatch(t, titles, displayed)

	require.NotEmpty(t, data.VersionId)
	contents, _, err := NewReportExportLogic(ctx, s).ReportExport(&types.ReportExportReq{TaskId: id, VersionId: data.VersionId})
	require.NoError(t, err)
	book, err := excelize.OpenReader(bytes.NewReader(contents))
	require.NoError(t, err)
	defer book.Close()
	for _, tc := range []struct {
		sheet  string
		column int
		want   []string
	}{
		{"资产列表", 1, owners},
		{"漏洞列表", 0, owners},
		{"目录扫描", 6, titles},
	} {
		sheet, err := book.GetRows(tc.sheet)
		require.NoError(t, err)
		require.Len(t, sheet, len(tc.want)+1)
		var values []string
		for _, row := range sheet[1:] {
			require.Greater(t, len(row), tc.column)
			values = append(values, row[tc.column])
		}
		require.ElementsMatch(t, tc.want, values)
	}
}

func TestReportWithoutLegacyIdExcludesUnassignedRows(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	task := model.MainTask{Name: "sample"}
	require.NoError(t, s.GetMainTaskModel().Insert(ctx, &task))
	require.NoError(t, s.GetAssetModel().Insert(ctx, &model.Asset{Host: "other"}))
	require.NoError(t, s.GetAssetModel().Insert(ctx, &model.Asset{TaskId: task.Id.Hex(), Host: "owned"}))
	got, err := NewReportDetailLogic(ctx, s).ReportDetail(&types.ReportDetailReq{TaskId: task.Id.Hex()})
	require.NoError(t, err)
	require.Zero(t, got.Code)
	require.Len(t, got.Data.Assets, 1)
	require.Equal(t, "owned", got.Data.Assets[0].Host)
}
