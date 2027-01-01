package logic

import (
	"context"
	"encoding/base64"
	"sort"
	"strings"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
)

type IconListLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewIconListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *IconListLogic {
	return &IconListLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *IconListLogic) IconList(req *types.IconListReq) (*types.IconListResp, error) {
	stats, err := l.aggregateIconStats()
	if err != nil {
		return nil, err
	}

	// 第一阶段：用 stat 数据（已含 count/iconData）做关键词过滤 + 分页
	// 不需要查 asset 即可得到 total 和当前页 icon hash 列表
	keyword := strings.TrimSpace(req.IconHash)
	filtered := make([]model.IconHashStatResult, 0, len(stats))
	for _, stat := range stats {
		if keyword != "" && !strings.Contains(strings.ToLower(stat.IconHash), strings.ToLower(keyword)) {
			continue
		}
		filtered = append(filtered, stat)
	}

	total := int64(len(filtered))
	pageStats := pageSlice(filtered, req.Page, req.PageSize)

	if len(pageStats) == 0 {
		return &types.IconListResp{Code: 0, Msg: "success", Total: total, List: []types.IconItem{}}, nil
	}

	// 第二阶段：仅对当前页的 icon 用 $in 批量查询资产（N+1 → 1 次批量查询）
	// 每个 icon 取最多 20 条资产，用于展示 host 列表/iconHashFile/screenshot/createTime/updateTime
	pageHashes := make([]string, 0, len(pageStats))
	for _, s := range pageStats {
		pageHashes = append(pageHashes, s.IconHash)
	}
	assetsByHash, err := l.findIconAssetsBatch(pageHashes)
	if err != nil {
		return nil, err
	}

	list := make([]types.IconItem, 0, len(pageStats))
	for _, stat := range pageStats {
		// stat.IconData 是 []byte，pickIconPresentation 需要 base64 字符串
		iconDataStr := ""
		if len(stat.IconData) > 0 {
			iconDataStr = base64.StdEncoding.EncodeToString(stat.IconData)
		}
		item, ok := l.pickIconPresentation(stat.IconHash, iconDataStr, assetsByHash[stat.IconHash])
		if !ok {
			continue
		}
		list = append(list, item)
	}

	return &types.IconListResp{Code: 0, Msg: "success", Total: total, List: list}, nil
}

func (l *IconListLogic) pickIconPresentation(iconHash, iconDataFromStat string, assets []model.Asset) (types.IconItem, bool) {
	assetNames := make([]string, 0, len(assets))
	seenHosts := make(map[string]struct{})
	iconHashFile := ""
	iconData := iconDataFromStat
	screenshot := ""
	var earliestCreate time.Time
	var latestUpdate time.Time

	for _, asset := range assets {
		if _, exists := seenHosts[asset.Host]; exists {
			continue
		}
		seenHosts[asset.Host] = struct{}{}
		assetNames = append(assetNames, asset.Host)
		if iconHashFile == "" && asset.IconHashFile != "" {
			iconHashFile = asset.IconHashFile
		}
		if iconData == "" && len(asset.IconHashBytes) > 0 {
			iconData = base64.StdEncoding.EncodeToString(asset.IconHashBytes)
		}
		if screenshot == "" && asset.Screenshot != "" {
			screenshot = asset.Screenshot
		}
		if !asset.CreateTime.IsZero() && (earliestCreate.IsZero() || asset.CreateTime.Before(earliestCreate)) {
			earliestCreate = asset.CreateTime
		}
		if !asset.UpdateTime.IsZero() && (latestUpdate.IsZero() || asset.UpdateTime.After(latestUpdate)) {
			latestUpdate = asset.UpdateTime
		}
	}

	if iconData == "" {
		return types.IconItem{}, false
	}

	item := types.IconItem{
		Id:           iconHash,
		IconHash:     iconHash,
		IconHashFile: iconHashFile,
		IconData:     iconData,
		Screenshot:   screenshot,
		Assets:       assetNames,
	}
	if !earliestCreate.IsZero() {
		item.CreateTime = earliestCreate.Format("2006-01-02 15:04:05")
	}
	if !latestUpdate.IsZero() {
		item.UpdateTime = latestUpdate.Format("2006-01-02 15:04:05")
	}
	return item, true
}

