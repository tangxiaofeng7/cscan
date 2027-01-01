package model

import (
	"context"
	"errors"
	"net/netip"
	"regexp"
	"strings"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// 只核对现有台账的单一归属。未认领、混合归属和找不到关联的记录均不可确认。
// 它不表示已经获得授权，也不产生或更新任何台账记录。
type TargetOwners map[string]bool

func (owners TargetOwners) observe(asset Asset, orgID string) {
	observe := func(kind AssetTargetType, value string) {
		if kind == "" || value == "" {
			return
		}
		id := EncodeTargetID(kind, strings.ToLower(value))
		previous, exists := owners[id]
		owners[id] = (!exists || previous) && asset.OrgId == orgID
	}
	observe(ResolveAssetTarget(asset.Host, asset.Domain))
	observeAddress := func(raw string) {
		if ip, err := netip.ParseAddr(raw); err == nil {
			observe(AssetTargetTypeIP, ip.String())
		}
	}
	observeAddress(normalizeHost(asset.Host))
	for _, ip := range asset.Ip.IpV4 {
		observeAddress(ip.IPName)
	}
	for _, ip := range asset.Ip.IpV6 {
		observeAddress(ip.IPName)
	}
}

func (m *AssetTargetMetaModel) TargetOrganizationActive(ctx context.Context, orgID string) (bool, error) {
	org, err := NewOrganizationModel(m.coll.Database()).FindById(ctx, orgID)
	if err != nil {
		return false, err
	}
	return org != nil && org.Id.Hex() == orgID && org.Status == StatusEnable && strings.TrimSpace(org.Name) != "", nil
}

func (m *AssetTargetMetaModel) VerifiedTargetOwners(ctx context.Context, orgID string) (TargetOwners, error) {
	active, err := m.TargetOrganizationActive(ctx, orgID)
	if err != nil || !active {
		return nil, errors.New("组织不可用")
	}
	// 预先按 org_id 过滤将遗漏另一组织的冲突记录。投影只保留判断归属所需的字段。
	cur, err := m.coll.Database().Collection("asset").Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{
		"_id": 0, "host": 1, "domain": 1, "org_id": 1, "ip.ipv4.ip": 1, "ip.ipv6.ip": 1,
	}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	owners := TargetOwners{}
	for cur.Next(ctx) {
		var row struct {
			Host   string `bson:"host"`
			Domain string `bson:"domain"`
			Owner  string `bson:"org_id"`
			IP     IP     `bson:"ip"`
		}
		if err := cur.Decode(&row); err != nil {
			return nil, err
		}
		owners.observe(Asset{Host: row.Host, Domain: row.Domain, OrgId: row.Owner, Ip: row.IP}, orgID)
	}
	return owners, cur.Err()
}

func (owners TargetOwners) confirms(doc AssetTargetMeta) bool {
	return owners[doc.Id] && !doc.Archived && ValidAssetHost(doc.TargetValue) &&
		EncodeTargetID(AssetTargetType(doc.TargetType), doc.TargetValue) == doc.Id
}

func (owners TargetOwners) Covers(ids []string, docs []AssetTargetMeta) bool {
	if len(ids) == 0 || len(ids) != len(docs) {
		return false
	}
	pending := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !owners[id] || pending[id] {
			return false
		}
		pending[id] = true
	}
	for _, doc := range docs {
		if !pending[doc.Id] || !owners.confirms(doc) {
			return false
		}
		delete(pending, doc.Id)
	}
	return len(pending) == 0
}

func (owners TargetOwners) matchingIDs() []string {
	ids := make([]string, 0, len(owners))
	for id, verified := range owners {
		if verified {
			ids = append(ids, id)
		}
	}
	return ids
}

func (m *AssetTargetMetaModel) FindVerifiedPage(ctx context.Context, owners TargetOwners, query string, page, size int) ([]AssetTargetMeta, int64, error) {
	docs, total, err := m.findTargetPage(ctx, "", strings.TrimSpace(query), nil, page, size, "last_scan_time", "", "", "", false, owners.matchingIDs())
	for _, doc := range docs {
		if !owners.confirms(doc) {
			return nil, 0, errors.New("台账归属无法确认")
		}
	}
	return docs, total, err
}

// 显式核对全选仅回传 ID。复用本次归属判断，避免每页重读整个资产集合。
// 仍需逐项校验，读取中总数变化时不返回部分结果。保存时另行核对当前归属。
func (m *AssetTargetMetaModel) ReviewedTargetIDs(ctx context.Context, owners TargetOwners, query string, total int64) ([]string, error) {
	filter := bson.M{"_id": bson.M{"$in": owners.matchingIDs()}, "archived": bson.M{"$ne": true}}
	if query = strings.TrimSpace(query); query != "" {
		filter["target_value"] = bson.M{"$regex": regexp.QuoteMeta(query), "$options": "i"}
	}
	opts := options.Find().SetProjection(bson.M{"target_type": 1, "target_value": 1, "archived": 1})
	cur, err := m.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	var ids []string
	for cur.Next(ctx) {
		var doc AssetTargetMeta
		if err := cur.Decode(&doc); err != nil {
			return nil, err
		}
		if !owners.confirms(doc) || int64(len(ids)) >= total {
			return nil, errors.New("台账归属或数量已发生变化")
		}
		ids = append(ids, doc.Id)
	}
	if err := cur.Err(); err != nil {
		return nil, err
	}
	if int64(len(ids)) != total {
		return nil, errors.New("台账核对不完整")
	}
	return ids, nil
}
