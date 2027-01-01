package logic

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/xerr"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// 删除前先校验完整选择集，重复 ID 只计一次，避免坏值使批量操作悄悄变成部分删除。
func selectedObjectIDs(ids []string) ([]primitive.ObjectID, bool) {
	seen := make(map[primitive.ObjectID]bool, len(ids))
	selected := make([]primitive.ObjectID, 0, len(ids))
	for _, id := range ids {
		oid, err := primitive.ObjectIDFromHex(id)
		if err != nil || oid.IsZero() {
			return nil, false
		}
		if !seen[oid] {
			seen[oid] = true
			selected = append(selected, oid)
		}
	}
	return selected, len(selected) > 0
}

func deleteAssetSelection(ctx context.Context, s *svc.ServiceContext, ids []string, filter bson.M, name string) *types.BaseResp {
	selected, ok := selectedObjectIDs(ids)
	if !ok {
		return &types.BaseResp{Code: 400, Msg: name + "ID无效"}
	}
	filter["_id"] = bson.M{"$in": selected}
	return deleteReviewedAssets(ctx, s, filter, int64(len(selected)), name)
}

const pendingAssetHistory = "资产仍有待补历史，请核对写入结果后再删除"

// 原始回执在历史写入完成前只保存在资产上。旧记录允许缺失或显式空值，
// 其余类型（包括内容异常的数组）都不能当成已完成。
func assetHistoryReady() bson.M {
	empty := func(field string) bson.M {
		return bson.M{"$in": bson.A{bson.M{"$type": field}, bson.A{"missing", "null"}}}
	}
	return bson.M{"$and": bson.A{empty("$pending_import"), empty("$pending_observation"), empty("$pending_manual")}}
}

func deleteReviewedAssets(ctx context.Context, s *svc.ServiceContext, filter bson.M, expected int64, name string) *types.BaseResp {
	m := s.GetAssetModel()
	ready := assetHistoryReady()
	guarded := bson.M{"$and": bson.A{filter, bson.M{"$expr": ready}}}
	missing := func() *types.BaseResp {
		pending, err := m.Exists(ctx, bson.M{"$and": bson.A{filter, bson.M{"$expr": bson.M{"$not": bson.A{ready}}}}})
		if err != nil {
			return &types.BaseResp{Code: xerr.ServerError, Msg: "无法确认资产状态，请刷新后核对"}
		}
		if pending {
			return &types.BaseResp{Code: 409, Msg: pendingAssetHistory}
		}
		// 历史补写可能恰在删除与复查之间完成。保留原选择，不自动重试删除。
		found, err := m.Count(ctx, filter)
		if err != nil {
			return &types.BaseResp{Code: xerr.ServerError, Msg: "无法确认资产状态，请刷新后核对"}
		}
		if found == expected {
			return &types.BaseResp{Code: 409, Msg: "记录已变化，请刷新后核对"}
		}
		if expected > 1 {
			return &types.BaseResp{Code: xerr.NotFound, Msg: "部分" + name + "不存在，未删除"}
		}
		return &types.BaseResp{Code: xerr.NotFound, Msg: name + "不存在"}
	}
	if expected > 1 {
		found, err := m.Count(ctx, guarded)
		if err != nil {
			return &types.BaseResp{Code: 500, Msg: "查询失败，未删除"}
		}
		if found != expected {
			return missing()
		}
	}
	// 预检与写入之间仍可能有并发修改，写入条件应保留视图范围并核对实际影响行数。
	deleted, err := m.DeleteByFilter(ctx, guarded)
	// MongoDB 在执行命令前明确拒绝授权时未发生删除。其他写入错误可能丢失了回执。
	var command mongo.CommandError
	denied := errors.As(err, &command) && command.Code == 13 // Unauthorized
	if deleted > 0 || (err != nil && !denied) {
		invalidateAssetTargetCaches(s, "")
	}
	if err != nil {
		return &types.BaseResp{Code: 500, Msg: "删除失败，请刷新后核对"}
	}
	if deleted == 0 {
		return missing()
	}
	if deleted != expected {
		return &types.BaseResp{Code: 409, Msg: fmt.Sprintf("记录已变化，实际删除 %d 条，请刷新后核对", deleted)}
	}
	return &types.BaseResp{Code: 0, Msg: fmt.Sprintf("成功删除 %d 条%s", deleted, name)}
}

