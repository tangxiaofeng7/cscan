package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredCronDeleteSelectionMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	a.s.CronTaskModel = model.NewCronTaskModel(a.s.MongoDB)
	const single = "/api/v1/task/cron/delete"
	const batch = "/api/v1/task/cron/batchDelete"
	const marker = "private-deletion-note"
	_, owner := a.account(t, "delete-owner", model.RoleSuperadmin)
	roles := []model.Role{
		{Name: "delete-reader", MenuPaths: []string{model.MenuCronTask}},
		{Name: "delete-other", IsSuperadmin: true, MenuPaths: []string{"/dashboard"}},
		{Name: "delete-scan", IsSuperadmin: true, MenuPaths: []string{model.MenuCronTask}},
		{Name: "delete-space", IsSuperadmin: true, MenuPaths: []string{"/space-engine/cron-task", "/cron-task/edit/:id"}},
	}
	tokens := make(map[string]string)
	for _, role := range roles {
		require.NoError(t, a.s.RoleModel.Insert(ctx, &role))
		_, tokens[role.Name] = a.account(t, "account-"+role.Name, role.Name)
	}
	coll := a.s.MongoDB.Collection("cron_task")
	snapshot := func(t *testing.T) []bson.Raw {
		t.Helper()
		cur, err := coll.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var rows []bson.Raw
		require.NoError(t, cur.All(ctx, &rows))
		return rows
	}
	seed := func(t *testing.T) {
		t.Helper()
		for _, key := range []string{"a", "b", "keep", "space"} {
			kind := "scan"
			if key == "space" {
				kind = "space_engine"
			}
			_, err := coll.InsertOne(ctx, bson.M{
				"cron_task_id": key, "task_type": kind, "status": model.StatusDisable,
				"name": "note", "config": `{"token":"` + marker + `"}`,
			})
			require.NoError(t, err)
		}
		t.Cleanup(func() {
			_, err := coll.DeleteMany(ctx, bson.M{})
			require.NoError(t, err)
		})
	}
	reject := func(t *testing.T, token, path, query, payload string, status, code int) {
		t.Helper()
		seed(t)
		before := snapshot(t)
		t.Cleanup(func() {
			require.True(t, reflect.DeepEqual(before, snapshot(t)), "rejected delete changed stored records")
		})
		var raw json.RawMessage
		a.check(t, token, http.MethodPost, path+query, json.RawMessage(payload), status, code, &raw)
		require.False(t, bytes.Contains(raw, []byte(marker)))
		t.Logf("POST %s http=%d business=%d", path, status, code)
	}
	for _, tc := range []struct{ title, path, query, body string }{
		{"query", single, "?id=b", `{"id":"a"}`},
		{"empty query", single, "?", `{"id":"a"}`},
		{"duplicate", single, "", `{"id":"a","id":"b"}`},
		{"alias", single, "", `{"id":"a","ID":"b"}`},
		{"unexpected", single, "", `{"id":"a","editRevision":"stale"}`},
		{"two selectors", single, "", `{"id":"a","ids":["b"]}`},
		{"padded", single, "", `{"id":" a "}`},
		{"batch query", batch, "?ids=b", `{"ids":["a"]}`},
		{"batch escaped duplicate", batch, "", `{"ids":["a"],"\u0069ds":["b"]}`},
		{"batch extra", batch, "", `{"ids":["a"],"id":"b"}`},
		{"batch padded", batch, "", `{"ids":["a"," b"]}`},
		{"batch duplicate", batch, "", `{"ids":["a","a"]}`},
		{"batch control", batch, "", `{"ids":["a","b\u0000c"]}`},
		{"batch mixed", batch, "", `{"ids":["a",null]}`},
		{"batch empty", batch, "", `{"ids":[]}`},
	} {
		t.Run(tc.title, func(t *testing.T) { reject(t, owner, tc.path, tc.query, tc.body, 200, 400) })
	}
	for path, body := range map[string]string{single: `{"id":"a"}`, batch: `{"ids":["a","b"]}`} {
		for role, code := range map[string]int{"": 401, "delete-reader": 403, "delete-other": 403} {
			t.Run(path+"/"+role, func(t *testing.T) { reject(t, tokens[role], path, "", body, code, code) })
		}
	}
	for _, tc := range []struct{ role, path, body string }{
		{"delete-space", single, `{"id":"a"}`},
		{"delete-scan", single, `{"id":"space"}`},
		{"delete-space", batch, `{"ids":["space","a"]}`},
		{"delete-scan", batch, `{"ids":["a","space"]}`},
	} {
		t.Run("mixed menu/"+tc.role+tc.path, func(t *testing.T) {
			reject(t, tokens[tc.role], tc.path, "", tc.body, 403, 403)
		})
	}
	for _, tc := range []struct {
		role, path, body string
		removed          []string
		missing          int
	}{
		{"delete-space", single, `{"id":"space"}`, []string{"space"}, 0},
		{"delete-scan", batch, `{"ids":["a","b"]}`, []string{"a", "b"}, 0},
		{"delete-scan", batch, `{"ids":["a","absent"]}`, []string{"a"}, 1},
		{"delete-scan", single, `{"id":"absent"}`, nil, 1},
	} {
		t.Run("receipt/"+tc.role+tc.path, func(t *testing.T) {
			seed(t)
			before := snapshot(t)
			code := 0
			if tc.missing > 0 {
				code = 409
			}
			var reply struct{ Data map[string]int }
			a.check(t, tokens[tc.role], http.MethodPost, tc.path, json.RawMessage(tc.body), 200, code, &reply)
			require.Equal(t, map[string]int{
				"requested": len(tc.removed) + tc.missing, "deleted": len(tc.removed), "missing": tc.missing, "failed": 0,
			}, reply.Data)
			var keep []bson.Raw
			for _, row := range before {
				if !slices.Contains(tc.removed, row.Lookup("cron_task_id").StringValue()) {
					keep = append(keep, row)
				}
			}
			require.True(t, reflect.DeepEqual(keep, snapshot(t)))
			t.Logf("POST %s http=200 business=%d", tc.path, code)
		})
	}
}
