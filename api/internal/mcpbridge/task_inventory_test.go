package mcpbridge

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestMCPTaskScopeAndBounds(t *testing.T) {
	s := service{} // Rejected inputs and an empty scope must not touch MongoDB.
	ctx := context.WithValue(t.Context(), identityKey{}, identity{})
	_, _, err := s.getTask(ctx, byID{ID: primitive.NewObjectID().Hex()})
	require.ErrorIs(t, err, denied)
	result, ids, err := s.tasks(ctx, page{})
	require.NoError(t, err)
	require.Empty(t, ids)
	require.Equal(t, taskResult{List: []taskRow{}}, result)

	ctx = context.WithValue(ctx, identityKey{}, identity{organizations: []model.Organization{{Id: primitive.NewObjectID()}}})
	for _, id := range []string{"", "invalid", primitive.NilObjectID.Hex(), "ABCDEF0123456789ABCDEF01"} {
		_, _, err := s.getTask(ctx, byID{ID: id})
		require.ErrorIs(t, err, denied)
	}
	for _, input := range []page{{Index: -1}, {Index: 10001}, {Size: -1}, {Size: 501}} {
		_, _, err := s.tasks(ctx, input)
		require.Error(t, err)
	}
}

func TestMCPTaskInventory(t *testing.T) {
	org, id := primitive.NewObjectID(), primitive.NewObjectID()
	ctx := context.WithValue(t.Context(), identityKey{}, identity{organizations: []model.Organization{{Id: org}}})
	start := time.Date(2026, 1, 2, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	doc := bson.D{
		{Key: "_id", Value: id}, {Key: "org_id", Value: org.Hex()}, {Key: "name", Value: " A.1 "},
		{Key: "status", Value: model.TaskStatusSuccess}, {Key: "progress", Value: 100},
		{Key: "create_time", Value: start.Add(-time.Minute)}, {Key: "start_time", Value: start},
		{Key: "end_time", Value: start.Add(time.Minute)}, {Key: "target", Value: "private target"},
		{Key: "config", Value: "private config"}, {Key: "result", Value: "private result"},
	}
	response := func(rows ...bson.D) bson.D {
		return mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, rows...)
	}
	checkProjection := func(mt *mtest.T, raw bson.Raw) {
		var projection map[string]int
		require.NoError(mt, bson.Unmarshal(raw, &projection))
		require.Equal(mt, map[string]int{
			"_id": 1, "org_id": 1, "name": 1, "progress": 1, "status": 1,
			"create_time": 1, "start_time": 1, "end_time": 1,
		}, projection)
	}
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("one authorized filter for page and total, same metadata as detail", func(mt *mtest.T) {
		s := service{db: mt.DB}
		mt.AddMockResponses(response(bson.D{
			{Key: "list", Value: bson.A{doc}},
			{Key: "total", Value: bson.A{bson.M{"n": 5}}},
		}), response(doc))
		result, ids, err := s.tasks(ctx, page{Index: 3, Size: 2, Search: " A.1 "})
		require.NoError(mt, err)
		require.Equal(mt, []string{org.Hex()}, ids)
		require.Equal(mt, int64(5), result.Total)
		require.Len(mt, result.List, 1)
		pipeline := mt.GetStartedEvent().Command.Lookup("pipeline").Array()
		match := pipeline.Lookup("0", "$match").Document()
		require.Equal(mt, org.Hex(), match.Lookup("org_id", "$in", "0").StringValue())
		require.Equal(mt, `A\.1`, match.Lookup("name", "$regex").StringValue())
		require.Equal(mt, int64(-1), pipeline.Lookup("1", "$sort", "_id").AsInt64())
		checkProjection(mt, pipeline.Lookup("2", "$project").Document())
		facet := pipeline.Lookup("3", "$facet").Document()
		require.Equal(mt, "n", facet.Lookup("total", "0", "$count").StringValue())
		require.Equal(mt, int64(4), facet.Lookup("list", "0", "$skip").AsInt64())
		require.Equal(mt, int64(2), facet.Lookup("list", "1", "$limit").AsInt64())

		detail, ids, err := s.getTask(ctx, byID{ID: id.Hex()})
		require.NoError(mt, err)
		require.Equal(mt, []string{org.Hex()}, ids)
		require.Equal(mt, result.List[0], detail)
		cmd := mt.GetStartedEvent().Command
		require.Equal(mt, id, cmd.Lookup("filter", "_id").ObjectID())
		require.Equal(mt, org.Hex(), cmd.Lookup("filter", "org_id", "$in", "0").StringValue())
		checkProjection(mt, cmd.Lookup("projection").Document())
		raw, err := json.Marshal(detail)
		require.NoError(mt, err)
		require.JSONEq(mt, `{
			"id":"`+id.Hex()+`","name":"A.1 [cscan:`+id.Hex()+`]","project":"`+org.Hex()+`",
			"status":"SUCCESS","progress":100,"creatTime":"2026-01-02T03:59:00Z",
			"startTime":"2026-01-02T04:00:00Z","endTime":"2026-01-02T04:01:00Z"
		}`, string(raw))
	})
	mt.Run("empty search result and page past the end", func(mt *mtest.T) {
		s := service{db: mt.DB}
		mt.AddMockResponses(
			response(bson.D{{Key: "list", Value: bson.A{}}, {Key: "total", Value: bson.A{}}}),
			response(bson.D{{Key: "list", Value: bson.A{}}, {Key: "total", Value: bson.A{bson.M{"n": 1}}}}),
		)
		for i, expected := range []string{`{"list":[],"total":0}`, `{"list":[],"total":1}`} {
			result, ids, err := s.tasks(ctx, page{Index: i + 1})
			require.NoError(mt, err)
			require.Empty(mt, ids)
			raw, err := json.Marshal(result)
			require.NoError(mt, err)
			require.JSONEq(mt, expected, string(raw))
		}
	})
	mt.Run("missing and out-of-scope tasks are indistinguishable", func(mt *mtest.T) {
		s := service{db: mt.DB}
		foreign := bson.D{{Key: "_id", Value: id}, {Key: "org_id", Value: primitive.NewObjectID().Hex()}}
		mt.AddMockResponses(response(), response(foreign))
		for range 2 {
			row, ids, err := s.getTask(ctx, byID{ID: id.Hex()})
			require.ErrorIs(mt, err, denied)
			require.Empty(mt, ids)
			require.Zero(mt, row)
		}
	})
	mt.Run("database failures never return a successful empty result", func(mt *mtest.T) {
		s := service{db: mt.DB}
		failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private error"})
		mt.AddMockResponses(failure, failure)
		_, _, err := s.tasks(ctx, page{})
		require.ErrorIs(mt, err, unavailable)
		_, _, err = s.getTask(ctx, byID{ID: id.Hex()})
		require.ErrorIs(mt, err, unavailable)
	})
}
