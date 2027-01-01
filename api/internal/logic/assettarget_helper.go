package logic

import (
	"context"
	"fmt"
	"strings"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/xerr"

	"go.mongodb.org/mongo-driver/bson"
)

// InvalidateInventoryQueries drops both global and scoped summaries as well
// as in-flight reads. A record ID alone cannot identify every cached scope.
func InvalidateInventoryQueries(svcCtx *svc.ServiceContext) {
	if svcCtx.QueryCache != nil {
		svcCtx.QueryCache.Clear()
	}
}

func invalidateAssetTargetCaches(svcCtx *svc.ServiceContext, _ string) {
	InvalidateInventoryQueries(svcCtx)
}

func deleteInventoryCategories(ctx context.Context, s *svc.ServiceContext, field string, ids []string, orgID *string) (*types.BaseResp, error) {
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return &types.BaseResp{Code: xerr.ParamError, Msg: "分类不能为空"}, nil
		}
		wanted[id] = true
	}
	valid := bson.M{"$eq": bson.A{bson.M{"$type": "$" + field}, "string"}}
	if field == "app" {
		// 应用允许多个字符串分类，也兼容历史单值。图标只能有一个哈希。
		element := bson.M{"$eq": bson.A{bson.M{"$type": "$$this"}, "string"}}
		valid = groupArrayType("$app", element, valid)
	}
	filter, expected, failure := freezeAssetGroup(ctx, s, bson.M{field: bson.M{"$in": ids}}, valid, orgID, "分类")
	if failure != nil {
		return failure, nil
	}
	assets := s.GetAssetModel()
	// Check the entire selection before removing any records. An asset can
	// belong to several categories, so the deleted row count is not sufficient.
	if len(wanted) > 1 {
		values, err := assets.Distinct(ctx, field, filter)
		if err != nil {
			return &types.BaseResp{Code: xerr.ServerError, Msg: "核对分类失败，未删除"}, nil
		}
		for _, value := range values {
			if key, ok := value.(string); ok {
				delete(wanted, key)
			}
		}
		if len(wanted) != 0 {
			return &types.BaseResp{Code: xerr.NotFound, Msg: fmt.Sprintf("%d 个分类已不存在，未删除资产", len(wanted))}, nil
		}
	}
	return deleteReviewedAssets(ctx, s, filter, expected, "资产"), nil
}
