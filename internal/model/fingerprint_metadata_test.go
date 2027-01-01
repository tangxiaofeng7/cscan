package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestBulkUpsertPreservesDisabledMetadata(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("existing_record", func(mt *mtest.T) {
		store := &ActiveFingerprintModel{coll: mt.Coll}
		mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}))
		// 导入不携带用户维护的说明和开关，新增时的默认值不能覆盖已有记录。
		row := &ActiveFingerprint{Name: "fixture", Enabled: true}
		inserted, updated, err := store.BulkUpsert(mt.Context(), []*ActiveFingerprint{row})
		require.NoError(mt, err)
		require.Zero(mt, inserted)
		require.Equal(mt, 1, updated)
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 1)
		update := events[0].Command.Lookup("updates", "0").Document()
		require.True(mt, update.Lookup("upsert").Boolean())
		var ops map[string]bson.M
		require.NoError(mt, bson.Unmarshal(update.Lookup("u").Document(), &ops))
		for op, fields := range ops {
			if op != "$setOnInsert" {
				require.NotContains(mt, fields, "enabled", op)
				require.NotContains(mt, fields, "description", op)
			}
		}
		require.Equal(mt, row.Enabled, ops["$setOnInsert"]["enabled"])
		require.Equal(mt, row.Description, ops["$setOnInsert"]["description"])
	})
}
