package mcpbridge

import (
	"context"
	"testing"

	"cscan/internal/model"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestInventoryIsolatesInvalidRegistrations(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	org := model.Organization{Id: primitive.NewObjectID(), BusinessApps: []string{"Current"}}
	ctx := context.WithValue(mt.Context(), identityKey{}, identity{organizations: []model.Organization{org}})
	row := func(host, app string) bson.D {
		return bson.D{{Key: "_id", Value: primitive.NewObjectID()}, {Key: "host", Value: host},
			{Key: "service", Value: "https"}, {Key: "port", Value: 443}, {Key: "business_app", Value: app}}
	}
	for _, bad := range []struct{ host, app string }{
		{"198.51.100", "Current"}, {"203.0.113.05", "Current"}, {"obsolete.example.invalid", "Removed"},
	} {
		mt.Run(bad.host, func(mt *mtest.T) {
			s := service{db: mt.DB}
			good := row("current.example.invalid", "")
			prepare := func() {
				mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.asset", mtest.FirstBatch, row(bad.host, bad.app), good),
					mtest.CreateCursorResponse(0, "test.asset_target_meta", mtest.FirstBatch))
			}
			prepare()
			d, err := s.reconcile(ctx, org, "")
			require.NoError(mt, err)
			require.Len(mt, d.services, 1)
			require.Equal(mt, good[0].Value.(primitive.ObjectID).Hex(), d.services[0]["sourceId"])
			require.Empty(mt, d.apps)
			filter := map[string][]string{"project": {org.Id.Hex()}}
			for kind, want := range map[string]int{"asset": 1, "app": 0, "subdomain": 1, "RootDomain": 1, "IPAsset": 0} {
				prepare()
				out, ids, err := s.countAssets(ctx, countQuery{Kind: kind, Filter: filter})
				require.NoError(mt, err)
				require.Equal(mt, []string{org.Id.Hex()}, ids)
				require.Equal(mt, want, out.Total, kind)
			}
		})
	}
}
