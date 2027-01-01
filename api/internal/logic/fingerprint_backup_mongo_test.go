package logic

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
	"gopkg.in/yaml.v3"
)

func TestCustomBackupMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	require.NoError(t, db.CreateCollection(ctx, "fingerprint", options.CreateCollection().SetValidator(bson.M{
		"name": bson.M{"$ne": "private-storage"},
	})))
	s := &svc.ServiceContext{MongoDB: db, FingerprintModel: model.NewFingerprintModel(db)}
	coll := db.Collection("fingerprint")
	raw := func(t *testing.T, id primitive.ObjectID) bson.Raw {
		t.Helper()
		data, err := coll.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		return data
	}
	encode := func(t *testing.T, records ...ARLFingerprint) []byte {
		t.Helper()
		data, err := yaml.Marshal(records)
		require.NoError(t, err)
		return data
	}
	load := func(t *testing.T, c context.Context, content []byte) *types.FingerprintImportResp {
		t.Helper()
		res, err := NewFingerprintImportLogic(c, s).FingerprintImport(&types.FingerprintImportReq{Format: "arl-yaml", Content: string(content)})
		require.NoError(t, err)
		return res
	}
	seed := func(t *testing.T, entry ARLFingerprint, builtin bool) primitive.ObjectID {
		t.Helper()
		id := primitive.NewObjectID()
		_, err := coll.InsertOne(ctx, model.Fingerprint{
			Id: id, Name: entry.Name, Rule: entry.Rule, Source: "manual", Enabled: false,
			Description: "人工维护", IsBuiltin: builtin, CreateTime: time.Unix(123, 0),
		})
		require.NoError(t, err)
		return id
	}
	t.Run("round trip", func(t *testing.T) {
		var records []ARLFingerprint
		before := map[primitive.ObjectID]bson.Raw{}
		for i := 0; i < 201; i++ {
			item := ARLFingerprint{Name: fmt.Sprintf("样例 \"%d\" \\ 备注", i), Rule: fmt.Sprintf("标签 '甲' # %d\n第二行", i)}
			records = append(records, item)
			id := seed(t, item, false)
			before[id] = raw(t, id)
		}
		content := encode(t, records...)
		// Playwright can supply the same synthetic fixture for a cross-language check.
		if path := os.Getenv("CSCAN_TEST_CUSTOM_EXPORT_YAML"); path != "" {
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			var got []ARLFingerprint
			require.NoError(t, yaml.Unmarshal(data, &got))
			require.Equal(t, records, got)
			content = data
		}
		r := load(t, ctx, content)
		require.Zero(t, r.Code)
		require.Zero(t, r.Imported)
		require.Equal(t, len(records), r.Skipped)
		for id, original := range before {
			require.Equal(t, original, raw(t, id))
		}
	})
	t.Run("stable paging", func(t *testing.T) {
		const name = "同名样例"
		seed(t, ARLFingerprint{Name: name, Rule: "内置"}, true)
		var ids []string
		for i := 0; i < 201; i++ {
			ids = append(ids, seed(t, ARLFingerprint{Name: name, Rule: fmt.Sprint(i)}, false).Hex())
		}
		no := false
		var got []string
		for page := 1; page <= 3; page++ {
			resp, err := NewFingerprintListLogic(ctx, s).FingerprintList(&types.FingerprintListReq{
				Keyword: name, IsBuiltin: &no, Enabled: &no, Page: page, PageSize: 100,
			})
			require.NoError(t, err)
			require.Zero(t, resp.Code)
			require.Equal(t, len(ids), resp.Total)
			for _, item := range resp.List {
				require.False(t, item.IsBuiltin)
				got = append(got, item.Id)
			}
		}
		require.Equal(t, ids, got)
	})
	t.Run("existing builtin", func(t *testing.T) {
		entry := ARLFingerprint{Name: "出厂", Rule: "文本"}
		id := seed(t, entry, true)
		before := raw(t, id)
		res := load(t, ctx, encode(t, entry))
		require.Zero(t, res.Code)
		require.Equal(t, 1, res.Skipped)
		require.Equal(t, before, raw(t, id))
	})
	t.Run("distinct keys", func(t *testing.T) {
		a, b := ARLFingerprint{Name: "甲|乙", Rule: "丙"}, ARLFingerprint{Name: "甲", Rule: "乙|丙"}
		seed(t, a, false)
		res := load(t, ctx, encode(t, a, b, a))
		require.Zero(t, res.Code)
		require.Equal(t, 1, res.Imported)
		require.Equal(t, 2, res.Skipped)
	})
	t.Run("partial write", func(t *testing.T) {
		old := ARLFingerprint{Name: "保留", Rule: "乙"}
		seed(t, old, false)
		res := load(t, ctx, encode(t, old, ARLFingerprint{Name: "private-storage", Rule: "甲"}, ARLFingerprint{Name: "新增", Rule: "丙"}))
		require.Equal(t, 206, res.Code)
		require.Equal(t, 1, res.Imported)
		require.Equal(t, 1, res.Skipped)
		require.NotContains(t, res.Msg, "private-storage")
	})
	t.Run("preserve original spacing", func(t *testing.T) {
		item := ARLFingerprint{Name: " 样例 ", Rule: " 备注 "}
		id := seed(t, item, false)
		before := raw(t, id)
		res := load(t, ctx, encode(t, item))
		require.Zero(t, res.Code)
		require.Equal(t, 1, res.Skipped)
		require.Zero(t, res.Imported)
		require.Equal(t, before, raw(t, id))
	})
	t.Run("failed second batch", func(t *testing.T) {
		items := make([]ARLFingerprint, 501)
		for i := range items {
			items[i] = ARLFingerprint{Name: "批次", Rule: fmt.Sprint(i)}
		}
		items[500].Name = "private-storage"
		res := load(t, ctx, encode(t, items...))
		require.Equal(t, 206, res.Code)
		require.Equal(t, 500, res.Imported)
		require.Zero(t, res.Skipped)
		again := load(t, ctx, encode(t, items...))
		require.Equal(t, 500, again.Code)
		require.Equal(t, 500, again.Skipped)
		require.Zero(t, again.Imported)
	})
	t.Run("cancelled", func(t *testing.T) {
		c, cancel := context.WithCancel(ctx)
		cancel()
		res := load(t, c, encode(t, ARLFingerprint{Name: "取消", Rule: "备注"}))
		require.Equal(t, 500, res.Code)
		require.Zero(t, res.Imported)
		r, err := NewFingerprintListLogic(c, s).FingerprintList(&types.FingerprintListReq{})
		require.NoError(t, err)
		require.Equal(t, 500, r.Code)
	})
	t.Run("private content", func(t *testing.T) {
		res := load(t, ctx, []byte("[private-sample"))
		require.Equal(t, 400, res.Code)
		require.NotContains(t, res.Msg, "private-sample")
	})
}
