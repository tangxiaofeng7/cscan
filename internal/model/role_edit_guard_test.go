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

func TestRoleEditGuardMongo(t *testing.T) {
	ctx := t.Context()
	roles := NewRoleModel(testdb.Open(t))
	seed := func(t *testing.T, state string) *Role {
		t.Helper()
		id := primitive.NewObjectID()
		name := "role_" + id.Hex()
		row := bson.M{"_id": id, "name": name, "display_name": "Reviewer"}
		switch state {
		case "missing":
		case "null":
			row["revision"] = nil
		default:
			row["revision"], row["assignment_revision"] = id.Hex(), primitive.NewObjectID().Hex()
			row["is_built_in"], row["is_superadmin"] = false, false
			row["menu_paths"] = bson.A{"/dashboard"}
		}
		_, err := roles.coll.InsertOne(ctx, row)
		require.NoError(t, err)
		original, err := roles.FindByName(ctx, name)
		require.NoError(t, err)
		require.NotNil(t, original)
		return original
	}

	for _, action := range []string{"update", "delete", "reserve"} {
		cases := []string{"name", "revision", "missing", "null", "is_built_in", "is_superadmin", "menu_paths", "display_name", "description"}
		if action == "delete" {
			// Assignment completions invalidate deletion independently of menu edits.
			cases = append(cases, "assignment_revision")
		}
		for _, change := range cases {
			t.Run(action+"/"+change, func(t *testing.T) {
				original := seed(t, change)
				next := bson.M{
					"name":                bson.A{original.Name, "unrelated"},
					"revision":            bson.A{original.Revision, "other"},
					"assignment_revision": bson.A{original.AssignmentRevision, "other"},
					"is_built_in":         true,
					"is_superadmin":       true,
					"menu_paths":          bson.A{"/dashboard", "/report"},
					"display_name":        "New reviewer",
					"description":         "$changed",
				}
				field, value := change, next[change]
				if change == "missing" || change == "null" {
					field, value = "revision", bson.A{nil, "other"}
				}
				selector := bson.M{"_id": original.Id}
				before, err := roles.coll.FindOneAndUpdate(ctx, selector, bson.M{"$set": bson.M{field: value}},
					options.FindOneAndUpdate().SetReturnDocument(options.After)).Raw()
				require.NoError(t, err)
				switch action {
				case "update":
					err = roles.Update(ctx, original, bson.M{"display_name": "Edited"})
				case "delete":
					err = roles.Delete(ctx, original)
				case "reserve":
					_, err = roles.ReserveAssignment(ctx, original, primitive.NewObjectID())
				}
				require.ErrorIs(t, err, mongo.ErrNoDocuments)
				after, err := roles.coll.FindOne(ctx, selector).Raw()
				require.NoError(t, err)
				require.Equal(t, before, after)
			})
		}
	}

	for _, state := range []string{"missing", "null"} {
		t.Run("legacy/"+state, func(t *testing.T) {
			original := seed(t, state)
			require.Equal(t, "initial", original.EditRevision())
			require.NoError(t, roles.Update(ctx, original, bson.M{"display_name": "Edited"}))
			current, err := roles.FindByName(ctx, original.Name)
			require.NoError(t, err)
			require.NotNil(t, current)
			require.Equal(t, "Edited", current.DisplayName)
			require.NotEmpty(t, current.Revision)
			require.NotEqual(t, "initial", current.EditRevision())
		})
	}
}
