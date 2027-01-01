package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"cscan/pkg/utils"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// BlacklistConfig 全局黑名单配置
type BlacklistConfig struct {
	Id         primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Rules      string             `bson:"rules" json:"rules"`   // 黑名单规则，每行一条
	Status     string             `bson:"status" json:"status"` // enable/disable
	CreateTime time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime time.Time          `bson:"update_time" json:"updateTime"`
}

// BlacklistConfigModel 黑名单配置模型
type BlacklistConfigModel struct {
	coll *mongo.Collection
}

// NewBlacklistConfigModel 创建黑名单配置模型
func NewBlacklistConfigModel(db *mongo.Database) *BlacklistConfigModel {
	// 全局单例不按 status 检索，读取时也不应在请求上下文之外建索引。
	return &BlacklistConfigModel{coll: db.Collection("blacklist_config")}
}

// Get 仅在空库允许首次编辑。保留结构正确的原始文本供管理员修正语法错误。
func (m *BlacklistConfigModel) Get(ctx context.Context) (*BlacklistConfig, error) {
	doc, err := m.load(ctx)
	if err == mongo.ErrNoDocuments {
		return &BlacklistConfig{Status: "enable"}, nil
	}
	return doc, err
}

// SeedBuiltin 只初始化没有记录的库。已有空规则和停用状态都是明确的用户选择。
func (m *BlacklistConfigModel) SeedBuiltin(ctx context.Context, rules string) (int, error) {
	now := time.Now()
	doc := &BlacklistConfig{Rules: rules, Status: "enable", CreateTime: now, UpdateTime: now}
	return seedBuiltins(ctx, m.coll, []builtinSeed{{"global", bson.M{}, doc, &doc.Id}})
}

var ErrBlacklistConflict = errors.New("blacklist configuration has changed")

// EditRevision 兼容没有修改时间的旧文档。版本仅用于并发控制。
func (doc *BlacklistConfig) EditRevision() string {
	if doc == nil || doc.Id.IsZero() {
		return "initial"
	}
	data := doc.Id.Hex() + ":" + strconv.FormatInt(doc.UpdateTime.UnixMilli(), 10) + ":" + doc.Status + ":" + doc.Rules
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:])
}

// Save 保存黑名单配置，不能用并发首写覆盖已存在的选择。
func (m *BlacklistConfigModel) Save(ctx context.Context, doc *BlacklistConfig) error {
	return m.SaveIfCurrent(ctx, doc, "")
}

// SaveIfCurrent 旧客户端可省略版本，所有写入都要核对本次读取到的原值。
func (m *BlacklistConfigModel) SaveIfCurrent(ctx context.Context, doc *BlacklistConfig, revision string) error {
	existing, err := m.load(ctx)
	if err != nil && err != mongo.ErrNoDocuments {
		return err
	}
	if revision != "" && revision != existing.EditRevision() {
		return ErrBlacklistConflict
	}

	if existing != nil {
		doc.Id = existing.Id
		doc.UpdateTime = nextRecordTime(existing.UpdateTime)
		update := bson.M{
			"rules":       doc.Rules,
			"status":      doc.Status,
			"update_time": doc.UpdateTime,
		}
		// 表达式按整个值比较，避免数组的某一项碰巧等于原值。
		filter := bson.M{"_id": existing.Id, "$expr": bson.M{"$and": bson.A{
			bson.M{"$eq": bson.A{"$rules", bson.M{"$literal": existing.Rules}}},
			bson.M{"$eq": bson.A{"$status", existing.Status}},
			bson.M{"$eq": bson.A{bson.M{"$ifNull": bson.A{"$update_time", time.Time{}}}, existing.UpdateTime}},
		}}}
		result, err := m.coll.UpdateOne(ctx, filter, bson.M{"$set": update})
		if err == nil && result.MatchedCount != 1 {
			return ErrBlacklistConflict
		}
		return err
	}

	// 与 SeedBuiltin 共用唯一预留编号，不改变初始化历史中的 done。
	history := m.coll.Database().Collection("builtin_seed_history")
	raw, err := history.FindOneAndUpdate(ctx, bson.M{"_id": m.coll.Name() + ":global"},
		bson.M{"$setOnInsert": bson.M{"reserved": primitive.NewObjectID()}},
		options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Raw()
	if err != nil {
		return err
	}
	id, ok := raw.Lookup("reserved").ObjectIDOK()
	if !ok || id.IsZero() {
		return errors.New("invalid reserved blacklist identity")
	}
	doc.Id = id
	doc.CreateTime = nextRecordTime(time.Time{})
	doc.UpdateTime = doc.CreateTime
	if doc.Status == "" {
		doc.Status = "enable"
	}
	result, err := m.coll.UpdateOne(ctx, bson.M{}, bson.M{"$setOnInsert": doc}, options.Update().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) || (err == nil && result.UpsertedCount != 1) {
		return ErrBlacklistConflict
	}
	return err
}

// 管理和执行共用相同的结构检查，避免缺失、歧义或非字符串字段变成空规则。
func (m *BlacklistConfigModel) load(ctx context.Context) (*BlacklistConfig, error) {
	cur, err := m.coll.Find(ctx, bson.M{}, options.Find().SetLimit(2))
	if err != nil {
		return nil, err
	}
	var docs []bson.Raw
	if err := cur.All(ctx, &docs); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(docs) == 0 {
		return nil, mongo.ErrNoDocuments
	}
	if len(docs) != 1 {
		return nil, errors.New("ambiguous blacklist configuration")
	}
	raw := docs[0]
	elements, err := raw.Elements()
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	for _, element := range elements {
		key := element.Key()
		switch strings.ToLower(key) {
		case "_id", "rules", "status":
			if key != strings.ToLower(key) || seen[key] {
				return nil, errors.New("ambiguous blacklist field")
			}
			seen[key] = true
		}
	}
	_, rulesOK := raw.Lookup("rules").StringValueOK()
	status, statusOK := raw.Lookup("status").StringValueOK()
	id, idOK := raw.Lookup("_id").ObjectIDOK()
	if !idOK || id.IsZero() || !statusOK || !rulesOK || (status != "enable" && status != "disable") {
		return nil, errors.New("invalid blacklist configuration")
	}
	var doc BlacklistConfig
	if err := bson.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// GetRules 必须读到唯一的明确配置。管理页用于首次编辑的默认值不能当作执行授权。
func (m *BlacklistConfigModel) GetRules(ctx context.Context) ([]string, error) {
	doc, err := m.load(ctx)
	if err != nil {
		return nil, err
	}
	rules, issues := utils.ParseBlacklistRules(doc.Rules)
	if len(issues) != 0 {
		return nil, errors.New("invalid blacklist rules")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if doc.Status == "disable" {
		return nil, nil
	}
	return rules, nil
}
