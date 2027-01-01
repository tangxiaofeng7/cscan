package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"sync"
	"testing"
	"time"

	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const templateWriteMarker = "private-template-write-fixture"
const templateWriteSecret = `{"token":"` + templateWriteMarker + `"}`

func templatePrivacyBatch(t *testing.T, skip bool, items ...types.ScanTemplateExportItem) types.ScanTemplateImportReq {
	t.Helper()
	raw, err := json.Marshal(items)
	require.NoError(t, err)
	return types.ScanTemplateImportReq{Data: string(raw), SkipExisting: skip}
}

func TestRegisteredTemplateWritePrivacyMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	a.s.ScanTemplateModel = model.NewScanTemplateModel(a.s.MongoDB)
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: "template-reader", MenuPaths: []string{model.MenuScanTemplate}}))
	_, admin := a.account(t, "template-admin", model.RoleSuperadmin)
	_, reader := a.account(t, "template-reader", "template-reader")

	// 临时库中只有备注、空对象和合成的私密字段，不创建或运行任务。
	const secret = "token=" + templateWriteMarker
	templates, tasks := a.s.MongoDB.Collection("scan_template"), a.s.MongoDB.Collection("maintask")
	ordinary, hidden, metadata := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
	_, err := templates.InsertMany(ctx, []any{
		model.ScanTemplate{Id: ordinary, Name: "Ordinary", Config: "{}"},
		model.ScanTemplate{Id: hidden, Name: "Old config", Config: templateWriteSecret},
		model.ScanTemplate{Id: metadata, Name: "Old metadata", Config: "{}", Description: secret},
	})
	require.NoError(t, err)
	source, privateSource := primitive.NewObjectID(), primitive.NewObjectID()
	_, err = tasks.InsertMany(ctx, []any{
		bson.M{"_id": source, "task_id": source.Hex(), "config": "{}"},
		bson.M{"_id": privateSource, "task_id": privateSource.Hex(), "config": templateWriteSecret},
	})
	require.NoError(t, err)
	snapshot := func(c *mongo.Collection) []bson.Raw {
		t.Helper()
		cur, err := c.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var rows []bson.Raw
		require.NoError(t, cur.All(ctx, &rows))
		return rows
	}
	stored, sources := snapshot(templates), snapshot(tasks)
	check := func(token, action string, input any, status, code int) types.ScanTemplateImportResp {
		t.Helper()
		var raw json.RawMessage
		a.check(t, token, http.MethodPost, "/api/v1/task/template/"+action, input, status, code, &raw)
		require.False(t, bytes.Contains(raw, []byte(templateWriteMarker)), "private value returned by %s", action)
		require.True(t, reflect.DeepEqual(sources, snapshot(tasks)), "changed source metadata")
		if code != 206 {
			require.True(t, reflect.DeepEqual(stored, snapshot(templates)), "unexpected template write")
		}
		var result types.ScanTemplateImportResp
		if action == "import" {
			require.NoError(t, json.Unmarshal(raw, &result))
		} else {
			var reply types.BaseRespWithId
			require.NoError(t, json.Unmarshal(raw, &reply))
			require.Empty(t, reply.Id)
		}
		t.Logf("POST /api/v1/task/template/%s http=%d business=%d", action, status, code)
		return result
	}

	safe := types.ScanTemplateExportItem{Name: "New note", Description: "ordinary", Category: "custom", Tags: []string{"label"}, Config: "{}"}
	for _, tc := range []struct {
		action string
		body   any
	}{
		{"save", types.ScanTemplateSaveReq{Name: safe.Name, Config: "{}"}},
		{"fromTask", types.ScanTemplateFromTaskReq{TaskId: source.Hex(), Name: safe.Name}},
		{"import", templatePrivacyBatch(t, false, safe)},
	} {
		check("", tc.action, tc.body, 401, 401)
		check(reader, tc.action, tc.body, 403, 403)
	}

	name, description, category, tag, config := safe, safe, safe, safe, safe
	description.Name, category.Name, tag.Name, config.Name = "Bad description", "Bad category", "Bad tag", "Bad config"
	name.Name, description.Description, category.Category = secret, secret, secret
	tag.Tags, config.Config = []string{secret}, templateWriteSecret
	unsafe := []types.ScanTemplateExportItem{name, description, category, tag, config}
	for _, item := range unsafe {
		input := types.ScanTemplateSaveReq{
			Name: item.Name, Description: item.Description, Category: item.Category, Tags: item.Tags, Config: item.Config,
		}
		check(admin, "save", input, 200, 400)
		input.Id = ordinary.Hex()
		check(admin, "save", input, 200, 400)
	}
	for _, id := range []primitive.ObjectID{hidden, metadata} {
		check(admin, "save", types.ScanTemplateSaveReq{
			Id: id.Hex(), Name: safe.Name, Category: safe.Category, Tags: safe.Tags, Config: "{}",
		}, 200, 409)
	}
	for _, req := range []types.ScanTemplateFromTaskReq{
		{TaskId: source.Hex(), Name: secret},
		{TaskId: source.Hex(), Name: safe.Name, Description: secret},
		{TaskId: privateSource.Hex(), Name: safe.Name},
	} {
		check(admin, "fromTask", req, 200, 400)
	}

	// 同名跳过不改原件。覆盖受限记录按单项失败计数，部分成功只能新增安全项。
	oldConfig, oldMetadata := safe, safe
	oldConfig.Name, oldMetadata.Name = "Old config", "Old metadata"
	skipped := check(admin, "import", templatePrivacyBatch(t, true, oldConfig, oldMetadata), 200, 0)
	require.Equal(t, 2, skipped.Skipped)
	require.Zero(t, skipped.Imported)
	require.Empty(t, skipped.Errors)
	rejected := append(unsafe, oldConfig, oldMetadata)
	failed := check(admin, "import", templatePrivacyBatch(t, false, rejected...), 200, 400)
	require.Zero(t, failed.Imported)
	require.Zero(t, failed.Skipped)
	require.Len(t, failed.Errors, len(rejected))
	mixed := check(admin, "import", templatePrivacyBatch(t, false, config, safe, oldConfig), 200, 206)
	require.Equal(t, 1, mixed.Imported)
	require.Zero(t, mixed.Skipped)
	require.Len(t, mixed.Errors, 2)
	require.Len(t, snapshot(templates), len(stored)+1)
	for _, before := range stored {
		after, err := templates.FindOne(ctx, bson.M{"_id": before.Lookup("_id").ObjectID()}).Raw()
		require.NoError(t, err)
		require.True(t, bytes.Equal(before, after), "batch changed an existing template")
	}
	var added model.ScanTemplate
	require.NoError(t, templates.FindOne(ctx, bson.M{"name": safe.Name}).Decode(&added))
	require.Equal(t, safe.Description, added.Description)
	require.Equal(t, safe.Category, added.Category)
	require.Equal(t, safe.Tags, added.Tags)
	require.Equal(t, safe.Config, added.Config)
}

func TestTemplatePrivacyConcurrentEditMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "template-editor", model.RoleSuperadmin)
	coll := a.s.MongoDB.Collection("scan_template")
	for _, action := range []string{"save", "import"} {
		for _, field := range []string{"config", "description"} {
			t.Run(action+"/"+field, func(t *testing.T) {
				ctx := t.Context()
				id := primitive.NewObjectID()
				row := model.ScanTemplate{
					Id: id, Name: "Note " + id.Hex(), Description: "original", Category: "custom",
					Config: "{}", Tags: []string{"label"}, UpdateTime: time.Unix(1700000000, 0).UTC(),
				}
				_, err := coll.InsertOne(ctx, row)
				require.NoError(t, err)
				// 在读后、写前改变内容，保留原始时间戳。过期请求不能覆盖这次修改。
				value := "token=" + templateWriteMarker
				if field == "config" {
					value = templateWriteSecret
				}
				var once sync.Once
				var latest bson.Raw
				var editErr error
				monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
					if (e.CommandName != "update" && e.CommandName != "findAndModify") ||
						e.Command.Lookup(e.CommandName).StringValue() != coll.Name() {
						return
					}
					once.Do(func() {
						latest, editErr = coll.FindOneAndUpdate(ctx, bson.M{"_id": id},
							bson.M{"$set": bson.M{field: value}},
							options.FindOneAndUpdate().SetReturnDocument(options.After)).Raw()
					})
				}}
				client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
				require.NoError(t, err)
				t.Cleanup(func() { closeFixtureClient(t, client) })
				a.s.ScanTemplateModel = model.NewScanTemplateModel(client.Database(a.s.MongoDB.Name()))
				var input any = types.ScanTemplateSaveReq{
					Id: id.Hex(), Name: row.Name, Description: "stale", Category: row.Category, Tags: row.Tags, Config: "{}",
				}
				code := 409
				if action == "import" {
					input = templatePrivacyBatch(t, false, types.ScanTemplateExportItem{
						Name: row.Name, Description: "stale", Category: row.Category, Tags: row.Tags, Config: "{}",
					})
					code = 400
				}
				var raw json.RawMessage
				a.post(t, admin, "task/template/"+action, input, code, &raw)
				require.NoError(t, editErr)
				require.True(t, bytes.Contains(latest, []byte(templateWriteMarker)), "concurrent edit did not run")
				require.False(t, bytes.Contains(raw, []byte(templateWriteMarker)))
				if action == "import" {
					var result types.ScanTemplateImportResp
					require.NoError(t, json.Unmarshal(raw, &result))
					require.Zero(t, result.Imported)
					require.Zero(t, result.Skipped)
					require.Len(t, result.Errors, 1)
				}
				after, err := coll.FindOne(ctx, bson.M{"_id": id}).Raw()
				require.NoError(t, err)
				require.True(t, bytes.Equal(latest, after), "stale edit changed a newly restricted template")
				count, err := coll.CountDocuments(ctx, bson.M{"name": row.Name})
				require.NoError(t, err)
				require.EqualValues(t, 1, count)
				t.Logf("POST /api/v1/task/template/%s http=200 business=%d", action, code)
			})
		}
	}
}
