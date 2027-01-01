package model

import (
	"context"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/mongo/readpref"
)

// NotifyConfig 通知配置
type NotifyConfig struct {
	Id              primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Revision        string             `bson:"revision,omitempty" json:"-"`
	Name            string             `bson:"name" json:"name"`                        // 配置名称
	Provider        string             `bson:"provider" json:"provider"`                // 提供者类型: smtp, feishu, dingtalk, wecom, slack, discord, telegram, teams, gotify, webhook
	Config          string             `bson:"config" json:"-"`                         // Private. Only return a sanitized view.
	Status          string             `bson:"status" json:"status"`                    // enable/disable
	MessageTemplate string             `bson:"message_template" json:"messageTemplate"` // 自定义消息模板
	WebURL          string             `bson:"web_url" json:"webUrl"`                   // 前端URL，用于生成报告链接
	CreateTime      time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime      time.Time          `bson:"update_time" json:"updateTime"`
	// 高危过滤配置
	HighRiskFilter *HighRiskFilter `bson:"high_risk_filter,omitempty" json:"highRiskFilter,omitempty"`

	CredentialsUnavailable bool `bson:"-" json:"-"`
	protected              bool
	ciphertext             []byte
	storedHash             *int64
}

// HighRiskFilter 高危过滤配置
type HighRiskFilter struct {
	Enabled               bool     `bson:"enabled" json:"enabled"`                                // 是否启用高危过滤，false时全部通知
	HighRiskFingerprints  []string `bson:"high_risk_fingerprints" json:"highRiskFingerprints"`    // 高危指纹列表
	HighRiskPorts         []int    `bson:"high_risk_ports" json:"highRiskPorts"`                  // 高危端口列表
	HighRiskPocSeverities []string `bson:"high_risk_poc_severities" json:"highRiskPocSeverities"` // 高危POC严重级别: critical, high
	NewAssetNotify        bool     `bson:"new_asset_notify" json:"newAssetNotify"`                // 新资产发现时通知
	// T1.4: 明细开关（指针，nil 视为默认开，兼容旧配置缺字段）
	NewRiskNotify *bool `bson:"new_risk_notify,omitempty" json:"newRiskNotify,omitempty"` // 新风险明细是否通知（默认开）
	FixedNotify   *bool `bson:"fixed_notify,omitempty" json:"fixedNotify,omitempty"`      // 已修复漏洞是否通知（默认开）
}

// NotifyConfigModel 通知配置模型
type NotifyConfigModel struct {
	coll   *mongo.Collection
	shared cipher.AEAD
	local  bool
}

// NewNotifyConfigModel leaves protected channels locked. It never obtains a
// local key on behalf of the read-only console.
func NewNotifyConfigModel(db *mongo.Database) *NotifyConfigModel {
	coll := db.Collection("notify_config", options.Collection().SetReadPreference(readpref.Primary()))

	// 创建索引
	ctx := context.Background()
	indexes := []mongo.IndexModel{
		{Keys: bson.D{{Key: "provider", Value: 1}}},
		{Keys: bson.D{{Key: "status", Value: 1}}},
	}
	if _, err := coll.Indexes().CreateMany(ctx, indexes); err != nil {
		logx.Errorf("[NotifyConfig] create indexes failed: %T", err)
	}

	return &NotifyConfigModel{coll: coll}
}

// Insert 插入配置
func (m *NotifyConfigModel) Insert(ctx context.Context, doc *NotifyConfig) error {
	if doc.Id.IsZero() {
		doc.Id = primitive.NewObjectID()
	}
	doc.Revision = primitive.NewObjectID().Hex()
	now := time.Now()
	doc.CreateTime = now
	doc.UpdateTime = now
	if doc.Status == "" {
		doc.Status = "enable"
	}
	record, err := m.protectChannel(ctx, doc)
	if err != nil {
		return err
	}
	_, err = m.coll.InsertOne(ctx, record)
	if err == nil {
		doc.protected, doc.ciphertext, doc.storedHash = true, record.Sealed, nil
	}
	return err
}

// FindById 根据ID查找
func (m *NotifyConfigModel) FindById(ctx context.Context, id string) (*NotifyConfig, error) {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return nil, err
	}
	return m.findChannel(ctx, bson.M{"_id": oid})
}

// FindByProvider 根据提供者类型查找
func (m *NotifyConfigModel) FindByProvider(ctx context.Context, provider string) (*NotifyConfig, error) {
	return m.findChannel(ctx, bson.M{"provider": provider, "status": StatusEnable})
}

