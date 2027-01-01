package logic

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"
	"time"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestScreenshotListPrivacyMongo(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	record := model.Asset{
		Id: primitive.NewObjectID(), Host: "ledger.invalid", Port: 443, Screenshot: "saved-image",
		HttpHeader: "marker-private-header", HttpBody: "marker-private-body",
	}
	_, err := s.MongoDB.Collection("asset").InsertOne(ctx, record)
	require.NoError(t, err)

	t.Run("list keeps empty compatibility keys", func(t *testing.T) {
		result, err := NewScreenshotsLogic(ctx, s).Screenshots(&types.ScreenshotsReq{HasScreenshot: true})
		require.NoError(t, err)
		require.Zero(t, result.Code)
		require.Len(t, result.List, 1)
		require.Equal(t, record.Screenshot, result.List[0].Screenshot)
		payload, err := json.Marshal(result)
		require.NoError(t, err)
		require.False(t, bytes.Contains(payload, []byte("marker-private-")), "saved detail content in screenshot list")
		var wire struct{ List []map[string]any }
		require.NoError(t, json.Unmarshal(payload, &wire))
		require.Len(t, wire.List, 1)
		for _, key := range []string{"httpHeader", "httpBody"} {
			require.Contains(t, wire.List[0], key)
			require.Equal(t, "", wire.List[0][key])
		}
	})
	t.Run("detail retains content", func(t *testing.T) {
		result, err := NewAssetDetailLogic(ctx, s).AssetDetail(&types.AssetDetailReq{Id: record.Id.Hex()})
		require.NoError(t, err)
		require.Zero(t, result.Code)
		require.Equal(t, record.HttpHeader, result.Data.HttpHeader)
		require.Equal(t, record.HttpBody, result.Data.HttpBody)
	})
	t.Run("list does not decode detail fields", func(t *testing.T) {
		_, err := s.MongoDB.Collection("asset").UpdateByID(ctx, record.Id, bson.M{"$set": bson.M{
			"body": bson.A{1}, "header": bson.A{2},
		}})
		require.NoError(t, err)
		result, err := NewScreenshotsLogic(ctx, s).Screenshots(&types.ScreenshotsReq{})
		require.NoError(t, err)
		require.Zero(t, result.Code)
		require.Len(t, result.List, 1)
		require.Equal(t, record.Id.Hex(), result.List[0].Id)
	})
}

func TestScreenshotListPagingMongo(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	list := NewScreenshotsLogic(ctx, s)
	now := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	hosts := []string{"Zulu.invalid", "alpha.invalid", "Bravo.invalid", "ALPHA.invalid", "charlie.invalid"}
	var records []model.Asset
	for i, host := range hosts {
		record := model.Asset{
			Id: primitive.NewObjectID(), Host: host, Port: 443, Screenshot: "saved-image",
			UpdateTime: now.Add(time.Duration(i) * time.Hour), Title: "ledger[one]",
			App: []string{"test.app"}, HttpStatus: "200",
		}
		if i == 0 {
			record.Screenshot = ""
		}
		if i == 2 {
			record.App = []string{"testXapp"}
		}
		_, err := s.MongoDB.Collection("asset").InsertOne(ctx, record)
		require.NoError(t, err)
		records = append(records, record)
	}
	checkPage := func(t *testing.T, req types.ScreenshotsReq, total int, indices ...int) {
		t.Helper()
		result, err := list.Screenshots(&req)
		require.NoError(t, err)
		require.Zero(t, result.Code)
		require.Equal(t, total, result.Total)
		require.NotNil(t, result.List)
		require.Len(t, result.List, len(indices))
		for i, index := range indices {
			require.Equal(t, records[index].Id.Hex(), result.List[i].Id)
			require.Equal(t, records[index].Host, result.List[i].Name)
		}
	}
	t.Run("default newest first", func(t *testing.T) {
		checkPage(t, types.ScreenshotsReq{Page: 1, PageSize: 2}, 5, 4, 3)
		checkPage(t, types.ScreenshotsReq{Page: 2, PageSize: 2}, 5, 2, 1)
		checkPage(t, types.ScreenshotsReq{Page: 3, PageSize: 2}, 5, 0)
	})
	t.Run("case insensitive names span pages without duplicates", func(t *testing.T) {
		// Two case variants share a sort key. Both must survive the page boundary.
		var previous []string
		for round := 0; round < 2; round++ {
			var ids []string
			for page := 1; page <= len(records); page++ {
				result, err := list.Screenshots(&types.ScreenshotsReq{Page: page, PageSize: 1, SortBy: "name"})
				require.NoError(t, err)
				require.Zero(t, result.Code)
				require.Equal(t, len(records), result.Total)
				require.Len(t, result.List, 1)
				ids = append(ids, result.List[0].Id)
			}
			require.ElementsMatch(t, []string{records[1].Id.Hex(), records[3].Id.Hex()}, ids[:2])
			require.Equal(t, []string{records[2].Id.Hex(), records[4].Id.Hex(), records[0].Id.Hex()}, ids[2:])
			if round > 0 {
				require.Equal(t, previous, ids)
			}
			previous = ids
		}
	})
	t.Run("filter before pagination", func(t *testing.T) {
		req := types.ScreenshotsReq{
			Page: 2, PageSize: 2, HasScreenshot: true, Query: "LEDGER[one]", Domain: ".invalid",
			Ports: []int{443}, Technologies: []string{"TEST.app"}, StatusCodes: []string{"200"},
		}
		checkPage(t, req, 3, 1)
		req.Domain = ".other.invalid"
		checkPage(t, req, 0)
	})
	t.Run("past end", func(t *testing.T) {
		checkPage(t, types.ScreenshotsReq{Page: math.MaxInt, PageSize: 2}, 5)
		checkPage(t, types.ScreenshotsReq{Page: 4, PageSize: 2, SortBy: "name"}, 5)
	})
}

func TestScreenshotListSelectedPageOnlyMongo(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	now := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	// A legacy malformed title is part of the count but cannot decode as a string.
	_, err := s.MongoDB.Collection("asset").InsertMany(ctx, []any{
		bson.M{"host": "a.invalid", "title": "good", "update_time": now},
		bson.M{"host": "b.invalid", "title": bson.A{1}, "update_time": now.Add(-time.Hour)},
	})
	require.NoError(t, err)
	for _, sort := range []string{"time", "name"} {
		t.Run(sort, func(t *testing.T) {
			list := NewScreenshotsLogic(ctx, s)
			req := types.ScreenshotsReq{Page: 1, PageSize: 1, SortBy: sort}
			result, err := list.Screenshots(&req)
			require.NoError(t, err)
			require.Zero(t, result.Code)
			require.Equal(t, 2, result.Total)
			require.Len(t, result.List, 1)
			require.Equal(t, "good", result.List[0].Title)
			req.Page = 2
			failed, err := list.Screenshots(&req)
			require.NoError(t, err)
			require.Equal(t, 500, failed.Code)
		})
	}
}
