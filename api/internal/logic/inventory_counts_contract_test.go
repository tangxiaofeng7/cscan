package logic

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/event"
)

func TestInventoryListReadBudgetMongo(t *testing.T) {
	// Check the actual reply crossing the database boundary. Slicing a
	// full collection in the API would still return a correct-looking page.
	const size, groups = 2, 9
	for _, list := range []string{"domains", "addresses"} {
		t.Run(list, func(t *testing.T) {
			var returned atomic.Int64
			monitor := &event.CommandMonitor{Succeeded: func(_ context.Context, e *event.CommandSucceededEvent) {
				ns, _ := e.Reply.Lookup("cursor", "ns").StringValueOK()
				if !strings.HasSuffix(ns, ".asset") {
					return
				}
				for _, key := range []string{"firstBatch", "nextBatch"} {
					batch, ok := e.Reply.Lookup("cursor", key).ArrayOK()
					if !ok {
						continue
					}
					records, err := batch.Values()
					if err != nil {
						t.Error(err)
					}
					for _, record := range records {
						// A count + data facet wraps the page in one document.
						if data, ok := record.Document().Lookup("data").ArrayOK(); ok {
							items, err := data.Values()
							if err != nil {
								t.Error(err)
							}
							returned.Add(int64(len(items)))
						} else {
							returned.Add(1)
						}
					}
				}
			}}
			ctx, db := disposableMonitoredDatabase(t, monitor)
			store := &svc.ServiceContext{MongoDB: db, OrganizationModel: model.NewOrganizationModel(db),
				QueryCache: cache.NewLocalCache(time.Minute)}
			t.Cleanup(store.QueryCache.Stop)
			var docs []any
			for n := 1; n <= groups; n++ {
				host := fmt.Sprintf("item-%d.example.test", n)
				for _, port := range []int{80, 443} {
					docs = append(docs, bson.M{"host": host, "domain": host, "category": "domain", "port": port,
						"ip": bson.M{"ipv4": bson.A{bson.M{"ip": fmt.Sprintf("192.0.2.%d", n)}}}})
				}
			}
			_, err := db.Collection("asset").InsertMany(ctx, docs)
			require.NoError(t, err)
			if list == "domains" {
				resp, err := NewDomainLogic(ctx, store).DomainList(&types.DomainListReq{Page: 2, PageSize: size})
				require.NoError(t, err)
				require.Zero(t, resp.Code)
				require.Len(t, resp.List, size)
				require.EqualValues(t, groups, resp.Total)
			} else {
				resp, err := NewIPLogic(ctx, store).IPList(&types.IPListReq{Page: 2, PageSize: size})
				require.NoError(t, err)
				require.Zero(t, resp.Code)
				require.Len(t, resp.List, size)
				require.EqualValues(t, groups, resp.Total)
			}
			require.EqualValues(t, size, returned.Load(), "database returned more than the requested page")
		})
	}
}

func TestInventoryIdentityMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	redisServer := miniredis.RunT(t)
	store := &svc.ServiceContext{MongoDB: db, RedisClient: redis.NewClient(&redis.Options{Addr: redisServer.Addr()})}
	defer store.RedisClient.Close()
	add := func(t *testing.T, targets ...string) *types.AssetImportResp {
		t.Helper()
		result, err := NewAssetImportLogic(ctx, store).AssetImport(&types.AssetImportReq{Targets: targets})
		require.NoError(t, err)
		return result
	}
	t.Run("range", func(t *testing.T) {
		res := add(t, "192.0.2.1-192.0.2.5", "192.0.2.1-5:80")
		require.Equal(t, 422, res.Code)
		require.Equal(t, 2, res.ErrorCount)
		n, err := db.Collection("asset").CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.Zero(t, n)
	})
	t.Run("case", func(t *testing.T) {
		res := add(t, "Gamma.example.test", "http://GAMMA.example.test", "https://gamma.example.test")
		require.Zero(t, res.Code)
		require.Equal(t, 2, res.NewCount)
		require.Equal(t, 1, res.SkipCount)

		// Before normalization, the same host could already be stored in mixed case.
		assets := db.Collection("asset")
		legacy := bson.M{"host": "Legacy.Example.TEST", "port": 80, "source": "import", "authority": "Legacy.Example.TEST:80"}
		original, err := assets.InsertOne(ctx, legacy)
		require.NoError(t, err)
		retry := add(t, "legacy.example.test", "http://LEGACY.example.test:80", "https://legacy.example.test")
		require.Zero(t, retry.Code)
		require.Equal(t, 2, retry.SkipCount)
		require.Equal(t, 1, retry.NewCount)
		legacy["_id"] = original.InsertedID
		require.NoError(t, assets.FindOne(ctx, legacy).Err())
		n, err := assets.CountDocuments(ctx, bson.M{"host": "legacy.example.test", "port": 80})
		require.NoError(t, err)
		require.Zero(t, n)
		require.NoError(t, assets.FindOne(ctx, bson.M{"host": "legacy.example.test", "port": 443}).Err())
	})
	t.Run("literal", func(t *testing.T) {
		require.Equal(t, 1, add(t, "site.literal.test").NewCount)
		for _, query := range []string{"(", ".*", "[", "literal.test"} {
			_, n, err := store.GetAssetTargetMetaModel().FindPage(ctx, "", query, nil, 1, 20, "", "", "", "", false)
			require.NoError(t, err)
			if query == "literal.test" {
				require.EqualValues(t, 1, n)
			} else {
				require.Zero(t, n)
			}
		}
	})
}

func TestInventoryDomainTotalsMongo(t *testing.T) {
	for _, scenario := range []string{"ports", "manual", "online"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, db := disposableReportDatabase(t)
			redisServer := miniredis.RunT(t)
			store := &svc.ServiceContext{MongoDB: db, RedisClient: redis.NewClient(&redis.Options{Addr: redisServer.Addr()})}
			defer store.RedisClient.Close()
			const host = "web-one.example.test"
			if scenario == "manual" {
				result, err := NewAssetImportLogic(ctx, store).AssetImport(&types.AssetImportReq{Targets: []string{host, "192.0.2.1"}})
				require.NoError(t, err)
				require.Equal(t, 2, result.NewCount)
			} else {
				for _, port := range []int{80, 443} {
					doc := bson.M{"host": host, "port": port, "domain": host, "create_time": time.Now()}
					if scenario == "ports" {
						doc["category"] = "domain"
					} else {
						doc["source"] = "online"
					}
					_, err := db.Collection("asset").InsertOne(ctx, doc)
					require.NoError(t, err)
				}
			}
			summary := NewDashboardSummaryLogic(ctx, store).buildSummary()
			require.NotContains(t, summary.Unavailable, "domainCount")
			require.Equal(t, 1, summary.DomainCount)
			records, total, err := store.GetAssetModel().AggregateDomains(ctx, bson.M{"$or": inventoryDomainConditions()}, 1, 20)
			require.NoError(t, err)
			require.Equal(t, summary.DomainCount, total)
			require.Len(t, records, 1)
			require.Equal(t, host, records[0].Domain)
			stat, err := buildAttackSurfaceStatData(ctx, store, "")
			require.NoError(t, err)
			for _, metric := range stat.Metrics {
				if metric.Key == "exposure.subdomains" {
					require.Equal(t, summary.DomainCount, metric.Value)
					return
				}
			}
			t.Fatal("missing subdomain count")
		})
	}
}