// Compute the additional concurrency check in the same read as the record.
// The projection wraps the document so stored fields cannot forge the result.
type channelSnapshot struct {
	Record storedChannel `bson:"record"`
	Hash   int64         `bson:"hash"`
}

func channelProjection() bson.M {
	return bson.M{"_id": 0, "record": "$$ROOT", "hash": bson.M{"$toHashedIndexKey": "$$ROOT"}}
}

func (m *NotifyConfigModel) findChannel(ctx context.Context, filter bson.M) (*NotifyConfig, error) {
	var stored channelSnapshot
	err := m.coll.FindOne(ctx, filter, options.FindOne().SetProjection(channelProjection())).Decode(&stored)
	if err != nil {
		if err == mongo.ErrNoDocuments {
			return nil, nil
		}
		return nil, err
	}
	doc := m.readChannel(ctx, stored.Record)
	doc.storedHash = &stored.Hash
	return &doc, nil
}

// FindAll 查找所有配置
func (m *NotifyConfigModel) FindAll(ctx context.Context) ([]NotifyConfig, error) {
	opts := options.Find().SetSort(bson.D{{Key: "create_time", Value: -1}})
	return m.findChannels(ctx, bson.M{}, opts)
}

// FindEnabled 查找所有启用的配置
func (m *NotifyConfigModel) FindEnabled(ctx context.Context) ([]NotifyConfig, error) {
	return m.findChannels(ctx, bson.M{"status": StatusEnable})
}

func (m *NotifyConfigModel) findChannels(ctx context.Context, filter bson.M, opts ...*options.FindOptions) ([]NotifyConfig, error) {
	opts = append(opts, options.Find().SetProjection(channelProjection()))
	cursor, err := m.coll.Find(ctx, filter, opts...)
	if err != nil {
		return nil, err
	}
	var rows []channelSnapshot
	if err = cursor.All(ctx, &rows); err != nil {
		return nil, err
	}
	docs := make([]NotifyConfig, 0, len(rows))
	for _, row := range rows {
		doc := m.readChannel(ctx, row.Record)
		doc.storedHash = &row.Hash
		docs = append(docs, doc)
	}
	return docs, nil
}

// Older documents have no revision. Include the persisted millisecond timestamp
// so writes from older API instances also invalidate a previously read version.
func (c *NotifyConfig) EditRevision() string {
	revision := c.Revision
	if revision != "" {
		if _, err := primitive.ObjectIDFromHex(revision); err != nil {
			// Keep malformed legacy values distinct without echoing their contents.
			digest := sha256.Sum256([]byte(c.Id.Hex() + "/" + revision))
			revision = "legacy-" + hex.EncodeToString(digest[:])
		}
	}
	return revision + "." + strconv.FormatInt(c.UpdateTime.UnixMilli(), 10)
}

func (original *NotifyConfig) editFilter() bson.M {
	// Compare the whole value, not a matching array element. A legacy writer
	// may have changed fields without advancing the revision.
	current, expected := bson.A{}, bson.A{}
	if original.storedHash != nil {
		// Supplement exact checks for fields which must stay out of the
		// predicate, including legacy plaintext credentials.
		current = append(current, bson.M{"$toHashedIndexKey": "$$ROOT"})
		expected = append(expected, *original.storedHash)
	}
	match := func(field string, fallback, value any) {
		current = append(current, bson.M{"$ifNull": bson.A{"$" + field, fallback}})
		expected = append(expected, value)
	}
	matchText := func(field, value string) {
		// Never copy private legacy metadata into a query or profiler log.
		if PrivateSetting(value) || field == "web_url" && strings.ContainsAny(value, "@?#") {
			current = append(current, bson.M{"$type": "$" + field})
			expected = append(expected, "string")
			return
		}
		match(field, "", value)
	}
	matchText("provider", original.Provider)
	if _, err := primitive.ObjectIDFromHex(original.Revision); err == nil || original.Revision == "" {
		match("revision", "", original.Revision)
	}
	matchText("name", original.Name)
	matchText("status", original.Status)
	matchText("web_url", original.WebURL)
	matchText("message_template", original.MessageTemplate)
	match("update_time", time.Time{}, original.UpdateTime)
	match("create_time", time.Time{}, original.CreateTime)
	if f := original.HighRiskFilter; f == nil {
		match("high_risk_filter", nil, nil)
	} else {
		current = append(current, bson.M{"$type": "$high_risk_filter"})
		expected = append(expected, "object")
		match("high_risk_filter.enabled", false, f.Enabled)
		match("high_risk_filter.new_asset_notify", false, f.NewAssetNotify)
		match("high_risk_filter.new_risk_notify", nil, f.NewRiskNotify)
		match("high_risk_filter.fixed_notify", nil, f.FixedNotify)
		match("high_risk_filter.high_risk_ports", nil, f.HighRiskPorts)
		if !slices.ContainsFunc(f.HighRiskFingerprints, PrivateSetting) {
			match("high_risk_filter.high_risk_fingerprints", nil, f.HighRiskFingerprints)
		}
		if !slices.ContainsFunc(f.HighRiskPocSeverities, PrivateSetting) {
			match("high_risk_filter.high_risk_poc_severities", nil, f.HighRiskPocSeverities)
		}
	}
	if original.ciphertext != nil {
		current = append(current, "$config", "$sealed_config")
		expected = append(expected, notifyConfigMarker, original.ciphertext)
	} else if !original.CredentialsUnavailable {
		// Do not include the plaintext of a legacy channel in the predicate.
		current = append(current, bson.M{"$type": "$config"}, bson.M{"$type": "$sealed_config"})
		expected = append(expected, "string", "missing")
	}
	return bson.M{"_id": original.Id, "$expr": bson.M{"$eq": bson.A{current, bson.M{"$literal": expected}}}}
}

