package logic

import (
	"context"
	"net"
	"regexp"
	"strings"
	"time"

	"cscan/api/internal/logic/common"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
)

// extractDomainFromAsset 从资产中提取域名，DomainList 与 DomainStat 共用。
// 回退顺序: Domain → Host → Authority（去端口），跳过 IP 地址。
func extractDomainFromAsset(asset *model.Asset) string {
	domain := asset.Domain
	if domain == "" {
		domain = asset.Host
	}
	if domain == "" {
		// Authority 格式为 "host:port"，需去除端口后再判断
		addr := asset.Authority
		if h, _, err := net.SplitHostPort(addr); err == nil {
			domain = h
		} else {
			domain = addr
		}
	}
	if domain == "" || common.IsIPAddress(domain) {
		return ""
	}
	return strings.ToLower(domain)
}

// 域名清单、工作台和资产统计共享来源条件，兼容没有 domain 字段的历史手工记录。
func inventoryDomainConditions() []bson.M {
	return model.DomainViewConditions()
}

type DomainLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewDomainLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DomainLogic {
	return &DomainLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// DomainList 域名列表 - 从资产中提取域名信息
func (l *DomainLogic) DomainList(req *types.DomainListReq) (*types.DomainListResp, error) {
	resp := &types.DomainListResp{Code: 0, List: []types.Domain{}}

	assetModel := l.svcCtx.GetAssetModel()

	// 构建查询条件
	baseCondition := inventoryDomainConditions()

	filter := bson.M{}

	// 优先使用通用 Query 关键字（当未指定 Domain/RootDomain/IP 时）
	if req.Query != "" && req.Domain == "" && req.RootDomain == "" && req.IP == "" {
		q := regexp.QuoteMeta(req.Query)
		filter["$and"] = []bson.M{
			{"$or": baseCondition},
			{"$or": []bson.M{
				{"domain": bson.M{"$regex": q, "$options": "i"}},
				{"host": bson.M{"$regex": q, "$options": "i"}},
				{"ip.ipv4.ip": bson.M{"$regex": q, "$options": "i"}},
			}},
		}
	} else if req.Domain != "" {
		filter["$and"] = []bson.M{
			{"$or": baseCondition},
			{"domain": bson.M{"$regex": regexp.QuoteMeta(req.Domain), "$options": "i"}},
		}
	} else if req.RootDomain != "" {
		escapedRoot := regexp.QuoteMeta(req.RootDomain)
		conditions := []bson.M{
			{"$or": baseCondition},
			{"$or": []bson.M{
				{"domain": bson.M{"$regex": "(^|\\.)" + escapedRoot + "$", "$options": "i"}},
				{"host": bson.M{"$regex": "(^|\\.)" + escapedRoot + "$", "$options": "i"}},
			}},
		}
		if q := strings.TrimSpace(req.Query); q != "" {
			qm := regexp.QuoteMeta(q)
			conditions = append(conditions, bson.M{"$or": []bson.M{
				{"domain": bson.M{"$regex": qm, "$options": "i"}},
				{"host": bson.M{"$regex": qm, "$options": "i"}},
				{"cname": bson.M{"$regex": qm, "$options": "i"}},
				{"ip.ipv4.ip": bson.M{"$regex": qm, "$options": "i"}},
			}})
		}
		if len(req.Labels) > 0 {
			conditions = append(conditions, bson.M{"labels": bson.M{"$in": req.Labels}})
		}
		filter["$and"] = conditions
	} else if req.IP != "" {
		filter["$and"] = []bson.M{
			{"$or": baseCondition},
			{"ip.ipv4.ip": bson.M{"$regex": regexp.QuoteMeta(req.IP), "$options": "i"}},
		}
	} else {
		filter["$or"] = baseCondition
	}

	if req.OrgId != "" {
		filter["org_id"] = req.OrgId
	}
	if len(req.Labels) > 0 && req.RootDomain == "" {
		appendBSONAndCondition(filter, bson.M{"labels": bson.M{"$in": req.Labels}})
	}
	if req.TargetId != "" {
		targetType, targetValue, err := model.DecodeTargetID(req.TargetId)
		if err != nil {
			return nil, err
		}
		appendBSONAndCondition(filter, bson.M{"host": hostFilterForTarget(targetType, targetValue)})
	}

	// 外部明细接口始终使用有界分页。
	req.Page, req.PageSize = normalizeListPage(req.Page, req.PageSize)
	resp.Page, resp.PageSize = req.Page, req.PageSize

	// 服务端聚合（$group by domain + $facet 分页），避免全量加载资产到内存
	aggResults, total, err := assetModel.AggregateDomains(l.ctx, filter, req.Page, req.PageSize)
	if err != nil {
		return &types.DomainListResp{Code: 500, Msg: "查询域名失败", List: []types.Domain{}}, nil
	}
	ids := make([]string, len(aggResults))
	for i := range aggResults {
		ids[i] = aggResults[i].OrgId
	}
	orgMap, err := common.LoadOrgMap(l.ctx, l.svcCtx, ids...)
	if err != nil {
		resp.Code, resp.Msg = xerr.ServerError, "组织信息查询失败"
		return resp, nil
	}

	// 转换为响应类型
	list := make([]types.Domain, 0, len(aggResults))
	for _, r := range aggResults {
		list = append(list, types.Domain{
			Id:         r.Id.Hex(),
			Domain:     r.Domain,
			RootDomain: common.GetRootDomain(r.Domain),
			IPs:        r.IPs,
			CName:      r.CName,
			Source:     r.Source,
			Labels:     r.Labels,
			OrgId:      r.OrgId,
			OrgName:    orgMap[r.OrgId],
			IsNew:      r.IsNew,
			CreateTime: r.CreateTime.Local().Format("2006-01-02 15:04:05"),
			UpdateTime: r.UpdateTime.Local().Format("2006-01-02 15:04:05"),
		})
	}

	resp.Total = total
	resp.List = list
	return resp, nil
}

// DomainStat 域名统计
// 优化点：原实现全表加载所有资产到内存只为 distinct 域名/根域名/解析数/新增数
// 现改用 FindWithSort+AssetListProjection 限制字段 + 整体结果走 60s 缓存
func (l *DomainLogic) DomainStat() (*types.DomainStatResp, error) {
	cacheKey := "domain_stat"
	cached, err := l.svcCtx.QueryCache.GetOrSetWithTTL(cacheKey, 60*time.Second, func() (interface{}, error) {
		resp := &types.DomainStatResp{Code: 0}

		seen := make(firstObservations)
		rootDomainSet := make(map[string]bool)
		resolved := make(map[string]bool)

		filter := model.DomainViewFilter(nil)
		assetModel := l.svcCtx.GetAssetModel()

		// 全量查询 + AssetAggProjection 瘦投影（FindWithSort 会被 NormalizePage 钳到 100 条导致漏统计）
		assets, err := assetModel.FindAllForAgg(l.ctx, filter)
		if err != nil {
			l.Logger.Errorf("DomainStat 查询资产失败: %T", err)
			return nil, err
		}

		for i := range assets {
			asset := &assets[i]
			domain := extractDomainFromAsset(asset)
			if domain == "" {
				continue
			}
			if _, exists := seen[domain]; !exists {
				rootDomainSet[common.GetRootDomain(domain)] = true
			}
			seen.record(domain, asset)
			if ip, _ := resolveAssetIP(asset.Ip, ""); ip != "" {
				resolved[domain] = true
			}
		}

		resp.Total = len(seen)
		resp.RootDomainCount = len(rootDomainSet)
		resp.ResolvedCount = len(resolved)
		resp.NewCount = seen.newCount(time.Now())
		return resp, nil
	})
	if r, ok := cached.(*types.DomainStatResp); err == nil && ok && r != nil {
		return r, nil
	}
	return &types.DomainStatResp{Code: 500}, nil
}

// DomainDelete 和 DomainBatchDelete 均按域名列表的分组删除，不匹配其他视图的记录。
func (l *DomainLogic) DomainDelete(req *types.DomainDeleteReq) (*types.BaseResp, error) {
	return l.deleteDomains([]string{req.Id}, req.OrgId), nil
}

func (l *DomainLogic) DomainBatchDelete(req *types.DomainBatchDeleteReq) (*types.BaseResp, error) {
	return l.deleteDomains(req.Ids, req.OrgId), nil
}

func (l *DomainLogic) deleteDomains(ids []string, orgID *string) *types.BaseResp {
	selected, ok := selectedObjectIDs(ids)
	if !ok {
		return &types.BaseResp{Code: 400, Msg: "域名ID无效"}
	}
	m := l.svcCtx.GetAssetModel()
	assets, err := m.FindDomainKeys(l.ctx, selected)
	if err != nil {
		l.Logger.Errorf("查询待删除域名失败: %T", err)
		return &types.BaseResp{Code: 500, Msg: "查询失败，未删除"}
	}
	if len(assets) != len(selected) {
		return &types.BaseResp{Code: 404, Msg: "部分域名不存在，未删除"}
	}

	names := make([]string, 0, len(assets))
	for _, asset := range assets {
		name := extractDomainFromAsset(&asset)
		if name == "" {
			return &types.BaseResp{Code: 404, Msg: "选择中包含非域名资产，未删除"}
		}
		names = append(names, name)
	}
	valid := bson.M{"$and": bson.A{
		groupFieldType("$category", "string"), groupFieldType("$source", "string"),
		groupFieldType("$domain", "string"), groupFieldType("$host", "string"), groupFieldType("$authority", "string"),
	}}
	filter, expected, failure := freezeAssetGroup(l.ctx, l.svcCtx, model.DomainViewFilter(names), valid, orgID, "域名")
	if failure != nil {
		return failure
	}
	// 使用与写入一致的条件核对选择集，防止其他视图的 ID 命中同名分组。
	matched, err := m.Count(l.ctx, bson.M{"$and": bson.A{filter, bson.M{"_id": bson.M{"$in": selected}}}})
	if err != nil {
		return &types.BaseResp{Code: 500, Msg: "核对域名范围失败，未删除"}
	}
	if matched != int64(len(selected)) {
		return &types.BaseResp{Code: 404, Msg: "部分记录不在所选域名分组中，未删除"}
	}
	return deleteReviewedAssets(l.ctx, l.svcCtx, filter, expected, "资产")
}
