package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

// A real race is intermittent. Replay a server that reports a duplicate on
// the first ordered upsert, then confirms the other writer's matching row.
func TestBuiltinSeedVerifiedConflict(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("finish remaining writes before acknowledging", func(mt *mtest.T) {
		first, last := primitive.NewObjectID(), primitive.NewObjectID()
		coll := mt.DB.Collection("seed_test")
		mt.AddMockResponses(
			mtest.CreateSuccessResponse(),
			mtest.CreateCursorResponse(0, mt.DB.Name()+".builtin_seed_history", mtest.FirstBatch,
				bson.D{{Key: "_id", Value: "seed_test:one"}, {Key: "reserved", Value: first}},
				bson.D{{Key: "_id", Value: "seed_test:two"}, {Key: "reserved", Value: last}}),
			mtest.CreateWriteErrorsResponse(mtest.WriteError{Index: 0, Code: 11000, Message: "conflict"}),
			mtest.CreateCursorResponse(0, mt.DB.Name()+".seed_test", mtest.FirstBatch,
				bson.D{{Key: "_id", Value: first}}),
			mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1},
				bson.E{Key: "upserted", Value: bson.A{bson.M{"index": 0, "_id": last}}}),
			mtest.CreateSuccessResponse(),
		)
		seed := func(name string) builtinSeed {
			doc := &DirScanDict{Name: name}
			return builtinSeed{name, bson.M{"name": name}, doc, &doc.Id}
		}
		n, err := seedBuiltins(mt.Context(), coll, []builtinSeed{seed("one"), seed("two")})
		require.NoError(mt, err)
		require.Equal(mt, 1, n)
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 6)
		require.Equal(mt, "find", events[3].CommandName)
		require.Equal(mt, events[2].Command.Lookup("updates", "0", "q").Document(),
			events[3].Command.Lookup("filter").Document())
		remaining, err := events[4].Command.Lookup("updates").Array().Values()
		require.NoError(mt, err)
		require.Len(mt, remaining, 1)
		require.Equal(mt, last, remaining[0].Document().Lookup("u", "$setOnInsert", "_id").ObjectID())
		require.Equal(mt, "builtin_seed_history", events[5].Command.Lookup("update").StringValue())
	})
}
