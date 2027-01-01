package model

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// ScanTemplate 扫描配置模板
type ScanTemplate struct {
	Id          primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Name        string             `bson:"name" json:"name"`               // 模板名称
	Description string             `bson:"description" json:"description"` // 模板描述
	Category    string             `bson:"category" json:"category"`       // 分类：quick/standard/full/custom
	Tags        []string           `bson:"tags" json:"tags"`               // 标签
	Config      string             `bson:"config" json:"config"`           // 扫描配置JSON
	IsBuiltin   bool               `bson:"is_builtin" json:"isBuiltin"`    // 是否内置模板
	UseCount    int                `bson:"use_count" json:"useCount"`      // 使用次数
	SortNumber  int                `bson:"sort_number" json:"sortNumber"`  // 排序号
	CreateTime  time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime  time.Time          `bson:"update_time" json:"updateTime"`
}

func (s *ScanTemplate) ManagementRestricted() bool {
	if PrivateSetting(s.Name) || PrivateSetting(s.Description) || PrivateSetting(s.Category) {
		return true
	}
	for _, tag := range s.Tags {
		if PrivateSetting(tag) {
			return true
		}
	}
	return RestrictedConfig(s.Config)
}

// GetId 实现 Identifiable 接口
func (s *ScanTemplate) GetId() primitive.ObjectID {
	return s.Id
}

// SetId 实现 Identifiable 接口
func (s *ScanTemplate) SetId(id primitive.ObjectID) {
	s.Id = id
}

// SetCreateTime 实现 Timestamped 接口
func (s *ScanTemplate) SetCreateTime(t time.Time) {
	s.CreateTime = t
}

// SetUpdateTime 实现 Timestamped 接口
func (s *ScanTemplate) SetUpdateTime(t time.Time) {
	s.UpdateTime = t
}

// ScanTemplateModel 扫描模板数据模型
type ScanTemplateModel struct {
	*BaseModel[ScanTemplate]
}

// NewScanTemplateModel 创建扫描模板模型
func NewScanTemplateModel(db *mongo.Database) *ScanTemplateModel {
	coll := db.Collection("scan_template")

	// 创建索引
	ctx := context.Background()
	indexes := []mongo.IndexModel{
		{Keys: bson.D{{Key: "name", Value: 1}}},
		{Keys: bson.D{{Key: "category", Value: 1}}},
		{Keys: bson.D{{Key: "tags", Value: 1}}},
		{Keys: bson.D{{Key: "is_builtin", Value: 1}}},
		{Keys: bson.D{{Key: "use_count", Value: -1}}},
		{Keys: bson.D{{Key: "sort_number", Value: 1}}},
		{Keys: bson.D{{Key: "create_time", Value: -1}}},
	}
	coll.Indexes().CreateMany(ctx, indexes)

	return &ScanTemplateModel{
		BaseModel: NewBaseModel[ScanTemplate](coll),
	}
}

// FindByCategory 按分类查找模板
func (m *ScanTemplateModel) FindByCategory(ctx context.Context, category string, page, pageSize int) ([]ScanTemplate, error) {
	page, pageSize = NormalizePage(page, pageSize)
	filter := bson.M{"category": category}
	return m.FindWithSort(ctx, filter, page, pageSize, "sort_number", 1)
}

// FindBuiltinTemplates 查找内置模板
func (m *ScanTemplateModel) FindBuiltinTemplates(ctx context.Context) ([]ScanTemplate, error) {
	filter := bson.M{"is_builtin": true}
	return m.FindWithSort(ctx, filter, 0, 0, "sort_number", 1)
}

