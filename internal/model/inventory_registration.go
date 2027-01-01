package model

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// InventoryRegistration 仅记录资产归属与负责人，不改变操作权限。
type InventoryRegistration struct {
	AssetAffiliation  string `json:"assetAffiliation,optional" bson:"asset_affiliation"`
	ResponsiblePerson string `json:"responsiblePerson,optional" bson:"responsible_person"`
}

// Registration changes have their own revision. Snapshot refreshes and ordinary
// metadata edits neither advance it nor overwrite the registration.
type RegistrationChange struct {
	ActorID   string                `bson:"actor_id"`
	ActorName string                `bson:"actor_name"`
	Reason    string                `bson:"reason"`
	Revision  int64                 `bson:"revision"`
	At        time.Time             `bson:"at"`
	After     InventoryRegistration `bson:"after"`
}

func (m *AssetTargetMetaModel) SaveRegistration(ctx context.Context, id string, revision int64, change RegistrationChange) error {
	filter := bson.M{"_id": id, "registration_revision": revision}
	if revision == 0 {
		// Targets predating revision tracking start at zero, including targets
		// for which a registration was already recorded.
		filter["registration_revision"] = bson.M{"$in": bson.A{nil, int64(0)}}
	}
	change.Revision = revision + 1
	change.At = time.Now()
	// Capture the previous value and write the new one in one document update.
	// User-entered text (including strings beginning with '$') stays literal.
	event := bson.M{"$mergeObjects": bson.A{
		bson.M{"$literal": change}, bson.M{"before": bson.M{"$ifNull": bson.A{"$registration", nil}}},
	}}
	// Preserve existing metadata such as the legacy network filter. Explicit
	// empty values can clear either editable field without deleting other keys.
	update := mongo.Pipeline{{{Key: "$set", Value: bson.M{
		"registration":          bson.M{"$mergeObjects": bson.A{"$registration", bson.M{"$literal": change.After}}},
		"registration_revision": change.Revision,
		"update_time":           change.At,
		"registration_history": bson.M{"$concatArrays": bson.A{
			bson.M{"$ifNull": bson.A{"$registration_history", bson.A{}}}, bson.A{event},
		}},
	}}}}
	res, err := m.coll.UpdateOne(ctx, filter, update)
	if err == nil && res.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

func (m *AssetTargetMetaModel) SetArchived(ctx context.Context, before *AssetTargetMeta, archived bool) error {
	if before == nil || before.Archived == archived {
		return mongo.ErrNoDocuments
	}
	// Compare the scalar identity and state together. Legacy ID-only records
	// may omit both identity fields and the initial false archive flag.
	actual := bson.A{
		bson.M{"$ifNull": bson.A{"$target_type", ""}},
		bson.M{"$ifNull": bson.A{"$target_value", ""}},
		bson.M{"$ifNull": bson.A{"$archived", false}},
	}
	expected := bson.A{before.TargetType, before.TargetValue, before.Archived}
	filter := bson.M{"_id": before.Id, "$expr": bson.M{"$eq": bson.A{actual, bson.M{"$literal": expected}}}}
	opts := options.Update().SetCollation(&options.Collation{Locale: "simple"})
	res, err := m.coll.UpdateOne(ctx, filter, bson.M{"$set": bson.M{"archived": archived, "update_time": time.Now()}, "$unset": bson.M{"risk_updated_at": ""}}, opts)
	if err == nil && res.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

func (m *AssetTargetMetaModel) SaveInventoryFields(ctx context.Context, id string, fields bson.M) error {
	fields["update_time"] = time.Now()
	res, err := m.coll.UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": fields})
	if err == nil && res.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

// InventoryDetails 仅包含用户选中的字段。nil 表示未编辑，空串和空数组表示清空。
type InventoryDetails struct {
	Labels   []string `json:"labels,omitzero" bson:"labels"`
	Memo     *string  `json:"memo,omitempty" bson:"memo"`
	ColorTag *string  `json:"colorTag,omitempty" bson:"color_tag"`
}

func (d InventoryDetails) MatchesFields(next InventoryDetails) bool {
	return (d.Labels != nil || d.Memo != nil || d.ColorTag != nil) &&
		(d.Labels == nil) == (next.Labels == nil) &&
		(d.Memo == nil) == (next.Memo == nil) &&
		(d.ColorTag == nil) == (next.ColorTag == nil)
}

// SaveInventoryDetails 只核对本次编辑的字段，允许其他资料、登记和统计快照独立更新。
func (m *AssetTargetMetaModel) SaveInventoryDetails(ctx context.Context, id string, before, after InventoryDetails) error {
	if !before.MatchesFields(after) {
		return errors.New("inventory detail fields do not match")
	}
	set := bson.M{"update_time": time.Now()}
	var checks bson.A
	change := func(key string, empty, original, value any) {
		// 旧记录的缺失或 null 与页面空值等价。比较整个数组，原值中的 $ 只作文本。
		checks = append(checks, bson.M{"$eq": bson.A{
			bson.M{"$ifNull": bson.A{"$" + key, empty}},
			bson.M{"$literal": original},
		}})
		set[key] = value
	}
	if after.Labels != nil {
		change("labels", bson.A{}, before.Labels, after.Labels)
	}
	if after.Memo != nil {
		change("memo", "", *before.Memo, *after.Memo)
	}
	if after.ColorTag != nil {
		change("color_tag", "", *before.ColorTag, *after.ColorTag)
	}
	filter := bson.M{"_id": id, "$expr": bson.M{"$and": checks}}
	opts := options.Update().SetCollation(&options.Collation{Locale: "simple"})
	res, err := m.coll.UpdateOne(ctx, filter, bson.M{"$set": set}, opts)
	if err == nil && res.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}
