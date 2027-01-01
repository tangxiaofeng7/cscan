package handler

import (
	"net/http"
	"reflect"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRegisteredOrganizationSelectionMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "organization-manager", model.RoleSuperadmin)
	_, member := a.account(t, "organization-reader", model.RoleUser)
	organizations := a.s.MongoDB.Collection("organization")
	snapshot := func(t *testing.T) map[primitive.ObjectID]bson.Raw {
		t.Helper()
		cur, err := organizations.Find(t.Context(), bson.M{})
		require.NoError(t, err)
		var rows []bson.Raw
		require.NoError(t, cur.All(t.Context(), &rows))
		result := make(map[primitive.ObjectID]bson.Raw, len(rows))
		for _, row := range rows {
			result[row.Lookup("_id").ObjectID()] = row
		}
		return result
	}
	seed := func(t *testing.T, revision string) *model.Organization {
		t.Helper()
		org := &model.Organization{Name: "Org " + primitive.NewObjectID().Hex(), Revision: revision, Description: "Original"}
		require.NoError(t, a.s.OrganizationModel.Insert(t.Context(), org))
		return org
	}

	for _, action := range []string{"save", "create", "delete", "updateStatus", "ownership"} {
		path := "/api/v1/organization/" + action
		for _, tc := range []struct {
			name, token  string
			status, code int
		}{
			{"anonymous", "", 401, 401},
			{"forbidden", member, 403, 403},
			{"query", admin, 200, 400},
			{"empty query", admin, 200, 400},
			{"extra selector", admin, 200, 400},
			{"valid", admin, 200, 0},
		} {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				revision := primitive.NewObjectID().Hex()
				selected, other := seed(t, revision), seed(t, revision)
				body := bson.M{"id": selected.Id.Hex(), "revision": revision}
				switch action {
				case "save", "create": // The compatibility alias also accepts an edit.
					body["name"], body["description"] = selected.Name, "Edited"
				case "delete":
					body["confirmName"] = selected.Name
				case "updateStatus":
					body["status"] = model.StatusDisable
				case "ownership":
					body = bson.M{"id": selected.Id.Hex(), "referencesOnly": true}
				}
				query := ""
				switch tc.name {
				case "anonymous", "forbidden", "query":
					// Access checks precede rejection of an ambiguous selection.
					query = "?id=" + other.Id.Hex()
				case "empty query":
					query = "?"
				case "extra selector":
					body["ids"] = []string{other.Id.Hex()}
				}
				before := snapshot(t)
				var reply types.OrganizationOwnershipResp
				a.check(t, tc.token, http.MethodPost, path+query, body, tc.status, tc.code, &reply)
				after := snapshot(t)
				if tc.code == 0 && action == "ownership" {
					require.Equal(t, selected.Id.Hex(), reply.Id)
					require.Equal(t, selected.Name, reply.Name)
					require.Equal(t, revision, reply.Revision)
					require.NotEmpty(t, reply.References)
				} else if tc.code == 0 {
					if action == "delete" {
						require.NotContains(t, after, selected.Id)
					} else {
						var saved model.Organization
						require.NoError(t, bson.Unmarshal(after[selected.Id], &saved))
						require.Equal(t, selected.Name, saved.Name)
						require.NotEmpty(t, saved.Revision)
						require.NotEqual(t, revision, saved.Revision)
						if action == "updateStatus" {
							require.Equal(t, model.StatusDisable, saved.Status)
							require.Equal(t, selected.Description, saved.Description)
						} else {
							require.Equal(t, model.StatusEnable, saved.Status)
							require.Equal(t, "Edited", saved.Description)
						}
					}
					delete(before, selected.Id)
					delete(after, selected.Id)
				}
				require.True(t, reflect.DeepEqual(before, after), "unexpected organization changes")
			})
		}
	}

	for _, action := range []string{"save", "create"} {
		for _, tc := range []struct {
			name         string
			empty, stale bool
		}{
			{"omitted", false, false},
			{"empty", true, false},
			{"revision without id", false, true},
			{"revision with empty id", true, true},
		} {
			t.Run(action+"/new/"+tc.name, func(t *testing.T) {
				name := "New " + primitive.NewObjectID().Hex()
				body := bson.M{"name": name, "description": "Created"}
				if tc.empty {
					body["id"], body["revision"] = "", ""
				}
				code := 0
				if tc.stale {
					body["revision"] = primitive.NewObjectID().Hex()
					code = 400
				}
				before := snapshot(t)
				a.post(t, admin, "organization/"+action, body, code, nil)
				after := snapshot(t)
				if !tc.stale {
					var created model.Organization
					require.NoError(t, organizations.FindOne(t.Context(), bson.M{"name": name}).Decode(&created))
					require.False(t, created.Id.IsZero())
					require.NotContains(t, before, created.Id)
					require.NotEmpty(t, created.Revision)
					require.Equal(t, model.StatusEnable, created.Status)
					require.Equal(t, "Created", created.Description)
					delete(after, created.Id)
				}
				require.True(t, reflect.DeepEqual(before, after), "unexpected organization changes on creation")
			})
		}
	}
}
