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

func TestCatalogDistinctCounts(t *testing.T) {
	view := disclosure{bindings: make(map[string][]string), apps: []string{"one", "two"}}
	addr := "192.0.2.40"
	for _, host := range []string{addr, "a.example.org", "b.example.org"} {
		for _, port := range []int{80, 8080} {
			_, err := view.add(inventoryRow{
				ID: primitive.NewObjectID(), Host: host, Port: port, Scheme: "http",
				IP: model.IP{IpV4: []model.IPV4{{IPName: addr}}},
			})
			require.NoError(t, err)
		}
	}
	view.deduplicate()
	for kind, want := range map[string]int{
		"Asset": 6, "app": 2, "subdomain": 2, "IPAsset": 1, "ip": 1, "RootDomain": 1, "root_domain": 1,
	} {
		require.Equal(t, want, view.count(normalizeKind(kind)), kind)
	}
}

func TestCatalogRejectsInvalidRequestsBeforeStorage(t *testing.T) {
	s := service{}
	org := model.Organization{Id: primitive.NewObjectID()}
	ctx := context.WithValue(t.Context(), identityKey{}, identity{organizations: []model.Organization{org}})
	for _, input := range []countQuery{
		{Kind: "asset"}, {Kind: "app", Filter: map[string][]string{"project": {primitive.NewObjectID().Hex()}}},
		{Kind: "unknown", Filter: map[string][]string{"project": {org.Id.Hex()}}},
	} {
		out, ids, err := s.countAssets(ctx, input)
		require.ErrorIs(t, err, denied)
		require.Zero(t, out)
		require.Empty(t, ids)
	}
	for _, input := range []detailQuery{
		{Kind: "asset", ID: primitive.NilObjectID.Hex()}, {Kind: "asset", ID: "bad"},
		{Kind: "vulnerability", ID: primitive.NewObjectID().Hex()},
	} {
		out, ids, err := s.assetDetail(ctx, input)
		require.ErrorIs(t, err, denied)
		require.Nil(t, out)
		require.Empty(t, ids)
	}
}

func TestCatalogRespectsParentArchival(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("archival and restoration change visible counts", func(mt *mtest.T) {
		org := model.Organization{Id: primitive.NewObjectID()}
		ctx := context.WithValue(mt.Context(), identityKey{}, identity{organizations: []model.Organization{org}})
		s := service{db: mt.DB}
		parentID := model.EncodeTargetID(model.AssetTargetTypeDomain, "example.org")
		asset := bson.D{
			{Key: "_id", Value: primitive.NewObjectID()}, {Key: "host", Value: "site.example.org"},
			{Key: "port", Value: 443}, {Key: "service", Value: "https"},
		}
		in := countQuery{Kind: "asset", Filter: map[string][]string{"project": {org.Id.Hex()}}}
		for _, want := range []int{1, 0, 1} {
			mt.ClearEvents()
			var archived []bson.D
			if want == 0 {
				archived = append(archived, bson.D{{Key: "_id", Value: parentID}})
			}
			mt.AddMockResponses(
				mtest.CreateCursorResponse(0, "test.asset", mtest.FirstBatch, asset),
				mtest.CreateCursorResponse(0, "test.asset_target_meta", mtest.FirstBatch, archived...),
			)
			out, ids, err := s.countAssets(ctx, in)
			require.NoError(mt, err)
			require.Equal(mt, []string{org.Id.Hex()}, ids)
			require.Equal(mt, want, out.Total)
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, 2)
			require.Equal(mt, org.Id.Hex(), events[0].Command.Lookup("filter", "org_id").StringValue())
			require.Equal(mt, "import", events[0].Command.Lookup("filter", "source").StringValue())
			require.True(mt, events[1].Command.Lookup("filter", "archived").Boolean())
			require.Equal(mt, parentID, events[1].Command.Lookup("filter", "_id", "$in", "0").StringValue())
		}
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.asset", mtest.FirstBatch))
		out, _, err := s.countAssets(ctx, in)
		require.NoError(mt, err)
		require.Zero(mt, out.Total)
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.asset", mtest.FirstBatch, asset),
			mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 13, Message: "internal detail"}))
		_, _, err = s.countAssets(ctx, in)
		require.ErrorIs(mt, err, unavailable)
	})
}
