package model

import (
	"bytes"
	"context"
	"errors"
	"strings"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// OnlineAssetStore is shared by all three provider import paths. A duplicate
// must not refresh the inventory, its target timestamp or its history.
type OnlineAssetStore struct {
	assets  *AssetModel
	history *AssetHistoryModel
	targets *AssetTargetMetaModel
}

func NewOnlineAssetStore(db *mongo.Database) *OnlineAssetStore {
	return &OnlineAssetStore{assets: NewAssetModel(db), history: NewAssetHistoryModel(db), targets: NewAssetTargetMetaModel(db)}
}

// 新手工登记明确写入 online_import=false。跨入口按业务键约束，旧库中无标记的行保持原样。
// 保留原在线索引，避免已有库的索引定义冲突。
func (m *AssetModel) ensureImportIndexes(ctx context.Context) error {
	m.importIndexMu.Lock()
	defer m.importIndexMu.Unlock()
	if m.importIndexesReady {
		return nil
	}
	_, err := m.coll.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "port", Value: 1}, {Key: "host", Value: 1}},
			Options: options.Index().SetName("inventory_import_port_host").SetUnique(true).
				SetPartialFilterExpression(bson.M{"online_import": bson.M{"$exists": true}, "port": bson.M{"$gt": 0}})},
		{Keys: bson.D{{Key: "host", Value: 1}, {Key: "port", Value: 1}, {Key: "online_import", Value: 1}},
			Options: options.Index().SetName("online_import_host_port").SetUnique(true).
				SetPartialFilterExpression(bson.M{"online_import": true, "port": bson.M{"$gt": 0}})},
		{Keys: bson.D{{Key: "authority", Value: 1}, {Key: "online_import", Value: 1}},
			Options: options.Index().SetName("online_import_authority").SetUnique(true).
				SetPartialFilterExpression(bson.M{"online_import": true, "port": bson.M{"$lte": 0}})},
	})
	m.importIndexesReady = err == nil
	return err
}

type OnlineAssetWrite int

const (
	OnlineAssetSkipped OnlineAssetWrite = iota
	OnlineAssetCreated
	OnlineAssetRepaired
)

var manualHostCollation = options.Collation{Locale: "en", Strength: 2}

// InsertPendingImport 只在业务键首次出现时写入，返回最初的回执而非重试时的输入。
func (m *AssetModel) InsertPendingImport(ctx context.Context, asset *Asset, planID string) (*Asset, error) {
	if err := m.ensureImportIndexes(ctx); err != nil {
		return nil, err
	}
	asset.Id = primitive.NewObjectID()
	asset.FirstSeenTime = asset.CreateTime
	asset.FirstSeenTaskId = planID
	asset.PendingImport = SnapshotFromAsset(asset, planID, asset.CreateTime, nil)
	asset.PendingImport.Id = primitive.NewObjectID()

	// Read only the original receipt. Never rebuild history from a retry or
	// from a row that may have been edited since the first write.
	var saved Asset
	filter := assetInsertFilter(asset)
	projection := bson.M{"_id": 1, "source": 1, "pending_import": 1}
	if asset.Source == "import" {
		// 手工重复登记按原记录的归属查询归档状态，包括绑定域名的 IP。
		projection["host"], projection["domain"] = 1, 1
	}
	insert := struct {
		Row    *Asset `bson:",inline"`
		Online bool   `bson:"online_import"`
	}{asset, asset.Source != "import"}
	opts := options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After).
		SetProjection(projection)
	read := options.FindOne().SetProjection(projection)
	// 旧库可能保留了域名的原始大小写。手工登记仍按主机和端口原子去重，保留旧行及其回执。
	if asset.Source == "import" && asset.Port > 0 && asset.Domain != "" {
		opts.SetCollation(&manualHostCollation)
		read.SetCollation(&manualHostCollation)
	}
	write := func() error {
		return m.coll.FindOneAndUpdate(ctx, filter, bson.M{"$setOnInsert": insert}, opts).Decode(&saved)
	}
	var err error
	if asset.Source == "import" && asset.OrgId != "" {
		// Only API-side manual registrations need to acquire this reference.
		// The persisted pending copy protects history until completion.
		err = NewOrganizationModel(m.coll.Database()).withImportReference(ctx, asset, write)
	} else {
		err = write()
	}
	if mongo.IsDuplicateKeyError(err) {
		// 仅当同一业务键已存在时才能复用并发写入者的回执。
		err = m.coll.FindOne(ctx, filter, read).Decode(&saved)
	}
	if err != nil {
		return nil, err
	}
	first := saved.PendingImport
	if saved.Id.IsZero() || (saved.Id == asset.Id && (first == nil ||
		first.Id != asset.PendingImport.Id || saved.Source != asset.Source)) {
		return nil, errors.New("incomplete first import receipt")
	}
	// 已完成的旧记录允许没有待补历史。手工登记和在线来源不能互相代补。
	if first != nil && (first.Source == "import") != (saved.Source == "import") {
		return nil, errors.New("conflicting pending import ownership")
	}
	return &saved, nil
}

