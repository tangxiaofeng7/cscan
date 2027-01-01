package logic

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestInventoryExcludesEmptyEvidence(t *testing.T) {
	s := inventoryService(t)
	_, err := s.MongoDB.Collection("asset").InsertMany(t.Context(), []any{
		bson.M{"host": "absent"},
		bson.M{"host": "null", "screenshot": nil, "icon_hash": nil, "app": nil},
		bson.M{"host": "empty", "screenshot": "", "icon_hash": "", "app": bson.A{}, "fingerprints": bson.A{}},
		bson.M{"host": "shot", "screenshot": "shot.png"},
		bson.M{"host": "icon", "icon_hash": "sample"},
		bson.M{"host": "label", "app": bson.A{"sample"}},
		bson.M{"host": "legacy", "fingerprints": bson.A{"sample"}},
	})
	require.NoError(t, err)
	got, err := NewAssetInventoryLogic(t.Context(), s).AssetInventory(&types.AssetInventoryReq{RequireRecognitionOrShot: true})
	require.NoError(t, err)
	require.Zero(t, got.Code)
	var hosts []string
	for _, item := range got.List {
		hosts = append(hosts, item.Host)
	}
	require.ElementsMatch(t, []string{"shot", "icon", "label", "legacy"}, hosts)
}

func inventoryService(t *testing.T) *svc.ServiceContext {
	t.Helper()
	s := newTestSvcCtxDB(t)
	s.QueryCache = cache.NewLocalCache(time.Minute)
	t.Cleanup(s.QueryCache.Stop)
	s.OrganizationModel = model.NewOrganizationModel(s.MongoDB)
	return s
}

func TestInventoryStatusAndFiltersRoundTrip(t *testing.T) {
	s := inventoryService(t)
	ctx := t.Context()
	inventory := s.GetAssetModel()
	for _, doc := range []model.Asset{
		{Authority: "a:80", Host: "a.b", Port: 80, Title: "one", App: []string{"alpha"}, HttpStatus: "200"},
		{Authority: "b:80", Host: "axb", Port: 80, Title: "one", App: []string{"alpha"}, HttpStatus: "200"},
		{Authority: "c:80", Host: "a.b", Port: 80, Title: "one", App: []string{"alpha"}, HttpStatus: "404"},
		{Authority: "d:80", Host: "a.b", Port: 80, Title: "two", App: []string{"beta"}, HttpStatus: "200"},
	} {
		require.NoError(t, inventory.Upsert(ctx, &doc))
	}
	list, err := NewAssetListLogic(ctx, s).AssetList(&types.AssetListReq{
		Page: 1, PageSize: 10, Query: "title=one", Host: "a.b", HttpStatus: "200",
	})
	require.NoError(t, err)
	require.Zero(t, list.Code)
	require.Len(t, list.List, 1)
	require.Equal(t, "a:80", list.List[0].Authority)
	items, err := NewAssetInventoryLogic(ctx, s).AssetInventory(&types.AssetInventoryReq{
		Query: "a.b", Technologies: []string{"alpha"}, StatusCodes: []string{"200"}, RequireRecognitionOrShot: true,
	})
	require.NoError(t, err)
	require.Zero(t, items.Code)
	require.Equal(t, 1, items.Total)
	require.Len(t, items.List, 1)
	require.Equal(t, "200", items.List[0].Status)
	require.Equal(t, "a.b", items.List[0].Host)
}

func TestAppQueryDeduplicatesHostsAndBoundsPages(t *testing.T) {
	s := inventoryService(t)
	ctx := t.Context()
	inventory := s.GetAssetModel()
	for _, doc := range []model.Asset{
		{Authority: "a:80", Host: "a", Port: 80, App: []string{"alpha"}},
		{Authority: "a:443", Host: "a", Port: 443, App: []string{"alpha"}},
		{Authority: "b:443", Host: "b", Port: 443, App: []string{"beta"}},
	} {
		require.NoError(t, inventory.Insert(ctx, &doc))
	}
	logic := NewAppListLogic(ctx, s)
	var req types.AppListReq
	require.NoError(t, json.Unmarshal([]byte(`{"query":"ALP","page":1,"pageSize":10}`), &req))
	got, err := logic.AppList(&req)
	require.NoError(t, err)
	require.Zero(t, got.Code)
	require.EqualValues(t, 1, got.Total)
	require.Len(t, got.List, 1)
	require.Equal(t, []string{"a"}, got.List[0].Assets)

	for _, tc := range []struct{ page, size, want int }{
		{0, 0, 2}, {1, 0, 2}, {2, 1, 1}, {3, 1, 0}, {math.MaxInt, 100, 0},
	} {
		got, err := logic.AppList(&types.AppListReq{Page: tc.page, PageSize: tc.size})
		require.NoError(t, err)
		require.EqualValues(t, 2, got.Total)
		require.Len(t, got.List, tc.want, "page=%d, size=%d", tc.page, tc.size)
	}
}
