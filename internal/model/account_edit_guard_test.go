package model

import (
	"testing"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

func TestAccountProfileRevisionMongo(t *testing.T) {
	ctx, db := t.Context(), testdb.Open(t)
	store := NewUserModel(db)
	for _, field := range []string{"avatar", "username", "email"} {
		t.Run(field, func(t *testing.T) {
			original := &User{Id: primitive.NewObjectID(), Username: "member-" + field, Role: RoleUser, Status: StatusEnable}
			_, err := store.coll.InsertOne(ctx, original)
			require.NoError(t, err)
			save := func(name string, email, avatar *string) {
				t.Helper()
				require.NoError(t, store.UpdateProfileFields(ctx, original.Id.Hex(), 0, name, email, nil, avatar))
			}
			switch field {
			case "avatar":
				save("", nil, new("/static/avatars/new.png"))
				save("", nil, new(""))
			case "username":
				save("renamed", nil, nil)
				save(original.Username, nil, nil)
			case "email":
				save("", new("member@example.invalid"), nil)
				require.NoError(t, store.UpdateAccount(ctx, original, bson.M{"status": StatusDisable}))
				return
			}
			// A public edit followed by a revert must not revive an old admin confirmation.
			require.ErrorIs(t, store.DeleteAccount(ctx, original), mongo.ErrNoDocuments)
			require.ErrorIs(t, store.UpdateAccount(ctx, original, bson.M{"status": StatusDisable}), mongo.ErrNoDocuments)
			current, err := store.FindByObjectId(ctx, original.Id)
			require.NoError(t, err)
			require.NotNil(t, current)
			require.Zero(t, current.SessionVersion)
			require.Equal(t, original.Username, current.Username)
			require.Equal(t, original.Avatar, current.Avatar)
			require.NoError(t, store.UpdateAccount(ctx, current, bson.M{"status": StatusDisable}))
		})
	}
}

func TestAccountEditGuardMongo(t *testing.T) {
	ctx, db := t.Context(), testdb.Open(t)
	store := NewUserModel(db)
	for _, op := range []string{"edit", "delete", "profile"} {
		for _, tc := range []struct {
			name, field string
			replacement any
		}{
			{"version array", "session_version", bson.A{int64(0), int64(1)}},
			{"concurrent write", "account_revision", primitive.NewObjectID().Hex()},
			{"revision array", "account_revision", bson.A{"", "other"}},
			{"status array", "status", bson.A{StatusEnable, StatusDisable}},
			{"role array", "role", bson.A{RoleUser, RoleAdmin}},
			{"username array", "username", bson.A{"$review", "other"}},
			{"renamed", "username", "changed"},
			{"avatar replaced", "avatar", "new-image"},
		} {
			if op == "profile" && tc.field != "session_version" && tc.field != "status" ||
				op == "delete" && tc.field == "avatar" {
				continue
			}
			t.Run(op+"/"+tc.name, func(t *testing.T) {
				doc := &User{Id: primitive.NewObjectID(), Username: "$review", Role: RoleUser, Status: StatusEnable}
				_, err := store.coll.InsertOne(ctx, doc)
				require.NoError(t, err)
				where := bson.M{"_id": doc.Id}
				_, err = store.coll.UpdateByID(ctx, doc.Id, bson.M{"$set": bson.M{tc.field: tc.replacement}})
				require.NoError(t, err)
				before, err := store.coll.FindOne(ctx, where).Raw()
				require.NoError(t, err)
				switch op {
				case "edit":
					err = store.UpdateAccount(ctx, doc, bson.M{"username": "edited", "avatar": "replacement"})
				case "delete":
					err = store.DeleteAccount(ctx, doc)
				case "profile":
					err = store.SetOnboardingDone(ctx, doc.Id.Hex(), 0)
				}
				require.ErrorIs(t, err, mongo.ErrNoDocuments)
				after, err := store.coll.FindOne(ctx, where).Raw()
				require.NoError(t, err)
				require.Equal(t, before, after)
			})
		}
	}
	t.Run("legacy account and unrelated profile edit", func(t *testing.T) {
		id := primitive.NewObjectID()
		_, err := store.coll.InsertOne(ctx, bson.M{
			"_id": id, "username": "$old", "status": StatusEnable, "avatar": nil,
		})
		require.NoError(t, err)
		original, err := store.FindByObjectId(ctx, id)
		require.NoError(t, err)
		require.NoError(t, store.UpdateAccount(ctx, original, bson.M{"username": "$new", "avatar": "$image"}))
		second, err := store.FindByObjectId(ctx, id)
		require.NoError(t, err)
		_, err = store.coll.UpdateByID(ctx, id, bson.M{"$set": bson.M{"avatar": "current"}})
		require.NoError(t, err)
		require.NoError(t, store.UpdateAccount(ctx, second, bson.M{"username": "final"}))
		result, err := store.FindByObjectId(ctx, id)
		require.NoError(t, err)
		require.Equal(t, "final", result.Username)
		require.Equal(t, "current", result.Avatar)
		require.Zero(t, result.SessionVersion)
	})
}
