package model

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/mongo/readpref"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Organization 组织
type Organization struct {
	NameKey      string             `bson:"name_key,omitempty" json:"-"`
	Revision     string             `bson:"revision,omitempty" json:"-"`
	Id           primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Name         string             `bson:"name" json:"name"`
	Description  string             `bson:"description" json:"description"`
	BusinessApps []string           `bson:"business_apps,omitempty" json:"-"` // 组织内独立登记，不能由技术指纹推断
	Status       string             `bson:"status" json:"status"`             // enable, disable
	CreateTime   time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime   time.Time          `bson:"update_time" json:"updateTime"`

	// A completed reference write invalidates an earlier count, without
	// invalidating the user's unrelated edits to this organization.
	GrantRevision primitive.ObjectID `bson:"grant_revision,omitempty" json:"-"`
	// Malformed legacy markers must not prevent emergency disable.
	PendingGrants bson.RawValue `bson:"pending_grants,omitempty" json:"-"`
}

func (o Organization) EditRevision() string {
	if o.Revision == "" {
		return "initial"
	}
	return o.Revision
}

func OrganizationNameKey(raw string) string {
	return cases.Fold().String(strings.Join(strings.Fields(norm.NFKC.String(raw)), " "))
}

// 旧数据可能已有同名记录，不批量改名。新写入的名称由唯一索引保护，
// 对未写入 name_key 的记录另做相同规则的比对。
func (m *OrganizationModel) NameInUse(ctx context.Context, key string, except primitive.ObjectID) (bool, error) {
	_, err := m.coll.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "name_key", Value: 1}},
		Options: options.Index().SetUnique(true).SetSparse(true),
	})
	if err != nil {
		return false, err
	}
	query := bson.M{"_id": bson.M{"$ne": except}, "name_key": bson.M{"$in": bson.A{key, nil, ""}}}
	cursor, err := m.coll.Find(ctx, query, options.Find().SetProjection(bson.M{"name": 1}))
	if err != nil {
		return false, err
	}
	// A duplicate may be found before the cursor has been exhausted.
	// Always finish cleanup, even after request cancellation.
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if closeErr := cursor.Close(cleanup); closeErr != nil {
			logx.Errorf("organization name cursor close failed: %T", closeErr)
		}
	}()
	for cursor.Next(ctx) {
		var item Organization
		if err := cursor.Decode(&item); err != nil {
			return false, err
		}
		if OrganizationNameKey(item.Name) == key {
			return true, nil
		}
	}
	return false, cursor.Err()
}

func (org *Organization) pendingMarkers() ([]bson.RawValue, error) {
	if org.PendingGrants.IsZero() {
		return nil, nil
	}
	raw, ok := org.PendingGrants.ArrayOK()
	if !ok {
		return nil, ErrOrganizationPending
	}
	markers, err := raw.Values()
	if err != nil {
		return nil, ErrOrganizationPending
	}
	return markers, nil
}

func (m *OrganizationModel) ReferenceCounts(ctx context.Context, org *Organization) (map[string]int64, error) {
	pending, err := org.pendingMarkers()
	if err != nil {
		return nil, err
	}
	counts := map[string]int64{"businessApps": int64(len(org.BusinessApps)), "pending": int64(len(pending))}
	id := org.Id.Hex()
	byOrg := bson.M{"org_id": id}
	// Count referencing documents, not matches. A service can include the same
	// organization in both versions. Release history is not a current grant.
	for _, source := range []struct {
		collection, key string
		filter          bson.M
	}{
		// Read pending snapshots before history. A later edit may have moved
		// the asset, but replay still persists the original organization.
		{"asset", "assets", bson.M{"$or": bson.A{
			byOrg, bson.M{"pending_import.org_id": id}, bson.M{"pending_observation.org_id": id},
			bson.M{"pending_manual.org_id": id},
		}}},
		{"maintask", "tasks", byOrg},
		{"cron_task", "schedules", byOrg},
		{"asset_history", "history", byOrg},
		{"user_tokens", "tokens", bson.M{"$or": bson.A{bson.M{"mcp_org_ids": id}, bson.M{"api_grant.org_ids": id}}}},
		{MCPServices, "services", bson.M{"$or": bson.A{bson.M{"draft.org_ids": id}, bson.M{"live.org_ids": id}}}},
	} {
		coll := m.coll.Database().Collection(source.collection, options.Collection().SetReadPreference(readpref.Primary()))
		n, err := coll.CountDocuments(ctx, source.filter)
		if err != nil {
			return nil, err
		}
		counts[source.key] = n
	}
	return counts, nil
}

type OrganizationModel struct {
	coll *mongo.Collection
}

func NewOrganizationModel(db *mongo.Database) *OrganizationModel {
	return &OrganizationModel{
		coll: db.Collection("organization", options.Collection().SetReadPreference(readpref.Primary())),
	}
}

