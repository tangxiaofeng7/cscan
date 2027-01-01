package logic

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestInventoryConcurrentImportMongo(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		t.Run(fmt.Sprintf("mixed-%t", mixed), func(t *testing.T) {
			ctx, db := disposableReportDatabase(t)
			s := &svc.ServiceContext{MongoDB: db, UserModel: model.NewUserModel(db), OrganizationModel: model.NewOrganizationModel(db), QueryCache: cache.NewLocalCache(time.Minute)}
			defer s.QueryCache.Stop()
			admin := model.User{Id: primitive.NewObjectID(), Role: model.RoleAdmin, Status: model.StatusEnable}
			org := model.Organization{Id: primitive.NewObjectID(), Name: "Test", Status: model.StatusEnable}
			_, err := db.Collection(model.UserCollection).InsertOne(ctx, admin)
			require.NoError(t, err)
			_, err = db.Collection("organization").InsertOne(ctx, org)
			require.NoError(t, err)
			denied, err := NewAssetImportLogic(ctx, s).AssetImport(&types.AssetImportReq{OrgId: org.Id.Hex(), Targets: []string{"round-0.invalid:443"}})
			require.NoError(t, err)
			require.Equal(t, 403, denied.Code)
			ctx = context.WithValue(ctx, middleware.UserIdKey, admin.Id.Hex())
			ctx = context.WithValue(ctx, middleware.RoleKey, admin.Role)
			store := model.NewOnlineAssetStore(db)
			const writers = 16
			type receipt struct {
				winner  bool
				binding string
				err     error
			}
			for round := range 6 {
				host := fmt.Sprintf("round-%d.invalid", round)
				target := host + ":443"
				done := make(chan receipt, writers)
				start := make(chan struct{})
				var ready sync.WaitGroup
				ready.Add(writers)
				for i := range writers {
					go func() {
						ready.Done()
						<-start
						if mixed && i%2 == 0 {
							write, err := store.Insert(ctx, &model.Asset{Host: host, Port: 443, Authority: target, Source: "onlineapi", CreateTime: time.Now()}, "provider")
							done <- receipt{write == model.OnlineAssetCreated, "", err}
							return
						}
						addr := fmt.Sprintf("192.0.2.%d", i+1)
						resp, err := NewAssetImportLogic(ctx, s).AssetImport(&types.AssetImportReq{
							OrgId: org.Id.Hex(), Targets: []string{target}, AddressBindings: []types.AssetAddressBinding{{Target: target, IP: addr}},
						})
						if err == nil && (resp.Code != 0 || resp.NewCount+resp.SkipCount+resp.RepairedCount != 1 || len(resp.AssetIds) != resp.NewCount) {
							err = fmt.Errorf("manual receipt code=%d rows=%v", resp.Code, resp.Rows)
						}
						done <- receipt{resp != nil && resp.NewCount == 1, addr, err}
					}()
				}
				ready.Wait()
				close(start)
				var winners []string
				var errs []error
				for range writers {
					r := <-done
					if r.err != nil {
						errs = append(errs, r.err)
					}
					if r.winner {
						winners = append(winners, r.binding)
					}
				}
				for _, name := range []string{"asset", "asset_history"} {
					count, err := db.Collection(name).CountDocuments(ctx, bson.M{"host": host})
					require.NoError(t, err)
					require.EqualValues(t, 1, count, "%s round %d", name, round)
				}
				require.Empty(t, errs)
				require.Len(t, winners, 1)
				asset, err := s.GetAssetModel().FindByHostPort(ctx, host, 443)
				require.NoError(t, err)
				require.NotNil(t, asset)
				require.Nil(t, asset.PendingImport)
				if winners[0] == "" {
					require.Equal(t, "onlineapi", asset.Source)
					require.Empty(t, asset.OrgId)
					require.Empty(t, asset.Ip.IpV4)
				} else {
					require.Equal(t, "import", asset.Source)
					require.Equal(t, org.Id.Hex(), asset.OrgId)
					require.Len(t, asset.Ip.IpV4, 1)
					require.Equal(t, winners[0], asset.Ip.IpV4[0].IPName)
				}
				require.NoError(t, db.Collection("asset_history").FindOne(ctx, bson.M{"assetId": asset.Id.Hex(), "source": asset.Source}).Err())
			}
		})
	}
}

