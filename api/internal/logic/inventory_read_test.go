package logic

import (
	"encoding/json"
	"strings"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func assertNoReviewFields(t *testing.T, row any) {
	t.Helper()
	data, err := json.Marshal(row)
	require.NoError(t, err)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(data, &fields))
	for name := range fields {
		require.False(t, strings.HasPrefix(name, "ai"), name)
	}
	require.NotContains(t, string(data), "private-reason")
}

func TestInventoryReadKeepsOriginalRecords(t *testing.T) {
	dir := model.DirScanResult{
		Id: primitive.NewObjectID(), Path: "/sample", StatusCode: 200, Title: "original",
	}
	js := model.JSFinderResult{
		Id: primitive.NewObjectID(), VulName: "original", Result: "sample", Severity: "info",
	}
	originalDir, originalJS := dir, js
	d, j := DirectoryItem(&dir), JSFinderItem(&js)
	require.Equal(t, originalDir, dir)
	require.Equal(t, originalJS, js)
	require.Equal(t, dir.Id.Hex(), d.Id)
	require.Equal(t, dir.Title, d.Title)
	require.Equal(t, dir.StatusCode, d.StatusCode)
	require.Equal(t, js.Id.Hex(), j.Id)
	require.Equal(t, js.Result, j.Result)
	require.Equal(t, js.Severity, j.Severity)
	assertNoReviewFields(t, d)
	assertNoReviewFields(t, j)
}

func inventoryReadContext(mt *mtest.T) *svc.ServiceContext {
	s := &svc.ServiceContext{MongoDB: mt.DB}
	mt.AddMockResponses(mtest.CreateSuccessResponse())
	s.GetDirScanResultModel()
	mt.ClearMockResponses()
	mt.ClearEvents()
	return s
}

func TestInventoryDetailIgnoresLegacyVerdicts(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, verdict := range []string{"risk", "no_risk", "", "ambiguous"} {
		mt.Run("verdict-"+verdict, func(mt *mtest.T) {
			id := primitive.NewObjectID()
			row := bson.D{
				{Key: "_id", Value: id}, {Key: "request", Value: "request text"}, {Key: "response", Value: "response text"},
				{Key: "legacy_annotation", Value: bson.M{"verdict": verdict, "reason": "private-reason"}},
			}
			s := inventoryReadContext(mt)
			mt.AddMockResponses(reportCursor("dirscan_result", row), reportCursor("jsfinder", row))
			dir, err := NewDirScanLogic(mt.Context(), s).GetDirScanDetail(&types.DirScanDetailReq{Id: id.Hex()})
			require.NoError(mt, err)
			require.Zero(mt, dir.Code)
			require.Equal(mt, "request text", dir.Data.Request)
			require.Equal(mt, "response text", dir.Data.Response)
			assertNoReviewFields(mt.T, dir.Data)
			js, err := NewJSFinderLogic(mt.Context(), s).GetJSFinderDetail(&types.JSFinderDetailReq{Id: id.Hex()})
			require.NoError(mt, err)
			require.Zero(mt, js.Code)
			require.Equal(mt, "request text", js.Data.Request)
			require.Equal(mt, "response text", js.Data.Response)
			assertNoReviewFields(mt.T, js.Data)
			commands := mt.GetAllStartedEvents()
			require.Len(mt, commands, 2)
			for _, command := range commands {
				require.Equal(mt, "find", command.CommandName)
			}
		})
	}
}

func TestInventoryMissingDetailIsReadOnly(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("deleted", func(mt *mtest.T) {
		id := primitive.NewObjectID().Hex()
		s := inventoryReadContext(mt)
		mt.AddMockResponses(reportCursor("dirscan_result"), reportCursor("jsfinder"))
		dir, err := NewDirScanLogic(mt.Context(), s).GetDirScanDetail(&types.DirScanDetailReq{Id: id})
		require.NoError(mt, err)
		require.Equal(mt, 404, dir.Code)
		require.Nil(mt, dir.Data)
		js, err := NewJSFinderLogic(mt.Context(), s).GetJSFinderDetail(&types.JSFinderDetailReq{Id: id})
		require.NoError(mt, err)
		require.Equal(mt, 404, js.Code)
		require.Nil(mt, js.Data)
		commands := mt.GetAllStartedEvents()
		require.Len(mt, commands, 2)
		for _, command := range commands {
			require.Equal(mt, "find", command.CommandName)
		}
	})
}