func (m *OrganizationModel) Insert(ctx context.Context, doc *Organization) error {
	if doc.Id.IsZero() {
		doc.Id = primitive.NewObjectID()
	}
	now := time.Now()
	doc.CreateTime = now
	doc.UpdateTime = now
	if doc.Status == "" {
		doc.Status = "enable"
	}
	_, err := m.coll.InsertOne(ctx, doc)
	return err
}

func (m *OrganizationModel) FindById(ctx context.Context, id string) (*Organization, error) {
	return m.findOne(ctx, id, options.FindOne())
}

// FindForDisable only reads the identity and state required for revocation.
func (m *OrganizationModel) FindForDisable(ctx context.Context, id string) (*Organization, error) {
	fields := bson.M{"_id": 1, "name": 1, "name_key": 1, "revision": 1, "status": 1}
	return m.findOne(ctx, id, options.FindOne().SetProjection(fields))
}

func (m *OrganizationModel) findOne(ctx context.Context, id string, opts *options.FindOneOptions) (*Organization, error) {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return nil, err
	}
	var doc Organization
	err = m.coll.FindOne(ctx, bson.M{"_id": oid}, opts).Decode(&doc)
	if err != nil {
		if err == mongo.ErrNoDocuments {
			return nil, nil
		}
		return nil, err
	}
	return &doc, nil
}

// FindNames 只读取清单展示所需的字段。历史记录仍可显示停用组织的名称。
func (m *OrganizationModel) FindNames(ctx context.Context, ids []primitive.ObjectID) (map[string]string, error) {
	names := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return names, nil
	}
	cursor, err := m.coll.Find(ctx, bson.M{"_id": bson.M{"$in": ids}},
		options.Find().SetProjection(bson.M{"_id": 1, "name": 1}))
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID   primitive.ObjectID `bson:"_id"`
		Name string             `bson:"name"`
	}
	if err := cursor.All(ctx, &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		names[row.ID.Hex()] = row.Name
	}
	return names, nil
}

func (m *OrganizationModel) Find(ctx context.Context, filter bson.M, page, pageSize int) ([]Organization, error) {
	return m.find(ctx, filter, page, pageSize, options.Find())
}

// FindDirectory never reads reference reservations or internal keys. Only
// authorized administrators need the independent application registry.
func (m *OrganizationModel) FindDirectory(ctx context.Context, filter bson.M, page, pageSize int, includeApps bool) ([]Organization, error) {
	fields := bson.M{"_id": 1, "name": 1, "description": 1, "status": 1, "revision": 1, "create_time": 1}
	if includeApps {
		fields["business_apps"] = 1
	}
	return m.find(ctx, filter, page, pageSize, options.Find().SetProjection(fields))
}

func (m *OrganizationModel) find(ctx context.Context, filter bson.M, page, pageSize int, opts *options.FindOptions) ([]Organization, error) {
	page, pageSize = NormalizePage(page, pageSize)
	if page > 0 && pageSize > 0 {
		opts.SetSkip(int64(min(page-1, math.MaxInt/pageSize) * pageSize))
		opts.SetLimit(int64(pageSize))
	}
	opts.SetSort(bson.D{{Key: "create_time", Value: -1}, {Key: "_id", Value: -1}})

	cursor, err := m.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	// Cursor.All also closes the cursor on decode and iteration failures.
	var docs []Organization
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}

func (m *OrganizationModel) Count(ctx context.Context, filter bson.M) (int64, error) {
	return m.coll.CountDocuments(ctx, filter)
}

// EstimatedCount 使用集合元数据快速估算文档总数（O(1)），仅适用于空 filter 场景
func (m *OrganizationModel) EstimatedCount(ctx context.Context) (int64, error) {
	return m.coll.EstimatedDocumentCount(ctx)
}

func orgVersionFilter(org *Organization, disableOnly bool) bson.M {
	filter := bson.M{"_id": org.Id, "revision": org.Revision}
	if org.Revision == "" {
		filter["revision"] = bson.M{"$in": bson.A{nil, ""}}
	}
	// Legacy writers may not advance revision. Query equality alone can
	// also match a single element of an array instead of the whole value.
	current := bson.A{
		bson.M{"$ifNull": bson.A{"$revision", ""}}, bson.M{"$ifNull": bson.A{"$name", ""}},
		bson.M{"$ifNull": bson.A{"$name_key", ""}}, bson.M{"$ifNull": bson.A{"$status", ""}},
	}
	expected := bson.A{org.Revision, org.Name, org.NameKey, org.Status}
	if !disableOnly {
		apps := org.BusinessApps
		if apps == nil {
			apps = []string{}
		}
		current = append(current, bson.M{"$ifNull": bson.A{"$description", ""}}, bson.M{"$ifNull": bson.A{"$business_apps", bson.A{}}})
		expected = append(expected, org.Description, apps)
	}
	filter["$expr"] = bson.M{"$eq": bson.A{current, bson.M{"$literal": expected}}}
	return filter
}

