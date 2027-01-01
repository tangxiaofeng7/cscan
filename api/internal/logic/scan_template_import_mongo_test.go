package logic

import (
	"context"
	"encoding/json"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestTemplateMetadataMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	m := model.NewScanTemplateModel(db)
	s := &svc.ServiceContext{MongoDB: db, ScanTemplateModel: m}
	save := NewScanTemplateSaveLogic(ctx, s)
	original := &model.ScanTemplate{Name: "existing", Config: "{}"}
	require.NoError(t, m.Insert(ctx, original))
	before, err := m.Coll.FindOne(ctx, bson.M{"_id": original.Id}).Raw()
	require.NoError(t, err)
	for _, tc := range []struct{ label, name, config string }{
		{"whitespace", " \t　", "{}"},
		{"empty", "no content", ""},
		{"null", "null value", " null "},
		{"array", "array value", "[]"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			for _, id := range []string{"", original.Id.Hex()} {
				res, err := save.ScanTemplateSave(&types.ScanTemplateSaveReq{Id: id, Name: tc.name, Config: tc.config}, "")
				require.NoError(t, err)
				require.Equal(t, 400, res.Code)
				require.Empty(t, res.Id)
			}
		})
	}
	t.Run("copy", func(t *testing.T) {
		id := primitive.NewObjectID()
		_, err := db.Collection("maintask").InsertOne(ctx, bson.M{"_id": id, "config": "{}"})
		require.NoError(t, err)
		res, err := NewScanTemplateFromTaskLogic(ctx, s).ScanTemplateFromTask(
			&types.ScanTemplateFromTaskReq{TaskId: id.Hex(), Name: " "}, "")
		require.NoError(t, err)
		require.Equal(t, 400, res.Code)
		require.Contains(t, res.Msg, "名称")
	})
	after, err := m.Coll.FindOne(ctx, bson.M{"_id": original.Id}).Raw()
	require.NoError(t, err)
	require.Equal(t, before, after)
	n, err := m.Count(ctx, bson.M{})
	require.NoError(t, err)
	require.Equal(t, int64(1), n)

	t.Run("trim", func(t *testing.T) {
		saved, err := save.ScanTemplateSave(&types.ScanTemplateSaveReq{Name: "  展示 名称  ", Config: "{}"}, "")
		require.NoError(t, err)
		require.Zero(t, saved.Code)
		got, err := m.FindById(ctx, saved.Id)
		require.NoError(t, err)
		require.Equal(t, "展示 名称", got.Name)
		duplicate, err := save.ScanTemplateSave(&types.ScanTemplateSaveReq{Name: "展示 名称", Config: "{}"}, "")
		require.NoError(t, err)
		require.Equal(t, 400, duplicate.Code)
	})
}

func TestScanTemplateImportMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	require.NoError(t, db.CreateCollection(ctx, "scan_template", options.CreateCollection().SetValidator(bson.M{
		"description": bson.M{"$ne": "private-storage"},
	})))
	m := model.NewScanTemplateModel(db)
	s := &svc.ServiceContext{MongoDB: db, ScanTemplateModel: m}
	add := func(name, description string, order int, builtin bool) primitive.ObjectID {
		t.Helper()
		doc := &model.ScanTemplate{Name: name, Description: description, SortNumber: order, IsBuiltin: builtin, UseCount: 8, Config: "{}"}
		require.NoError(t, m.Insert(ctx, doc))
		return doc.Id
	}
	raw := func(id primitive.ObjectID) bson.Raw {
		t.Helper()
		data, err := m.Coll.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		return data
	}
	load := func(t *testing.T, c context.Context, skip bool, items ...types.ScanTemplateExportItem) *types.ScanTemplateImportResp {
		t.Helper()
		data, err := json.Marshal(items)
		require.NoError(t, err)
		resp, err := NewScanTemplateImportLogic(c, s).ScanTemplateImport(&types.ScanTemplateImportReq{Data: string(data), SkipExisting: skip}, "")
		require.NoError(t, err)
		return resp
	}
	item := func(name string) types.ScanTemplateExportItem {
		return types.ScanTemplateExportItem{Name: name, Description: "after", Config: `{"note":"stored"}`, Category: "custom", Tags: []string{"label"}}
	}
	for _, tc := range []struct{ name, other, description string }{
		{"exact", "different", ""},
		{"prefix", "prefix-other", ""},
		{"notes", "neutral", "has notes"},
		{"a[", "a", ""},
		{"sameCase", "samecase", ""},
	} {
		id := add(tc.name, "prior", 88, false)
		other := add(tc.other, tc.description, 1, false)
		before := raw(other)
		t.Run(tc.name, func(t *testing.T) {
			resp := load(t, ctx, false, item(tc.name))
			require.Zero(t, resp.Code)
			require.Equal(t, 1, resp.Imported)
			require.Equal(t, before, raw(other))
			got, err := m.FindById(ctx, id.Hex())
			require.NoError(t, err)
			require.Equal(t, "after", got.Description)
			require.Equal(t, 88, got.SortNumber)
			require.Equal(t, 8, got.UseCount)
			require.Equal(t, item(tc.name).Config, got.Config)
			n, err := m.Count(ctx, bson.M{"name": tc.name})
			require.NoError(t, err)
			require.Equal(t, int64(1), n)
		})
	}
	built := add("标准扫描", "original", 2, true)
	quick := add("快速扫描", "original", 1, true)
	dupe1, dupe2 := add("ambiguous", "one", 1, false), add("ambiguous", "two", 2, false)
	t.Run("builtin and duplicate", func(t *testing.T) {
		a, b, c := raw(built), raw(dupe1), raw(dupe2)
		d := raw(quick)
		resp := load(t, ctx, false, item("标准扫描"), item("ambiguous"), item("快速扫描"))
		require.Equal(t, 400, resp.Code)
		require.Zero(t, resp.Imported)
		require.Len(t, resp.Errors, 3)
		require.Equal(t, d, raw(quick))
		require.Equal(t, a, raw(built))
		require.Equal(t, b, raw(dupe1))
		require.Equal(t, c, raw(dupe2))
	})
	t.Run("empty and malformed batches", func(t *testing.T) {
		for _, data := range []string{"[]", "null", "[", "{}"} {
			resp, err := NewScanTemplateImportLogic(ctx, s).ScanTemplateImport(&types.ScanTemplateImportReq{Data: data}, "")
			require.NoError(t, err)
			require.Equal(t, 400, resp.Code)
			require.Zero(t, resp.Imported)
		}
	})
	t.Run("skip", func(t *testing.T) {
		a, b := raw(built), raw(dupe1)
		resp := load(t, ctx, true, item("标准扫描"), item("ambiguous"))
		require.Zero(t, resp.Code)
		require.Equal(t, 2, resp.Skipped)
		require.Zero(t, resp.Imported)
		require.Equal(t, a, raw(built))
		require.Equal(t, b, raw(dupe1))
	})
	rejected := add("refuse", "before", 3, false)
	t.Run("partial", func(t *testing.T) {
		before := raw(rejected)
		bad := item("refuse")
		bad.Description = "private-storage"
		invalid := item("private-input")
		invalid.Config = "null"
		resp := load(t, ctx, false, item("fresh"), bad, invalid, item("  "))
		require.Equal(t, 206, resp.Code)
		require.Equal(t, 1, resp.Imported)
		require.Len(t, resp.Errors, 3)
		require.Equal(t, before, raw(rejected))
		info, err := json.Marshal(resp)
		require.NoError(t, err)
		require.NotContains(t, string(info), "private-")
	})
	t.Run("storage errors", func(t *testing.T) {
		bad := item("new-invalid")
		bad.Description = "private-storage"
		for _, name := range []string{"refuse", "new-invalid"} {
			bad.Name = name
			resp := load(t, ctx, false, bad)
			require.Equal(t, 500, resp.Code)
			require.Zero(t, resp.Imported)
			require.Len(t, resp.Errors, 1)
			require.NotContains(t, resp.Errors[0], "private-")
		}
		stopped, cancel := context.WithCancel(ctx)
		cancel()
		require.Equal(t, 500, load(t, stopped, true, item("cancelled")).Code)
	})
}