func siteAssetFilter() bson.M {
	return bson.M{"$or": []bson.M{
		{"is_http": true},
		{"title": bson.M{"$exists": true, "$ne": ""}},
		{"status": bson.M{"$exists": true, "$nin": []string{"", "0"}}},
		{"screenshot": bson.M{"$exists": true, "$ne": ""}},
	}}
}

// A normal Mongo equality also matches an array containing the organization.
// Only scalar IDs are valid. Older unassigned rows can omit the field.
func groupOwnerFilter(owner string) bson.M {
	equal := bson.M{"$eq": bson.A{"$org_id", bson.M{"$literal": owner}}}
	if owner == "" {
		absent := bson.M{"$in": bson.A{bson.M{"$type": "$org_id"}, bson.A{"missing", "null"}}}
		return bson.M{"$expr": bson.M{"$or": bson.A{equal, absent}}}
	}
	return bson.M{"org_id": owner, "$expr": equal}
}

// 查询条件可以匹配数组中的任意成员。按实际 BSON 类型复核分组字段，
// 同时保留旧记录中缺少的可选字段。
func groupFieldType(field, kind string) bson.M {
	return bson.M{"$in": bson.A{bson.M{"$type": field}, bson.A{kind, "null", "missing"}}}
}

func groupArrayType(field string, element, fallback bson.M) bson.M {
	valid := bson.M{"$map": bson.M{"input": field, "in": element}}
	return bson.M{"$cond": bson.A{
		bson.M{"$isArray": field}, bson.M{"$allElementsTrue": bson.A{valid}}, fallback,
	}}
}

// Read each ID and its organization together. Preserve the same view, scope
// and reviewed IDs in the selection checks and in the final write.
func freezeAssetGroup(ctx context.Context, s *svc.ServiceContext, view, valid bson.M, orgID *string, name string) (bson.M, int64, *types.BaseResp) {
	view = constrainTokenRows(ctx, view)
	filter := view
	if orgID != nil {
		filter = bson.M{"$and": bson.A{view, groupOwnerFilter(*orgID)}}
	}
	failure := &types.BaseResp{Code: xerr.ServerError, Msg: "核对" + name + "成员失败，未删除"}
	// 必须检查全部候选记录，不能在预读时过滤掉异常成员后只删除其余成员。
	opts := options.Find().SetProjection(bson.M{"_id": 1, "org_id": 1, "validGroup": valid})
	cur, err := s.MongoDB.Collection("asset").Find(ctx, filter, opts)
	if err != nil {
		return nil, 0, failure
	}
	defer cur.Close(ctx)
	var ids []primitive.ObjectID
	var owner string
	for cur.Next(ctx) {
		// Bound the ID list in the final BSON command. Never split a reviewed
		// selection into a sequence of independently committed batches.
		if len(ids) >= 200_000 {
			return nil, 0, &types.BaseResp{Code: 409, Msg: "分组成员过多，请缩小选择范围"}
		}
		id, ok := cur.Current.Lookup("_id").ObjectIDOK()
		if !ok || id.IsZero() {
			return nil, 0, &types.BaseResp{Code: 409, Msg: "包含无法识别的资产ID，未删除"}
		}
		if validGroup, ok := cur.Current.Lookup("validGroup").BooleanOK(); !ok || !validGroup {
			return nil, 0, &types.BaseResp{Code: 409, Msg: "资产分组信息异常，未删除"}
		}
		raw := cur.Current.Lookup("org_id")
		value, isString := raw.StringValueOK()
		if (!isString && raw.Type != 0 && raw.Type != bson.TypeNull) || strings.TrimSpace(value) != value {
			return nil, 0, &types.BaseResp{Code: 409, Msg: "资产组织信息异常，未删除"}
		}
		if len(ids) > 0 && owner != value || orgID != nil && *orgID != value {
			return nil, 0, &types.BaseResp{Code: 409, Msg: "所选资产跨组织，请指定组织后重新核对"}
		}
		owner = value
		ids = append(ids, id)
	}
	if cur.Err() != nil {
		return nil, 0, failure
	}
	if len(ids) == 0 {
		return nil, 0, &types.BaseResp{Code: xerr.NotFound, Msg: name + "不存在"}
	}
	return bson.M{"$and": bson.A{view, groupOwnerFilter(owner)}, "_id": bson.M{"$in": ids}, "$expr": valid}, int64(len(ids)), nil
}
