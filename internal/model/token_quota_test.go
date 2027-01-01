package model

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestQuotaIndexRecovery(t *testing.T) {
	var blocked chan struct{}
	monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
		if e.CommandName == "createIndexes" && blocked != nil {
			<-blocked
		}
	}}
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock).ClientOptions(options.Client().SetMonitor(monitor)))
	mt.Run("failed startup retried before writes", func(mt *mtest.T) {
		synctest.Test(mt.T, func(t *testing.T) {
			ctx := t.Context()
			failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 85, Message: "index unavailable"})
			mt.AddMockResponses(failure)
			store := NewUserTokenModel(mt.DB)
			owner := primitive.NewObjectID()
			create := func() error {
				return store.Insert(ctx, &UserToken{UserId: owner, TokenHash: primitive.NewObjectID().Hex()})
			}
			enable := func() error {
				_, err := store.EnableWithQuota(ctx, owner, 0, bson.M{"user_id": owner, "_id": primitive.NewObjectID(), "status": StatusDisable},
					bson.M{"$set": bson.M{"status": StatusEnable}})
				return err
			}
			for range 4 {
				time.Sleep(time.Second)
				require.ErrorIs(t, create(), errTokenIndexesUnavailable)
				require.ErrorIs(t, enable(), errTokenIndexesUnavailable)
			}
			require.Len(t, mt.GetAllStartedEvents(), 1, "failed index must not trigger a retry storm")
			time.Sleep(time.Second)
			mt.AddMockResponses(failure)
			require.Error(t, enable())
			require.Error(t, create())
			require.Len(t, mt.GetAllStartedEvents(), 2, "retry before any grant write")
			time.Sleep(5 * time.Second)
			cursor := mtest.CreateCursorResponse(0, "test.user_tokens", mtest.FirstBatch)
			write := mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}, bson.E{Key: "nModified", Value: 1})
			mt.AddMockResponses(mtest.CreateSuccessResponse(), cursor, write, cursor, write)
			blocked = make(chan struct{})
			retry := make(chan error, 1)
			go func() { retry <- enable() }()
			synctest.Wait()
			// An overlapping grant request must not bypass an unfinished index
			// build or trigger another one. Only the first request retries.
			overlap := create()
			close(blocked)
			require.ErrorIs(t, overlap, errTokenIndexesUnavailable)
			require.NoError(t, <-retry)
			require.NoError(t, create())
			var calls []string
			for _, event := range mt.GetAllStartedEvents() {
				calls = append(calls, event.CommandName)
			}
			require.Equal(t, []string{"createIndexes", "createIndexes", "createIndexes", "find", "update", "find", "insert"}, calls)
		})
	})
}
