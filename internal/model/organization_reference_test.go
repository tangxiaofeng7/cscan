package model

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestOrganizationImportOrderingMongo(t *testing.T) {
	db := testdb.Open(t)
	ctx := t.Context()
	orgs := NewOrganizationModel(db)
	create := func(t *testing.T) *Organization {
		t.Helper()
		org := &Organization{Name: primitive.NewObjectID().Hex()}
		require.NoError(t, orgs.Insert(ctx, org))
		counts, err := orgs.ReferenceCounts(ctx, org)
		require.NoError(t, err)
		for key, count := range counts {
			require.Zero(t, count, key)
		}
		return org
	}
	row := func(org *Organization) *Asset {
		return &Asset{OrgId: org.Id.Hex(), Source: "import", Authority: org.Name + ".invalid", CreateTime: time.Now()}
	}
	for _, change := range []string{"deleted", "disabled", "unregistered application"} {
		t.Run(change, func(t *testing.T) {
			org := create(t)
			asset := row(org)
			switch change {
			case "deleted":
				require.NoError(t, orgs.Delete(ctx, asset.OrgId))
			case "disabled":
				require.NoError(t, orgs.UpdateVersion(ctx, org, bson.M{"status": StatusDisable}))
			default:
				asset.BusinessApp = "Removed"
			}
			_, err := NewAssetModel(db).InsertPendingImport(ctx, asset, "")
			require.Error(t, err)
			n, err := db.Collection("asset").CountDocuments(ctx, bson.M{"org_id": asset.OrgId})
			require.NoError(t, err)
			require.Zero(t, n)
		})
	}
	t.Run("stale count after insert", func(t *testing.T) {
		org := create(t)
		asset := row(org)
		_, err := NewAssetModel(db).InsertPendingImport(ctx, asset, "")
		require.NoError(t, err)
		deleted, err := orgs.DeleteUnusedVersion(ctx, org)
		require.NoError(t, err)
		require.False(t, deleted)
		require.ErrorIs(t, orgs.Delete(ctx, asset.OrgId), ErrOrganizationInUse)
	})
	t.Run("independent deletion during insert", func(t *testing.T) {
		org := create(t)
		asset := row(org)
		var observed atomic.Bool
		monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
			if e.CommandName != "findAndModify" || e.Command.Lookup("findAndModify").StringValue() != "asset" ||
				!observed.CompareAndSwap(false, true) {
				return
			}
			deleted, err := orgs.DeleteUnusedVersion(ctx, org)
			require.NoError(t, err)
			require.False(t, deleted)
			current, err := orgs.FindById(ctx, asset.OrgId)
			require.NoError(t, err)
			require.NotNil(t, current)
			counts, err := orgs.ReferenceCounts(ctx, current)
			require.NoError(t, err)
			require.EqualValues(t, 1, counts["pending"])
			data, err := json.Marshal(current)
			require.NoError(t, err)
			require.NotContains(t, string(data), "pending_grants")
			require.NotContains(t, string(data), asset.Id.Hex())
		}}
		client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
		require.NoError(t, err)
		defer func() { require.NoError(t, client.Disconnect(ctx)) }()
		saved, err := NewAssetModel(client.Database(db.Name())).InsertPendingImport(ctx, asset, "")
		require.NoError(t, err)
		require.True(t, observed.Load())
		require.Equal(t, asset.Id, saved.Id)
		current, err := orgs.FindById(ctx, asset.OrgId)
		require.NoError(t, err)
		require.NotNil(t, current)
		require.Equal(t, org.EditRevision(), current.EditRevision())
		counts, err := orgs.ReferenceCounts(ctx, current)
		require.NoError(t, err)
		require.Zero(t, counts["pending"])
		require.EqualValues(t, 1, counts["assets"])
	})
}

func TestOrganizationReopeningMongo(t *testing.T) {
	db := testdb.Open(t)
	ctx := t.Context()
	store := NewOrganizationModel(db)
	for _, marker := range []any{bson.A{bson.M{"id": primitive.NewObjectID()}}, "invalid", nil} {
		org := &Organization{Name: "Legacy"}
		require.NoError(t, store.Insert(ctx, org))
		_, err := db.Collection("organization").UpdateByID(ctx, org.Id, bson.M{"$set": bson.M{"pending_grants": marker}})
		require.NoError(t, err)
		current, err := store.FindById(ctx, org.Id.Hex())
		require.NoError(t, err)
		require.NoError(t, store.UpdateVersion(ctx, current, bson.M{"status": StatusDisable}))
		current, err = store.FindById(ctx, org.Id.Hex())
		require.NoError(t, err)
		require.Equal(t, StatusDisable, current.Status)
		require.ErrorIs(t, store.UpdateVersion(ctx, current, bson.M{"status": StatusEnable}), ErrOrganizationPending)
		// A caller with a partial snapshot cannot bypass the atomic database check.
		partial := &Organization{Id: current.Id, Revision: current.Revision, Status: current.Status}
		require.ErrorIs(t, store.UpdateVersion(ctx, partial, bson.M{"status": StatusEnable}), mongo.ErrNoDocuments)
		deleted, err := store.DeleteUnusedVersion(ctx, partial)
		require.NoError(t, err)
		require.False(t, deleted)
	}
}

