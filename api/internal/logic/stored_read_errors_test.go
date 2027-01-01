package logic

import (
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/cache"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestStoredReadDetailErrors(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	const marker = "private-storage-marker"
	for _, tc := range []struct {
		name, id string
		code     int
	}{
		{"malformed", "invalid-record", 400},
		{"missing", primitive.NewObjectID().Hex(), 404},
		{"unavailable", primitive.NewObjectID().Hex(), 503},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			s := inventoryReadContext(mt)
			logs := captureRecordDiagnostics(mt.T)
			switch tc.code {
			case 404:
				mt.AddMockResponses(reportCursor("dirscan_result"), reportCursor("jsfinder"))
			case 503:
				failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 13, Message: marker})
				mt.AddMockResponses(failure, failure)
			}
			dir, err := NewDirScanLogic(mt.Context(), s).GetDirScanDetail(&types.DirScanDetailReq{Id: tc.id})
			require.NoError(mt, err)
			require.Equal(mt, tc.code, dir.Code)
			require.Nil(mt, dir.Data)
			js, err := NewJSFinderLogic(mt.Context(), s).GetJSFinderDetail(&types.JSFinderDetailReq{Id: tc.id})
			require.NoError(mt, err)
			require.Equal(mt, tc.code, js.Code)
			require.Nil(mt, js.Data)
			require.NotContains(mt, dir.Msg+js.Msg+logs.String(), marker)
			require.NotContains(mt, logs.String(), tc.id)
			events := mt.GetAllStartedEvents()
			if tc.code == 400 {
				require.Empty(mt, events)
			} else {
				require.Len(mt, events, 2)
				for _, event := range events {
					require.Equal(mt, "find", event.CommandName)
				}
			}
		})
	}
}

func TestStoredReadInvalidFilter(t *testing.T) {
	const marker = "private-filter-marker"
	logs := captureRecordDiagnostics(t)
	s := &svc.ServiceContext{QueryCache: cache.NewLocalCache(time.Minute)}
	t.Cleanup(s.QueryCache.Stop)
	check := func(err error) {
		t.Helper()
		var problem *xerr.CodeError
		require.ErrorAs(t, err, &problem)
		require.Equal(t, 400, problem.Code)
		require.Equal(t, "目标编号无效", problem.Msg)
	}
	for _, id := range []string{marker, marker + ":item"} {
		dir, err := NewDirScanLogic(t.Context(), s).GetDirScanList(&types.DirScanResultListReq{TargetId: id})
		require.NoError(t, err)
		require.Equal(t, 400, dir.Code)
		require.Equal(t, "目标编号无效", dir.Msg)
		require.Empty(t, dir.List)
		_, err = NewJSFinderLogic(t.Context(), s).GetJSFinderList(&types.JSFinderListReq{TargetId: id})
		check(err)
		_, err = NewJSFinderLogic(t.Context(), &svc.ServiceContext{}).GetJSFinderList(&types.JSFinderListReq{TargetId: id})
		check(err)
		_, err = NewVulListLogic(t.Context(), s).VulList(&types.VulListReq{TargetId: id})
		check(err)
		_, err = NewVulStatLogic(t.Context(), s).VulStat(&types.VulListReq{TargetId: id})
		check(err)
	}
	require.NotContains(t, logs.String(), marker)
}

func TestStoredReadLoaderFailure(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("one attempt per read", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
		mt.Cleanup(s.QueryCache.Stop)
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s.GetVulModel()
		mt.ClearMockResponses()
		mt.ClearEvents()
		logs := captureRecordDiagnostics(mt.T)
		const marker = "private-storage-marker"
		failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 13, Message: marker})
		for i := 1; i <= 2; i++ {
			mt.AddMockResponses(failure)
			_, err := NewJSFinderLogic(mt.Context(), s).GetJSFinderList(&types.JSFinderListReq{Severity: "info"})
			var problem *xerr.CodeError
			require.ErrorAs(mt, err, &problem)
			require.Equal(mt, 500, problem.Code)
			require.NotContains(mt, problem.Msg, marker)
			require.Len(mt, mt.GetAllStartedEvents(), i)
		}
		mt.AddMockResponses(failure)
		stat, err := NewVulStatLogic(mt.Context(), s).VulStat(&types.VulListReq{})
		require.NoError(mt, err)
		require.Equal(mt, 500, stat.Code)
		require.Len(mt, mt.GetAllStartedEvents(), 3)
		require.NotContains(mt, stat.Msg+logs.String(), marker)
	})
}
