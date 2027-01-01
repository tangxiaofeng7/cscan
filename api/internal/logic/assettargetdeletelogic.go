package logic

import (
	"context"
	"errors"
	"maps"
	"net"
	"strings"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
)

type AssetTargetDeleteLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetTargetDeleteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetTargetDeleteLogic {
	return &AssetTargetDeleteLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// 归档、恢复和清理都需核对展示值。旧记录可能只有 ID，不能把编码后缀当成 IPv6 原地址。
func inventoryArchiveValue(kind model.AssetTargetType, value string, meta *model.AssetTargetMeta) (string, bool) {
	if meta.TargetType != "" || meta.TargetValue != "" {
		if meta.TargetType != string(kind) || model.EncodeTargetID(kind, meta.TargetValue) != meta.Id {
			return "", false
		}
		value = meta.TargetValue
	}
	if kind == model.AssetTargetTypeIP {
		return value, net.ParseIP(value) != nil
	}
	return value, !strings.Contains(value, ":") && net.ParseIP(value) == nil
}

// 归档始终保留元数据、历史记录与任务。可选清理仅处理直接归属的当前记录。
// 同一地址关联其他主机，或记录明确指向其他域时，保守保留这些可能共享的记录。
func inventoryCleanupFilters(kind model.AssetTargetType, value string) (bson.M, bson.M) {
	host := hostFilterForTarget(kind, value)
	direct := bson.M{"host": host}
	linked := bson.M{"domain": host}
	if kind == model.AssetTargetTypeIP {
		linked = bson.M{"$or": bson.A{bson.M{"ip.ipv4.ip": value}, bson.M{"ip.ipv6.ip": value}}}
	}
	// 普通等值和正则条件也匹配数组成员。归属不明确的记录只计入共享范围。
	own := bson.M{
		"host": host,
		"$expr": bson.M{"$and": bson.A{
			bson.M{"$eq": bson.A{bson.M{"$type": "$host"}, "string"}},
			bson.M{"$in": bson.A{bson.M{"$type": "$domain"}, bson.A{"string", "null", "missing"}}},
		}},
		"$or": bson.A{
			bson.M{"domain": bson.M{"$in": bson.A{"", nil}}},
			bson.M{"domain": host},
		},
	}
	shared := bson.M{"$or": bson.A{linked, direct}, "$nor": bson.A{own}}
	return own, shared
}

func (l *AssetTargetDeleteLogic) AssetTargetDelete(req *types.AssetTargetDeleteReq) (*types.AssetTargetDeleteResp, error) {
	id := req.TargetId
	kind, value, err := model.DecodeTargetID(id)
	resp := &types.AssetTargetDeleteResp{Results: map[string]types.InventoryCleanupResult{}}
	reject := func(code int, msg string) (*types.AssetTargetDeleteResp, error) {
		resp.Code, resp.Msg = code, msg
		return resp, nil
	}
	if err != nil || id != strings.TrimSpace(id) || req.Preview == req.Confirm || (req.Restore && req.DeleteAssets) {
		return reject(400, "请重新核对操作范围并确认")
	}
	metaModel := l.svcCtx.GetAssetTargetMetaModel()
	meta, err := metaModel.FindByID(l.ctx, id)
	if err != nil {
		return reject(500, "读取目标失败")
	}
	if meta == nil {
		return reject(404, "目标不存在")
	}
	if meta.Archived != req.Restore {
		return reject(409, "目标归档状态已改变，请刷新")
	}
	value, ok := inventoryArchiveValue(kind, value, meta)
	if !ok || meta.Id != id {
		return reject(409, "目标标识与原始记录不一致，已停止操作")
	}
	if req.DeleteAssets {
		if req.Confirm && len(req.PreviewID) != 64 {
			return reject(409, "请先预览永久清理范围")
		}
		own, shared := inventoryCleanupFilters(kind, value)
		review := newInventoryReview(id)
		names := []string{"asset", "vul", "dirscan_result", "jsfinder"}
		expected := map[string]int64{}
		for _, name := range names {
			coll := l.svcCtx.MongoDB.Collection(name)
			count, err := review.read(l.ctx, coll, own, req.Confirm)
			if err != nil {
				resp.Results[name] = types.InventoryCleanupResult{State: "failed"}
				return reject(500, "清理范围查询失败")
			}
			if name == "asset" && review.pendingHistory {
				resp.Reason = "history_pending"
				return reject(409, pendingAssetHistory)
			}
			if name == "vul" {
				resp.RetainedEvents = review.retainedEvents
			}
			kept, err := review.read(l.ctx, coll, shared, false)
			if err != nil {
				resp.Results[name] = types.InventoryCleanupResult{State: "failed"}
				return reject(500, "共享记录核对失败")
			}
			resp.SharedCount += kept
			expected[name] = count
			if req.Preview {
				resp.Results[name] = types.InventoryCleanupResult{State: "pending", Count: count}
			}
		}
		expected["shared"] = resp.SharedCount
		if req.Preview {
			resp.PreviewID = review.previewID()
			return resp, nil
		}
		if !maps.Equal(req.Expected, expected) || req.PreviewID != review.previewID() {
			return reject(409, "清理范围发生变化，请重新预览")
		}
		defer invalidateAssetTargetCaches(l.svcCtx, id)
		for _, name := range names {
			deleted, err := review.remove(l.ctx, l.svcCtx.MongoDB.Collection(name), own)
			if name == "asset" {
				resp.DeletedCount = deleted
			}
			if err != nil || deleted != expected[name] {
				state := "unconfirmed"
				if errors.Is(err, errInventoryChanged) || err == nil {
					state = "failed"
				}
				l.Errorf("inventory cleanup %s: %T", name, err)
				resp.Results[name] = types.InventoryCleanupResult{State: state, Count: deleted}
				return reject(409, "清理未全部完成，目标未归档，请重新核对")
			}
			resp.Results[name] = types.InventoryCleanupResult{State: "success", Count: deleted}
		}
	} else if req.Confirm {
		// 写入回执丢失时归档状态也可能已经变化。
		defer invalidateAssetTargetCaches(l.svcCtx, id)
	}
	if req.Preview {
		return resp, nil
	}
	if err := metaModel.SetArchived(l.ctx, meta, !req.Restore); err != nil {
		resp.Results["target"] = types.InventoryCleanupResult{State: "unconfirmed"}
		return reject(409, "目标状态未确认，请刷新后重新核对")
	}
	resp.Results["target"] = types.InventoryCleanupResult{State: "success", Count: 1}
	return resp, nil
}
