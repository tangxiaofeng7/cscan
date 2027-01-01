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
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestAdministratorReservationMongo(t *testing.T) {
	ctx := t.Context()
	db, uri := testdb.OpenPort(t)
	store := NewUserModel(db)
	_, err := store.coll.InsertOne(ctx, &User{Id: primitive.NewObjectID(), Username: "remaining", Role: RoleSuperadmin, Status: StatusEnable})
	require.NoError(t, err)
	expired := primitive.NewObjectIDFromTimestamp(time.Now().Add(-time.Hour))
	for _, tc := range []struct {
		name    string
		marker  any
		allowed bool
	}{
		{"pending", primitive.NewObjectID(), false},
		{"zero", primitive.NilObjectID, false},
		{"array", bson.A{nil, expired}, false},
		{"malformed", "unexpected", false},
		{"expired", expired, true},
		{"null", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := &User{Id: primitive.NewObjectID(), Username: tc.name, Role: RoleAdmin, Status: StatusEnable}
			_, err := store.coll.InsertOne(ctx, target)
			require.NoError(t, err)
			where := bson.M{"_id": target.Id}
			_, err = store.coll.UpdateByID(ctx, target.Id, bson.M{"$set": bson.M{"admin_removal": tc.marker}})
			require.NoError(t, err)
			before, err := store.coll.FindOne(ctx, where).Raw()
			require.NoError(t, err)
			err = store.DeleteAccount(ctx, target)
			if tc.allowed {
				require.NoError(t, err)
				require.ErrorIs(t, store.coll.FindOne(ctx, where).Err(), mongo.ErrNoDocuments)
				return
			}
			require.ErrorIs(t, err, mongo.ErrNoDocuments)
			after, err := store.coll.FindOne(ctx, where).Raw()
			require.NoError(t, err)
			require.Equal(t, before, after)
		})
	}
	t.Run("marker changed after reservation", func(t *testing.T) {
		target := &User{Id: primitive.NewObjectID(), Username: "reserved", Role: RoleAdmin, Status: StatusEnable}
		_, err := store.coll.InsertOne(ctx, target)
		require.NoError(t, err)
		where := bson.M{"_id": target.Id}
		var changed bson.Raw
		var changeErr error
		monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
			if e.CommandName != "delete" || e.DatabaseName != db.Name() {
				return
			}
			marker := e.Command.Lookup("deletes", "0", "q", "admin_removal").ObjectID()
			update := bson.M{"$set": bson.M{"admin_removal": bson.A{marker, primitive.NewObjectID()}}}
			doc := store.coll.FindOneAndUpdate(ctx, where, update, options.FindOneAndUpdate().SetReturnDocument(options.After))
			changed, changeErr = doc.Raw()
		}}
		client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri).SetMonitor(monitor))
		require.NoError(t, err)
		defer client.Disconnect(ctx)
		err = NewUserModel(client.Database(db.Name())).DeleteAccount(ctx, target)
		require.NoError(t, changeErr)
		require.NotEmpty(t, changed)
		require.ErrorIs(t, err, mongo.ErrNoDocuments)
		after, err := store.coll.FindOne(ctx, where).Raw()
		require.NoError(t, err)
		require.Equal(t, changed, after, "cleanup must not unset another reservation")
	})
}

func TestAdministratorSurvivorMongo(t *testing.T) {
	ctx, db := t.Context(), testdb.Open(t)
	store := NewUserModel(db)
	for _, tc := range []struct {
		name  string
		field string
		value any
	}{
		{"role array", "role", bson.A{RoleSuperadmin, RoleUser}},
		{"status array", "status", bson.A{StatusEnable, StatusDisable}},
		{"pending marker array", "admin_removal", bson.A{nil, primitive.NewObjectID()}},
		{"zero marker", "admin_removal", primitive.NilObjectID},
		{"expired marker array", "admin_removal", bson.A{primitive.NewObjectIDFromTimestamp(time.Now().Add(-time.Hour))}},
		{"version array", "session_version", bson.A{int64(0)}},
		{"invalid version", "session_version", int64(-1)},
		{"username array", "username", bson.A{"other"}},
		{"blank name", "username", "   "},
		{"wide space", "username", "\u3000"},
		{"nonbreaking space", "username", "\u00a0"},
		{"browser blank", "username", "\ufeff"},
		{"mixed whitespace", "username", "\u205f\t\u3000\ufeff "},
		{"legacy string ID", "_id", primitive.NewObjectID().Hex()},
		{"zero ID", "_id", primitive.NilObjectID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := &User{Id: primitive.NewObjectID(), Username: "current", Role: RoleSuperadmin, Status: StatusEnable}
			other := bson.M{"_id": primitive.NewObjectID(), "username": "remaining", "role": RoleSuperadmin, "status": StatusEnable}
			other[tc.field] = tc.value
			_, err := store.coll.InsertMany(ctx, []any{target, other})
			require.NoError(t, err)
			t.Cleanup(func() {
				_, err := store.coll.DeleteMany(ctx, bson.M{"_id": bson.M{"$in": bson.A{target.Id, other["_id"]}}})
				require.NoError(t, err)
			})
			read := func(id any) bson.Raw {
				t.Helper()
				doc, err := store.coll.FindOne(ctx, bson.M{"_id": id}).Raw()
				require.NoError(t, err)
				return doc
			}
			original, damaged := read(target.Id), read(other["_id"])
			require.ErrorIs(t, store.DeleteAccount(ctx, target), ErrLastAdministrator)
			require.Equal(t, original, read(target.Id))
			require.Equal(t, damaged, read(other["_id"]))
		})
	}
	t.Run("legacy administrator without session version", func(t *testing.T) {
		target := &User{Id: primitive.NewObjectID(), Username: "current", Role: RoleSuperadmin, Status: StatusEnable}
		_, err := store.coll.InsertMany(ctx, []any{
			target, bson.M{"username": "\u3000remaining ", "role": RoleSuperadmin, "status": StatusEnable},
		})
		require.NoError(t, err)
		require.NoError(t, store.DeleteAccount(ctx, target))
		require.NoError(t, store.coll.FindOne(ctx, bson.M{"username": "\u3000remaining "}).Err())
	})
}

func TestLegacyUsernameConflictMongo(t *testing.T) {
	ctx := t.Context()
	store := NewUserModel(testdb.Open(t))
	id := primitive.NewObjectID()
	_, err := store.coll.InsertMany(ctx, []any{
		bson.M{"_id": id, "username": "\u3000$legacy\u205f"},
		bson.M{"username": bson.A{"damaged"}},
	})
	require.NoError(t, err)
	for _, tc := range []struct {
		name   string
		except primitive.ObjectID
		taken  bool
	}{
		{"$legacy", primitive.NilObjectID, true},
		{"$legacy", id, false},
		{"damaged", primitive.NilObjectID, true},
		{"available", primitive.NilObjectID, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			taken, err := store.UsernameTaken(ctx, tc.name, tc.except)
			require.NoError(t, err)
			require.Equal(t, tc.taken, taken)
		})
	}
}
