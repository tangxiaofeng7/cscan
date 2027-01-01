package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/mongo/readpref"
)

// APIConfig API配置
// 安全说明:Key/Secret 是敏感凭证,使用 json:"-" 永不序列化到 JSON 响应中,
// 调用方必须显式构造仅显示凭据是否存在的展示对象。
type APIConfig struct {
	Id       primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Revision string             `bson:"revision,omitempty" json:"revision,omitempty"`
	Platform string             `bson:"platform" json:"platform"` // fofa/hunter/quake
	Key      string             `bson:"key" json:"-"`             // 凭证,永不序列化
	Secret   string             `bson:"secret" json:"-"`          // 凭证,永不序列化
	Version  string             `bson:"version" json:"version"`   // fofa版本: v4/v5
	Status   string             `bson:"status" json:"status"`

	SealedSecret      []byte              `bson:"sealed_secret,omitempty" json:"-"`
	SealedCredentials platformCredentials `bson:"sealed_credentials,omitempty" json:"-"`

	CreateTime time.Time `bson:"create_time" json:"createTime"`
	UpdateTime time.Time `bson:"update_time" json:"updateTime"`
}

// APIConfigModel API配置模型
type APIConfigModel struct {
	coll *mongo.Collection
}

// NewAPIConfigModel 创建API配置模型
func NewAPIConfigModel(db *mongo.Database) *APIConfigModel {
	return &APIConfigModel{
		coll: db.Collection("api_config", options.Collection().SetReadPreference(readpref.Primary())),
	}
}

func (m *APIConfigModel) Insert(ctx context.Context, doc *APIConfig) error {
	if doc.Platform != "ai" && (doc.Key != "" || doc.Secret != "") {
		return ErrPlatformCredentialsUnavailable
	}
	if doc.Id.IsZero() {
		doc.Id = primitive.NewObjectID()
	}
	now := time.Now()
	doc.CreateTime = now
	doc.UpdateTime = now
	_, err := m.coll.InsertOne(ctx, doc)
	return err
}

const InitialAPIConfigRevision = "initial"

var ErrAPIConfigConflict = errors.New("platform configuration already exists or has changed")

func platformConfigID(platform string) (id primitive.ObjectID) {
	sum := sha256.Sum256([]byte("api_config/platform/" + platform))
	copy(id[:], sum[:])
	return id
}

// InsertPlatform preserves legacy IDs. The platform filter matches disabled
// records too. Concurrent first writes target the same MongoDB _id, so only
// one can insert even if both upserts initially see an empty collection.
// This ID is not a creation timestamp. Use CreateTime for display and sorting.
func (m *APIConfigModel) InsertPlatform(ctx context.Context, doc *APIConfig) error {
	if doc.Platform != "ai" && (doc.Key != "" || doc.Secret != "") {
		return ErrPlatformCredentialsUnavailable
	}
	doc.Id = platformConfigID(doc.Platform)
	doc.CreateTime = time.Now()
	doc.UpdateTime = doc.CreateTime
	result, err := m.coll.UpdateOne(ctx, bson.M{"platform": doc.Platform},
		bson.M{"$setOnInsert": doc}, options.Update().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) || (err == nil && result.UpsertedCount != 1) {
		return ErrAPIConfigConflict
	}
	return err
}

func (m *APIConfigModel) FindByPlatform(ctx context.Context, platform string) (*APIConfig, error) {
	var doc APIConfig
	err := m.coll.FindOne(ctx, bson.M{"platform": platform, "status": "enable"}).Decode(&doc)
	if err != nil {
		if err == mongo.ErrNoDocuments {
			return nil, nil
		}
		return nil, err
	}
	return &doc, nil
}

