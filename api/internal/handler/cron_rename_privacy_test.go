package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"cscan/internal/logprivacy"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestRegisteredCronRenamePrivacyMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx, db := t.Context(), a.s.MongoDB
	a.s.CronTaskModel = model.NewCronTaskModel(db)

	session := func(role model.Role) string {
		t.Helper()
		require.NoError(t, a.s.RoleModel.Insert(ctx, &role))
		_, token := a.account(t, "rename-"+role.Name, role.Name)
		return token
	}
	menus := []string{model.MenuCronTask, "/cron-task/edit/:id"}
	editor := session(model.Role{Name: "cron-editor", MenuPaths: menus})
	listOnly := session(model.Role{Name: "cron-list-admin", IsSuperadmin: true, MenuPaths: []string{model.MenuCronTask}})
	admin := session(model.Role{Name: model.RoleAdmin, MenuPaths: menus})

	// One disabled document without a target or schedule. Keep the original
	// storage representation, including fields unknown to the current model.
	const id = "disabled-rename-fixture"
	const marker = "private-rename-fixture"
	const path = "/api/v1/task/cron/rename"
	coll := db.Collection("cron_task")
	at := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	_, err := coll.InsertOne(ctx, bson.M{
		"cron_task_id": id, "name": "原名称", "task_type": "scan", "status": model.StatusDisable,
		"create_time": at, "update_time": at, "config": `{ "display": "original-label" }`,
		"org_id": "saved-group", "run_count": int64(7), "legacy": bson.A{nil, int32(1), int64(1)},
	})
	require.NoError(t, err)
	snapshot := func() bson.Raw {
		t.Helper()
		raw, err := coll.FindOne(ctx, bson.M{"cron_task_id": id}).Raw()
		require.NoError(t, err)
		return raw
	}
	detail := func(name string) string {
		t.Helper()
		var reply struct {
			Data struct{ Name, Status, NameRevision, EditRevision string }
		}
		a.post(t, admin, "task/cron/detail", bson.M{"id": id}, 0, &reply)
		require.Equal(t, name, reply.Data.Name)
		require.Equal(t, model.StatusDisable, reply.Data.Status)
		require.NotEmpty(t, reply.Data.NameRevision)
		require.NotEmpty(t, reply.Data.EditRevision)
		require.NotEqual(t, reply.Data.EditRevision, reply.Data.NameRevision)
		return reply.Data.NameRevision
	}
	rename := func(token, revision, name string, status, code int) {
		t.Helper()
		before := snapshot()
		var raw json.RawMessage
		a.check(t, token, http.MethodPost, path, bson.M{
			"id": id, "name": name, "nameRevision": revision,
		}, status, code, &raw)
		for _, value := range []string{marker, "original-label", revision} {
			require.False(t, bytes.Contains(raw, []byte(value)), "rename echoed private or stored data")
		}
		after := snapshot()
		if code != 0 {
			require.True(t, bytes.Equal(before, after), "rejected rename changed the stored record")
		} else {
			require.Equal(t, "新名称", after.Lookup("name").StringValue())
			require.True(t, after.Lookup("update_time").Time().After(at))
			var want, got bson.M
			require.NoError(t, bson.Unmarshal(before, &want))
			require.NoError(t, bson.Unmarshal(after, &got))
			want["name"], want["update_time"] = "新名称", got["update_time"]
			require.Equal(t, want, got)
		}
		t.Logf("POST %s http=%d business=%d", path, status, code)
	}

	initial := detail("原名称")
	rename("", initial, "新名称", 401, 401)
	rename(editor, initial, "新名称", 403, 403)
	rename(listOnly, initial, "新名称", 403, 403)
	for _, name := range []string{"apiKey=" + marker, " **** ", "[redacted]", logprivacy.Omitted} {
		rename(admin, initial, name, 200, 409)
	}
	rename(admin, initial, "　新名称 ", 200, 0)
	current := detail("新名称")
	require.NotEqual(t, initial, current)
	rename(admin, initial, "过期改名", 200, 409)
	require.Equal(t, current, detail("新名称"))
}
