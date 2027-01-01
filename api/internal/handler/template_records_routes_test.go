package handler

import (
	"encoding/json"
	"net/http"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRegisteredTemplateFormsMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	a.s.ScanTemplateModel = model.NewScanTemplateModel(a.s.MongoDB)
	_, admin := a.account(t, "template-forms", model.RoleSuperadmin)
	coll := a.s.MongoDB.Collection("scan_template")
	id := primitive.NewObjectID()
	_, err := coll.InsertOne(ctx, bson.M{"_id": id, "name": "note", "description": "original", "config": "{}"})
	require.NoError(t, err)
	original, err := coll.FindOne(ctx, bson.M{"_id": id}).Raw()
	require.NoError(t, err)
	entry := `[{"name":"note","config":"{}"}]`
	for _, tc := range []struct {
		label, action string
		body          any
	}{
		{"null id", "save", bson.M{"id": nil, "name": "other", "config": "{}"}},
		{"alias", "save", bson.M{"ID": id.Hex(), "name": "other", "config": "{}"}},
		{"duplicate id", "save", json.RawMessage(`{"id":"` + id.Hex() + `","i\u0064":"","name":"other","config":"{}"}`)},
		{"query id", "save?id=" + id.Hex(), bson.M{"name": "other", "config": "{}"}},
		{"null tag", "save", bson.M{"name": "other", "config": "{}", "tags": bson.A{nil}}},
		{"null overwrite", "import", bson.M{"data": entry, "skipExisting": nil}},
		{"misspelled skip", "import", bson.M{"data": entry, "skipExising": true}},
		{"duplicate name", "import", bson.M{"data": `[{"name":"other","Name":"note","config":"{}"}]`}},
		{"duplicate delete", "delete", json.RawMessage(`{"id":"missing","id":"` + id.Hex() + `"}`)},
	} {
		t.Run(tc.label, func(t *testing.T) {
			a.post(t, admin, "task/template/"+tc.action, tc.body, http.StatusBadRequest, nil)
			count, err := coll.CountDocuments(ctx, bson.M{})
			require.NoError(t, err)
			require.EqualValues(t, 1, count)
			after, err := coll.FindOne(ctx, bson.M{"_id": id}).Raw()
			require.NoError(t, err)
			require.Equal(t, original, after)
		})
	}
}

func TestRegisteredTemplateNotesMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	m := model.NewScanTemplateModel(a.s.MongoDB)
	a.s.ScanTemplateModel = m
	_, admin := a.account(t, "template-notes", model.RoleSuperadmin)
	post := func(action string, body, reply any) {
		t.Helper()
		a.post(t, admin, "task/template/"+action, body, 0, reply)
		t.Logf("POST /api/v1/task/template/%s http=200 business=0", action)
	}
	// 仅验证空配置和备注的存储、精度与删除，不启动调度或执行。
	var created types.BaseRespWithId
	post("save", bson.M{"name": "note", "config": "{}"}, &created)
	require.NotEmpty(t, created.Id)
	var updated types.BaseRespWithId
	post("save", bson.M{"id": created.Id, "name": "note", "description": "edited", "config": "{}"}, &updated)
	require.Equal(t, created.Id, updated.Id)
	current, err := m.FindById(ctx, created.Id)
	require.NoError(t, err)
	require.NotNil(t, current)
	require.Equal(t, "edited", current.Description)
	var imported types.ScanTemplateImportResp
	post("import", bson.M{"data": `[{"name":"note","description":"imported","tags":null,"config":"{}"}]`}, &imported)
	require.Equal(t, 1, imported.Imported)
	current, err = m.FindById(ctx, created.Id)
	require.NoError(t, err)
	require.NotNil(t, current)
	require.Equal(t, "imported", current.Description)
	source := primitive.NewObjectID()
	const config = `{"note":9007199254740993}`
	_, err = a.s.MongoDB.Collection("maintask").InsertOne(ctx, bson.M{"_id": source, "task_id": source.Hex(), "config": config})
	require.NoError(t, err)
	var copied types.BaseRespWithId
	post("fromTask", bson.M{"name": "copied note", "taskId": source.Hex()}, &copied)
	require.NotEmpty(t, copied.Id)
	copyRow, err := m.FindById(ctx, copied.Id)
	require.NoError(t, err)
	require.NotNil(t, copyRow)
	require.Equal(t, config, copyRow.Config)
	for _, id := range []string{created.Id, copied.Id} {
		post("delete", bson.M{"id": id}, nil)
		missing, err := m.FindById(ctx, id)
		require.NoError(t, err)
		require.Nil(t, missing)
	}
}
