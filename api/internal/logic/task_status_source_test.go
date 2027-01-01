package logic

import (
	"encoding/json"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestMainTaskDisplayStatus(t *testing.T) {
	for _, raw := range []string{
		"CREATED", "PENDING", "STARTED", "PAUSED", "SUCCESS", "PARTIAL",
		"FAILURE", "REVOKED", "STOPPED", "COMPLETED",
	} {
		status, source := mainTaskDisplayStatus(&model.MainTask{Status: raw, Progress: 100})
		require.Equal(t, raw, status)
		require.Equal(t, "recorded", source, raw)
	}
	for _, tc := range []struct {
		task   model.MainTask
		status string
		source string
	}{
		{model.MainTask{}, "CREATED", "inferred"},
		{model.MainTask{Progress: 1}, "STARTED", "inferred"},
		{model.MainTask{SubTaskDone: 1}, "STARTED", "inferred"},
		{model.MainTask{SubTaskDone: 2, SubTaskCount: 2}, "SUCCESS", "inferred"},
		{model.MainTask{Progress: 100}, "SUCCESS", "inferred"},
		{model.MainTask{Status: "success", Progress: 100}, "success", "unknown"},
		{model.MainTask{Status: "FUTURE", Progress: 100}, "FUTURE", "unknown"},
	} {
		task := tc.task
		status, source := mainTaskDisplayStatus(&task)
		require.Equal(t, tc.status, status)
		require.Equal(t, tc.source, source)
		require.Equal(t, tc.task, task)
	}
}

func TestMainTaskStatusSourceResponses(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("list and detail preserve status and expose its source", func(mt *mtest.T) {
		store := &svc.ServiceContext{MongoDB: mt.DB}
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		store.GetMainTaskModel()
		mt.ClearMockResponses()

		for _, tc := range []struct{ raw, status, source string }{
			{"SUCCESS", "SUCCESS", "recorded"},
			{"", "SUCCESS", "inferred"},
			{"FUTURE", "FUTURE", "unknown"},
		} {
			id := primitive.NewObjectID()
			doc := bson.D{{Key: "_id", Value: id}, {Key: "progress", Value: 100}}
			if tc.raw != "" {
				doc = append(doc, bson.E{Key: "status", Value: tc.raw})
			}
			read := mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, doc)
			mt.AddMockResponses(
				mtest.CreateSuccessResponse(bson.E{Key: "values", Value: bson.A{}}),
				mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, bson.D{{Key: "n", Value: 1}}),
				read, read,
			)
			list, err := NewMainTaskListLogic(mt.Context(), store).MainTaskList(&types.MainTaskListReq{})
			require.NoError(mt, err)
			require.Zero(mt, list.Code)
			require.Len(mt, list.List, 1)
			detail, err := NewMainTaskDetailLogic(mt.Context(), store).MainTaskDetail(&types.MainTaskDetailReq{Id: id.Hex()})
			require.NoError(mt, err)
			require.Zero(mt, detail.Code)
			for _, row := range []types.MainTask{list.List[0], detail.Data} {
				data, err := json.Marshal(row)
				require.NoError(mt, err)
				var fields map[string]any
				require.NoError(mt, json.Unmarshal(data, &fields))
				require.Equal(mt, tc.status, fields["status"])
				require.Equal(mt, tc.source, fields["statusSource"])
			}
		}
	})
}
