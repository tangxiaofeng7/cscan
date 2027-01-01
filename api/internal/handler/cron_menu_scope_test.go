package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRegisteredCronListTypeMongo(t *testing.T) {
	const path = "/api/v1/task/cron/list"
	a := newManagementAPI(t)
	ctx := t.Context()
	a.s.CronTaskModel = model.NewCronTaskModel(a.s.MongoDB)
	_, admin := a.account(t, "type-review", model.RoleSuperadmin)
	coll := a.s.MongoDB.Collection("cron_task")
	_, err := coll.InsertMany(ctx, []any{
		bson.M{"cron_task_id": "first", "name": "note-one", "task_type": "scan", "status": model.StatusDisable},
		bson.M{"cron_task_id": "second", "name": "note-two", "task_type": "space_engine", "status": model.StatusDisable},
		bson.M{"cron_task_id": "both", "name": "note-invalid", "task_type": bson.A{"scan", "space_engine"}, "status": model.StatusDisable},
	})
	require.NoError(t, err)
	for _, kind := range []string{"scan", "space_engine", ""} {
		for _, keyword := range []string{"", "note-"} {
			t.Run("kind="+kind+"/keyword="+keyword, func(t *testing.T) {
				var resp struct {
					Data struct {
						List  []struct{ ID, TaskType string }
						Total int
					}
				}
				req := bson.M{"taskType": kind, "page": 1, "pageSize": 1, "keyword": keyword}
				a.check(t, admin, http.MethodPost, path, req, 200, 0, &resp)
				require.Len(t, resp.Data.List, 1)
				require.NotEqual(t, "both", resp.Data.List[0].ID)
				if kind == "" {
					require.Equal(t, 2, resp.Data.Total)
				} else {
					require.Equal(t, 1, resp.Data.Total)
					require.Equal(t, kind, resp.Data.List[0].TaskType)
				}
				t.Logf("POST %s http=200 business=0", path)
			})
		}
	}
}

func TestRegisteredCronMenuScopeMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	a.s.CronTaskModel = model.NewCronTaskModel(a.s.MongoDB)
	const list = "/api/v1/task/cron/list"
	const detail = "/api/v1/task/cron/detail"
	const spaceMenu = "/space-engine/cron-task"
	roles := []model.Role{
		{Name: "scan-view", MenuPaths: []string{model.MenuCronTask}},
		{Name: "space-view", MenuPaths: []string{spaceMenu}},
		{Name: "scan-edit", MenuPaths: []string{"/cron-task/edit/:id"}},
		{Name: "scan-new", MenuPaths: []string{model.MenuCronTaskCreate}},
		{Name: "mixed-view", MenuPaths: []string{spaceMenu, "/cron-task/edit/:id"}},
	}
	tokens := make(map[string]string)
	for _, role := range roles {
		require.NoError(t, a.s.RoleModel.Insert(ctx, &role))
		_, tokens[role.Name] = a.account(t, "reader-"+role.Name, role.Name)
	}
	coll := a.s.MongoDB.Collection("cron_task")
	for _, kind := range []string{"scan", "space_engine"} {
		_, err := coll.InsertOne(ctx, bson.M{
			"_id": primitive.NewObjectID(), "cron_task_id": "id-" + kind,
			"task_type": kind, "status": model.StatusDisable, "name": "label-" + kind,
		})
		require.NoError(t, err)
	}
	type item struct{ ID, Name, TaskType string }
	for _, tc := range []struct {
		role, own, other string
	}{
		{"scan-view", "scan", "space_engine"},
		{"space-view", "space_engine", "scan"},
		{"mixed-view", "space_engine", "scan"},
	} {
		t.Run(tc.role+" list", func(t *testing.T) {
			for _, input := range []bson.M{
				{"page": 1, "pageSize": 1}, {"keyword": "label-"}, {"taskType": tc.own},
			} {
				var result struct {
					Data struct {
						List  []item
						Total int
					}
				}
				a.check(t, tokens[tc.role], http.MethodPost, list, input, 200, 0, &result)
				require.Equal(t, 1, result.Data.Total)
				require.Equal(t, []item{{"id-" + tc.own, "label-" + tc.own, tc.own}}, result.Data.List)
				t.Logf("POST %s http=200 business=0", list)
			}
		})
		t.Run(tc.role+" explicit other", func(t *testing.T) {
			var raw json.RawMessage
			a.check(t, tokens[tc.role], http.MethodPost, list, bson.M{"taskType": tc.other}, 403, 403, &raw)
			require.False(t, bytes.Contains(raw, []byte("label-")))
			t.Logf("POST %s http=403 business=403", list)
		})
	}
	for _, role := range []string{"scan-new", "scan-edit"} {
		a.check(t, tokens[role], http.MethodPost, list, bson.M{}, 403, 403, nil)
		t.Logf("POST %s http=403 business=403", list)
	}
	for _, role := range roles {
		for _, kind := range []string{"scan", "space_engine"} {
			t.Run(role.Name+" detail "+kind, func(t *testing.T) {
				code := 0
				if (kind == "scan" && role.Name == "space-view") ||
					(kind == "space_engine" && role.Name != "space-view" && role.Name != "mixed-view") {
					code = 404
				}
				var raw json.RawMessage
				a.check(t, tokens[role.Name], http.MethodPost, detail, bson.M{"id": "id-" + kind}, 200, code, &raw)
				if code == 0 {
					var result struct{ Data item }
					require.NoError(t, json.Unmarshal(raw, &result))
					require.Equal(t, item{"id-" + kind, "label-" + kind, kind}, result.Data)
				} else {
					require.False(t, bytes.Contains(raw, []byte("label-")))
					require.False(t, bytes.Contains(raw, []byte("id-"+kind)))
				}
				t.Logf("POST %s http=200 business=%d", detail, code)
			})
		}
	}
}