// UpdateChannel 仅更新读取时的同一渠道版本，避免覆盖并发更换的目的地或凭据。
func (m *NotifyConfigModel) UpdateChannel(ctx context.Context, original *NotifyConfig, changes bson.M) error {
	update := bson.M{}
	config, replacing := original.Config, false
	for field, value := range changes {
		switch field {
		case "config":
			config, replacing = value.(string)
			if !replacing {
				return ErrNotifyCredentialsUnavailable
			}
		case "name", "status", "message_template", "web_url", "high_risk_filter":
			update[field] = value
		default:
			return ErrNotifyCredentialsUnavailable
		}
	}
	disableOnly := len(changes) == 1 && changes["status"] == StatusDisable
	if original.CredentialsUnavailable {
		if !disableOnly {
			return ErrNotifyCredentialsUnavailable
		}
	} else if replacing || !original.protected {
		// Migrate legacy data in the same conditional update as the edit.
		data, err := m.sealChannel(ctx, original, config)
		if err != nil && !disableOnly {
			return err
		}
		if err == nil {
			update["config"], update["sealed_config"] = notifyConfigMarker, data
		}
	}
	now := time.Now().Truncate(time.Millisecond)
	if !now.After(original.UpdateTime) {
		now = original.UpdateTime.Add(time.Millisecond)
	}
	update["update_time"] = now
	update["revision"] = primitive.NewObjectID().Hex()
	result, err := m.coll.UpdateOne(ctx, original.editFilter(), bson.M{"$set": update})
	if err == nil && result.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

// Delete 删除配置
func (m *NotifyConfigModel) Delete(ctx context.Context, original *NotifyConfig) error {
	result, err := m.coll.DeleteOne(ctx, original.editFilter())
	if err == nil && result.DeletedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

// CreateChannel 对已有渠道不做覆盖。仅携带新建表单时，不能静默清掉原有凭据。
// 并发创建同一提供者时使用确定的 ID，与已有的随机 ID 记录兼容。
func (m *NotifyConfigModel) CreateChannel(ctx context.Context, doc *NotifyConfig) error {
	sum := sha256.Sum256([]byte("notify_config/provider/" + doc.Provider))
	copy(doc.Id[:], sum[:])
	doc.Revision = primitive.NewObjectID().Hex()
	doc.CreateTime = time.Now()
	doc.UpdateTime = doc.CreateTime
	if doc.Status == "" {
		doc.Status = "enable"
	}
	record, err := m.protectChannel(ctx, doc)
	if err != nil {
		return err
	}
	result, err := m.coll.UpdateOne(ctx, bson.M{"provider": doc.Provider}, bson.M{"$setOnInsert": record}, options.Update().SetUpsert(true))
	if err == nil && result.UpsertedCount != 1 {
		return mongo.ErrNoDocuments
	}
	if err == nil {
		doc.protected, doc.ciphertext, doc.storedHash = true, record.Sealed, nil
	}
	return err
}