// SearchTemplates 未筛选列表保留受限占位行，筛选时只统计可读记录。
func (m *ScanTemplateModel) SearchTemplates(ctx context.Context, keyword, category string, tags []string, page, pageSize int) ([]ScanTemplate, int64, error) {
	page, pageSize = NormalizePage(page, pageSize)
	filter := bson.M{}

	if keyword != "" {
		keyword = regexp.QuoteMeta(keyword)
		filter["$or"] = []bson.M{
			{"name": bson.M{"$regex": keyword, "$options": "i"}},
			{"description": bson.M{"$regex": keyword, "$options": "i"}},
		}
	}

	if category != "" {
		filter["category"] = category
	}

	if len(tags) > 0 {
		filter["tags"] = bson.M{"$in": tags}
	}
	if len(filter) != 0 {
		order := bson.D{{Key: "sort_number", Value: 1}, {Key: "_id", Value: 1}}
		return publicSearchPage(ctx, m.Coll, filter, order, page, pageSize, (*ScanTemplate).ManagementRestricted)
	}

	total, err := m.Count(ctx, filter)
	if err != nil {
		return nil, 0, err
	}

	templates, err := m.FindWithSort(ctx, filter, page, pageSize, "sort_number", 1)
	if err != nil {
		return nil, 0, err
	}

	return templates, total, nil
}

// IncrUseCount 增加使用次数
func (m *ScanTemplateModel) IncrUseCount(ctx context.Context, id string) error {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return err
	}
	_, err = m.Coll.UpdateOne(ctx, bson.M{"_id": oid}, bson.M{
		"$inc": bson.M{"use_count": 1},
		"$set": bson.M{"update_time": time.Now()},
	})
	return err
}

// PublicFacets 分类和标签必须来自可读的完整记录，不能单独从受限行提取。
func (m *ScanTemplateModel) PublicFacets(ctx context.Context) ([]string, []string, error) {
	cursor, err := m.Coll.Find(ctx, bson.M{})
	if err != nil {
		return nil, nil, err
	}
	defer cursor.Close(ctx)
	categories, tags := map[string]bool{}, map[string]bool{}
	for cursor.Next(ctx) {
		var row ScanTemplate
		if err := cursor.Decode(&row); err != nil {
			return nil, nil, err
		}
		if row.ManagementRestricted() {
			continue
		}
		if row.Category != "" {
			categories[row.Category] = true
		}
		for _, tag := range row.Tags {
			if tag != "" {
				tags[tag] = true
			}
		}
	}
	if err := cursor.Err(); err != nil {
		return nil, nil, err
	}
	return slices.Sorted(maps.Keys(categories)), slices.Sorted(maps.Keys(tags)), nil
}

// 删除只需要编号、内置标记和版本，不将受限内容放入删除条件。
func (m *ScanTemplateModel) DeleteCustom(ctx context.Context, old *ScanTemplate) (bool, error) {
	if old == nil || old.Id.IsZero() || old.IsBuiltin {
		return false, nil
	}
	filter := bson.M{"_id": old.Id, "$expr": bson.M{"$and": bson.A{
		storedFieldEquals("is_builtin", false, false),
		storedFieldEquals("update_time", time.Time{}, old.UpdateTime),
	}}}
	result, err := m.Coll.DeleteOne(ctx, filter)
	if err != nil {
		return false, err
	}
	return result.DeletedCount == 1, nil
}

// 管理操作以判定可读性时的原字段为准，防止无时间戳的并发修改绕过校验。
func (old *ScanTemplate) managementFilter() bson.M {
	return bson.M{"_id": old.Id, "$expr": bson.M{"$and": bson.A{
		storedFieldEquals("name", "", old.Name), storedFieldEquals("description", "", old.Description),
		storedFieldEquals("category", "", old.Category), storedFieldEquals("tags", nil, old.Tags),
		storedFieldEquals("config", "", old.Config), storedFieldEquals("is_builtin", false, old.IsBuiltin),
		storedFieldEquals("use_count", 0, old.UseCount),
		storedFieldEquals("sort_number", 0, old.SortNumber), storedFieldEquals("update_time", time.Time{}, old.UpdateTime),
	}}}
}