func (s *OnlineAssetStore) Insert(ctx context.Context, asset *Asset, planID string) (OnlineAssetWrite, error) {
	saved, err := s.assets.InsertPendingImport(ctx, asset, planID)
	if err != nil {
		return OnlineAssetSkipped, err
	}
	first := saved.PendingImport
	if first == nil || first.Source == "import" {
		return OnlineAssetSkipped, nil
	}
	if first.Id.IsZero() || first.AssetId != saved.Id.Hex() ||
		(first.Source != "onlineapi" && !strings.HasPrefix(first.Source, "onlineapi-") && !strings.HasPrefix(first.Source, "space_engine-")) {
		return OnlineAssetSkipped, errors.New("invalid pending online import")
	}
	if err := s.history.EnsureImportHistory(ctx, first); err != nil {
		return OnlineAssetSkipped, err
	}
	if err := s.targets.EnsureForAsset(ctx, first.Host, first.Domain, nil); err != nil {
		return OnlineAssetSkipped, err
	}
	if err := s.assets.CompleteImport(ctx, saved); err != nil {
		return OnlineAssetSkipped, err
	}
	if saved.Id == asset.Id {
		return OnlineAssetCreated, nil
	}
	return OnlineAssetRepaired, nil
}

// The pending copy preserves the original values across later edits. The
// stable history ID makes a retry safe after a successful but unacknowledged write.
func (m *AssetHistoryModel) EnsureImportHistory(ctx context.Context, doc *AssetHistory) error {
	_, err := m.coll.InsertOne(ctx, doc)
	if !mongo.IsDuplicateKeyError(err) {
		return err
	}
	// 编号相同并不能证明已保存的是原事件。按模型重新编码，统一时间精度和字段顺序。
	var saved AssetHistory
	if err := m.coll.FindOne(ctx, bson.M{"_id": doc.Id, "assetId": doc.AssetId}).Decode(&saved); err != nil {
		return err
	}
	want, err := bson.Marshal(doc)
	if err != nil {
		return err
	}
	got, err := bson.Marshal(&saved)
	if err != nil {
		return err
	}
	if !bytes.Equal(want, got) {
		return errors.New("asset history receipt mismatch")
	}
	return nil
}

func (m *AssetModel) CompleteImport(ctx context.Context, doc *Asset) error {
	result, err := m.coll.UpdateOne(ctx, bson.M{"_id": doc.Id, "pending_import": doc.PendingImport},
		bson.M{"$unset": bson.M{"pending_import": ""}})
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		// Another retry may already have completed the same record.
		return m.coll.FindOne(ctx, bson.M{"_id": doc.Id, "pending_import": bson.M{"$exists": false}}).Err()
	}
	return nil
}

func (m *AssetHistoryModel) FieldChangesPage(ctx context.Context, assetID string, page, size int) ([]AssetHistory, int64, error) {
	filter := bson.M{"assetId": assetID}
	total, err := m.coll.CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	cursor, err := m.coll.Find(ctx, filter, options.Find().
		SetSort(bson.D{{Key: "create_time", Value: -1}, {Key: "_id", Value: -1}}).
		SetSkip(int64(page-1)*int64(size)).SetLimit(int64(size)).
		SetProjection(bson.M{"header": 0, "body": 0, "banner": 0, "screenshot": 0, "cert": 0}))
	if err != nil {
		return nil, 0, err
	}
	defer cursor.Close(ctx)
	var docs []AssetHistory
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, 0, err
	}
	return docs, total, nil
}