func TestInventoryPendingOwnerMongo(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*model.AssetHistory)
	}{
		{"wrong asset", func(p *model.AssetHistory) { p.AssetId = primitive.NewObjectID().Hex() }},
		{"missing history id", func(p *model.AssetHistory) { p.Id = primitive.NilObjectID }},
		{"foreign source", func(p *model.AssetHistory) { p.Source = "onlineapi" }},
		{"unknown source", func(p *model.AssetHistory) { p.Source = "" }},
		{"history collision", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, db := disposableReportDatabase(t)
			s := &svc.ServiceContext{MongoDB: db, QueryCache: cache.NewLocalCache(time.Minute)}
			defer s.QueryCache.Stop()
			asset := &model.Asset{Id: primitive.NewObjectID(), Host: "pending.invalid", Port: 443,
				Authority: "pending.invalid:443", Source: "import", OrgId: "retained", Memo: "private"}
			first := model.SnapshotFromAsset(asset, "", time.Now(), nil)
			first.Id = primitive.NewObjectID()
			if tc.edit != nil {
				tc.edit(first)
			}
			asset.PendingImport = first
			require.NoError(t, s.GetAssetModel().Insert(ctx, asset))
			if tc.edit == nil {
				conflict := *first
				conflict.OrgId = "another"
				_, err := db.Collection("asset_history").InsertOne(ctx, &conflict)
				require.NoError(t, err)
			}
			snapshot := func() map[string][]bson.Raw {
				state := map[string][]bson.Raw{}
				for _, name := range []string{"asset", "asset_history", "asset_target_meta"} {
					cur, err := db.Collection(name).Find(ctx, bson.M{})
					require.NoError(t, err)
					var rows []bson.Raw
					require.NoError(t, cur.All(ctx, &rows))
					state[name] = rows
				}
				return state
			}
			before := snapshot()
			if tc.name == "foreign source" {
				online := model.NewOnlineAssetStore(db)
				_, err := online.Insert(ctx, &model.Asset{Host: asset.Host, Port: asset.Port, Source: "onlineapi"}, "")
				require.Error(t, err)
				require.Equal(t, before, snapshot())
			}
			for range 2 {
				result, err := NewAssetImportLogic(ctx, s).AssetImport(&types.AssetImportReq{Targets: []string{"pending.invalid:443"}})
				require.NoError(t, err)
				require.NotZero(t, result.Code)
				require.Zero(t, result.RepairedCount+result.NewCount+result.SkipCount)
				require.Equal(t, 1, result.ErrorCount+result.PendingCount)
				require.Len(t, result.Rows, 1)
				require.NotContains(t, result.Rows[0].Message, "private")
				require.Equal(t, before, snapshot())
			}
		})
	}
}

