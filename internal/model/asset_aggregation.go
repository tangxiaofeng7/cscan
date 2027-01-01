package model

import (
	"context"
	"regexp"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// DomainAggResult 域名聚合结果（MongoDB $group 输出）
type DomainAggResult struct {
	Domain     string             `bson:"_id" json:"domain"`
	Id         primitive.ObjectID `bson:"id" json:"id"`
	IPs        []string           `bson:"ips" json:"ips"`
	CName      string             `bson:"cname" json:"cname"`
	Source     string             `bson:"source" json:"source"`
	Labels     []string           `bson:"labels" json:"labels"`
	OrgId      string             `bson:"org_id" json:"orgId"`
	IsNew      bool               `bson:"is_new" json:"isNew"`
	CreateTime time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime time.Time          `bson:"update_time" json:"updateTime"`
	AssetCount int                `bson:"asset_count" json:"assetCount"`
}

// IPAggResult IP聚合结果（MongoDB $group 输出）
type IPAggResult struct {
	IP         string             `bson:"_id" json:"ip"`
	Id         primitive.ObjectID `bson:"id" json:"id"`
	Location   string             `bson:"location" json:"location"`
	Ports      []PortAgg          `bson:"ports" json:"ports"`
	Domains    []string           `bson:"domains" json:"domains"`
	OrgId      string             `bson:"org_id" json:"orgId"`
	IsNew      bool               `bson:"is_new" json:"isNew"`
	CreateTime time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime time.Time          `bson:"update_time" json:"updateTime"`
	AssetCount int                `bson:"asset_count" json:"assetCount"`
}

// PortAgg 端口聚合中间结构
type PortAgg struct {
	Port    int    `bson:"port" json:"port"`
	Service string `bson:"service" json:"service"`
}

// ipRegex 用于过滤 IP 地址（域名聚合时排除 IP）
const ipRegexPattern = `^\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}$`

// omitempty 写入的缺失字段在聚合表达式中不等于显式 null，统一按空字符串处理。
func presentAssetField(field string) bson.M {
	return bson.M{"$ne": bson.A{bson.M{"$ifNull": bson.A{field, ""}}, ""}}
}

// buildDomainExtractExpr 与详情中的 Domain → Host → Authority 回退顺序保持一致。
func buildDomainExtractExpr() bson.M {
	authority := bson.M{"$ifNull": bson.A{"$authority", ""}}
	return bson.M{"$switch": bson.M{
		"branches": bson.A{
			bson.M{"case": presentAssetField("$domain"), "then": "$domain"},
			bson.M{"case": presentAssetField("$host"), "then": "$host"},
		},
		// 仅回退到明确的 host 或 host:port。不能把 IPv6 截断成第一个片段。
		"default": bson.M{"$cond": bson.A{
			bson.M{"$regexMatch": bson.M{"input": authority, "regex": "^[^:]+(:[0-9]+)?$"}},
			bson.M{"$arrayElemAt": bson.A{bson.M{"$split": bson.A{authority, ":"}}, 0}}, "",
		}},
	}}
}

func domainNameCondition(field string) bson.M {
	return bson.M{"$and": bson.A{
		presentAssetField(field),
		bson.M{"$not": bson.A{bson.M{"$regexMatch": bson.M{"input": field, "regex": ipRegexPattern + "|:"}}}},
	}}
}

// DomainViewConditions 为列表、统计和删除提供相同的候选记录范围。
func DomainViewConditions() []bson.M {
	return []bson.M{
		{"category": "domain"},
		{"domain": bson.M{"$exists": true, "$nin": bson.A{nil, ""}}},
		{"source": bson.M{"$in": bson.A{"subfinder", "import"}}},
	}
}

// AssetDomainKey is the normalized grouping key for the domain view.
// Use DomainViewFilter to exclude non-domain records before grouping.
func AssetDomainKey() bson.M {
	return bson.M{"$toLower": buildDomainExtractExpr()}
}

// DomainViewFilter 复用聚合分组键，避免用某个低优先级字段跨组删除。
// nil 表示整个域名视图，非 nil 空切片不匹配任何记录。
func DomainViewFilter(names []string) bson.M {
	condition := domainNameCondition("$$name")
	if names != nil {
		condition = bson.M{"$and": bson.A{condition, bson.M{
			"$in": bson.A{"$$name", bson.M{"$literal": names}},
		}}}
	}
	return bson.M{
		"$or": DomainViewConditions(),
		"$expr": bson.M{"$let": bson.M{
			"vars": bson.M{"name": AssetDomainKey()}, "in": condition,
		}},
	}
}

func IPv4HostFilter() bson.M {
	return bson.M{"host": bson.M{"$regex": ipRegexPattern}}
}

func assetIPv4Values() bson.M {
	return bson.M{"$filter": bson.M{
		"input": addressArray("$ip.ipv4.ip"),
		"cond":  presentAssetField("$$this"),
	}}
}

func domainRecords(filter bson.M) mongo.Pipeline {
	return mongo.Pipeline{
		{{Key: "$match", Value: filter}},
		{{Key: "$addFields", Value: bson.M{"_domain": AssetDomainKey()}}},
		// IPv4、带冒号的 IPv6 及空值都不是域名。
		{{Key: "$match", Value: bson.M{"_domain": bson.M{
			"$ne": "", "$not": bson.M{"$regex": ipRegexPattern + "|:"},
		}}}},
	}
}

// DistinctDomainCount 与列表共享提取和去重规则，计数时不构造全部分组的详情。
func (m *AssetModel) DistinctDomainCount(ctx context.Context, filter bson.M) (int, error) {
	pipeline := append(domainRecords(filter),
		bson.D{{Key: "$group", Value: bson.M{"_id": "$_domain"}}},
		bson.D{{Key: "$count", Value: "n"}},
	)
	cursor, err := m.coll.Aggregate(ctx, pipeline)
	if err != nil {
		return 0, err
	}
	var rows []struct{ N int }
	if err := cursor.All(ctx, &rows); err != nil || len(rows) == 0 {
		return 0, err
	}
	return rows[0].N, nil
}

// AggregateDomains 服务端域名聚合（$group by domain + $facet 分页）。
// 替代 FindAllForAgg + 内存去重的模式，避免全量加载资产到内存。
func (m *AssetModel) AggregateDomains(ctx context.Context, filter bson.M, page, pageSize int) ([]DomainAggResult, int, error) {
	// 8. 分面数据管道：page>0 && pageSize>0 时分页，否则返回全部
	dataPipeline := mongo.Pipeline{}
	if page > 0 && pageSize > 0 {
		dataPipeline = mongo.Pipeline{
			{{Key: "$skip", Value: int64((page - 1) * pageSize)}},
			{{Key: "$limit", Value: int64(pageSize)}},
		}
	}

	pipeline := mongo.Pipeline{
		// 4. 提取所有非空 IPv4 地址
		{{Key: "$addFields", Value: bson.M{"_all_ips": assetIPv4Values(), "_org": assetOrgID()}}},
		// 5. 按域名分组
		{{Key: "$group", Value: bson.M{
			"_id":           "$_domain",
			"id":            bson.M{"$first": "$_id"},
			"all_ipv4_arrs": bson.M{"$push": bson.M{"$ifNull": []interface{}{"$_all_ips", []interface{}{}}}},
			"all_labels":    bson.M{"$push": bson.M{"$ifNull": []interface{}{"$labels", []interface{}{}}}},
			"cname":         bson.M{"$first": "$cname"},
			"source":        bson.M{"$first": "$source"},
			"category":      bson.M{"$first": "$category"},
			"org_min":       bson.M{"$min": "$_org"},
			"org_max":       bson.M{"$max": "$_org"},
			"is_new":        bson.M{"$first": "$new"},
			"create_time":   bson.M{"$min": "$create_time"},
			"update_time":   bson.M{"$max": "$update_time"},
			"asset_count":   bson.M{"$sum": 1},
		}}},
		// 6. 展平 IP 和标签（$reduce + $setUnion 去重）
		{{Key: "$addFields", Value: bson.M{
			"org_id": groupOrganizationID(),
			"ips": bson.M{
				"$reduce": bson.M{
					"input":        "$all_ipv4_arrs",
					"initialValue": []interface{}{},
					"in":           bson.M{"$setUnion": []interface{}{"$$value", "$$this"}},
				},
			},
			"labels": bson.M{
				"$reduce": bson.M{
					"input":        "$all_labels",
					"initialValue": []interface{}{},
					"in":           bson.M{"$setUnion": []interface{}{"$$value", "$$this"}},
				},
			},
			"source": bson.M{
				"$cond": bson.M{
					"if": bson.M{"$or": []interface{}{
						bson.M{"$eq": []interface{}{"$source", nil}},
						bson.M{"$eq": []interface{}{"$source", ""}},
					}},
					"then": bson.M{
						"$cond": bson.M{
							"if":   bson.M{"$eq": []interface{}{"$category", "domain"}},
							"then": "subfinder",
							"else": "scan",
						},
					},
					"else": "$source",
				},
			},
		}}},
		// 7. 排序
		{{Key: "$sort", Value: bson.D{{Key: "update_time", Value: -1}, {Key: "_id", Value: 1}}}},
		// 8. 分面：count + 分页数据
		{{Key: "$facet", Value: bson.M{
			"total": mongo.Pipeline{{{Key: "$count", Value: "count"}}},
			"data":  dataPipeline,
		}}},
	}

	cursor, err := m.coll.Aggregate(ctx, append(domainRecords(filter), pipeline...))
	if err != nil {
		return nil, 0, err
	}
	defer cursor.Close(ctx)

	var result []struct {
		Total []struct {
			Count int `bson:"count"`
		} `bson:"total"`
		Data []DomainAggResult `bson:"data"`
	}
	if err := cursor.All(ctx, &result); err != nil {
		return nil, 0, err
	}
	if len(result) == 0 {
		return nil, 0, nil
	}

	total := 0
	if len(result[0].Total) > 0 {
		total = result[0].Total[0].Count
	}
	return result[0].Data, total, nil
}

// DistinctIPCount 与 IP 列表共用地址提取规则，每个地址只计算一次。
func (m *AssetModel) DistinctIPCount(ctx context.Context, filter bson.M) (int64, error) {
	cursor, err := m.coll.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: filter}},
		{{Key: "$project", Value: bson.M{"_all_ips": AssetAddressSet()}}},
		{{Key: "$unwind", Value: "$_all_ips"}},
		{{Key: "$group", Value: bson.M{"_id": "$_all_ips"}}},
		{{Key: "$count", Value: "n"}},
	})
	if err != nil {
		return 0, err
	}
	var rows []struct {
		N int64 `bson:"n"`
	}
	if err := cursor.All(ctx, &rows); err != nil || len(rows) == 0 {
		return 0, err
	}
	return rows[0].N, nil
}

