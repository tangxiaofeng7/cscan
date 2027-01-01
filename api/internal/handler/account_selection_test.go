package handler

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

func TestRegisteredAccountSelectionMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "selection-manager", model.RoleSuperadmin)
	_, member := a.account(t, "selection-member", model.RoleUser)

	for _, path := range []string{"user/update", "user/delete", "user/approve", "user/resetPassword", "role/update", "role/delete"} {
		for _, tc := range []struct {
			name, caller string
			status, code int
		}{
			{"anonymous", "", 401, 401},
			{"forbidden", member, 403, 403},
			{"query", admin, 200, 400},
			{"empty query", admin, 200, 400},
			{"extra selector", admin, 200, 400},
			{"valid", admin, 200, 0},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				ctx := t.Context()
				selected, other := primitive.NewObjectID(), primitive.NewObjectID()
				name := func(id primitive.ObjectID) string { return "entry_" + id.Hex() }
				users := strings.HasPrefix(path, "user/")
				collection := model.UserCollection
				if !users {
					collection = model.RoleCollection
				}
				coll := a.s.MongoDB.Collection(collection)
				// Both selectors identify eligible rows, so a wrong choice is observable.
				revision := primitive.NewObjectID().Hex()
				for _, id := range []primitive.ObjectID{selected, other} {
					doc := bson.M{"_id": id}
					if users {
						doc["username"], doc["role"], doc["status"] = name(id), model.RoleUser, model.StatusDisable
						if path == "user/approve" {
							doc["status"] = "pending"
						}
					} else {
						doc["name"], doc["revision"] = name(id), revision
						doc["description"], doc["menu_paths"] = "original", bson.A{"/dashboard"}
					}
					_, err := coll.InsertOne(ctx, doc)
					require.NoError(t, err)
				}
				read := func(id primitive.ObjectID) bson.Raw {
					t.Helper()
					row, err := coll.FindOne(ctx, bson.M{"_id": id}).Raw()
					require.NoError(t, err)
					return row
				}
				before, untouched := read(selected), read(other)
				body := bson.M{"id": selected.Hex()}
				conflict := "?id=" + other.Hex()
				if !users {
					body = bson.M{"name": name(selected), "revision": revision}
					conflict = "?name=" + name(other)
				}
				switch path {
				case "user/update":
					body["username"], body["status"] = "renamed-"+selected.Hex(), model.StatusDisable
				case "user/approve":
					body["status"] = model.StatusDisable
				case "user/resetPassword":
					body["newPassword"] = primitive.NewObjectID().Hex() + "Aa1"
				case "role/update":
					body["description"] = "edited"
				}

				query := ""
				switch tc.name {
				case "anonymous", "forbidden", "query":
					// Authorization must take precedence over ambiguous input.
					query = conflict
				case "empty query":
					query = "?"
				case "extra selector":
					if users {
						body["ids"] = []string{other.Hex()}
					} else {
						body["id"] = other.Hex()
					}
				}
				endpoint := "/api/v1/" + path
				a.check(t, tc.caller, http.MethodPost, endpoint+query, body, tc.status, tc.code, nil)
				require.True(t, bytes.Equal(untouched, read(other)), "changed the other record")
				switch {
				case tc.code != 0:
					require.True(t, bytes.Equal(before, read(selected)), "rejected request changed the selected record")
				case strings.HasSuffix(path, "/delete"):
					require.ErrorIs(t, coll.FindOne(ctx, bson.M{"_id": selected}).Err(), mongo.ErrNoDocuments)
				case users:
					after := read(selected)
					want := name(selected)
					if path == "user/update" {
						want = "renamed-" + selected.Hex()
					}
					if path == "user/resetPassword" {
						require.EqualValues(t, 1, after.Lookup("session_version").AsInt64())
						require.True(t, model.CheckPassword(body["newPassword"].(string), after.Lookup("password").StringValue()))
					}
					require.Equal(t, want, after.Lookup("username").StringValue())
					require.Equal(t, model.StatusDisable, after.Lookup("status").StringValue())
					require.Equal(t, model.RoleUser, after.Lookup("role").StringValue())
				default:
					after := read(selected)
					require.Equal(t, "edited", after.Lookup("description").StringValue())
					require.Equal(t, name(selected), after.Lookup("name").StringValue())
					require.Equal(t, before.Lookup("menu_paths"), after.Lookup("menu_paths"))
					require.NotEqual(t, revision, after.Lookup("revision").StringValue())
				}
			})
		}
	}
}
