package logic

import (
	"context"
	"fmt"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
)

func TestListPagingPreservesProvidedField(t *testing.T) {
	s := inventoryService(t)
	ctx := t.Context()
	var records []any
	for i := range 13 {
		host := fmt.Sprintf("row%02d.test", i)
		records = append(records, model.Asset{Host: host, Authority: host, Screenshot: "sample"})
	}
	_, err := s.MongoDB.Collection("asset").InsertMany(ctx, records)
	require.NoError(t, err)
	for _, tc := range []struct{ page, size, want, start int }{
		{0, 4, 4, 0}, {2, 0, 3, 10}, {0, 0, 10, 0},
	} {
		t.Run(fmt.Sprintf("page=%d,size=%d", tc.page, tc.size), func(t *testing.T) {
			groups, err := NewAssetGroupsLogic(ctx, s).AssetGroups(&types.AssetGroupsReq{
				Page: tc.page, PageSize: tc.size,
			})
			require.NoError(t, err)
			require.Equal(t, 13, groups.Total)
			require.Len(t, groups.List, tc.want)
			shots, err := NewScreenshotsLogic(ctx, s).Screenshots(&types.ScreenshotsReq{
				Page: tc.page, PageSize: tc.size, SortBy: "name",
			})
			require.NoError(t, err)
			require.Equal(t, 13, shots.Total)
			require.Len(t, shots.List, tc.want)
			for i := range tc.want {
				host := fmt.Sprintf("row%02d.test", tc.start+i)
				require.Equal(t, host, groups.List[i].Domain)
				require.Equal(t, host, shots.List[i].Name)
			}
		})
	}
}

func TestTaskLogPagingUsesLastVisibleCursor(t *testing.T) {
	s := newTestSvcCtxDB(t)
	s.WorkerLogReader = svc.NewWorkerLogReader(s.MongoDB)
	const taskID = "fixture"
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, "alice")
	require.NoError(t, s.GetMainTaskModel().Insert(ctx, &model.MainTask{TaskId: taskID, CreatedBy: "alice"}))
	require.NoError(t, s.GetMainTaskModel().Insert(ctx, &model.MainTask{TaskId: taskID + "2", CreatedBy: "bob"}))
	logs := model.NewWorkerLogModel(s.MongoDB)
	now := time.Now()
	require.NoError(t, logs.InsertMany(ctx, []any{
		model.WorkerLog{TaskId: taskID, Level: "INFO", Seq: 90, CreateTime: now, Msg: "match 1"},
		model.WorkerLog{TaskId: taskID, Level: "DEBUG", Seq: 91, CreateTime: now, Msg: "match hidden"},
		model.WorkerLog{TaskId: taskID + "2", Level: "INFO", Seq: 92, CreateTime: now, Msg: "match private"},
	}))
	logic := NewGetTaskLogsLogic(ctx, s)
	req := &types.GetTaskLogsReq{TaskId: taskID, Limit: 1, Search: "MATCH"}
	checkPage := func(message string, cursor int64) {
		t.Helper()
		page, err := logic.GetTaskLogs(req)
		require.NoError(t, err)
		require.Zero(t, page.Code)
		require.Len(t, page.List, 1)
		require.Equal(t, message, page.List[0].Message)
		require.Equal(t, cursor, page.NextCursor)
		require.Equal(t, page.List[0].Timestamp, page.NextTime)
		require.NotEmpty(t, page.NextID)
		req.AfterTime, req.AfterID, req.Cursor = page.NextTime, page.NextID, page.NextCursor
	}
	checkPage("match 1", 90)
	later := now.Add(time.Second)
	require.NoError(t, logs.InsertMany(ctx, []any{
		model.WorkerLog{TaskId: taskID, Level: "INFO", Seq: 1, CreateTime: later, Msg: "match 2"},
		model.WorkerLog{TaskId: taskID, Level: "INFO", Seq: 2, CreateTime: later, Msg: "other"},
	}))
	checkPage("match 2", 1)
	empty, err := logic.GetTaskLogs(req)
	require.NoError(t, err)
	require.Zero(t, empty.Code)
	require.Empty(t, empty.List)
	require.Equal(t, req.Cursor, empty.NextCursor)
	require.Equal(t, req.AfterTime, empty.NextTime)
	require.Equal(t, req.AfterID, empty.NextID)

	req.IncludeDebug = true
	req.Search = "debug"
	req.Cursor, req.AfterTime, req.AfterID = 0, "", ""
	checkPage("match hidden", 91)
	req.TaskId = taskID + "2"
	denied, err := logic.GetTaskLogs(req)
	require.NoError(t, err)
	require.Equal(t, 403, denied.Code)
	require.Empty(t, denied.List)
}
