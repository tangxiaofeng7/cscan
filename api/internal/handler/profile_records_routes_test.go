package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRegisteredProfileRecordsMongo(t *testing.T) {
	api := newManagementAPI(t)
	api.s.ProfileModel = model.NewTaskProfileModel(api.s.MongoDB)
	for _, role := range []*model.Role{
		{Name: model.RoleAdmin, MenuPaths: []string{model.MenuScanTemplate}},
		{Name: "profile-reader", MenuPaths: []string{model.MenuScanTemplate}},
		{Name: "profile-limited", MenuPaths: []string{}, IsSuperadmin: true},
	} {
		require.NoError(t, api.s.RoleModel.Insert(t.Context(), role))
	}
	_, admin := api.account(t, "profile-manager", model.RoleAdmin)
	_, reader := api.account(t, "profile-viewer", "profile-reader")
	_, limited := api.account(t, "profile-no-menu", "profile-limited")

	const list, save, remove = "task/profile/list", "task/profile/save", "task/profile/delete"
	check := func(token, path string, input any, status, code int, want ...types.TaskProfile) string {
		t.Helper()
		var reply types.TaskProfileListResp
		api.check(t, token, http.MethodPost, "/api/v1/"+path, input, status, code, &reply)
		var id string
		require.Len(t, reply.List, len(want))
		if len(want) == 1 {
			id = reply.List[0].Id
			oid, err := primitive.ObjectIDFromHex(id)
			require.NoError(t, err)
			require.False(t, oid.IsZero())
			if want[0].Id == "" {
				want[0].Id = id
			}
			require.Equal(t, want[0], reply.List[0])
		}
		t.Logf("POST /api/v1/%s http=%d business=%d", path, status, code)
		return id
	}

	// Only inert notes are stored. The list provides the ID for later edits.
	original := types.TaskProfile{Name: "First note", Description: "Original", Config: `{"note":"first"}`}
	check(admin, list, bson.M{}, 200, 0)
	check(admin, save, original, 200, 0)
	original.Id = check(reader, list, bson.M{}, 200, 0, original)
	changed := types.TaskProfile{Id: original.Id, Name: "Second note", Description: "Edited", Config: `{"note":"second"}`}
	deleteReq := types.TaskProfileDeleteReq{Id: original.Id}
	for _, tc := range []struct {
		token  string
		status int
	}{{"", 401}, {limited, 403}, {reader, 403}} {
		if tc.token != reader {
			check(tc.token, list, bson.M{}, tc.status, tc.status)
		}
		check(tc.token, save, changed, tc.status, tc.status)
		check(tc.token, remove, deleteReq, tc.status, tc.status)
	}
	check(admin, list, bson.M{}, 200, 0, original)

	bad := changed
	bad.Id = "invalid-profile-id"
	check(admin, save, bad, 200, 400)
	check(admin, remove, types.TaskProfileDeleteReq{Id: bad.Id}, 200, 400)
	check(admin, list, bson.M{}, 200, 0, original)

	check(admin, save, changed, 200, 0)
	check(reader, list, bson.M{}, 200, 0, changed)
	check(admin, save, changed, 200, 0)
	check(admin, list, bson.M{}, 200, 0, changed)
	check(admin, remove, deleteReq, 200, 0)
	check(admin, list, bson.M{}, 200, 0)
	check(admin, remove, deleteReq, 200, 404)
	check(admin, save, changed, 200, 404)
	check(reader, list, bson.M{}, 200, 0)

	// Ambiguous IDs must never turn a stale update into an insert.
	for _, selector := range []string{
		`"id":null`, `"ID":""`, `"profileId":"missing"`,
		fmt.Sprintf(`"id":%q,"i\u0064":""`, original.Id),
	} {
		body := json.RawMessage(`{` + selector + `,"name":"unexpected","config":"{\"note\":1}"}`)
		check(admin, save, body, 200, 400)
	}
	check(admin, list, bson.M{}, 200, 0)
	check(admin, save, bson.M{"name": "New", "config": original.Config}, 200, 0)
	id := check(admin, list, bson.M{}, 200, 0, types.TaskProfile{Name: "New", Config: original.Config})
	require.NotEqual(t, original.Id, id)
	check(admin, remove, json.RawMessage(fmt.Sprintf(`{"id":%q,"id":%q}`, original.Id, id)), 200, 400)
	check(admin, list, bson.M{}, 200, 0, types.TaskProfile{Id: id, Name: "New", Config: original.Config})
}
