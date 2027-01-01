package task

import (
	"fmt"
	"testing"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Measure a 100-page review of 10,000 synthetic inventory rows, with no cache or job services.
func BenchmarkPlanInventoryReviewMongo(t *testing.B) {
	ctx, db, _ := openPlanRecordsMongo(t)
	org := primitive.NewObjectID()
	_, err := db.Collection("organization").InsertOne(ctx, bson.M{"_id": org, "name": "fixture", "status": model.StatusEnable})
	require.NoError(t, err)
	service := &svc.ServiceContext{MongoDB: db}
	service.GetAssetTargetMetaModel()
	a, b := make([]any, 10000), make([]any, 10000)
	for i := range a {
		host := fmt.Sprintf("r%05d.invalid", i)
		a[i] = bson.M{"host": host, "org_id": org.Hex()}
		b[i] = bson.M{"_id": "domain:" + host, "target_type": "domain", "target_value": host, "archived": false}
	}
	_, err = db.Collection("asset").InsertMany(ctx, a)
	require.NoError(t, err)
	_, err = db.Collection("asset_target_meta").InsertMany(ctx, b)
	require.NoError(t, err)
	l := logic.NewAssetTargetListLogic(ctx, service)
	t.Run("paged", func(t *testing.B) {
		for range t.N {
			for page := 1; page <= 100; page++ {
				res, err := l.AssetTargetList(&types.AssetTargetListReq{Page: page, PageSize: 100, OrgId: org.Hex()})
				require.NoError(t, err)
				require.Len(t, res.List, 100)
				require.EqualValues(t, 10000, res.Total)
			}
		}
	})
	t.Run("single", func(t *testing.B) {
		for range t.N {
			res, err := l.AssetTargetList(&types.AssetTargetListReq{Page: 1, PageSize: 100, OrgId: org.Hex(), ReviewTotal: 10000})
			require.NoError(t, err)
			require.Len(t, res.List, 100)
			require.EqualValues(t, 10000, res.Total)
			require.Len(t, res.ReviewedIDs, 10000)
		}
	})
}
