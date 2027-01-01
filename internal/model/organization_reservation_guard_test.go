package model

import (
	"testing"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestOrganizationReservationGuardMongo(t *testing.T) {
	store := NewOrganizationModel(testdb.Open(t))
	ctx := t.Context()
	create := func(t *testing.T, status, apps any) primitive.ObjectID {
		t.Helper()
		id := primitive.NewObjectID()
		_, err := store.coll.InsertOne(ctx, bson.M{"_id": id, "status": status, "business_apps": apps})
		require.NoError(t, err)
		return id
	}
	read := func(t *testing.T, id primitive.ObjectID) bson.Raw {
		t.Helper()
		raw, err := store.coll.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		return raw
	}
	for _, tc := range []struct {
		name   string
		status any
	}{
		{"array", bson.A{StatusEnable, StatusDisable}}, {"empty", ""}, {"disabled", StatusDisable}, {"null", nil},
	} {
		t.Run("batch/"+tc.name, func(t *testing.T) {
			first, second := create(t, StatusEnable, nil), create(t, tc.status, nil)
			before := read(t, second)
			calls := 0
			err := store.WithGrantReferences(ctx, []string{first.Hex(), second.Hex()}, "user_tokens", primitive.NewObjectID(), func() error {
				calls++
				return nil
			})
			require.ErrorIs(t, err, ErrGrantOrgUnavailable)
			require.Zero(t, calls)
			require.Equal(t, before, read(t, second))
			current, err := store.FindById(ctx, first.Hex())
			require.NoError(t, err)
			require.True(t, current.GrantRevision.IsZero())
			markers, err := current.pendingMarkers()
			require.NoError(t, err)
			require.Empty(t, markers)
		})
	}
	for _, tc := range []struct {
		name string
		apps any
		want int
	}{
		{"scalar", "Billing", 0}, {"nested", bson.A{bson.A{"Billing"}}, 0},
		{"absent", nil, 0}, {"registered", bson.A{"Portal", "Billing"}, 1},
	} {
		t.Run("registry/"+tc.name, func(t *testing.T) {
			id := create(t, StatusEnable, tc.apps)
			before := read(t, id)
			calls := 0
			asset := &Asset{Id: primitive.NewObjectID(), OrgId: id.Hex(), BusinessApp: "Billing"}
			err := store.withImportReference(ctx, asset, func() error {
				calls++
				return nil
			})
			if tc.want == 0 {
				require.ErrorIs(t, err, ErrGrantOrgUnavailable)
				require.Equal(t, before, read(t, id))
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.want, calls)
		})
	}
	for _, action := range []string{"replaced", "alongside"} {
		t.Run("cleanup/"+action, func(t *testing.T) {
			id := create(t, StatusEnable, nil)
			target := primitive.NewObjectID()
			var marker primitive.ObjectID
			var other bson.Raw
			err := store.WithGrantReferences(ctx, []string{id.Hex()}, MCPServices, target, func() error {
				original := read(t, id).Lookup("pending_grants", "0").Document()
				marker = original.Lookup("id").ObjectID()
				foreign := bson.M{"id": marker, "target": primitive.NewObjectID(), "collection": MCPServices}
				markers := bson.A{foreign}
				if action == "alongside" {
					foreign["id"] = bson.A{marker}
					markers = append(markers, original)
				}
				_, err := store.coll.UpdateByID(ctx, id, bson.M{"$set": bson.M{"pending_grants": markers}})
				require.NoError(t, err)
				other = read(t, id).Lookup("pending_grants", "0").Document()
				return nil
			})
			require.NoError(t, err)
			after := read(t, id)
			markers, err := after.Lookup("pending_grants").Array().Values()
			require.NoError(t, err)
			require.Len(t, markers, 1)
			require.Equal(t, other, markers[0].Document())
			if action == "replaced" {
				require.Zero(t, after.Lookup("grant_revision").Type)
			} else {
				require.Equal(t, marker, after.Lookup("grant_revision").ObjectID())
			}
		})
	}
}
