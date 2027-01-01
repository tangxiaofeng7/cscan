package model

import (
	"context"
	"testing"
	"time"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestOrganizationGrantReservationsMongo(t *testing.T) {
	db := testdb.Open(t)
	ctx := t.Context()
	store, deleter := NewOrganizationModel(db), NewOrganizationModel(db)
	create := func(t *testing.T) *Organization {
		t.Helper()
		org := &Organization{Name: primitive.NewObjectID().Hex()}
		require.NoError(t, store.Insert(ctx, org))
		return org
	}
	check := func(t *testing.T, original *Organization, pending int) *Organization {
		t.Helper()
		var state struct {
			Markers []bson.M `bson:"pending_grants"`
		}
		require.NoError(t, db.Collection("organization").FindOne(ctx, bson.M{"_id": original.Id}).Decode(&state))
		require.Len(t, state.Markers, pending)
		for _, marker := range state.Markers {
			require.Len(t, marker, 3)
			require.IsType(t, primitive.ObjectID{}, marker["id"])
			require.IsType(t, primitive.ObjectID{}, marker["target"])
			require.Contains(t, []string{"user_tokens", MCPServices}, marker["collection"])
		}
		now, err := deleter.FindById(ctx, original.Id.Hex())
		require.NoError(t, err)
		require.NotNil(t, now)
		require.Equal(t, original.EditRevision(), now.EditRevision())
		require.Equal(t, original.UpdateTime.UnixMilli(), now.UpdateTime.UnixMilli())
		return now
	}
	t.Run("partial reservation preserves another writer", func(t *testing.T) {
		first, second := create(t), create(t)
		ids := []string{first.Id.Hex(), second.Id.Hex()}
		err := store.WithGrantReferences(ctx, ids, "user_tokens", primitive.NewObjectID(), func() error {
			for _, org := range []*Organization{first, second} {
				check(t, org, 1)
				deleted, err := deleter.DeleteUnusedVersion(ctx, org)
				require.NoError(t, err)
				require.False(t, deleted)
			}
			missing := primitive.NewObjectID().Hex()
			err := store.WithGrantReferences(ctx, []string{first.Id.Hex(), missing}, MCPServices, primitive.NewObjectID(), func() error {
				t.Fatal("a subset cannot authorize the requested write")
				return nil
			})
			require.ErrorIs(t, err, ErrGrantOrgUnavailable)
			require.True(t, check(t, first, 1).GrantRevision.IsZero())
			err = store.WithGrantReferences(ctx, ids, MCPServices, primitive.NewObjectID(), func() error {
				check(t, first, 2)
				check(t, second, 2)
				return ErrMCPConflict
			})
			require.ErrorIs(t, err, ErrMCPConflict)
			during := check(t, first, 1)
			require.False(t, during.GrantRevision.IsZero())
			require.ErrorIs(t, deleter.Delete(ctx, first.Id.Hex()), mongo.ErrNoDocuments)
			return nil
		})
		require.NoError(t, err)
		for _, org := range []*Organization{first, second} {
			current := check(t, org, 0)
			require.False(t, current.GrantRevision.IsZero())
			deleted, err := deleter.DeleteUnusedVersion(ctx, org)
			require.NoError(t, err)
			require.False(t, deleted)
			require.NoError(t, deleter.Delete(ctx, org.Id.Hex()))
		}
	})
	t.Run("deleted or disabled first", func(t *testing.T) {
		deleted, disabled, active := create(t), create(t), create(t)
		require.NoError(t, deleter.Delete(ctx, deleted.Id.Hex()))
		require.NoError(t, store.UpdateVersion(ctx, disabled, bson.M{"status": StatusDisable}))
		for _, last := range []string{deleted.Id.Hex(), disabled.Id.Hex(), active.Id.Hex(), "invalid"} {
			req := []string{active.Id.Hex(), last}
			err := store.WithGrantReferences(ctx, req, MCPServices, primitive.NewObjectID(), func() error {
				t.Fatal("write must not run with an unavailable or invalid group")
				return nil
			})
			require.ErrorIs(t, err, ErrGrantOrgUnavailable)
			check(t, active, 0)
		}
		require.NoError(t, deleter.Delete(ctx, active.Id.Hex()))
	})
	t.Run("unknown outcome stays reserved across other completions", func(t *testing.T) {
		org := create(t)
		ids := []string{org.Id.Hex()}
		err := store.WithGrantReferences(ctx, ids, "user_tokens", primitive.NewObjectID(), func() error {
			return context.DeadlineExceeded
		})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		check(t, org, 1)
		err = store.WithGrantReferences(ctx, ids, MCPServices, primitive.NewObjectID(), func() error { return nil })
		require.NoError(t, err)
		check(t, org, 1)
		require.ErrorIs(t, deleter.Delete(ctx, org.Id.Hex()), mongo.ErrNoDocuments)
	})
	t.Run("known result survives request cancellation", func(t *testing.T) {
		org := create(t)
		request, cancel := context.WithCancel(ctx)
		defer cancel()
		err := store.WithGrantReferences(request, []string{org.Id.Hex()}, MCPServices, primitive.NewObjectID(), func() error {
			cancel()
			return nil
		})
		require.NoError(t, err)
		check(t, org, 0)
		require.NoError(t, deleter.Delete(ctx, org.Id.Hex()))
	})
	t.Run("direct deletion also checks existing references", func(t *testing.T) {
		org := create(t)
		_, err := db.Collection("user_tokens").InsertOne(ctx, bson.M{"api_grant": bson.M{"org_ids": bson.A{org.Id.Hex()}}})
		require.NoError(t, err)
		require.ErrorIs(t, deleter.Delete(ctx, org.Id.Hex()), ErrOrganizationInUse)
	})
}

func TestOrganizationGrantStorageErrors(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	failed := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private-storage-detail"})
	ok := mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := options.Client().SetMonitor(&event.CommandMonitor{
		Succeeded: func(_ context.Context, e *event.CommandSucceededEvent) {
			if e.CommandName == "update" {
				cancel()
			}
		},
	})
	mt.RunOpts("cancel after reservation", mtest.NewOptions().ClientOptions(client), func(mt *mtest.T) {
		mt.AddMockResponses(ok, ok)
		ids := []string{primitive.NewObjectID().Hex()}
		err := NewOrganizationModel(mt.DB).WithGrantReferences(ctx, ids, MCPServices, primitive.NewObjectID(), func() error {
			mt.Fatal("canceled write must not start")
			return nil
		})
		require.ErrorIs(mt, err, context.Canceled)
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 2)
		marker := events[0].Command.Lookup("updates", "0", "u", "$push", "pending_grants").Document()
		release := events[1].Command.Lookup("updates", "0", "u").Document()
		require.Equal(mt, marker, release.Lookup("$pullAll", "pending_grants", "0").Document())
		require.Zero(mt, release.Lookup("$set").Type)
	})
	for _, stage := range []string{"reserve", "cleanup"} {
		mt.Run(stage, func(mt *mtest.T) {
			wantCommands := 2
			if stage == "reserve" {
				mt.AddMockResponses(failed, ok)
			} else {
				// Exhaust the cleanup budget without retrying the grant itself.
				mt.AddMockResponses(ok, failed, failed)
				wantCommands = 3
			}
			writes := 0
			ids := []string{primitive.NewObjectID().Hex()}
			err := NewOrganizationModel(mt.DB).WithGrantReferences(mt.Context(), ids, MCPServices, primitive.NewObjectID(), func() error {
				writes++
				return nil
			})
			if stage == "reserve" {
				require.Error(mt, err)
				require.Zero(mt, writes)
			} else {
				require.NoError(mt, err)
				require.Equal(mt, 1, writes)
			}
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, wantCommands)
			marker := events[0].Command.Lookup("updates", "0", "u", "$push", "pending_grants").Document()
			for _, e := range events[1:] {
				release := e.Command.Lookup("updates", "0").Document()
				require.Equal(mt, marker, release.Lookup("q", "pending_grants", "$eq").Document())
				require.Equal(mt, marker, release.Lookup("u", "$pullAll", "pending_grants", "0").Document())
			}
		})
	}
}