func TestOrganizationRegistryOrderingMongo(t *testing.T) {
	db := testdb.Open(t)
	ctx := t.Context()
	store, editor := NewOrganizationModel(db), NewOrganizationModel(db)
	create := func(t *testing.T) *Organization {
		t.Helper()
		org := &Organization{Name: primitive.NewObjectID().Hex(), BusinessApps: []string{"Portal", "Billing"}}
		require.NoError(t, store.Insert(ctx, org))
		return org
	}
	read := func(t *testing.T, id primitive.ObjectID) *Organization {
		t.Helper()
		current, err := editor.FindById(ctx, id.Hex())
		require.NoError(t, err)
		require.NotNil(t, current)
		return current
	}
	remove := func(org *Organization) error {
		return editor.UpdateVersion(ctx, org, bson.M{"business_apps": []string{"Billing"}})
	}
	t.Run("removal while an import still relies on the registry", func(t *testing.T) {
		org := create(t)
		asset := &Asset{Id: primitive.NewObjectID(), OrgId: org.Id.Hex(), BusinessApp: "Portal"}
		err := store.withImportReference(ctx, asset, func() error {
			current := read(t, org.Id)
			require.ErrorIs(t, remove(current), ErrOrganizationPending)
			require.Equal(t, current, read(t, org.Id))
			return nil
		})
		require.NoError(t, err)
		require.NoError(t, remove(read(t, org.Id)))
	})
	t.Run("stale snapshot during and after completion", func(t *testing.T) {
		org := create(t)
		asset := &Asset{Id: primitive.NewObjectID(), OrgId: org.Id.Hex(), BusinessApp: "Portal"}
		var during error
		require.NoError(t, store.withImportReference(ctx, asset, func() error {
			during = remove(org)
			return nil
		}))
		require.ErrorIs(t, during, mongo.ErrNoDocuments)
		require.ErrorIs(t, remove(org), mongo.ErrNoDocuments)
		current := read(t, org.Id)
		require.Equal(t, org.BusinessApps, current.BusinessApps)
		require.Equal(t, org.EditRevision(), current.EditRevision())
		require.NoError(t, remove(current))
	})
	t.Run("unknown outcome does not block additions or emergency disable", func(t *testing.T) {
		org := create(t)
		asset := &Asset{Id: primitive.NewObjectID(), OrgId: org.Id.Hex(), BusinessApp: "Portal"}
		err := store.withImportReference(ctx, asset, func() error { return context.DeadlineExceeded })
		require.ErrorIs(t, err, context.DeadlineExceeded)
		before := read(t, org.Id)
		require.NoError(t, editor.UpdateVersion(ctx, before, bson.M{"business_apps": []string{"Billing", "Portal", "Mail"}}))
		require.NoError(t, editor.UpdateVersion(ctx, read(t, org.Id), bson.M{"status": StatusDisable}))
		disabled := read(t, org.Id)
		require.ErrorIs(t, remove(disabled), ErrOrganizationPending)
		require.Equal(t, disabled, read(t, org.Id))
		require.Equal(t, StatusDisable, disabled.Status)
	})
	t.Run("partial snapshot cannot remove an unknown application", func(t *testing.T) {
		org := create(t)
		partial := &Organization{Id: org.Id, Revision: org.Revision}
		require.ErrorIs(t, remove(partial), mongo.ErrNoDocuments)
		require.Equal(t, org.BusinessApps, read(t, org.Id).BusinessApps)
	})
	t.Run("unrelated token write does not rely on application names", func(t *testing.T) {
		org := create(t)
		err := store.WithGrantReferences(ctx, []string{org.Id.Hex()}, "user_tokens", primitive.NewObjectID(), func() error {
			return remove(read(t, org.Id))
		})
		require.NoError(t, err)
		require.Equal(t, []string{"Billing"}, read(t, org.Id).BusinessApps)
	})
	t.Run("import arriving during a service write invalidates a removal", func(t *testing.T) {
		org := create(t)
		err := store.WithGrantReferences(ctx, []string{org.Id.Hex()}, MCPServices, primitive.NewObjectID(), func() error {
			before := read(t, org.Id)
			asset := &Asset{Id: primitive.NewObjectID(), OrgId: org.Id.Hex(), BusinessApp: "Portal"}
			require.NoError(t, store.withImportReference(ctx, asset, func() error {
				require.ErrorIs(t, remove(before), mongo.ErrNoDocuments)
				return nil
			}))
			require.ErrorIs(t, remove(before), mongo.ErrNoDocuments)
			return editor.UpdateVersion(ctx, read(t, org.Id), bson.M{"business_apps": []string{}})
		})
		require.NoError(t, err)
		require.Empty(t, read(t, org.Id).BusinessApps)
	})
	for _, tc := range []struct {
		name    string
		markers any
	}{
		{"null", nil}, {"not an array", "invalid"}, {"scalar item", bson.A{"unknown"}},
		{"unknown collection", bson.A{bson.M{"collection": "other", "id": primitive.NewObjectID(), "target": primitive.NewObjectID()}}},
		{"incomplete token", bson.A{bson.M{"collection": "user_tokens", "id": primitive.NewObjectID()}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			org := create(t)
			_, err := db.Collection("organization").UpdateByID(ctx, org.Id, bson.M{"$set": bson.M{"pending_grants": tc.markers}})
			require.NoError(t, err)
			before := read(t, org.Id)
			require.ErrorIs(t, editor.UpdateVersion(ctx, before, bson.M{"business_apps": []string{"Portal 2", "Billing"}}), ErrOrganizationPending)
			require.Equal(t, before, read(t, org.Id))
			require.NoError(t, editor.UpdateVersion(ctx, before, bson.M{"status": StatusDisable}))
			require.Equal(t, StatusDisable, read(t, org.Id).Status)
		})
	}
}
