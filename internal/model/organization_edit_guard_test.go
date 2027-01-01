package model

import (
	"testing"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestOrganizationEditGuardMongo(t *testing.T) {
	ctx := t.Context()
	store := NewOrganizationModel(testdb.Open(t))
	for _, action := range []string{"edit", "delete", "registry"} {
		changes := []string{"name", "name_key", "status", "description", "revision", "legacy", "business_apps"}
		if action != "edit" {
			changes = append(changes, "grant_revision")
		}
		for _, field := range changes {
			t.Run(action+"/"+field, func(t *testing.T) {
				org := &Organization{
					Name: "Original", NameKey: "original", Description: "$title", Status: StatusEnable,
					Revision: primitive.NewObjectID().Hex(), GrantRevision: primitive.NewObjectID(),
				}
				if action == "registry" {
					org.BusinessApps = []string{"Billing"}
				}
				if field == "legacy" {
					org.Revision = ""
				}
				require.NoError(t, store.Insert(ctx, org))
				change := bson.M{
					"name":           bson.A{org.Name, "Other"},
					"name_key":       "other",
					"description":    "Updated before write",
					"status":         StatusDisable,
					"revision":       bson.A{org.Revision, "next"},
					"grant_revision": bson.A{org.GrantRevision, primitive.NewObjectID()},
					"business_apps":  "Billing",
				}
				update := bson.M{field: change[field]}
				if field == "legacy" {
					update = bson.M{"revision": bson.A{nil, "next"}}
				} else if field == "business_apps" && action == "registry" {
					update = bson.M{"business_apps": bson.A{org.BusinessApps, "Another"}}
				}
				where := bson.M{"_id": org.Id}
				before, err := store.coll.FindOneAndUpdate(ctx, where, bson.M{"$set": update},
					options.FindOneAndUpdate().SetReturnDocument(options.After)).Raw()
				require.NoError(t, err)
				switch action {
				case "edit":
					err = store.UpdateVersion(ctx, org, bson.M{"description": "New", "business_apps": []string{"New"}})
					require.ErrorIs(t, err, mongo.ErrNoDocuments)
				case "registry":
					err = store.UpdateVersion(ctx, org, bson.M{"business_apps": []string{}})
					require.ErrorIs(t, err, mongo.ErrNoDocuments)
				case "delete":
					deleted, err := store.DeleteUnusedVersion(ctx, org)
					require.NoError(t, err)
					require.False(t, deleted)
				}
				after, err := store.coll.FindOne(ctx, where).Raw()
				require.NoError(t, err)
				require.Equal(t, before, after)
			})
		}
	}
	for _, state := range []string{"missing", "null", "empty"} {
		t.Run("legacy/"+state, func(t *testing.T) {
			id := primitive.NewObjectID()
			row := bson.M{"_id": id, "name": "Legacy", "description": "$description"}
			switch state {
			case "null":
				row["revision"], row["business_apps"] = nil, nil
			case "empty":
				row["revision"], row["business_apps"] = "", bson.A{}
			}
			_, err := store.coll.InsertOne(ctx, row)
			require.NoError(t, err)
			org, err := store.FindById(ctx, id.Hex())
			require.NoError(t, err)
			require.Equal(t, "initial", org.EditRevision())
			require.NoError(t, store.UpdateVersion(ctx, org, bson.M{"business_apps": []string{}, "status": StatusDisable}))
			require.NoError(t, store.Delete(ctx, id.Hex()))
		})
	}
}