// RecordVisibleUse 仅管理页需要保证计数回执与返回的详情来自同一版本。
func (m *ScanTemplateModel) RecordVisibleUse(ctx context.Context, old *ScanTemplate) (bool, error) {
	if old == nil || old.Id.IsZero() || old.ManagementRestricted() {
		return false, nil
	}
	result, err := m.Coll.UpdateOne(ctx, old.managementFilter(), bson.M{
		"$inc": bson.M{"use_count": 1},
		"$set": bson.M{"update_time": nextRecordTime(old.UpdateTime)},
	}, options.Update().SetCollation(&options.Collation{Locale: "simple"}))
	if err != nil {
		return false, err
	}
	return result.MatchedCount == 1 && result.ModifiedCount == 1, nil
}

func (m *ScanTemplateModel) replaceCustom(ctx context.Context, old *ScanTemplate, update bson.M) error {
	if old == nil || old.Id.IsZero() || old.IsBuiltin || old.ManagementRestricted() {
		return ErrTemplateImportConflict
	}
	update["update_time"] = nextRecordTime(old.UpdateTime)
	result, err := m.Coll.UpdateOne(ctx, old.managementFilter(), bson.M{"$set": update},
		options.Update().SetCollation(&options.Collation{Locale: "simple"}))
	if err != nil {
		return err
	}
	if result.MatchedCount != 1 {
		return ErrTemplateImportConflict
	}
	return nil
}

func (m *ScanTemplateModel) Update(ctx context.Context, old, template *ScanTemplate) error {
	return m.replaceCustom(ctx, old, bson.M{
		"name":        template.Name,
		"description": template.Description,
		"category":    template.Category,
		"tags":        template.Tags,
		"config":      template.Config,
		"sort_number": template.SortNumber,
	})
}

// ExistsName 检查名称是否存在
func (m *ScanTemplateModel) ExistsName(ctx context.Context, name string, excludeId string) (bool, error) {
	filter := bson.M{"name": name}
	if excludeId != "" {
		oid, err := primitive.ObjectIDFromHex(excludeId)
		if err == nil {
			filter["_id"] = bson.M{"$ne": oid}
		}
	}
	return m.Exists(ctx, filter)
}

var ErrTemplateImportConflict = errors.New("template name is protected, ambiguous or changed")

// ImportCustom replaces only a single exact custom match. The import format
// does not carry sort order, usage or creation metadata.
func (m *ScanTemplateModel) ImportCustom(ctx context.Context, doc *ScanTemplate, skip bool) (imported bool, err error) {
	filter := bson.M{"name": doc.Name}
	matches, err := m.Find(ctx, filter, 1, 2)
	if err != nil {
		return false, err
	}
	if len(matches) == 0 {
		doc.IsBuiltin = false
		m.PrepareDocument(doc)
		result, err := m.Coll.UpdateOne(ctx, filter, bson.M{"$setOnInsert": doc}, options.Update().SetUpsert(true))
		if err != nil {
			return false, err
		}
		if result.UpsertedCount == 1 {
			return true, nil
		}
		if !skip {
			return false, ErrTemplateImportConflict
		}
		return false, nil
	}
	if skip {
		return false, nil
	}
	if len(matches) != 1 {
		return false, ErrTemplateImportConflict
	}
	err = m.replaceCustom(ctx, &matches[0], bson.M{
		"description": doc.Description, "category": doc.Category, "tags": doc.Tags, "config": doc.Config,
	})
	return err == nil, err
}

// BatchInsert 批量插入模板
func (m *ScanTemplateModel) BatchInsert(ctx context.Context, templates []ScanTemplate) error {
	if len(templates) == 0 {
		return nil
	}

	now := time.Now()
	docs := make([]interface{}, len(templates))
	for i := range templates {
		if templates[i].Id.IsZero() {
			templates[i].Id = primitive.NewObjectID()
		}
		templates[i].CreateTime = now
		templates[i].UpdateTime = now
		docs[i] = templates[i]
	}

	_, err := m.Coll.InsertMany(ctx, docs, options.InsertMany().SetOrdered(false))
	return err
}
