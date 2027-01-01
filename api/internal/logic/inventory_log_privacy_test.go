package logic

import (
	"bytes"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/cache"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

// A server diagnostic may echo document contents. Keep the failed operation
// and error type, without logging that diagnostic or request identifiers.
func TestInventoryLogPrivacy(t *testing.T) {
	const detail = "synthetic-private-inventory-value"
	const host = "private-inventory.invalid"
	const target = "domain:" + host
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name, command, context string
	}{
		{"label-read", "find", "[AssetLabels] read"},
		{"label-write", "update", "[AssetLabels] write"},
		{"label-history", "insert", "[AssetLabels] insert history"},
		{"detail", "find", "[AssetDetail] FindById"},
		{"inventory", "aggregate", "[AssetInventory] AggregateInventoryPaged"},
		{"inventory-tls", "find", "[AssetInventory]"},
		{"filter-options", "distinct", "AssetFilterOptions"},
		{"media", "find", "[AssetMedia] Find"},
		{"assets-count", "aggregate", "[AssetTargetAssets] Count"},
		{"assets-list", "find", "[AssetTargetAssets] Find"},
		{"certs-count", "aggregate", "[AssetTargetCerts] Count"},
		{"certs-list", "find", "[AssetTargetCerts] Find"},
		{"groups", "aggregate", "[AssetTargetGroups] aggregate"},
		{"sync-read", "aggregate", "[AssetTargetList] syncTargetsFromAssets"},
		{"sync-write", "update", "[AssetTargetList] sync upsert"},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx := mt.Context()
			s := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
			defer s.QueryCache.Stop()
			// Prime the two index initializers before injecting the command error.
			mt.AddMockResponses(mtest.CreateSuccessResponse(), mtest.CreateSuccessResponse())
			s.GetAssetModel()
			meta := s.GetAssetTargetMetaModel()
			mt.ClearEvents()
			mt.ClearMockResponses()

			var logs bytes.Buffer
			previous := logx.Reset()
			defer logx.SetWriter(previous)
			logx.SetWriter(logx.NewWriter(&logs))

			id := primitive.NewObjectID()
			switch tc.name {
			case "label-write", "label-history", "sync-write":
				mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".asset", mtest.FirstBatch,
					bson.D{{Key: "_id", Value: id}, {Key: "host", Value: host}}))
				if tc.name == "label-history" {
					mt.AddMockResponses(mtest.CreateSuccessResponse(
						bson.E{Key: "n", Value: int32(1)}, bson.E{Key: "nModified", Value: int32(1)}))
				}
			case "assets-list", "certs-list":
				collection := "asset"
				if tc.name == "certs-list" {
					collection = "cert"
				}
				mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+"."+collection, mtest.FirstBatch,
					bson.D{{Key: "n", Value: int32(1)}}))
			}
			mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: detail}))

			switch tc.name {
			case "label-read", "label-write", "label-history":
				res, err := NewAssetAddLabelLogic(ctx, s).AssetAddLabel(&types.AssetAddLabelReq{Id: id.Hex(), Label: "sample"})
				require.NoError(mt, err)
				require.Equal(mt, 500, res.Code)
				require.NotContains(mt, res.Msg, detail)
			case "detail":
				res, err := NewAssetDetailLogic(ctx, s).AssetDetail(&types.AssetDetailReq{Id: id.Hex()})
				require.NoError(mt, err)
				require.Equal(mt, &types.AssetDetailResp{Code: 500, Msg: "查询失败"}, res)
			case "inventory":
				res, err := NewAssetInventoryLogic(ctx, s).AssetInventory(&types.AssetInventoryReq{TargetId: target})
				require.NoError(mt, err)
				require.Equal(mt, &types.AssetInventoryResp{Code: 500, Msg: "查询失败"}, res)
			case "inventory-tls":
				items := []types.AssetInventoryItem{{Host: host, Port: 443}}
				NewAssetInventoryLogic(ctx, s).attachInventoryTLSSummaries(items)
				require.Equal(mt, &types.AssetInventoryTLSSummary{Status: "unavailable"}, items[0].TLS)
			case "filter-options":
				res, err := NewAssetFilterOptionsLogic(ctx, s).AssetFilterOptions(&types.AssetFilterOptionsReq{TargetId: target})
				require.NoError(mt, err)
				require.Equal(mt, &types.AssetFilterOptionsResp{Code: 500, Msg: "查询失败"}, res)
			case "media":
				_, err := NewAssetMediaLogic(ctx, s).AssetMedia(&types.AssetMediaReq{Ids: []string{id.Hex()}})
				require.Equal(mt, xerr.NewServerError(""), err)
			case "assets-count", "assets-list":
				_, err := NewAssetTargetAssetsLogic(ctx, s).AssetTargetAssets(&types.AssetTargetAssetsReq{TargetId: target})
				require.Equal(mt, xerr.NewServerError(""), err)
			case "certs-count", "certs-list":
				_, err := NewAssetTargetCertsLogic(ctx, s).AssetTargetCerts(&types.AssetTargetCertsReq{TargetId: target})
				require.Equal(mt, xerr.NewServerError(""), err)
			case "groups":
				_, err := NewAssetTargetGroupsLogic(ctx, s).AssetTargetGroups(&types.AssetTargetGroupsReq{TargetId: target, GroupBy: "host"})
				require.Equal(mt, xerr.NewServerError(""), err)
			case "sync-read", "sync-write":
				require.Zero(mt, NewAssetTargetListLogic(ctx, s).syncTargetsFromAssets(meta))
			}
			events := mt.GetAllStartedEvents()
			require.NotEmpty(mt, events)
			require.Equal(mt, tc.command, events[len(events)-1].CommandName)
			got := logs.String()
			require.Contains(mt, got, tc.context)
			require.NotContains(mt, got, detail)
			require.NotContains(mt, got, host)
			require.NotContains(mt, got, id.Hex())
			require.NotContains(mt, got, "groupBy=")
			require.Contains(mt, got, "mongo.CommandError")
		})
	}
}
