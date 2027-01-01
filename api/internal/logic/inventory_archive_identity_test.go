package logic

import (
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

func TestInventoryArchiveIdentityMongo(t *testing.T) {
	const domainID = "domain:first.invalid"
	const ipv6 = "2001:db8::57"
	ipv6ID := model.EncodeTargetID(model.AssetTargetTypeIP, ipv6)
	for _, tc := range []struct {
		name, id, kind, value string
		valid                 bool
	}{
		{"wrong domain", domainID, "domain", "second.invalid", false},
		{"wrong type", domainID, "ip", "first.invalid", false},
		{"missing type", domainID, "", "first.invalid", false},
		{"missing value", domainID, "domain", "", false},
		{"wrong IPv6", ipv6ID, "ip", "2001:db8::58", false},
		{"encoded suffix as address", ipv6ID, "ip", "2001_db8__57", false},
		{"legacy domain", domainID, "", "", true},
		{"legacy IPv4", "ip:192.0.2.57", "", "", true},
		{"matching domain", domainID, "domain", "first.invalid", true},
		{"matching IPv6", ipv6ID, "ip", ipv6, true},
	} {
		for _, action := range []string{"archive", "restore"} {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				restore := action == "restore"
				ctx, s := t.Context(), newTestSvcCtxDB(t)
				meta := s.MongoDB.Collection("asset_target_meta")
				doc := bson.M{
					"_id":          tc.id,
					"memo":         "keep",
					"labels":       bson.A{"reviewed"},
					"registration": bson.M{"asset_affiliation": "internal"},
				}
				if tc.kind != "" {
					doc["target_type"] = tc.kind
				}
				if tc.value != "" {
					doc["target_value"] = tc.value
				}
				if restore {
					doc["archived"] = true
				}
				_, err := meta.InsertOne(ctx, doc)
				require.NoError(t, err)
				filter := bson.M{"_id": tc.id}
				before, err := meta.FindOne(ctx, filter).Raw()
				require.NoError(t, err)

				resp, err := NewAssetTargetDeleteLogic(ctx, s).AssetTargetDelete(&types.AssetTargetDeleteReq{
					TargetId: tc.id, Confirm: true, Restore: restore,
				})
				require.NoError(t, err)
				require.Zero(t, resp.DeletedCount)
				after, err := meta.FindOne(ctx, filter).Raw()
				require.NoError(t, err)
				if !tc.valid {
					require.Equal(t, 409, resp.Code)
					require.Empty(t, resp.Results)
					require.Equal(t, before, after)
					return
				}
				require.Zero(t, resp.Code)
				require.Equal(t, types.InventoryCleanupResult{State: "success", Count: 1}, resp.Results["target"])
				require.Equal(t, !restore, after.Lookup("archived").Boolean())
				for _, key := range []string{"target_type", "target_value", "memo", "labels", "registration"} {
					require.Equal(t, before.Lookup(key), after.Lookup(key), key)
				}
			})
		}
	}
}

func TestInventoryArchiveChangedIdentityMongo(t *testing.T) {
	const id = "domain:first.invalid"
	for _, tc := range []struct {
		name   string
		change bson.M
	}{
		{"type", bson.M{"target_type": "ip"}},
		{"value", bson.M{"target_value": "second.invalid"}},
		{"array", bson.M{"target_value": bson.A{"first.invalid", "second.invalid"}}},
		{"state", bson.M{"archived": true}},
		{"state type", bson.M{"archived": int32(0)}},
		{"identity removed", bson.M{"target_type": "", "target_value": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, s := t.Context(), newTestSvcCtxDB(t)
			meta := s.MongoDB.Collection("asset_target_meta")
			_, err := meta.InsertOne(ctx, bson.M{"_id": id, "target_type": "domain", "target_value": "first.invalid"})
			require.NoError(t, err)
			store := s.GetAssetTargetMetaModel()
			reviewed, err := store.FindByID(ctx, id)
			require.NoError(t, err)
			require.NotNil(t, reviewed)
			_, err = meta.UpdateByID(ctx, id, bson.M{"$set": tc.change})
			require.NoError(t, err)
			before, err := meta.FindOne(ctx, bson.M{"_id": id}).Raw()
			require.NoError(t, err)
			require.ErrorIs(t, store.SetArchived(ctx, reviewed, true), mongo.ErrNoDocuments)
			after, err := meta.FindOne(ctx, bson.M{"_id": id}).Raw()
			require.NoError(t, err)
			require.Equal(t, before, after)
		})
	}
}
