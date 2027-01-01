package logic

import (
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestConfigMaskPresence(t *testing.T) {
	require.Empty(t, maskSecret(""))
	for _, sample := range []string{"short", "模拟配置记录", "1234\n5678", "a b c d e"} {
		require.Equal(t, "****", maskSecret(sample))
	}
	require.Equal(t, "abcd****wxyz", maskSecret("abcd_sample_wxyz"))
}

func TestPlatformStorageFailureReceipts(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, stage := range []string{"find", "update"} {
		mt.Run(stage, func(mt *mtest.T) {
			id := primitive.NewObjectID()
			s := &svc.ServiceContext{MongoDB: mt.DB}
			s.Config.AIConfigKey = "settings storage fixture"
			if stage == "update" {
				mt.AddMockResponses(reportCursor("api_config", bson.D{
					{Key: "_id", Value: id}, {Key: "platform", Value: "offline"}, {Key: "key", Value: "legacy-value"},
				}))
			}
			mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private-driver-detail"}))
			got, err := NewOnlineAPILogic(mt.Context(), s).ConfigSave(&types.APIConfigSaveReq{
				Id: id.Hex(), Platform: "offline", Key: "private-value", Status: "disable",
			})
			require.NoError(mt, err)
			// A storage command failure does not prove that a write was refused.
			require.Equal(mt, &types.APIConfigSaveResp{Code: 500, Msg: "保存失败"}, got)
			events := mt.GetAllStartedEvents()
			require.NotEmpty(mt, events)
			require.Equal(mt, stage, events[len(events)-1].CommandName)
			for _, event := range events {
				require.NotContains(mt, string(event.Command), "private-value")
				require.NotContains(mt, string(event.Command), "legacy-value")
			}
		})
	}
}

func TestConfigUpdatePreservesUnchangedFields(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("partial edits must be bound to the saved record", func(mt *mtest.T) {
		oid := primitive.NewObjectID()
		id := oid.Hex()
		r := httptest.NewRequest("POST", "/", strings.NewReader(`{"platform":"sample","id":"`+id+`","status":"disable"}`))
		r.Header.Set("Content-Type", "application/json")
		var input types.APIConfigSaveReq
		require.NoError(mt, httpx.Parse(r, &input))
		save := NewOnlineAPILogic(mt.Context(), &svc.ServiceContext{MongoDB: mt.DB})
		row := bson.D{{Key: "_id", Value: oid}, {Key: "platform", Value: "sample"}, {Key: "key", Value: "legacy"}}
		mt.AddMockResponses(
			reportCursor("api_config", row), mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}),
			reportCursor("api_config", row), mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0}),
		)
		res, err := save.ConfigSave(&input)
		require.NoError(mt, err)
		require.Zero(mt, res.Code)
		read := mt.GetStartedEvent()
		require.Equal(mt, "find", read.CommandName)
		require.Equal(mt, oid, read.Command.Lookup("filter", "_id").ObjectID())
		update := mt.GetStartedEvent().Command.Lookup("updates", "0").Document()
		require.Equal(mt, "sample", update.Lookup("q", "platform").StringValue())
		require.Zero(mt, update.Lookup("u", "$set", "key").Type)
		require.Zero(mt, update.Lookup("u", "$set", "secret").Type)
		require.Zero(mt, update.Lookup("u", "$set", "sealed_credentials").Type)
		require.True(mt, read.Command.Lookup("filter", "revision").Equal(update.Lookup("q", "revision")))
		res, err = save.ConfigSave(&input)
		require.NoError(mt, err)
		require.Equal(mt, 409, res.Code)
	})
	mt.Run("incomplete insert blocked", func(mt *mtest.T) {
		save := NewOnlineAPILogic(mt.Context(), &svc.ServiceContext{MongoDB: mt.DB})
		res, err := save.ConfigSave(&types.APIConfigSaveReq{Platform: "sample"})
		require.NoError(mt, err)
		require.NotZero(mt, res.Code)
		require.Empty(mt, mt.GetAllStartedEvents())
	})
}
