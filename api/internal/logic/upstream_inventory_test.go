package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestInventoryQueriesMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	store := &svc.ServiceContext{
		MongoDB: db, OrganizationModel: model.NewOrganizationModel(db),
		QueryCache: cache.NewLocalCache(time.Minute),
	}
	// More than one public page, a repeated host, and a legacy placeholder.
	var docs []any
	for i := 0; i < 125; i++ {
		host := fmt.Sprintf("host-%03d.example.invalid", i)
		docs = append(docs, &model.Asset{
			Host: host, Domain: host, Port: 443, Service: "https", App: []string{"alpha"},
		})
	}
	docs = append(docs,
		&model.Asset{Host: "host-000.example.invalid", Domain: "host-000.example.invalid", Port: 80, Service: "http", App: []string{"beta"}},
		&model.Asset{Host: "placeholder.example.invalid", Port: 0},
	)
	_, err := db.Collection("asset").InsertMany(ctx, docs)
	require.NoError(t, err)
	assets := store.GetAssetModel()
	t.Run("domain totals before pagination", func(t *testing.T) {
		stats, err := NewDomainLogic(ctx, store).DomainStat()
		require.NoError(t, err)
		require.Zero(t, stats.Code)
		require.Equal(t, 125, stats.Total)
	})
	t.Run("placeholder excluded from port counts", func(t *testing.T) {
		stats, err := assets.AggregatePort(ctx, 10)
		require.NoError(t, err)
		require.ElementsMatch(t, []model.PortStatResult{{Port: 443, Count: 125}, {Port: 80, Count: 1}}, stats)
		distinct, err := assets.DistinctPortCount(ctx)
		require.NoError(t, err)
		require.EqualValues(t, 2, distinct)
		page, total, err := assets.AggregatePortList(ctx, nil, 0, 1)
		require.NoError(t, err)
		require.Equal(t, distinct, total)
		require.Len(t, page, 1)
		require.Equal(t, 80, page[0].Port)
	})
	t.Run("sort direction before offset", func(t *testing.T) {
		for field, expected := range map[string]string{"host": "host-001", "-host": "host-123"} {
			page, err := assets.FindWithOffset(ctx, bson.M{"port": 443}, 1, 1, field)
			require.NoError(t, err)
			require.Len(t, page, 1)
			require.Equal(t, expected+".example.invalid", page[0].Host)
		}
	})
	t.Run("independent query filters", func(t *testing.T) {
		list, err := NewAssetListLogic(ctx, store).AssetList(&types.AssetListReq{
			Query: "host=host-000", Host: "ignored", Port: 80, Page: 1, PageSize: 10,
		})
		require.NoError(t, err)
		require.Zero(t, list.Code)
		require.Equal(t, 1, list.Total)
		require.Len(t, list.List, 1)
		require.Equal(t, 80, list.List[0].Port)
	})
	t.Run("application query field", func(t *testing.T) {
		var req types.AppListReq
		require.NoError(t, json.Unmarshal([]byte(`{"query":"BeTa","page":1,"pageSize":10}`), &req))
		list, err := NewAppListLogic(ctx, store).AppList(&req)
		require.NoError(t, err)
		require.Zero(t, list.Code)
		require.EqualValues(t, 1, list.Total)
		require.Len(t, list.List, 1)
		require.Equal(t, "beta", list.List[0].App)
	})
}

func TestDirectoryLegacyIndexMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	coll := db.Collection("dirscan_result")
	_, err := coll.InsertMany(ctx, []any{bson.M{"url": "a"}, bson.M{"url": "a"}})
	require.NoError(t, err)
	require.NoError(t, model.NewDirScanResultModel(db).EnsureIndexes(ctx))
	// The non-unique index must work for the historical data, independently
	// of the partial unique index used for modern ledger entries.
	cursor, err := coll.Indexes().List(ctx)
	require.NoError(t, err)
	var indexes []struct {
		Key     bson.D `bson:"key"`
		Unique  bool   `bson:"unique"`
		Partial bson.M `bson:"partialFilterExpression"`
	}
	require.NoError(t, cursor.All(ctx, &indexes))
	for _, idx := range indexes {
		if len(idx.Key) == 1 && idx.Key[0].Key == "url" && !idx.Unique && idx.Partial == nil {
			return
		}
	}
	t.Fatal("no index available to search all prior URLs")
}

func TestNotificationFilterTypesMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	store := &svc.ServiceContext{MongoClient: db.Client(), MongoDB: db}
	store.Config.Mongo.DbName = db.Name()
	saved, err := NewHighRiskFilterConfigSaveLogic(ctx, store).HighRiskFilterConfigSave(&types.HighRiskFilterConfigSaveReq{
		Enabled: true, HighRiskPorts: []int{80, 443}, HighRiskPocSeverities: []string{"高危", "high", "严重"},
	})
	require.NoError(t, err)
	require.Zero(t, saved.Code)
	read, err := NewHighRiskFilterConfigGetLogic(ctx, store).HighRiskFilterConfigGet()
	require.NoError(t, err)
	require.Zero(t, read.Code)
	require.NotNil(t, read.Config)
	require.True(t, read.Config.Enabled)
	require.Equal(t, []int{80, 443}, read.Config.HighRiskPorts)
	require.Equal(t, []string{"high", "critical"}, read.Config.HighRiskPocSeverities)
}

func TestUnknownRoleCannotBeAssignedMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	store := &svc.ServiceContext{MongoDB: db, RoleModel: model.NewRoleModel(db), UserModel: model.NewUserModel(db)}
	ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
	ctx = context.WithValue(ctx, middleware.UserIdKey, primitive.NewObjectID().Hex())
	resp, err := NewUserCreateLogic(ctx, store).UserCreate(&types.UserCreateReq{
		Username: "fixture", Role: "absent", Status: model.StatusEnable, Password: "FixturePass123!",
	})
	require.NoError(t, err)
	require.Equal(t, 400, resp.Code)
	count, err := db.Collection(model.UserCollection).CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.Zero(t, count)
}
