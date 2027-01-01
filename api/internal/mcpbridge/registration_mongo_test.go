package mcpbridge

import (
	"context"
	"os"
	"testing"
	"time"

	"cscan/api/internal/logic"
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

func TestRegisteredInventoryObservationsMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().SetHosts([]string{"127.0.0.1:" + port}).SetDirect(true))
	require.NoError(t, err)
	db := client.Database("cscan_test_catalog_" + primitive.NewObjectID().Hex())
	t.Cleanup(func() {
		ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := db.Drop(ctx); err != nil {
			t.Error(err)
		}
		if err := client.Disconnect(ctx); err != nil {
			t.Error(err)
		}
	})
	org := model.Organization{Id: primitive.NewObjectID(), Name: "Fixture", BusinessApps: []string{"Portal"}, Status: model.StatusEnable}
	admin, task := primitive.NewObjectID(), primitive.NewObjectID()
	ctx = context.WithValue(ctx, middleware.UserIdKey, admin.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleAdmin)
	ctx = context.WithValue(ctx, identityKey{}, identity{organizations: []model.Organization{org}})
	s := &svc.ServiceContext{MongoDB: db, UserModel: model.NewUserModel(db), OrganizationModel: model.NewOrganizationModel(db), QueryCache: cache.NewLocalCache(time.Minute)}
	defer s.QueryCache.Stop()
	for name, doc := range map[string]any{
		"organization":       org,
		model.UserCollection: model.User{Id: admin, Role: model.RoleAdmin, Status: model.StatusEnable},
		"maintask":           model.MainTask{Id: task, OrgId: org.Id.Hex(), Name: "inventory"},
	} {
		_, err := db.Collection(name).InsertOne(ctx, doc)
		require.NoError(t, err)
	}
	data := &types.AssetImportReq{
		OrgId: org.Id.Hex(), TaskId: task.Hex(), BusinessApp: "Portal",
		Targets:         []string{"https://a.example.org", "https://b.example.org", "http://203.0.113.13"},
		AddressBindings: []types.AssetAddressBinding{{Target: "https://a.example.org", IP: "203.0.113.11"}, {Target: "https://b.example.org", IP: "203.0.113.12"}},
	}
	importer := logic.NewAssetImportLogic(ctx, s)
	created, err := importer.AssetImport(data)
	require.NoError(t, err)
	require.Equal(t, 3, created.NewCount, created.Msg)
	// A legacy registration kept its selected business task in taskId.
	_, err = db.Collection("asset").UpdateOne(ctx, bson.M{"host": "b.example.org"}, bson.M{"$unset": bson.M{"business_task_id": ""}, "$set": bson.M{"taskId": task.Hex()}})
	require.NoError(t, err)
	reader := service{db: db}
	local := localInventoryTransport()
	t.Logf("isolated inventory transport: %t", local)
	if os.Getenv("CSCAN_TEST_REQUIRE_ISOLATION") == "1" {
		require.True(t, local, "expected an isolated network for list and detail assertions")
	}
	var initial disclosure
	check := func(stage string) {
		t.Helper()
		for _, filter := range []map[string][]string{{"project": {org.Id.Hex()}}, {"task": {label("inventory", task.Hex())}}} {
			for kind, want := range map[string]int{"asset": 3, "app": 1, "subdomain": 2, "RootDomain": 1, "IPAsset": 3} {
				count, _, err := reader.countAssets(ctx, countQuery{Kind: kind, Filter: filter})
				require.NoError(t, err, stage)
				require.Equal(t, want, count.Total, stage+" "+kind)
			}
			owner, selected, err := reader.selection(ctx, filter)
			require.NoError(t, err)
			view, err := reader.reconcile(ctx, owner, selected)
			require.NoError(t, err)
			if initial.orgID == "" {
				initial = view
			}
			require.Equal(t, initial, view, stage)
			list, _, err := reader.listAssets(ctx, assetQuery{Kind: "asset", Filter: filter})
			if local {
				require.NoError(t, err)
				require.Equal(t, initial.services, list.List)
			} else {
				require.ErrorIs(t, err, denied)
			}
			for _, item := range initial.services {
				detail, _, err := reader.assetDetail(ctx, detailQuery{Kind: "asset", ID: item["sourceId"].(string)})
				if local {
					require.NoError(t, err)
					require.Equal(t, item, detail)
				} else {
					require.ErrorIs(t, err, denied)
				}
			}
		}
	}
	check("registered")
	writer := model.NewAssetWriteService(db)
	for _, stage := range []string{"first", "repeat"} {
		current := primitive.NewObjectID().Hex()
		result, err := writer.SaveAssets(ctx, current, primitive.NewObjectID().Hex(), []*model.ScannerAsset{
			{Host: "a.example.org", Authority: "a.example.org:443", Port: 443, Service: "other", Title: stage, IPV4: []model.ScannerIPInfo{{IP: "203.0.113.73"}}},
			{Host: "b.example.org", Authority: "b.example.org:443", Port: 443, Service: "http", Title: stage},
			{Host: "new.example.org", Authority: "new.example.org:443", Port: 443, Service: "https", Title: stage, Source: "import"},
		})
		require.NoError(t, err)
		require.Zero(t, result.FailedWrites)
		newRow, err := s.GetAssetModel().FindByHostPort(ctx, "new.example.org", 443)
		require.NoError(t, err)
		require.Equal(t, "scan", newRow.Source)
		check(stage)
		for _, host := range []string{"a.example.org", "b.example.org"} {
			row, err := s.GetAssetModel().FindByHostPort(ctx, host, 443)
			require.NoError(t, err)
			require.Equal(t, current, row.TaskId)
			require.Equal(t, stage, row.Title)
			require.True(t, row.IsHTTP)
			require.NotNil(t, row.BusinessTaskID)
			require.Equal(t, task.Hex(), *row.BusinessTaskID)
		}
	}
	outcome, err := model.NewOnlineAssetStore(db).Insert(ctx, &model.Asset{Host: "a.example.org", Port: 443, Source: "onlineapi"}, "")
	require.NoError(t, err)
	require.Equal(t, model.OnlineAssetSkipped, outcome)
	check("online")
	repeat, err := importer.AssetImport(data)
	require.NoError(t, err)
	require.Equal(t, 3, repeat.SkipCount)
	check("reimport")
	parent := model.EncodeTargetID(model.ResolveAssetTarget("a.example.org", ""))
	for _, archived := range []bool{true, false} {
		res, err := db.Collection("asset_target_meta").UpdateByID(ctx, parent, bson.M{"$set": bson.M{"archived": archived}})
		require.NoError(t, err)
		require.Equal(t, int64(1), res.MatchedCount)
		if archived {
			current, err := reader.reconcile(ctx, org, task.Hex())
			require.NoError(t, err)
			require.Len(t, current.services, 1)
		} else {
			check("restored")
		}
	}
}