func noPendingReferences() bson.A {
	return bson.A{
		bson.M{"pending_grants": bson.M{"$exists": false}},
		bson.M{"pending_grants": bson.M{"$size": 0}},
	}
}

func (org *Organization) matchGrantRevision(filter bson.M) {
	filter["grant_revision"] = org.GrantRevision
	if org.GrantRevision.IsZero() {
		filter["grant_revision"] = bson.M{"$exists": false}
	} else {
		filter["$expr"] = bson.M{"$and": bson.A{filter["$expr"], bson.M{"$eq": bson.A{"$grant_revision", org.GrantRevision}}}}
	}
}

// A manual registration can depend on any previously listed name. Compare
// both the pending set and its completion revision, so even an import that
// starts and finishes between the read and the edit invalidates a removal.
func (org *Organization) matchRegistry(filter bson.M, apps []string) error {
	if len(org.BusinessApps) == 0 {
		filter["business_apps.0"] = bson.M{"$exists": false}
		return nil
	}
	filter["business_apps"] = org.BusinessApps
	if !slices.ContainsFunc(org.BusinessApps, func(name string) bool { return !slices.Contains(apps, name) }) {
		return nil
	}
	markers, err := org.pendingMarkers()
	if err != nil {
		return err
	}
	org.matchGrantRevision(filter)
	if len(markers) == 0 {
		filter["$or"] = noPendingReferences()
		return nil
	}
	// Only well-formed authorization writes are independent of the registry.
	for _, marker := range markers {
		doc, ok := marker.DocumentOK()
		if !ok {
			return ErrOrganizationPending
		}
		collection, _ := doc.Lookup("collection").StringValueOK()
		id, _ := doc.Lookup("id").ObjectIDOK()
		target, _ := doc.Lookup("target").ObjectIDOK()
		if id.IsZero() || target.IsZero() || (collection != "user_tokens" && collection != MCPServices) {
			return ErrOrganizationPending
		}
	}
	filter["pending_grants"] = org.PendingGrants
	filter["$expr"] = bson.M{"$and": bson.A{
		filter["$expr"], bson.M{"$eq": bson.A{"$pending_grants", bson.M{"$literal": org.PendingGrants}}},
	}}
	return nil
}

func (m *OrganizationModel) UpdateVersion(ctx context.Context, org *Organization, update bson.M) error {
	filter := orgVersionFilter(org, len(update) == 1 && update["status"] == StatusDisable)
	// Revocation must not wait for an unconfirmed write. Reopening a
	// disabled organization, in contrast, must wait for reconciliation.
	if update["status"] == StatusEnable {
		if org.Status == StatusEnable {
			filter["status"] = StatusEnable
		} else {
			if markers, err := org.pendingMarkers(); err != nil || len(markers) > 0 {
				return ErrOrganizationPending
			}
			filter["$or"] = noPendingReferences()
		}
	}
	if value, changed := update["business_apps"]; changed {
		apps, ok := value.([]string)
		if !ok || apps == nil {
			return mongo.ErrNoDocuments
		}
		if err := org.matchRegistry(filter, apps); err != nil {
			return err
		}
	}
	update["update_time"] = time.Now()
	update["revision"] = primitive.NewObjectID().Hex()
	result, err := m.coll.UpdateOne(ctx, filter, bson.M{"$set": update})
	if err == nil && result.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

func (m *OrganizationModel) Delete(ctx context.Context, id string) error {
	org, err := m.FindById(ctx, id)
	if err != nil {
		return err
	}
	if org == nil {
		return mongo.ErrNoDocuments
	}
	counts, err := m.ReferenceCounts(ctx, org)
	if err != nil {
		return err
	}
	if counts["pending"] > 0 {
		return mongo.ErrNoDocuments
	}
	for _, count := range counts {
		if count != 0 {
			return ErrOrganizationInUse
		}
	}
	deleted, err := m.DeleteUnusedVersion(ctx, org)
	if err == nil && !deleted {
		return mongo.ErrNoDocuments
	}
	return err
}

// DeleteUnusedVersion requires a zero ReferenceCounts result for this same snapshot.
func (m *OrganizationModel) DeleteUnusedVersion(ctx context.Context, org *Organization) (bool, error) {
	filter := orgVersionFilter(org, false)
	org.matchGrantRevision(filter)
	filter["$or"] = noPendingReferences()
	filter["business_apps.0"] = bson.M{"$exists": false}
	filter["name"] = org.Name
	result, err := m.coll.DeleteOne(ctx, filter)
	if err != nil {
		return false, err
	}
	return result.DeletedCount == 1, nil
}
