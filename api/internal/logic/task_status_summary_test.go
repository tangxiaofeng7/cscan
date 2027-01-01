package logic

import (
	"encoding/json"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestMainTaskUnverifiedFilter(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("tags, count and page share the recorded-status exclusion", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB}
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s.GetMainTaskModel()
		mt.ClearMockResponses()
		for _, archived := range []bool{false, true} {
			mt.ClearEvents()
			mt.AddMockResponses(
				mtest.CreateSuccessResponse(bson.E{Key: "values", Value: bson.A{"a", "b"}}),
				mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, bson.D{{Key: "n", Value: 4}}),
				mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch,
					bson.D{{Key: "progress", Value: 100}},
					bson.D{{Key: "status", Value: ""}},
					bson.D{{Key: "status", Value: nil}},
					bson.D{{Key: "status", Value: "FUTURE"}}),
			)
			resp, err := NewMainTaskListLogic(mt.Context(), s).MainTaskList(&types.MainTaskListReq{
				Status: "UNVERIFIED", OrgId: "org1", Tags: []string{"a"}, Archived: archived,
			})
			require.NoError(mt, err)
			require.Zero(mt, resp.Code)
			require.Equal(mt, 4, resp.Total)
			require.Len(mt, resp.List, 4)
			require.Equal(mt, []string{"a", "b"}, resp.AvailableTags)
			for i, source := range []string{"inferred", "inferred", "inferred", "unknown"} {
				require.Equal(mt, source, resp.List[i].StatusSource)
			}
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, 3)
			projection := events[2].Command.Lookup("projection").Document()
			for _, key := range []string{"archive_changes", "archive_change_count", "archive_changed_by", "archive_changed_at"} {
				require.EqualValues(mt, 0, projection.Lookup(key).AsInt64())
			}
			require.Zero(mt, projection.Lookup("archived").Type)
			queries := []bson.Raw{
				events[0].Command.Lookup("query").Document(),
				events[1].Command.Lookup("pipeline", "0", "$match").Document(),
				events[2].Command.Lookup("filter").Document(),
			}
			for i, q := range queries {
				var excluded []string
				require.NoError(mt, q.Lookup("status", "$nin").Unmarshal(&excluded))
				require.ElementsMatch(mt, []string{
					"CREATED", "PENDING", "STARTED", "PAUSED", "SUCCESS", "PARTIAL",
					"FAILURE", "REVOKED", "STOPPED", "COMPLETED",
				}, excluded)
				require.Equal(mt, "org1", q.Lookup("org_id").StringValue())
				if archived {
					require.True(mt, q.Lookup("archived").Boolean())
				} else {
					require.True(mt, q.Lookup("archived", "$ne").Boolean())
				}
				if i == 0 {
					require.Zero(mt, q.Lookup("tags").Type)
				} else {
					require.Equal(mt, "a", q.Lookup("tags", "$in", "0").StringValue())
				}
			}
		}
	})
}

func TestDashboardTaskStatusBreakdown(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("legacy counts stay compatible and missing days stay null", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB}
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		s.GetMainTaskModel()
		mt.ClearMockResponses()
		row := func(status any, n int) bson.D {
			return bson.D{{Key: "_id", Value: status}, {Key: "count", Value: n}}
		}
		all := mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch,
			row("SUCCESS", 4), row("COMPLETED", 2), row("PARTIAL", 1),
			row("PAUSED", 1), row("STOPPED", 1), row("REVOKED", 1),
			row(nil, 2), row("", 3), row("FUTURE", 1))
		today := mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch,
			row("SUCCESS", 3), row("COMPLETED", 1))
		empty := mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch)
		fail := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "missing day"})
		mt.AddMockResponses(all, empty, fail, empty, empty, empty, empty, today)
		var resp types.DashboardSummaryResp
		NewDashboardSummaryLogic(mt.Context(), s).fillTaskSummary(&resp, time.Now())
		require.Equal(mt, []string{"trend"}, resp.Unavailable)
		require.Equal(mt, 16, resp.TaskTotal)
		require.Equal(mt, 6, resp.TaskCompleted)
		require.Equal(mt, 1, resp.TaskPartial)
		data, err := json.Marshal(resp)
		require.NoError(mt, err)
		var fields map[string]any
		require.NoError(mt, json.Unmarshal(data, &fields))
		require.Equal(mt, float64(4), fields["taskSuccess"])
		require.Equal(mt, float64(2), fields["taskLegacyCompleted"])
		require.Equal(mt, float64(6), fields["taskUnverified"])
		for key, n := range map[string]int{"trendCompleted": 4, "trendSuccess": 3, "trendLegacyCompleted": 1} {
			require.Equal(mt, []any{0.0, nil, 0.0, 0.0, 0.0, 0.0, float64(n)}, fields[key])
		}
	})
}