func TestInventoryLegacyDirectoryAnnotation(t *testing.T) {
	const base = "路径: /sample | 状态码: 200"
	const full = base + " | AI研判: private-reason"
	for _, sample := range []struct {
		tag, input, want string
	}{
		{"dirscan", full, base},
		{"dirscan", full + "\ncontinued", base},
		{"dirscan", base, base},
		{"dirscan", "路径: 示例 | 状态码: 未知 | AI研判: 示例", "路径: 示例 | 状态码: 未知 | AI研判: 示例"},
		{"dirscan", "路径: 用户内容 | AI研判: 示例", "路径: 用户内容 | AI研判: 示例"},
		{"dirscan", "原始文本 | AI研判: 示例", "原始文本 | AI研判: 示例"},
		{"other", full, full},
	} {
		doc := model.JSFinderResult{Tags: []string{"info-leak", sample.tag}, Result: sample.input, Response: full}
		got := JSFinderItem(&doc)
		require.Equal(t, sample.want, got.Result)
		require.Equal(t, full, got.Response)
		require.Equal(t, sample.input, doc.Result)
	}
}

func TestInventorySensitiveScope(t *testing.T) {
	all, err := jsFinderListFilter(&types.JSFinderListReq{})
	require.NoError(t, err)
	require.Empty(t, all)
	sensitive, err := jsFinderListFilter(&types.JSFinderListReq{
		SensitiveOnly: true, Severity: "info", Tags: "js-file",
	})
	require.NoError(t, err)
	require.ElementsMatch(t, []bson.M{
		model.SensitiveJSFilter(), {"severity": "info"}, {"tags": "js-file"},
	}, sensitive["$and"])
}

func TestSensitiveTabMatchesMetricsMongo(t *testing.T) {
	ctx := t.Context()
	db := testdb.Open(t)
	s := &svc.ServiceContext{MongoDB: db}
	for _, tags := range []bson.A{
		{"jsfinder", "js-file"}, {"url"}, {"risk", "high-risk"}, {"sensitive"}, {"info-leak"}, {"high-risk"}, nil,
	} {
		_, err := db.Collection("jsfinder").InsertOne(ctx, bson.M{"host": "app.example.test", "tags": tags})
		require.NoError(t, err)
	}
	_, err := db.Collection("jsfinder").InsertOne(ctx, bson.M{"host": "other.test", "tags": bson.A{"risk"}})
	require.NoError(t, err)
	for _, scope := range []struct {
		target string
		all    int
		risk   int
	}{{"", 8, 5}, {model.EncodeTargetID(model.AssetTargetTypeDomain, "example.test"), 7, 4}} {
		stats, err := buildAttackSurfaceStatData(ctx, s, scope.target)
		require.NoError(t, err)
		seen := 0
		for _, metric := range stats.Metrics {
			if metric.Key != "exposure.js" && metric.Key != "risk.sensitiveInfo" {
				continue
			}
			seen++
			req := types.JSFinderListReq{TargetId: scope.target, Page: 1, PageSize: 20}
			want := scope.all
			if metric.Key == "risk.sensitiveInfo" {
				require.Equal(t, "sensitive", metric.Drilldown.Tab)
				require.Equal(t, map[string]any{"sensitiveOnly": true}, metric.Drilldown.Filters)
				req.SensitiveOnly, want = true, scope.risk
			}
			page, err := NewJSFinderLogic(ctx, s).getJSFinderListUncached(&req)
			require.NoError(t, err)
			require.Equal(t, want, metric.Value)
			require.EqualValues(t, want, page.Total)
			require.Len(t, page.List, want)
		}
		require.Equal(t, 2, seen)
	}
}
