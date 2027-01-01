package logic

import (
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestProviderListMask(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("multibyte and malformed credentials", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateSuccessResponse(), mtest.CreateCursorResponse(
			0, "test.subfinder_provider", mtest.FirstBatch, bson.D{
				{Key: "provider", Value: "fixture"},
				{Key: "description", Value: "token=sample"},
				{Key: "keys", Value: bson.A{"多字节模拟值", "abcd\n12345678", "short", "abcd_example_wxyz"}},
			},
		))
		res, err := NewSubfinderLogic(mt.Context(), &svc.ServiceContext{MongoDB: mt.DB}).ProviderList()
		require.NoError(mt, err)
		require.Zero(mt, res.Code)
		require.Len(mt, res.List, 1)
		require.Equal(mt, "fixture", res.List[0].Provider)
		require.NotContains(mt, res.List[0].Description, "sample")
		require.Equal(mt, []string{"****", "****", "****", "****"}, res.List[0].Keys)
	})
}

func TestProviderStorageFailurePrivacy(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	const marker = "fixture-private-provider"
	failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: marker})
	id := primitive.NewObjectID()
	row := model.SubfinderProvider{Id: id, Provider: "fixture-provider", Status: model.StatusDisable}
	for _, stage := range []string{"list", "lookup", "edit", "create"} {
		mt.Run(stage, func(mt *mtest.T) {
			l := NewSubfinderLogic(mt.Context(), &svc.ServiceContext{MongoDB: mt.DB})
			req := types.SubfinderProviderSaveReq{Provider: row.Provider, Keys: []string{marker}, Status: row.Status}
			mt.AddMockResponses(mtest.CreateSuccessResponse()) // 构造时检查的普通索引
			switch stage {
			case "list":
				mt.AddMockResponses(failure)
				resp, err := l.ProviderList()
				require.NoError(mt, err)
				require.Equal(mt, xerr.ServerError, resp.Code)
				require.NotContains(mt, resp.Msg, marker)
				require.Empty(mt, resp.List)
				return
			case "edit":
				req.Revision = row.EditRevision()
				mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.subfinder_provider", mtest.FirstBatch,
					bson.D{{Key: "_id", Value: id}, {Key: "provider", Value: row.Provider}, {Key: "status", Value: row.Status}}))
			case "create":
				mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.subfinder_provider", mtest.FirstBatch),
					mtest.CreateSuccessResponse())
			}
			mt.AddMockResponses(failure)
			resp, err := l.ProviderSave(&req)
			require.NoError(mt, err)
			require.Equal(mt, xerr.ServerError, resp.Code)
			require.NotContains(mt, resp.Msg, marker)
			require.Empty(mt, resp.Revision)
			var commands []string
			for _, event := range mt.GetAllStartedEvents() {
				commands = append(commands, event.CommandName)
			}
			require.Equal(mt, map[string][]string{
				"lookup": {"createIndexes", "find"},
				"edit":   {"createIndexes", "find", "update"},
				"create": {"createIndexes", "find", "createIndexes", "insert"},
			}[stage], commands)
		})
	}
}
