package handler

import (
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestNotificationSettingRevisionMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "filter-reviewer", model.RoleSuperadmin)
	type view struct {
		Config   *types.HighRiskFilterConfig
		Revision string
	}
	post := func(op string, payload bson.M, code int) view {
		t.Helper()
		var reply view
		postNotificationAdmin(t, a, admin, "highrisk/config/"+op, payload, code, &reply)
		if code != 0 {
			require.Empty(t, reply)
		}
		return reply
	}
	for _, initial := range []string{"absent", "legacy"} {
		t.Run(initial, func(t *testing.T) {
			ctx := t.Context()
			coll := a.s.MongoDB.Collection("system_config")
			key := bson.M{"key": "high_risk_filter_config"}
			if initial == "legacy" {
				_, err := coll.InsertOne(ctx, bson.M{"key": key["key"], "config": bson.M{"enabled": false}})
				require.NoError(t, err)
			}
			old := post("get", bson.M{}, 0)
			require.Equal(t, initial, old.Revision)
			saved := post("save", bson.M{"revision": old.Revision, "enabled": true, "newRiskNotify": false}, 0)
			id, err := primitive.ObjectIDFromHex(saved.Revision)
			require.NoError(t, err)
			require.False(t, id.IsZero())
			require.Equal(t, saved, post("get", bson.M{}, 0))
			before, err := coll.FindOne(ctx, key).Raw()
			require.NoError(t, err)
			post("save", bson.M{"revision": old.Revision, "enabled": false}, 409)
			after, err := coll.FindOne(ctx, key).Raw()
			require.NoError(t, err)
			require.Equal(t, before, after)
			latest := post("save", bson.M{"revision": saved.Revision, "enabled": false}, 0)
			require.NotEqual(t, saved.Revision, latest.Revision)
			require.Nil(t, latest.Config.NewRiskNotify)
			require.Equal(t, latest, post("get", bson.M{}, 0))
			result, err := coll.DeleteOne(ctx, key)
			require.NoError(t, err)
			require.EqualValues(t, 1, result.DeletedCount)
		})
	}
}