// AggregateIPs 服务端 IP 聚合（$group by IP + $facet 分页）。
// 替代 FindAllForAgg + 内存去重的模式，避免全量加载资产到内存。
func (m *AssetModel) AggregateIPs(ctx context.Context, filter bson.M, address string, page, pageSize int) ([]IPAggResult, int, error) {
	// 分面数据管道：page>0 && pageSize>0 时分页，否则返回全部
	dataPipelineIP := mongo.Pipeline{}
	if page > 0 && pageSize > 0 {
		dataPipelineIP = mongo.Pipeline{
			{{Key: "$skip", Value: int64((page - 1) * pageSize)}},
			{{Key: "$limit", Value: int64(pageSize)}},
		}
	}

	// 一个资产可能关联多个地址。展开之后再核对 IP 筛选条件，避免混入同记录的其他地址。
	addressMatch := bson.M{}
	if address != "" {
		addressMatch["_all_ips"] = bson.M{"$regex": regexp.QuoteMeta(address), "$options": "i"}
	}
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: filter}},
		{{Key: "$addFields", Value: bson.M{"_org": assetOrgID(), "_all_ips": AssetAddressSet()}}},
		{{Key: "$unwind", Value: "$_all_ips"}},
		{{Key: "$match", Value: addressMatch}},
		// 按 IP 分组
		{{Key: "$group", Value: bson.M{
			"_id": "$_all_ips",
			"id":  bson.M{"$first": "$_id"},
			// 仅在当前筛选结果内判断一致性，无须收集每个 IP 的全部组织。
			"org_min":     bson.M{"$min": "$_org"},
			"org_max":     bson.M{"$max": "$_org"},
			"is_new":      bson.M{"$first": "$new"},
			"create_time": bson.M{"$min": "$create_time"},
			"update_time": bson.M{"$max": "$update_time"},
			"asset_count": bson.M{"$sum": 1},
			// 端口去重：收集 {port, service} 对
			"port_set": bson.M{"$addToSet": bson.M{
				"$cond": bson.M{
					"if":   bson.M{"$gt": []interface{}{"$port", 0}},
					"then": bson.M{"port": "$port", "service": "$service"},
					"else": nil,
				},
			}},
			// 域名去重：收集域名（domain 或 host 非 IP）
			"domain_set": bson.M{"$addToSet": buildDomainExtractExpr()},
			// 位置只采用当前地址对应的记录，避免把同一资产的 IPv4 位置赋给 IPv6。
			"location": bson.M{"$max": bson.M{"$let": bson.M{
				"vars": bson.M{"match": bson.M{"$arrayElemAt": bson.A{bson.M{"$filter": bson.M{
					"input": bson.M{"$concatArrays": bson.A{addressArray("$ip.ipv4"), addressArray("$ip.ipv6")}},
					"cond":  bson.M{"$eq": bson.A{"$$this.ip", "$_all_ips"}},
				}}, 0}}},
				"in": bson.M{"$ifNull": bson.A{"$$match.location", ""}},
			}}},
		}}},
		// 清理 null 值
		{{Key: "$addFields", Value: bson.M{
			"org_id": groupOrganizationID(),
			"ports": bson.M{
				"$filter": bson.M{
					"input": "$port_set",
					"cond":  bson.M{"$ne": []interface{}{"$$this", nil}},
				},
			},
			"domains": bson.M{
				"$filter": bson.M{
					"input": "$domain_set",
					"cond":  domainNameCondition("$$this"),
				},
			},
		}}},
		// 添加端口数字段并排序
		{{Key: "$addFields", Value: bson.M{
			"port_count": bson.M{"$size": "$ports"},
		}}},
		{{Key: "$sort", Value: bson.D{{Key: "port_count", Value: -1}, {Key: "_id", Value: 1}}}},
		// 分面：count + 分页数据
		{{Key: "$facet", Value: bson.M{
			"total": mongo.Pipeline{{{Key: "$count", Value: "count"}}},
			"data":  dataPipelineIP,
		}}},
	}

	cursor, err := m.coll.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, 0, err
	}
	defer cursor.Close(ctx)

	var result []struct {
		Total []struct {
			Count int `bson:"count"`
		} `bson:"total"`
		Data []IPAggResult `bson:"data"`
	}
	if err := cursor.All(ctx, &result); err != nil {
		return nil, 0, err
	}
	if len(result) == 0 {
		return nil, 0, nil
	}

	total := 0
	if len(result[0].Total) > 0 {
		total = result[0].Total[0].Count
	}
	return result[0].Data, total, nil
}