// FindAIConfigForEdit includes disabled records so the editor cannot mistake
// one for a new installation. Never pick an arbitrary row from duplicates.
func (m *APIConfigModel) FindAIConfigForEdit(ctx context.Context) (*APIConfig, error) {
	cursor, err := m.coll.Find(ctx, bson.M{"platform": "ai"}, options.Find().SetLimit(2))
	if err != nil {
		return nil, err
	}
	var rows []APIConfig
	if err := cursor.All(ctx, &rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	if len(rows) != 1 {
		return nil, ErrAPIConfigConflict
	}
	doc := &rows[0]
	if doc.Status == StatusDisable {
		return &APIConfig{Status: StatusDisable}, nil
	}
	if doc.Status != StatusEnable || doc.Id.IsZero() {
		return nil, ErrAPIConfigConflict
	}
	if doc.Revision == "" {
		doc.Revision = InitialAPIConfigRevision
	} else if rev, err := primitive.ObjectIDFromHex(doc.Revision); err != nil || rev.Hex() != doc.Revision {
		return nil, ErrAPIConfigConflict
	}
	return doc, nil
}

func (m *APIConfigModel) FindAll(ctx context.Context) ([]APIConfig, error) {
	cursor, err := m.coll.Find(ctx, bson.M{})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var docs []APIConfig
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}

func (m *APIConfigModel) Update(ctx context.Context, id, platform string, update bson.M) error {
	return m.update(ctx, id, platform, nil, update)
}

func platformRevisionMatch(expected string) any {
	if expected == "" || expected == InitialAPIConfigRevision {
		return bson.M{"$in": bson.A{nil, ""}}
	}
	return expected
}

// UpdateAIConfig 在同一次写入中复核读取的配置。旧版本写入者不一定会递增 revision。
func (m *APIConfigModel) UpdateAIConfig(ctx context.Context, previous *APIConfig, key string, sealed []byte, revision string) error {
	if previous == nil || previous.Platform != "ai" || previous.Status != StatusEnable || previous.Id.IsZero() ||
		previous.Revision == "" || revision == "" || revision == previous.Revision {
		return ErrAPIConfigConflict
	}
	filter := bson.M{
		"_id": previous.Id, "platform": "ai", "status": StatusEnable,
		"revision": platformRevisionMatch(previous.Revision), "key": previous.Key,
		"sealed_secret": previous.SealedSecret, "update_time": previous.UpdateTime,
	}
	// 兼容未写入空字段的旧记录。查询条件不包含明文凭据。
	if previous.Key == "" {
		filter["key"] = bson.M{"$in": bson.A{nil, ""}}
	}
	if previous.UpdateTime.IsZero() {
		filter["update_time"] = bson.M{"$in": bson.A{nil, previous.UpdateTime}}
	}
	if previous.Secret == "" {
		filter["secret"] = bson.M{"$in": bson.A{nil, ""}}
	} else {
		filter["secret"] = bson.M{"$type": "string", "$ne": ""}
	}
	result, err := m.coll.UpdateOne(ctx, filter, bson.M{"$set": bson.M{
		"key": key, "secret": "", "sealed_secret": sealed, "revision": revision, "update_time": time.Now(),
	}})
	if err == nil && result.MatchedCount != 1 {
		return ErrAPIConfigConflict
	}
	return err
}

// A client without a revision may edit a legacy row once. It cannot
// overwrite a versioned record without first loading its latest revision.
func (m *APIConfigModel) UpdatePlatform(ctx context.Context, id, platform, expected string, update bson.M) error {
	err := m.update(ctx, id, platform, platformRevisionMatch(expected), update)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return ErrAPIConfigConflict
	}
	return err
}

func (m *APIConfigModel) update(ctx context.Context, id, platform string, revision any, update bson.M) error {
	if platform != "ai" {
		for _, field := range []string{"key", "secret"} {
			if value, ok := update[field]; ok && value != "" {
				return ErrPlatformCredentialsUnavailable
			}
		}
	}
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return err
	}
	update["update_time"] = time.Now()
	filter := bson.M{"_id": oid, "platform": platform}
	if revision != nil {
		filter["revision"] = revision
		if platform == "ai" {
			// A concurrent disable must also win if it left the revision unchanged.
			filter["status"] = StatusEnable
		}
	}
	result, err := m.coll.UpdateOne(ctx, filter, bson.M{"$set": update})
	if err == nil && result.MatchedCount != 1 {
		return mongo.ErrNoDocuments
	}
	return err
}