// Run only against a disposable local server and a new database.
func TestInventoryIntegrityMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://"+net.JoinHostPort("127.0.0.1", port)).SetDirect(true))
	require.NoError(t, err)
	defer client.Disconnect(ctx)
	db := client.Database("inventory_test_" + primitive.NewObjectID().Hex())
	defer db.Drop(ctx)
	s := &svc.ServiceContext{MongoDB: db, QueryCache: cache.NewLocalCache(time.Minute)}
	defer s.QueryCache.Stop()
	const host = "service.example"
	now := time.Now()

	t.Run("pending history and replay", func(t *testing.T) {
		block := options.CreateCollection().SetValidator(bson.M{"missing_test_field": bson.M{"$exists": true}})
		require.NoError(t, db.CreateCollection(ctx, "asset_history", block))
		logic := NewAssetImportLogic(ctx, s)
		req := &types.AssetImportReq{Targets: []string{"https://" + host + ":443"}}
		first, err := logic.AssetImport(req)
		require.NoError(t, err)
		require.Equal(t, 207, first.Code)
		require.Equal(t, 1, first.PendingCount)
		require.Zero(t, first.NewCount)
		require.Equal(t, "pending", first.Rows[0].Status)
		require.Contains(t, first.Rows[0].Message, "只补齐原记录")
		asset, err := s.GetAssetModel().FindByHostPort(ctx, host, 443)
		require.NoError(t, err)
		require.NotNil(t, asset)
		require.NotNil(t, asset.PendingImport)
		require.Equal(t, asset.CreateTime, asset.PendingImport.CreateTime)
		require.NoError(t, db.RunCommand(ctx, bson.D{{Key: "collMod", Value: "asset_history"}, {Key: "validator", Value: bson.M{}}}).Err())
		// The original value and history ID survive edits and retries.
		require.NoError(t, s.GetAssetModel().Update(ctx, asset.Id.Hex(), bson.M{"title": "later"}))
		retry, err := logic.AssetImport(req)
		require.NoError(t, err)
		require.Zero(t, retry.Code)
		require.Equal(t, 1, retry.RepairedCount)
		require.Equal(t, "repaired", retry.Rows[0].Status)
		require.Contains(t, retry.Rows[0].Message, "保留原归属和地址关联")
		require.NoError(t, s.GetAssetHistoryModel().EnsureImportHistory(ctx, asset.PendingImport))
		require.NoError(t, s.GetAssetModel().CompleteImport(ctx, asset))
		done, err := logic.AssetImport(req)
		require.NoError(t, err)
		require.Equal(t, 1, done.SkipCount)
		current, err := s.GetAssetModel().FindById(ctx, asset.Id.Hex())
		require.NoError(t, err)
		require.Nil(t, current.PendingImport)
		require.Equal(t, "later", current.Title)
		var saved model.AssetHistory
		require.NoError(t, db.Collection("asset_history").FindOne(ctx, bson.M{"_id": asset.PendingImport.Id}).Decode(&saved))
		require.Equal(t, asset.CreateTime, saved.CreateTime)
		require.Empty(t, saved.Title)
		for _, collection := range []string{"asset", "asset_history"} {
			n, err := db.Collection(collection).CountDocuments(ctx, bson.M{})
			require.NoError(t, err)
			require.EqualValues(t, 1, n)
		}
	})

	t.Run("retry metadata and confirmation with original attribution", func(t *testing.T) {
		const target = "192.0.2.51"
		s.GetAssetTargetMetaModel()
		validate := func(collection string, rule bson.M) {
			require.NoError(t, db.RunCommand(ctx, bson.D{{Key: "collMod", Value: collection}, {Key: "validator", Value: rule}}).Err())
		}
		submit := func() (*types.AssetImportResp, error) {
			return NewAssetImportLogic(ctx, s).AssetImport(&types.AssetImportReq{Targets: []string{target + ":443"}})
		}
		validate("asset_target_meta", bson.M{"missing_test_field": bson.M{"$exists": true}})
		first, err := submit()
		require.NoError(t, err)
		require.Equal(t, 1, first.PendingCount)
		validate("asset_target_meta", bson.M{})
		asset, err := s.GetAssetModel().FindByHostPort(ctx, target, 443)
		require.NoError(t, err)
		require.NotNil(t, asset)
		require.NoError(t, s.GetAssetModel().Update(ctx, asset.Id.Hex(), bson.M{"org_id": "preserved", "business_task_id": "retained"}))
		// Metadata can now be written, but clearing the confirmation fails.
		validate("asset", bson.M{"pending_import": bson.M{"$exists": true}})
		retry, err := submit()
		require.NoError(t, err)
		require.Equal(t, 1, retry.PendingCount)
		validate("asset", bson.M{})
		type result struct {
			resp *types.AssetImportResp
			err  error
		}
		results := make(chan result, 2)
		for range 2 {
			go func() {
				data, err := submit()
				results <- result{data, err}
			}()
		}
		confirmed := 0
		for range 2 {
			r := <-results
			require.NoError(t, r.err)
			require.Zero(t, r.resp.Code)
			require.Equal(t, 1, r.resp.RepairedCount+r.resp.SkipCount)
			confirmed += r.resp.RepairedCount
		}
		require.Positive(t, confirmed)
		current, err := s.GetAssetModel().FindById(ctx, asset.Id.Hex())
		require.NoError(t, err)
		require.Nil(t, current.PendingImport)
		require.Equal(t, "preserved", current.OrgId)
		require.NotNil(t, current.BusinessTaskID)
		require.Equal(t, "retained", *current.BusinessTaskID)
		for _, collection := range []string{"asset", "asset_history"} {
			n, err := db.Collection(collection).CountDocuments(ctx, bson.M{"host": target})
			require.NoError(t, err)
			require.EqualValues(t, 1, n)
		}
	})

	t.Run("inventory exposes same-second edits without changing scope", func(t *testing.T) {
		const endpoint = "time.example"
		start := now.Truncate(time.Second).Add(112 * time.Millisecond)
		id := primitive.NewObjectID()
		_, err := db.Collection("asset").InsertMany(ctx, []any{
			bson.M{"_id": id, "host": endpoint, "port": 443, "service": "https", "update_time": start},
			bson.M{"host": endpoint, "port": 123, "service": "other", "update_time": start},
		})
		require.NoError(t, err)
		read := func() types.AssetInventoryItem {
			res, err := NewAssetInventoryLogic(ctx, s).AssetInventory(&types.AssetInventoryReq{
				Query: endpoint, WebOnly: true, Page: 1, PageSize: 100,
			})
			require.NoError(t, err)
			require.Zero(t, res.Code)
			require.Equal(t, 1, res.Total)
			require.Len(t, res.List, 1)
			require.Equal(t, id.Hex(), res.List[0].Id)
			return res.List[0]
		}
		before := read()
		require.Equal(t, start.UnixMilli(), before.UpdatedAtMs)
		require.NoError(t, s.GetAssetModel().Update(ctx, id.Hex(), bson.M{"update_time": start.Add(time.Millisecond)}))
		after := read()
		require.Equal(t, before.LastUpdatedFull, after.LastUpdatedFull)
		require.Equal(t, before.UpdatedAtMs+1, after.UpdatedAtMs)
	})

	t.Run("field history pages and errors", func(t *testing.T) {
		id := primitive.NewObjectID()
		_, err := db.Collection("asset").InsertOne(ctx, bson.M{"_id": id, "host": "other.example", "port": 80})
		require.NoError(t, err)
		var rows []any
		for range 21 {
			rows = append(rows, bson.M{"assetId": id.Hex(), "create_time": now})
		}
		_, err = db.Collection("asset_history").InsertMany(ctx, rows)
		require.NoError(t, err)
		logic := NewAssetHistoryV2Logic(ctx, s)
		seen := map[string]bool{}
		for page, n := range []int{20, 1} {
			history, err := logic.AssetHistoryV2(&types.AssetScanHistoryReq{AssetId: id.Hex(), FieldsOnly: true, Page: page + 1})
			require.NoError(t, err)
			require.EqualValues(t, 21, history.Total)
			require.Len(t, history.List, n)
			for _, item := range history.List {
				require.False(t, seen[item.Id])
				seen[item.Id] = true
			}
		}
		_, err = db.Collection("asset_history").InsertOne(ctx, bson.M{"assetId": id.Hex(), "create_time": now.Add(time.Minute), "changes": "invalid"})
		require.NoError(t, err)
		_, err = logic.AssetHistoryV2(&types.AssetScanHistoryReq{AssetId: id.Hex(), FieldsOnly: true})
		require.Error(t, err)
	})

	t.Run("risk timeline on exact endpoint", func(t *testing.T) {
		id := primitive.NewObjectID()
		rows := []any{bson.M{"_id": id, "host": host, "port": 443, "status": "open", "create_time": now.Add(-time.Hour)},
			bson.M{"host": host, "port": 8443, "create_time": now}}
		for range 100 {
			rows = append(rows, bson.M{"host": host, "port": 443, "create_time": now})
		}
		_, err := db.Collection("vul").InsertMany(ctx, rows)
		require.NoError(t, err)
		v := s.GetVulModel()
		ids := []string{id.Hex()}
		_, err = v.MarkFixed(ctx, ids, "manual")
		require.NoError(t, err)
		_, err = v.MarkOpen(ctx, ids, "manual")
		require.NoError(t, err)
		_, err = v.MarkFixed(ctx, ids, "manual")
		require.NoError(t, err)
		logic := NewVulListLogic(ctx, s)
		req := &types.VulListReq{Page: 2, PageSize: 100, Host: host, Port: 443, Timeline: true}
		resp, err := logic.VulList(req)
		require.NoError(t, err)
		require.Equal(t, 101, resp.Total)
		require.Len(t, resp.List, 1)
		require.Len(t, resp.List[0].ResolutionEvents, 3)
		for i, status := range []string{"fixed", "open", "fixed"} {
			require.Equal(t, status, resp.List[0].ResolutionEvents[i].Status)
			require.NotEmpty(t, resp.List[0].ResolutionEvents[i].At)
		}
		req.Timeline = false
		resp, err = logic.VulList(req)
		require.NoError(t, err)
		require.Empty(t, resp.List[0].ResolutionEvents)
	})

	t.Run("certificate order and endpoint", func(t *testing.T) {
		rows := []any{bson.M{"host": host, "port": 443, "issuer": bson.M{"organization": "current-443"}, "update_time": now, "not_after": now.Add(-time.Hour)},
			bson.M{"host": host, "port": 8443, "issuer": bson.M{"organization": "current-8443"}, "update_time": now.Add(time.Minute), "not_after": now.AddDate(1, 0, 0)}}
		require.Equal(t, "unknown", inventoryTLSStatus(time.Time{}, now))
		for range 11 {
			rows = append(rows, bson.M{"host": host, "port": 443, "update_time": now.Add(-time.Hour), "not_after": now.AddDate(1, 0, 0)})
		}
		_, err := db.Collection("cert").InsertMany(ctx, rows)
		require.NoError(t, err)
		items := []types.AssetInventoryItem{{Host: host, Port: 443}, {Host: host, Port: 8443}}
		NewAssetInventoryLogic(ctx, s).attachInventoryTLSSummaries(items)
		logic := NewAssetTargetCertsLogic(ctx, s)
		for i, expected := range []string{"expired", "valid"} {
			item := items[i]
			require.NotNil(t, item.TLS)
			require.Equal(t, expected, item.TLS.Status)
			certs, err := logic.AssetTargetCerts(&types.AssetTargetCertsReq{Host: host, Port: item.Port, Page: 1, PageSize: 1})
			require.NoError(t, err)
			require.EqualValues(t, []int{12, 1}[i], certs.Total)
			require.Len(t, certs.List, 1)
			require.Equal(t, item.Port, certs.List[0].Port)
			require.Equal(t, "current-"+strconv.Itoa(item.Port), item.TLS.IssuerOrg)
			require.Equal(t, item.TLS.IssuerOrg, certs.List[0].IssuerOrg)
			require.Equal(t, item.TLS.Status, certs.List[0].Status)
			require.Equal(t, item.TLS.NotAfter, certs.List[0].NotAfter)
		}
		_, err = logic.AssetTargetCerts(&types.AssetTargetCertsReq{Host: host})
		require.Error(t, err)
		// A working lookup with no certificate differs from a failed lookup.
		review := NewAssetInventoryLogic(ctx, s)
		items = []types.AssetInventoryItem{{Host: "missing.example", Port: 443}, {Host: "missing.example", Port: 0}}
		review.attachInventoryTLSSummaries(items)
		require.Nil(t, items[0].TLS)
		_, err = db.Collection("cert").InsertOne(ctx, bson.M{"host": "missing.example", "port": 443, "not_after": "invalid"})
		require.NoError(t, err)
		review.attachInventoryTLSSummaries(items)
		require.NotNil(t, items[0].TLS)
		require.Equal(t, "unavailable", items[0].TLS.Status)
		require.Nil(t, items[1].TLS)
	})
}
