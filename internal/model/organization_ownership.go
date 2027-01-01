package model

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

func addressArray(field string) bson.M {
	return bson.M{"$cond": bson.A{bson.M{"$isArray": field}, field, bson.A{}}}
}

// AssetAddressSet is shared by the IP view and the two counts. Old records may
// store an IPv4 address only in host. IPv6 records use the typed ipv6 array.
func AssetAddressSet() bson.M {
	host := bson.M{"$cond": bson.A{bson.M{"$eq": bson.A{bson.M{"$type": "$host"}, "string"}}, "$host", ""}}
	all := bson.M{"$setUnion": bson.A{
		addressArray("$ip.ipv4.ip"), addressArray("$ip.ipv6.ip"),
		bson.M{"$cond": bson.A{bson.M{"$regexMatch": bson.M{"input": host, "regex": ipRegexPattern}}, bson.A{"$host"}, bson.A{}}},
	}}
	return bson.M{"$filter": bson.M{"input": all, "cond": bson.M{"$and": bson.A{
		bson.M{"$eq": bson.A{bson.M{"$type": "$$this"}, "string"}}, bson.M{"$ne": bson.A{"$$this", ""}},
	}}}}
}

// Missing and malformed IDs must participate in $min, which ignores nulls.
func assetOrgID() bson.M {
	id := bson.M{"$cond": bson.A{bson.M{"$eq": bson.A{bson.M{"$type": "$org_id"}, "string"}}, "$org_id", ""}}
	valid := bson.M{"$regexMatch": bson.M{"input": id, "regex": "^(?!0{24}$)[0-9a-f]{24}$"}}
	return bson.M{"$cond": bson.A{valid, "$org_id", ""}}
}

// 只有筛选范围内全部记录归属一致时，分组才能展示单一组织。
func groupOrganizationID() bson.M {
	return bson.M{"$cond": bson.A{
		bson.M{"$eq": bson.A{"$org_min", "$org_max"}}, "$org_min", "",
	}}
}

type OrganizationOwnership struct {
	Addresses   int64 `bson:"addresses"`
	Assigned    int64 `bson:"assigned"`
	Conflicting int64 `bson:"conflicting"`
	Incomplete  int64 `bson:"incomplete"`
}

// OrganizationOwnershipCounts is an administrator-only reconciliation. A
// pre-filter by organization would hide collisions and unassigned records.
// The database returns at most one row and never returns another tenant's IDs.
func (m *AssetModel) OrganizationOwnershipCounts(ctx context.Context, org *Organization) (OrganizationOwnership, error) {
	var counts OrganizationOwnership
	id := org.Id.Hex()
	incomplete := bson.M{"$or": bson.A{org.Status != StatusEnable || strings.TrimSpace(org.Name) == "", bson.M{"$eq": bson.A{"$allValid", false}}}}
	countIf := func(condition any) bson.M {
		return bson.M{"$sum": bson.M{"$cond": bson.A{condition, 1, 0}}}
	}
	pipeline := mongo.Pipeline{
		{{Key: "$project", Value: bson.M{"ips": AssetAddressSet(), "owner": assetOrgID()}}},
		// 每条资产记录都核对组织是否真实存在且启用。保留原 owner 用于判定关联，
		// 避免在查看停用组织时将它的记录从计数中提前丢弃。
		{{Key: "$set", Value: bson.M{"ownerID": bson.M{"$convert": bson.M{"input": "$owner", "to": "objectId", "onError": nil, "onNull": nil}}}}},
		{{Key: "$lookup", Value: bson.M{
			"from": "organization", "localField": "ownerID", "foreignField": "_id", "as": "org",
		}}},
		{{Key: "$set", Value: bson.M{"valid": bson.M{"$and": bson.A{
			bson.M{"$eq": bson.A{bson.M{"$arrayElemAt": bson.A{"$org.status", 0}}, StatusEnable}},
			bson.M{"$ne": bson.A{bson.M{"$trim": bson.M{"input": bson.M{"$ifNull": bson.A{bson.M{"$arrayElemAt": bson.A{"$org.name", 0}}, ""}}}}, ""}},
		}}}}},
		{{Key: "$unwind", Value: "$ips"}},
		{{Key: "$group", Value: bson.M{
			"_id": "$ips", "lo": bson.M{"$min": "$owner"}, "hi": bson.M{"$max": "$owner"},
			"allValid": bson.M{"$min": "$valid"},
			"linked":   bson.M{"$max": bson.M{"$eq": bson.A{"$owner", id}}},
		}}},
		{{Key: "$match", Value: bson.M{"linked": true}}},
		{{Key: "$group", Value: bson.M{
			"_id": nil, "addresses": bson.M{"$sum": 1}, "incomplete": countIf(incomplete),
			"assigned": countIf(bson.M{"$and": bson.A{bson.M{"$not": bson.A{incomplete}}, bson.M{"$eq": bson.A{"$lo", "$hi"}}}}),
		}}},
	}
	cursor, err := m.coll.Aggregate(ctx, pipeline)
	if err != nil {
		return counts, err
	}
	defer cursor.Close(ctx)
	if cursor.Next(ctx) {
		if err = cursor.Decode(&counts); err != nil {
			return counts, err
		}
	}
	counts.Conflicting = counts.Addresses - counts.Incomplete - counts.Assigned
	return counts, cursor.Err()
}