func (l *IconListLogic) IconStat() (*types.IconStatResp, error) {
	stats, err := l.aggregateIconStats()
	if err != nil {
		return nil, err
	}

	newCount, err := l.countNewIconAssets()
	if err != nil {
		return nil, err
	}

	return &types.IconStatResp{Code: 0, Msg: "success", Total: len(stats), NewCount: int(newCount)}, nil
}

func (l *IconListLogic) aggregateIconStats() ([]model.IconHashStatResult, error) {
	cacheKey := "icon_stats"
	cached, err := l.svcCtx.QueryCache.GetOrSetWithTTL(cacheKey, 60*time.Second, func() (interface{}, error) {
		stats, err := l.svcCtx.GetAssetModel().AggregateIconHash(l.ctx, 1000)
		if err != nil {
			return nil, err
		}
		sort.Slice(stats, func(i, j int) bool {
			if stats[i].Count == stats[j].Count {
				return stats[i].IconHash < stats[j].IconHash
			}
			return stats[i].Count > stats[j].Count
		})
		return stats, nil
	})
	if err != nil {
		return nil, err
	}
	if results, ok := cached.([]model.IconHashStatResult); ok {
		return results, nil
	}
	return nil, nil
}

// findIconAssetsBatch 批量查询多个 icon hash 对应的资产（替代 N+1 的 findIconAssets）
// 一次 $in 查询所有 hash，再按 hash 分组，每个 hash 最多保留 20 条最新资产
// 优化点：用 FindWithSort 走 AssetListProjection，排除 body/header/cert/banner 等大字段
// （只需要 host/iconHashFile/screenshot/createTime/updateTime/iconHashBytes）
func (l *IconListLogic) findIconAssetsBatch(iconHashes []string) (map[string][]model.Asset, error) {
	if len(iconHashes) == 0 {
		return make(map[string][]model.Asset), nil
	}
	result := make(map[string][]model.Asset, len(iconHashes))

	// 一次 $in 查询所有 hash；用 sort + 限制总量避免拉过多
	// 单个 hash 最多需要 20 条，N 个 hash 最多 N*20 条
	limit := int64(len(iconHashes) * 20)
	filter := bson.M{"icon_hash": bson.M{"$in": iconHashes}}

	// 用 FindWithOffset 走 AssetScreenshotProjection（保留 screenshot/icon_hash_bytes，排除 cert/banner）
	// 不用 FindWithSort（AssetListProjection 排除 screenshot/icon_hash_bytes，pickIconPresentation 需要这两个字段）
	assets, err := l.svcCtx.GetAssetModel().FindWithOffset(l.ctx, filter, 0, limit, "-update_time")
	if err != nil {
		return nil, err
	}
	for _, asset := range assets {
		if asset.IconHash == "" {
			continue
		}
		result[asset.IconHash] = append(result[asset.IconHash], asset)
	}

	// 每个 hash 最多保留 20 条，并按 updateTime 降序
	for hash, assets := range result {
		sort.Slice(assets, func(i, j int) bool {
			return assets[i].UpdateTime.After(assets[j].UpdateTime)
		})
		if len(assets) > 20 {
			assets = assets[:20]
		}
		result[hash] = assets
	}
	return result, nil
}

func (l *IconListLogic) countNewIconAssets() (int64, error) {
	return l.svcCtx.GetAssetModel().Count(l.ctx, bson.M{"icon_hash": bson.M{"$exists": true, "$ne": ""}, "new": true})
}

func (l *IconListLogic) IconBatchDelete(req *types.IconBatchDeleteReq) (*types.BaseResp, error) {
	if len(req.Ids) == 0 {
		return &types.BaseResp{Code: 400, Msg: "请选择要删除的Icon"}, nil
	}

	return deleteInventoryCategories(l.ctx, l.svcCtx, "icon_hash", req.Ids, req.OrgId)
}
