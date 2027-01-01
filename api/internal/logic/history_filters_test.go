package logic

import (
	"context"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/cache"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestVulListFilterAndSummary(t *testing.T) {
	for _, status := range []string{"", "open", "fixed", "ignored"} {
		require.Equal(t, status == "" || status == "open", displayVulStatus(status) == "open")
	}
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("scoped summary bypasses global cache and disposal invalidates it", func(mt *mtest.T) {
		store := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
		defer store.QueryCache.Stop()
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		store.GetVulModel()
		mt.ClearMockResponses()
		mt.ClearEvents()
		store.QueryCache.Set("vul_stat", &types.VulStatResp{Total: 10})
		store.QueryCache.Set("dashboard_summary", &types.DashboardSummaryResp{VulnOpen: 1})
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.vul", mtest.FirstBatch,
			bson.D{{Key: "total", Value: 2}, {Key: "open", Value: 2}}))
		ctx := context.Background()
		req := &types.VulListReq{Status: "open", Host: "a.invalid", Query: "foo.bar", Page: 3}
		res, err := NewVulStatLogic(ctx, store).VulStat(req)
		require.NoError(mt, err)
		require.Equal(mt, 2, res.Total)
		require.Equal(mt, 2, res.Open)
		match := mt.GetStartedEvent().Command.Lookup("pipeline", "0", "$match").Document()
		require.Equal(mt, "a.invalid", match.Lookup("host").StringValue())
		require.Equal(mt, `foo\.bar`, match.Lookup("$or", "0", "authority", "$regex").StringValue())
		require.Equal(mt, "fixed", match.Lookup("status", "$nin", "0").StringValue())
		require.Equal(mt, "ignored", match.Lookup("status", "$nin", "1").StringValue())

		mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}, bson.E{Key: "nModified", Value: 1}))
		update, err := NewVulUpdateStatusLogic(ctx, store).VulUpdateStatus(&types.VulUpdateStatusReq{
			Ids: []string{primitive.NewObjectID().Hex()}, Status: "fixed",
		})
		require.NoError(mt, err)
		require.Zero(mt, update.Code)
		require.Equal(mt, 1, update.Updated)
		require.False(mt, store.QueryCache.Exists("vul_stat"))
		require.False(mt, store.QueryCache.Exists("dashboard_summary"))
	})
}

func TestTaskHistoryTagsAcrossPages(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("tag options ignore pagination and the selected tag", func(mt *mtest.T) {
		store := &svc.ServiceContext{MongoDB: mt.DB}
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		store.GetMainTaskModel()
		mt.ClearMockResponses()
		mt.ClearEvents()
		mt.AddMockResponses(
			mtest.CreateSuccessResponse(bson.E{Key: "values", Value: bson.A{"z", "a"}}),
			mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, bson.D{{Key: "n", Value: 1}}),
			mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, bson.D{{Key: "tags", Value: bson.A{"a"}}}),
		)
		res, err := NewMainTaskListLogic(context.Background(), store).MainTaskList(&types.MainTaskListReq{
			OrgId: "org1", Status: "SUCCESS", Tags: []string{"a"}, Page: 1, PageSize: 1,
		})
		require.NoError(mt, err)
		require.Zero(mt, res.Code)
		require.Equal(mt, []string{"a", "z"}, res.AvailableTags)
		require.Len(mt, res.List, 1)
		events := mt.GetAllStartedEvents()
		query := events[0].Command.Lookup("query").Document()
		require.Equal(mt, "org1", query.Lookup("org_id").StringValue())
		require.Equal(mt, "SUCCESS", query.Lookup("status").StringValue())
		require.Zero(mt, query.Lookup("tags").Type)
		require.Equal(mt, "a", events[2].Command.Lookup("filter", "tags", "$in", "0").StringValue())
	})
}
