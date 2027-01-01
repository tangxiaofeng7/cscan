package logic

import (
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

// All operations are configuration storage only. Each contender uses the
// same form snapshot and a different synthetic key and model name.
func TestAIConfigConcurrentEditsMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	s := &svc.ServiceContext{MongoDB: db}
	s.Config.AIConfigKey = primitive.NewObjectID().Hex()
	l := NewAIConfigLogic(ctx, s)
	store := model.NewAPIConfigModel(db)
	for _, stage := range []string{"create", "edit"} {
		t.Run(stage, func(t *testing.T) {
			view, err := l.GetConfig()
			require.NoError(t, err)
			require.Zero(t, view.Code)
			require.NotNil(t, view.Data)
			type result struct {
				form  types.AIConfigSaveReq
				reply *types.APIConfigSaveResp
				err   error
			}
			start := make(chan struct{})
			done := make(chan result, 8)
			for range cap(done) {
				go func() {
					form := types.AIConfigSaveReq{
						Id: view.Data.Id, Revision: view.Data.Revision,
						Protocol: "openai", BaseUrl: "https://offline.invalid/v1",
						ApiKey: primitive.NewObjectID().Hex(), Model: primitive.NewObjectID().Hex(),
					}
					<-start
					reply, err := NewAIConfigLogic(ctx, s).SaveConfig(&form)
					done <- result{form, reply, err}
				}()
			}
			close(start)
			var winners []result
			for range cap(done) {
				r := <-done
				require.NoError(t, r.err)
				require.NotNil(t, r.reply)
				if r.reply.Code == 0 {
					winners = append(winners, r)
				} else {
					require.Equal(t, 409, r.reply.Code)
					require.Empty(t, r.reply.Revision)
				}
			}
			require.Len(t, winners, 1)
			winner := winners[0]
			saved, err := store.FindAIConfigForEdit(ctx)
			require.NoError(t, err)
			require.NotNil(t, saved)
			require.Equal(t, winner.reply.Revision, saved.Revision)
			require.NotEqual(t, view.Data.Revision, saved.Revision)
			require.Equal(t, "openai|https://offline.invalid/v1|"+winner.form.Model, saved.Key)
			require.Empty(t, saved.Secret)
			secret, err := openAIConfigSecret(s.Config.AIConfigKey, saved)
			require.NoError(t, err)
			require.True(t, secret == winner.form.ApiKey, "stored fields came from different edits")
		})
	}
}

func TestAIConfigEditGuard(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	id, rev := primitive.NewObjectID(), primitive.NewObjectID().Hex()
	valid := types.AIConfigSaveReq{
		Id: id.Hex(), Revision: rev, Protocol: "openai", BaseUrl: "https://offline.invalid/v1", Model: "offline",
	}
	row := bson.D{{Key: "_id", Value: id}, {Key: "platform", Value: "ai"}, {Key: "status", Value: "enable"}, {Key: "revision", Value: rev}}
	for _, tc := range []struct {
		name string
		resp bson.D
		code int
	}{
		{"concurrent disable", mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0}), 409},
		{"write failed", mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "database-detail"}), 500},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			mt.AddMockResponses(reportCursor("api_config", row), tc.resp)
			reply, err := NewAIConfigLogic(mt.Context(), &svc.ServiceContext{MongoDB: mt.DB}).SaveConfig(&valid)
			require.NoError(mt, err)
			require.Equal(mt, tc.code, reply.Code)
			require.Empty(mt, reply.Revision)
			require.NotContains(mt, reply.Msg, "database-detail")
			require.Len(mt, mt.GetAllStartedEvents(), 2)
			query := mt.GetStartedEvent().Command
			require.EqualValues(mt, 2, query.Lookup("limit").AsInt64())
			require.Zero(mt, query.Lookup("filter", "status").Type)
			update := mt.GetStartedEvent().Command.Lookup("updates", "0").Document()
			require.Equal(mt, id, update.Lookup("q", "_id").ObjectID())
			require.Equal(mt, rev, update.Lookup("q", "revision").StringValue())
			require.Equal(mt, "ai", update.Lookup("q", "platform").StringValue())
			require.Equal(mt, model.StatusEnable, update.Lookup("q", "status").StringValue())
			require.Zero(mt, update.Lookup("u", "$set", "status").Type)
		})
	}
	for _, tc := range []struct {
		name string
		rows []bson.D
	}{
		{"deleted record", nil},
		{"invalid status", []bson.D{{{Key: "_id", Value: id}, {Key: "status", Value: "unknown"}}}},
		{"invalid id", []bson.D{{{Key: "status", Value: "enable"}}}},
		{"invalid revision", []bson.D{{{Key: "_id", Value: id}, {Key: "status", Value: "enable"}, {Key: "revision", Value: "initial"}}}},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			mt.AddMockResponses(reportCursor("api_config", tc.rows...))
			reply, err := NewAIConfigLogic(mt.Context(), &svc.ServiceContext{MongoDB: mt.DB}).SaveConfig(&valid)
			require.NoError(mt, err)
			require.Equal(mt, 409, reply.Code)
			require.Empty(mt, reply.Revision)
			require.Len(mt, mt.GetAllStartedEvents(), 1)
		})
	}
}
