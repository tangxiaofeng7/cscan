package logic

import (
	"context"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type IPLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewIPLogic(ctx context.Context, svcCtx *svc.ServiceContext) *IPLogic {
	return &IPLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// ipOrganizationIDs 只核对本页已有的候选归属，跳过缺失、冲突和无效 ID。
func ipOrganizationIDs(rows []model.IPAggResult) []primitive.ObjectID {
	seen := make(map[primitive.ObjectID]bool)
	var ids []primitive.ObjectID
	for _, row := range rows {
		id, err := primitive.ObjectIDFromHex(row.OrgId)
		if err != nil || id.IsZero() || id.Hex() != row.OrgId || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

// IPList IP列表 - 从资产中聚合IP信息
// 显示所有有IP的资产，按IP聚合端口和域名信息
func (l *IPLogic) IPList(req *types.IPListReq) (*types.IPListResp, error) {
	resp := &types.IPListResp{Code: 0, List: []types.IPAsset{}}

	assetModel := l.svcCtx.GetAssetModel()

	// 构建查询条件
	filter := bson.M{}
	conditions := []bson.M{}

	// 最上方筛选 (Query)
	if req.Query != "" {
		q := regexp.QuoteMeta(req.Query)
		conditions = append(conditions, bson.M{
			"$or": []bson.M{
				{"host": bson.M{"$regex": q, "$options": "i"}},
				{"ip.ipv4.ip": bson.M{"$regex": q, "$options": "i"}},
				{"ip.ipv6.ip": bson.M{"$regex": q, "$options": "i"}},
			},
		})
	}

	// IP搜索
	if req.IP != "" {
		ipQuery := regexp.QuoteMeta(req.IP)
		conditions = append(conditions, bson.M{
			"$or": []bson.M{
				{"host": bson.M{"$regex": ipQuery, "$options": "i"}},
				{"ip.ipv4.ip": bson.M{"$regex": ipQuery, "$options": "i"}},
				{"ip.ipv6.ip": bson.M{"$regex": ipQuery, "$options": "i"}},
			},
		})
	}
	// 端口搜索
	if req.Port != "" {
		if port, err := strconv.Atoi(req.Port); err == nil {
			conditions = append(conditions, bson.M{"port": port})
		}
	}
	// 服务搜索
	if req.Service != "" {
		conditions = append(conditions, bson.M{"service": bson.M{"$regex": regexp.QuoteMeta(req.Service), "$options": "i"}})
	}
	// 位置搜索
	if req.Location != "" {
		location := bson.M{"$regex": regexp.QuoteMeta(req.Location), "$options": "i"}
		conditions = append(conditions, bson.M{"$or": bson.A{bson.M{"ip.ipv4.location": location}, bson.M{"ip.ipv6.location": location}}})
	}
	// 组织
	if req.OrgId != "" {
		conditions = append(conditions, bson.M{"org_id": req.OrgId})
	}

	if len(conditions) > 0 {
		filter["$and"] = conditions
	}

	// 分页参数
	req.Page, req.PageSize = normalizeListPage(req.Page, req.PageSize)

	// 服务端聚合（$group by IP + $facet 分页），避免全量加载资产到内存
	aggResults, total, err := assetModel.AggregateIPs(l.ctx, filter, req.IP, req.Page, req.PageSize)
	if err != nil {
		l.Logger.Errorf("[IPList] 聚合查询失败: %T", err)
		resp.Code, resp.Msg = 500, "IP 归属查询失败"
		return resp, nil
	}

	// 直接核对启用状态，不使用包含已停用组织的全局名称缓存。
	orgMap := make(map[string]string)
	if ids := ipOrganizationIDs(aggResults); len(ids) > 0 {
		orgs, err := l.svcCtx.OrganizationModel.Find(l.ctx, bson.M{
			"_id": bson.M{"$in": ids}, "status": model.StatusEnable,
		}, 0, 0)
		if err != nil {
			l.Logger.Errorf("[IPList] 核对组织失败: %T", err)
			resp.Code, resp.Msg = 500, "组织信息查询失败"
			return resp, nil
		} else {
			for _, org := range orgs {
				orgMap[org.Id.Hex()] = strings.TrimSpace(org.Name)
			}
		}
	}

	// 转换为响应类型
	list := make([]types.IPAsset, 0, len(aggResults))
	for _, r := range aggResults {
		ports := make([]types.PortInfo, 0, len(r.Ports))
		for _, p := range r.Ports {
			ports = append(ports, types.PortInfo{Port: p.Port, Service: p.Service})
		}
		orgName := orgMap[r.OrgId]
		if orgName == "" {
			r.OrgId = ""
		}
		list = append(list, types.IPAsset{
			Id:          r.Id.Hex(),
			IP:          r.IP,
			Location:    r.Location,
			Ports:       ports,
			Domains:     r.Domains,
			DomainCount: len(r.Domains),
			OrgId:       r.OrgId,
			OrgName:     orgName,
			CreateTime:  r.CreateTime.Local().Format("2006-01-02 15:04:05"),
			UpdateTime:  r.UpdateTime.Local().Format("2006-01-02 15:04:05"),
			IsNew:       r.IsNew,
		})
	}

	resp.Total = total
	resp.List = list
	return resp, nil
}

// IPStat IP统计
// 优化点：原实现全表加载所有资产到内存只为 distinct IP/port/service/newIPs，且每个 ws 一次全表 scan
// 现改用：
//  1. DB 端 distinct 命令替代内存 distinct（port/service 直接 distinct 字段）
//  2. IP 仍需内存聚合（来源 ip.ipv4.ip + host），但用 FindWithSort+Projection 限制字段
//  3. 整体结果走 60s 缓存（统计数据不需要实时）
func (l *IPLogic) IPStat() (*types.IPStatResp, error) {
	cacheKey := "ip_stat"
	cached, err := l.svcCtx.QueryCache.GetOrSetWithTTL(cacheKey, 60*time.Second, func() (interface{}, error) {
		resp := &types.IPStatResp{Code: 0}

		seen := make(firstObservations)
		portSet := make(map[int]bool)
		serviceSet := make(map[string]bool)

		assetModel := l.svcCtx.GetAssetModel()

		// 用 DB 端 distinct 替代内存 distinct（port/service）
		if values, err := assetModel.Distinct(l.ctx, "port", nil); err != nil {
			return nil, err
		} else {
			for _, v := range values {
				if i, ok := v.(int32); ok && i > 0 {
					portSet[int(i)] = true
				} else if i, ok := v.(int64); ok && i > 0 {
					portSet[int(i)] = true
				} else if i, ok := v.(int); ok && i > 0 {
					portSet[i] = true
				}
			}
		}
		if values, err := assetModel.Distinct(l.ctx, "service", nil); err != nil {
			return nil, err
		} else {
			for _, v := range values {
				if s, ok := v.(string); ok && s != "" {
					serviceSet[s] = true
				}
			}
		}

		// IP 需要聚合 ip.ipv4.ip + host(IP)，全量查询 + 瘦投影（FindWithSort 会被钳到 100 条漏统计）
		assets, err := assetModel.FindAllForAgg(l.ctx, bson.M{})
		if err != nil {
			return nil, err
		}

		for i := range assets {
			asset := &assets[i]
			for _, ipv4 := range asset.Ip.IpV4 {
				seen.record(ipv4.IPName, asset)
			}
			for _, ipv6 := range asset.Ip.IpV6 {
				seen.record(ipv6.IPName, asset)
			}
			if ip := net.ParseIP(asset.Host); ip != nil && ip.To4() != nil {
				seen.record(asset.Host, asset)
			}
		}

		resp.Total = len(seen)
		resp.PortCount = len(portSet)
		resp.ServiceCount = len(serviceSet)
		resp.NewCount = seen.newCount(time.Now())

		return resp, nil
	})
	if err != nil {
		return &types.IPStatResp{Code: 500}, nil
	}
	if r, ok := cached.(*types.IPStatResp); ok {
		return r, nil
	}
	return &types.IPStatResp{Code: 500}, nil
}

// IP 与资产是多对多关系，单删和批量删除都必须核对完整选择集。
func (l *IPLogic) IPDelete(req *types.IPDeleteReq) (*types.BaseResp, error) {
	return l.deleteIPs([]string{req.IP}, req.OrgId), nil
}

func (l *IPLogic) IPBatchDelete(req *types.IPBatchDeleteReq) (*types.BaseResp, error) {
	return l.deleteIPs(req.IPs, req.OrgId), nil
}

func (l *IPLogic) deleteIPs(ips []string, orgID *string) *types.BaseResp {
	if len(ips) == 0 {
		return &types.BaseResp{Code: 400, Msg: "请选择要删除的IP"}
	}
	missing := make(map[string]bool, len(ips))
	for _, ip := range ips {
		if net.ParseIP(ip) == nil {
			return &types.BaseResp{Code: 400, Msg: "包含无效IP，未删除"}
		}
		missing[ip] = true
	}
	selected := make([]string, 0, len(missing))
	for ip := range missing {
		selected = append(selected, ip)
	}
	m := l.svcCtx.GetAssetModel()
	match := bson.M{"$in": selected}
	view := bson.M{"$or": bson.A{
		bson.M{"host": match}, bson.M{"ip.ipv4.ip": match}, bson.M{"ip.ipv6.ip": match},
	}}
	address := bson.M{"$and": bson.A{
		bson.M{"$eq": bson.A{bson.M{"$type": "$$this"}, "object"}},
		groupFieldType("$$this.ip", "string"),
	}}
	valid := bson.M{"$and": bson.A{
		groupFieldType("$host", "string"), groupFieldType("$ip", "object"),
		groupArrayType("$ip.ipv4", address, groupFieldType("$ip.ipv4", "array")),
		groupArrayType("$ip.ipv6", address, groupFieldType("$ip.ipv6", "array")),
	}}
	filter, expected, failure := freezeAssetGroup(l.ctx, l.svcCtx, view, valid, orgID, "IP")
	if failure != nil {
		return failure
	}
	// 同一条资产可能覆盖多个所选 IP，不能用文档数判断地址是否齐全。
	if len(selected) > 1 {
		for _, field := range []string{"host", "ip.ipv4.ip", "ip.ipv6.ip"} {
			found, err := m.Distinct(l.ctx, field, bson.M{"$and": bson.A{filter, bson.M{field: match}}})
			if err != nil {
				return &types.BaseResp{Code: 500, Msg: "核对IP范围失败，未删除"}
			}
			for _, v := range found {
				if value, ok := v.(string); ok {
					delete(missing, value)
				}
			}
		}
		if len(missing) != 0 {
			return &types.BaseResp{Code: 404, Msg: "部分IP不存在，未删除"}
		}
	}

	// 不允许删除未一并选中的 IP 所在的共享记录，写入时再次应用相同条件。
	allowed := bson.A{"", nil}
	for _, ip := range selected {
		allowed = append(allowed, ip)
	}
	otherIP := bson.M{"$elemMatch": bson.M{"ip": bson.M{"$nin": allowed}}}
	outside := bson.A{
		bson.M{"ip.ipv4": otherIP},
		bson.M{"ip.ipv6": otherIP},
		bson.M{"$and": bson.A{
			bson.M{"$or": bson.A{model.IPv4HostFilter(), bson.M{"host": bson.M{"$regex": ":"}}}},
			bson.M{"host": bson.M{"$nin": selected}},
		}},
	}
	conflict, err := m.Exists(l.ctx, bson.M{"$and": bson.A{filter, bson.M{"$or": outside}}})
	if err != nil {
		return &types.BaseResp{Code: 500, Msg: "核对IP关联资产失败，未删除"}
	}
	if conflict {
		return &types.BaseResp{Code: 409, Msg: "资产还关联了未选中的IP，未删除，请核对关联资产"}
	}
	filter["$nor"] = outside
	return deleteReviewedAssets(l.ctx, l.svcCtx, filter, expected, "资产")
}
