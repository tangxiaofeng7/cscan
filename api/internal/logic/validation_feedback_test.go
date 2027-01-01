package logic

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestTemplateValidationBatchReceiptsMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	require.NoError(t, db.CreateCollection(ctx, "custom_poc", options.CreateCollection().SetValidator(bson.M{"name": bson.M{"$ne": "private-storage"}})))
	s := &svc.ServiceContext{MongoDB: db, CustomPocModel: model.NewCustomPocModel(db), NucleiTemplateModel: model.NewNucleiTemplateModel(db)}
	service := NewCustomPocBatchImportLogic(ctx, s)
	invalid := types.CustomPocSaveReq{Name: "private-input", Content: "broken: ["}
	missing := types.CustomPocSaveReq{Name: "  ", Content: "label: x"}
	rejected := types.CustomPocSaveReq{Name: "private-storage", Content: "label: x"}
	plain := types.CustomPocSaveReq{Name: "local", Content: "label: x"}
	for _, tc := range []struct {
		name           string
		rows           []types.CustomPocSaveReq
		code, imported int
		reasons        []string
	}{
		{"invalid", []types.CustomPocSaveReq{invalid, missing}, 400, 0, []string{"第1条：内容必须是单个 YAML 对象", "第2条：名称不能为空"}},
		{"storage", []types.CustomPocSaveReq{rejected}, 500, 0, []string{"第1条：写入失败"}},
		{"mixed", []types.CustomPocSaveReq{invalid, plain, rejected}, 206, 1, []string{"第1条：内容必须是单个 YAML 对象", "第3条：写入失败"}},
		{"saved", []types.CustomPocSaveReq{plain}, 0, 1, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := service.CustomPocBatchImport(&types.CustomPocBatchImportReq{Pocs: tc.rows})
			require.NoError(t, err)
			require.Equal(t, tc.code, res.Code)
			require.Equal(t, tc.imported, res.Imported)
			require.Equal(t, len(tc.reasons), res.Failed)
			require.Equal(t, tc.reasons, res.Errors)
			if tc.imported == 0 {
				require.NotContains(t, res.Msg, "成功")
			}
		})
	}
	total, err := s.CustomPocModel.Count(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(2), total)
	plain.TemplateId = "catalog-fixture"
	req := &types.CustomPocBatchImportReq{Pocs: []types.CustomPocSaveReq{plain}}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	aborted, err := NewCustomPocBatchImportLogic(cancelled, s).CustomPocBatchImport(req)
	require.NoError(t, err)
	require.Equal(t, 500, aborted.Code)
	require.Equal(t, []string{"第1条：无法核对已有记录"}, aborted.Errors)
	_, err = db.Collection("nuclei_template").InsertOne(ctx, bson.M{"template_id": plain.TemplateId})
	require.NoError(t, err)
	duplicate, err := service.CustomPocBatchImport(req)
	require.NoError(t, err)
	require.Equal(t, 1, duplicate.Imported)
	require.Contains(t, duplicate.Msg, "1个POC与默认模板重复")
	doc, err := s.CustomPocModel.FindByTemplateId(ctx, plain.TemplateId)
	require.NoError(t, err)
	require.NotNil(t, doc)
	require.False(t, doc.Enabled)
}

func TestTemplateValidationFailuresMongo(t *testing.T) {
	// An empty local directory prevents any external validator from running.
	t.Setenv("PATH", t.TempDir())
	if _, err := exec.LookPath("nuclei"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatal("test requires an absent dependency")
	}
	ctx, db := disposableReportDatabase(t)
	s := &svc.ServiceContext{MongoDB: db, CustomPocModel: model.NewCustomPocModel(db)}
	stored := db.Collection("custom_poc")
	id := primitive.NewObjectID()
	_, err := stored.InsertOne(ctx, bson.M{"_id": id, "content": "original", "protocol": "test", "severity": "info"})
	require.NoError(t, err)
	expired, stop := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer stop()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for _, tc := range []struct {
		name, content, reason string
		ctx                   context.Context
		code                  int
	}{
		{"unavailable", "label: private-fixture", "校验工具不可用", ctx, 503},
		{"timeout", "label: private-fixture", "校验超时", expired, 504},
		{"cancel", "label: private-fixture", "校验已取消", cancelled, 499},
		{"empty", "  ", "内容不能为空", ctx, 400},
		{"malformed", "private-fixture: [", "YAML", ctx, 400},
		{"multiple", "a: b\n---\nc: d", "YAML", ctx, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NewValidatePocSyntaxLogic(tc.ctx, s).ValidatePocSyntax(&types.ValidatePocSyntaxReq{Content: tc.content})
			require.NoError(t, err)
			require.False(t, got.Valid)
			require.Equal(t, tc.code, got.Code)
			require.Contains(t, got.Msg, tc.reason)
			require.Equal(t, got.Msg, got.Error)
			require.NotContains(t, got.Msg, "private")
			for _, record := range []string{"", id.Hex()} {
				res, err := NewCustomPocSaveLogic(tc.ctx, s).CustomPocSave(&types.CustomPocSaveReq{Id: record, Name: "test", Content: tc.content})
				require.NoError(t, err)
				require.Equal(t, got.Code, res.Code)
				require.Equal(t, got.Msg, res.Msg)
			}
		})
	}
	n, err := stored.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.Equal(t, int64(1), n)
	var row model.CustomPoc
	require.NoError(t, stored.FindOne(ctx, bson.M{"_id": id}).Decode(&row))
	require.Equal(t, "original", row.Content)
}
