package common

import (
	"strings"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/pkg/cache"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestOrganizationMapCache(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("read only requested names and ignore stale cache entries", func(mt *mtest.T) {
		s := &svc.ServiceContext{QueryCache: cache.NewLocalCache(time.Minute), OrganizationModel: model.NewOrganizationModel(mt.DB)}
		defer s.QueryCache.Stop()
		id, err := primitive.ObjectIDFromHex("1234567890abcdef12345678")
		require.NoError(mt, err)
		s.QueryCache.Set("org_map", map[string]string{id.Hex(): "outdated"})
		query := func() (map[string]string, error) {
			return LoadOrgMap(mt.Context(), s, id.Hex(), id.Hex(), "", "bad", primitive.NilObjectID.Hex(), strings.ToUpper(id.Hex()))
		}
		row := func(name string) bson.D {
			return mtest.CreateCursorResponse(0, "test.organization", mtest.FirstBatch,
				bson.D{{Key: "_id", Value: id}, {Key: "name", Value: name}})
		}
		names, err := LoadOrgMap(mt.Context(), s, "", "bad", strings.ToUpper(id.Hex()), primitive.NilObjectID.Hex())
		require.NoError(mt, err)
		require.Empty(mt, names)
		require.Empty(mt, mt.GetAllStartedEvents())
		unavailable := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "unavailable"})
		mt.AddMockResponses(unavailable, row("before"), row("after"), mtest.CreateCursorResponse(0, "test.organization", mtest.FirstBatch))
		names, err = query()
		require.Error(mt, err)
		require.Nil(mt, names)
		for _, want := range []string{"before", "after", ""} {
			names, err = query()
			require.NoError(mt, err)
			require.Equal(mt, want, names[id.Hex()])
		}
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 4)
		for _, event := range events {
			require.Equal(mt, "find", event.CommandName)
			require.Equal(mt, "organization", event.Command.Lookup("find").StringValue())
			var filter, projection bson.M
			require.NoError(mt, bson.Unmarshal(event.Command.Lookup("filter").Document(), &filter))
			require.NoError(mt, bson.Unmarshal(event.Command.Lookup("projection").Document(), &projection))
			require.Equal(mt, bson.M{"_id": bson.M{"$in": bson.A{id}}}, filter)
			require.Equal(mt, bson.M{"_id": int32(1), "name": int32(1)}, projection)
		}
		mt.AddMockResponses(mtest.CreateCursorResponse(31, "test.organization", mtest.FirstBatch,
			bson.D{{Key: "_id", Value: id}, {Key: "name", Value: "partial"}}), unavailable)
		names, err = query()
		require.Error(mt, err)
		require.Nil(mt, names)
	})
}