func TestOrganizationGrantCleanupRetry(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	matched := func(n int) bson.D {
		return mtest.CreateSuccessResponse(bson.E{Key: "n", Value: n}, bson.E{Key: "nModified", Value: n})
	}
	failed := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 91, Message: "cleanup interrupted"})
	for _, tc := range []struct {
		name     string
		writeErr error
		cleanup  []bson.D
	}{
		{"full acknowledgement", nil, []bson.D{matched(2)}},
		{"interrupted cleanup", nil, []bson.D{failed, matched(2)}},
		{"partial acknowledgement", nil, []bson.D{matched(1), matched(1)}},
		{"already released on replay", nil, []bson.D{failed, matched(0)}},
		{"known conflict", ErrMCPConflict, []bson.D{failed, matched(1)}},
		{"unknown write outcome", context.DeadlineExceeded, nil},
	} {
		var deadlines []time.Time
		client := options.Client().SetMonitor(&event.CommandMonitor{
			Started: func(ctx context.Context, e *event.CommandStartedEvent) {
				if e.Command.Lookup("updates", "0", "u", "$pullAll").Type != 0 {
					deadline, _ := ctx.Deadline()
					deadlines = append(deadlines, deadline)
				}
			},
		})
		mt.RunOpts(tc.name, mtest.NewOptions().ClientOptions(client), func(mt *mtest.T) {
			mt.AddMockResponses(matched(2))
			mt.AddMockResponses(tc.cleanup...)
			first, second := primitive.NewObjectID(), primitive.NewObjectID()
			request, cancel := context.WithCancel(mt.Context())
			defer cancel()
			writes := 0
			err := NewOrganizationModel(mt.DB).WithGrantReferences(request, []string{first.Hex(), second.Hex()}, "user_tokens", primitive.NewObjectID(), func() error {
				writes++
				cancel()
				return tc.writeErr
			})
			require.ErrorIs(mt, err, tc.writeErr)
			require.Equal(mt, 1, writes)
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, 1+len(tc.cleanup))
			require.Len(mt, deadlines, len(tc.cleanup))
			var marker bson.M
			require.NoError(mt, events[0].Command.Lookup("updates", "0", "u", "$push", "pending_grants").Unmarshal(&marker))
			require.False(mt, marker["id"].(primitive.ObjectID).IsZero())
			for i, e := range events[1:] {
				require.False(mt, deadlines[i].IsZero())
				require.Equal(mt, deadlines[0], deadlines[i], "retry must share the detached cleanup budget")
				release := e.Command.Lookup("updates", "0").Document()
				require.True(mt, release.Lookup("multi").Boolean())
				// Another writer may have completed between attempts. Matching the
				// old marker protects its newer revision and any unrelated markers.
				var filter, update bson.M
				require.NoError(mt, release.Lookup("q").Unmarshal(&filter))
				require.NoError(mt, release.Lookup("u").Unmarshal(&update))
				require.Equal(mt, bson.M{
					"_id": bson.M{"$in": bson.A{first, second}}, "pending_grants": bson.M{"$type": "array", "$eq": marker},
				}, filter)
				require.Equal(mt, bson.M{
					"$pullAll": bson.M{"pending_grants": bson.A{marker}},
					"$set":     bson.M{"grant_revision": marker["id"]},
				}, update)
			}
		})
	}
}
