package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"sync"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/logprivacy"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredProfilePrivacyMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	a.s.ProfileModel = model.NewTaskProfileModel(a.s.MongoDB)
	for _, role := range []*model.Role{
		{Name: model.RoleAdmin, MenuPaths: []string{model.MenuScanTemplate}},
		{Name: "profile-reader", MenuPaths: []string{model.MenuScanTemplate}},
		{Name: "profile-form", MenuPaths: []string{model.MenuTaskCreate}},
		{Name: "profile-limited", MenuPaths: []string{"/dashboard"}},
	} {
		require.NoError(t, a.s.RoleModel.Insert(ctx, role))
	}
	_, admin := a.account(t, "profile-manager", model.RoleAdmin)
	_, reader := a.account(t, "profile-reader", "profile-reader")
	_, form := a.account(t, "profile-form", "profile-form")
	_, denied := a.account(t, "profile-limited", "profile-limited")

	// 仅在临时库中直接插入惰性备注，分别覆盖名称、描述和嵌套配置。
	const marker = "private-profile-fixture"
	const note = `{"note":"ordinary"}`
	ordinary := model.TaskProfile{Id: primitive.NewObjectID(), Name: "普通档案", Description: "保留说明", Config: note}
	private := []model.TaskProfile{
		{Name: "token=" + marker, Description: "private metadata", Config: note},
		{Name: "隐藏描述", Description: "password=" + marker, Config: note},
		{Name: "隐藏字段", Config: `{"notes":[{"apiKey":"` + marker + `"}]}`},
		{Name: "旧格式", Config: `{"fields":[{"value":"` + marker + `","key":"password"}]}`},
	}
	coll := a.s.MongoDB.Collection("task_profile")
	_, err := coll.InsertOne(ctx, ordinary)
	require.NoError(t, err)
	restricted := make(map[string]bool)
	for i := range private {
		private[i].Id = primitive.NewObjectID()
		restricted[private[i].Id.Hex()] = true
		_, err = coll.InsertOne(ctx, private[i])
		require.NoError(t, err)
	}
	snapshot := func() []bson.Raw {
		t.Helper()
		cursor, err := coll.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var rows []bson.Raw
		require.NoError(t, cursor.All(ctx, &rows))
		return rows
	}
	before := snapshot()
	require.Equal(t, len(private)+1, len(before))
	check := func(token, path string, input any, status, code int) {
		t.Helper()
		var raw json.RawMessage
		a.check(t, token, http.MethodPost, "/api/v1/task/profile/"+path, input, status, code, &raw)
		require.False(t, bytes.Contains(raw, []byte(marker)), "private field returned by %s", path)
		require.True(t, reflect.DeepEqual(before, snapshot()), "profile records changed on %s", path)
		if path == "list" && code == 0 {
			var reply struct{ List []json.RawMessage }
			require.NoError(t, json.Unmarshal(raw, &reply))
			require.Equal(t, len(before), len(reply.List))
			seen := make(map[string]bool)
			for _, data := range reply.List {
				var row struct {
					ID, Name, Description, Config string
					Restricted                    bool
				}
				require.NoError(t, json.Unmarshal(data, &row))
				require.False(t, seen[row.ID])
				seen[row.ID] = true
				if row.ID == ordinary.Id.Hex() {
					require.False(t, row.Restricted)
					require.Equal(t, ordinary.Name, row.Name)
					require.Equal(t, ordinary.Description, row.Description)
					require.Equal(t, ordinary.Config, row.Config)
					continue
				}
				require.True(t, restricted[row.ID])
				require.True(t, row.Restricted && row.Name == "[redacted]")
				var fields map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(data, &fields))
				require.True(t, len(fields) == 3 && fields["id"] != nil && fields["name"] != nil && fields["restricted"] != nil)
			}
		} else {
			require.False(t, bytes.Contains(raw, []byte(ordinary.Name)))
		}
		t.Logf("POST /api/v1/task/profile/%s http=%d business=%d", path, status, code)
	}
	for _, token := range []string{admin, reader, form} {
		check(token, "list", struct{}{}, 200, 0)
	}
	update := types.TaskProfileSaveReq{Id: ordinary.Id.Hex(), Name: "普通编辑", Config: note}
	for _, tc := range []struct {
		token  string
		status int
	}{{"", 401}, {denied, 403}, {reader, 403}, {form, 403}} {
		if tc.token == "" || tc.token == denied {
			check(tc.token, "list", struct{}{}, tc.status, tc.status)
		}
		check(tc.token, "save", update, tc.status, tc.status)
	}
	for id := range restricted {
		update.Id = id
		check(admin, "save", update, 200, 409)
	}
	for _, input := range []types.TaskProfileSaveReq{
		{Name: "token=" + marker, Config: note},
		{Name: "备注", Description: "password=" + marker, Config: note},
		{Name: "备注", Config: `{"notes":[{"apiKey":"` + marker + `"}]}`},
		{Name: "[redacted]", Config: note},
		{Name: "备注", Description: logprivacy.Omitted, Config: note},
		{Name: "备注", Config: `{"note":"****"}`},
	} {
		check(admin, "save", input, 200, 400)
		input.Id = ordinary.Id.Hex()
		check(admin, "save", input, 200, 400)
	}
}

func TestProfilePrivacyConcurrentEditMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "profile-manager", model.RoleSuperadmin)
	ctx := t.Context()
	coll := a.s.MongoDB.Collection("task_profile")
	id := primitive.NewObjectID()
	_, err := coll.InsertOne(ctx, bson.M{"_id": id, "name": "旧备注", "config": `{"note":"ordinary"}`})
	require.NoError(t, err)

	// 在管理端完成读取、准备写入时，用同一临时库的另一个连接更改内容，
	// 故意不改时间戳。过期请求必须完整保留并发写入的原始记录。
	const marker = "private-profile-fixture"
	var once sync.Once
	var latest bson.Raw
	var changedErr error
	monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
		if e.CommandName != "update" || e.Command.Lookup("update").StringValue() != coll.Name() {
			return
		}
		once.Do(func() {
			latest, changedErr = coll.FindOneAndUpdate(ctx, bson.M{"_id": id},
				bson.M{"$set": bson.M{"description": "token=" + marker}},
				options.FindOneAndUpdate().SetReturnDocument(options.After)).Raw()
		})
	}}
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
	require.NoError(t, err)
	t.Cleanup(func() { closeFixtureClient(t, client) })
	a.s.ProfileModel = model.NewTaskProfileModel(client.Database(a.s.MongoDB.Name()))
	update := types.TaskProfileSaveReq{Id: id.Hex(), Name: "过期编辑", Config: `{"note":"changed"}`}
	var raw json.RawMessage
	a.post(t, admin, "task/profile/save", update, 409, &raw)
	require.NoError(t, changedErr)
	require.True(t, bytes.Contains(latest, []byte(marker)), "concurrent fixture update did not occur")
	require.False(t, bytes.Contains(raw, []byte(marker)))
	after, err := coll.FindOne(ctx, bson.M{"_id": id}).Raw()
	require.NoError(t, err)
	require.True(t, bytes.Equal(latest, after), "stale edit replaced a newly restricted profile")
	t.Log("POST /api/v1/task/profile/save http=200 business=409")
}
