package model

import (
	"context"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// DirScanResult 目录扫描结果
type DirScanResult struct {
	Id            primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	MainTaskId    string             `bson:"main_task_id" json:"mainTaskId"`
	Authority     string             `bson:"authority" json:"authority"`
	Host          string             `bson:"host" json:"host"`
	Port          int                `bson:"port" json:"port"`
	URL           string             `bson:"url" json:"url"`
	Path          string             `bson:"path" json:"path"`
	StatusCode    int                `bson:"status_code" json:"statusCode"`
	ContentLength int64              `bson:"content_length" json:"contentLength"`
	ContentType   string             `bson:"content_type" json:"contentType"`
	Title         string             `bson:"title" json:"title"`
	RedirectURL   string             `bson:"redirect_url" json:"redirectUrl"`
	ContentWords  int64              `bson:"content_words" json:"contentWords"`
	ContentLines  int64              `bson:"content_lines" json:"contentLines"`
	Duration      int64              `bson:"duration" json:"duration"`
	Request       string             `bson:"request,omitempty" json:"request,omitempty"`
	Response      string             `bson:"response,omitempty" json:"response,omitempty"`
	CreateTime    time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime    time.Time          `bson:"update_time" json:"updateTime"`
	ScanTime      time.Time          `bson:"scan_time,omitempty" json:"scanTime,omitempty"`
	Version       int64              `bson:"version,omitempty" json:"version,omitempty"`
}

// DirScanResultModel 目录扫描结果模型
type DirScanResultModel struct {
	coll        *mongo.Collection
	indexMu     sync.Mutex
	ledgerReady bool
}

// 保留普通 URL 查询索引，覆盖旧库可能重复的行。
var dirScanResultIndexes = []mongo.IndexModel{
	{Keys: bson.D{{Key: "main_task_id", Value: 1}}},
	{Keys: bson.D{{Key: "report_pending.main_task_id", Value: 1}}},
	{Keys: bson.D{{Key: "authority", Value: 1}}},
	{Keys: bson.D{{Key: "url", Value: 1}}},
	{Keys: bson.D{{Key: "create_time", Value: -1}}},
	{Keys: bson.D{{Key: "update_time", Value: -1}}},
	{Keys: bson.D{
		{Key: "authority", Value: 1},
		{Key: "host", Value: 1},
		{Key: "port", Value: 1},
		{Key: "scan_time", Value: -1},
	}},
	{Keys: bson.D{{Key: "scan_time", Value: -1}}},
	{Keys: bson.D{{Key: "version", Value: 1}}},
	{Keys: bson.D{{Key: "status_code", Value: 1}}},
}

// NewDirScanResultModel 全局集合模型
func NewDirScanResultModel(db *mongo.Database) *DirScanResultModel {
	coll := db.Collection("dirscan_result")
	if err := ensureIndexes(coll, dirScanResultIndexes); err != nil {
		logx.Errorf("[DirScanResultModel] ensureIndexes failed for %s: %T", coll.Name(), err)
	}
	return &DirScanResultModel{
		coll: coll,
	}
}

// Collection 返回底层集合
func (m *DirScanResultModel) Collection() *mongo.Collection {
	return m.coll
}

// EnsureIndexes 创建索引
func (m *DirScanResultModel) EnsureIndexes(ctx context.Context) error {
	_, err := m.coll.Indexes().CreateMany(ctx, dirScanResultIndexes)
	if err != nil {
		return err
	}
	return m.ensureLedgerIndex(ctx)
}

// 只约束新建台账。索引键与 upsert 等值条件一致，MongoDB 可重试并发首写。
// 同名索引定义冲突不能被通用查询索引的容错逻辑忽略。
func (m *DirScanResultModel) ensureLedgerIndex(ctx context.Context) error {
	m.indexMu.Lock()
	defer m.indexMu.Unlock()
	if m.ledgerReady {
		return nil
	}
	_, err := m.coll.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{{Key: "url", Value: -1}},
		Options: options.Index().SetName("directory_ledger_url").SetUnique(true).
			SetPartialFilterExpression(bson.M{"ledger_unique": true}),
	})
	m.ledgerReady = err == nil
	return err
}

// Insert 插入单条记录
func (m *DirScanResultModel) Insert(ctx context.Context, doc *DirScanResult) error {
	if doc.Id.IsZero() {
		doc.Id = primitive.NewObjectID()
	}
	now := time.Now()
	if doc.CreateTime.IsZero() {
		doc.CreateTime = now
	}
	if doc.UpdateTime.IsZero() {
		doc.UpdateTime = now
	}
	if doc.ScanTime.IsZero() {
		doc.ScanTime = now
	}
	if doc.Version == 0 {
		doc.Version = 1
	}
	_, err := m.coll.InsertOne(ctx, doc)
	return err
}

// InsertMany 批量插入
func (m *DirScanResultModel) InsertMany(ctx context.Context, docs []*DirScanResult) error {
	if len(docs) == 0 {
		return nil
	}
	now := time.Now()
	var documents []interface{}
	for _, doc := range docs {
		if doc.Id.IsZero() {
			doc.Id = primitive.NewObjectID()
		}
		if doc.CreateTime.IsZero() {
			doc.CreateTime = now
		}
		if doc.UpdateTime.IsZero() {
			doc.UpdateTime = now
		}
		if doc.ScanTime.IsZero() {
			doc.ScanTime = now
		}
		if doc.Version == 0 {
			doc.Version = 1
		}
		documents = append(documents, doc)
	}
	opts := options.InsertMany().SetOrdered(false)
	_, err := m.coll.InsertMany(ctx, documents, opts)
	return err
}

// 只保留白名单字段，原始请求、响应及研判内容均不进入待留证数据。
// 释放暂存时也用同一份字段核对已提交的快照。
func directoryReportFields(doc *DirScanResult, observed time.Time) bson.M {
	return bson.M{
		"create_time": observed, "authority": doc.Authority, "url": doc.URL, "path": doc.Path,
		"status_code": doc.StatusCode, "content_length": doc.ContentLength,
		"content_type": doc.ContentType, "title": doc.Title,
	}
}

// 同一个 URL 只有一条台账。终态留证之前，为每个任务原子保留最近一次的报告字段。
func directoryUpdate(doc *DirScanResult, now time.Time, batch bool) mongo.Pipeline {
	id := doc.Id
	if batch {
		id = primitive.NewObjectID()
	} else if id.IsZero() {
		id = primitive.NewObjectID()
		doc.Id = id
	}
	if doc.CreateTime.IsZero() {
		doc.CreateTime = now
	}
	if doc.ScanTime.IsZero() {
		doc.ScanTime = now
	}
	if doc.Version == 0 {
		doc.Version = 1
	}

	initial := bson.M{"_id": id, "create_time": doc.CreateTime}
	latest := bson.M{
		"main_task_id": doc.MainTaskId, "scan_time": doc.ScanTime, "update_time": now, "version": doc.Version,
		"status_code": doc.StatusCode, "content_length": doc.ContentLength, "content_type": doc.ContentType,
		"title": doc.Title, "redirect_url": doc.RedirectURL, "content_words": doc.ContentWords,
		"content_lines": doc.ContentLines, "duration": doc.Duration, "request": doc.Request, "response": doc.Response,
	}
	// 保留原有批量写入的首次归属字段与单条更新语义。
	identity := latest
	if batch {
		identity = initial
	}
	identity["authority"], identity["host"], identity["port"], identity["path"] = doc.Authority, doc.Host, doc.Port, doc.Path

	isInsert := bson.M{"$eq": bson.A{bson.M{"$type": "$_id"}, "missing"}}
	merge := bson.A{
		bson.M{"$literal": initial}, "$$ROOT", bson.M{"$literal": latest},
		bson.M{"$cond": bson.A{isInsert, bson.M{"ledger_unique": true}, bson.M{}}},
	}
	if doc.MainTaskId != "" {
		observation := directoryReportFields(doc, doc.ScanTime)
		observation["main_task_id"] = doc.MainTaskId
		others := bson.M{"$filter": bson.M{
			"input": bson.M{"$ifNull": bson.A{"$report_pending", bson.A{}}},
			"cond":  bson.M{"$ne": bson.A{"$$this.main_task_id", bson.M{"$literal": doc.MainTaskId}}},
		}}
		merge = append(merge, bson.M{"report_pending": bson.M{"$concatArrays": bson.A{bson.M{"$literal": bson.A{observation}}, others}}})
	}
	return mongo.Pipeline{{{Key: "$replaceWith", Value: bson.M{"$mergeObjects": merge}}}}
}

// Upsert 插入或更新（基于URL去重），保留已有研判字段。
func (m *DirScanResultModel) Upsert(ctx context.Context, doc *DirScanResult) error {
	if err := m.ensureLedgerIndex(ctx); err != nil {
		return err
	}
	filter := bson.M{"url": doc.URL}
	opts := options.Update().SetUpsert(true)
	_, err := m.coll.UpdateOne(ctx, filter, directoryUpdate(doc, time.Now(), false), opts)
	return err
}

// UpsertMany 基于 URL 去重，重复扫描刷新 update_time。
func (m *DirScanResultModel) UpsertMany(ctx context.Context, docs []*DirScanResult) error {
	if len(docs) == 0 {
		return nil
	}
	if err := m.ensureLedgerIndex(ctx); err != nil {
		return err
	}
	now := time.Now()
	const batchSize = 200
	for start := 0; start < len(docs); start += batchSize {
		end := start + batchSize
		if end > len(docs) {
			end = len(docs)
		}
		batch := docs[start:end]

		var models []mongo.WriteModel
		for _, doc := range batch {
			model := mongo.NewUpdateOneModel().
				SetFilter(bson.M{"url": doc.URL}).
				SetUpdate(directoryUpdate(doc, now, true)).
				SetUpsert(true)
			models = append(models, model)
		}
		opts := options.BulkWrite().SetOrdered(false)
		if _, err := m.coll.BulkWrite(ctx, models, opts); err != nil {
			return err
		}
	}
	return nil
}

// FindByFilter 根据条件查询
func (m *DirScanResultModel) FindByFilter(ctx context.Context, filter bson.M, page, pageSize int) ([]DirScanResult, error) {
	page, pageSize = NormalizePage(page, pageSize)
	return m.FindByFilterWithSort(ctx, filter, page, pageSize, "", "")
}

// FindByFilterWithSort 根据条件查询并支持排序
func (m *DirScanResultModel) FindByFilterWithSort(ctx context.Context, filter bson.M, page, pageSize int, sortField string, sortOrder string) ([]DirScanResult, error) {
	page, pageSize = NormalizePage(page, pageSize)
	return m.FindByFilterWithSortAndProjection(ctx, filter, page, pageSize, sortField, sortOrder, nil)
}

// FindByFilterWithSortAndProjection 支持投影的查询（列表页排除大字段时使用）
func (m *DirScanResultModel) FindByFilterWithSortAndProjection(ctx context.Context, filter bson.M, page, pageSize int, sortField string, sortOrder string, projection bson.M) ([]DirScanResult, error) {
	page, pageSize = NormalizePage(page, pageSize)
	opts := options.Find()
	if page > 0 && pageSize > 0 {
		opts.SetSkip(int64((page - 1) * pageSize))
		opts.SetLimit(int64(pageSize))
	}
	if projection != nil {
		opts.SetProjection(projection)
	}

	sortValue := -1
	if sortOrder == "asc" {
		sortValue = 1
	}
	switch sortField {
	case "statusCode":
		opts.SetSort(bson.D{{Key: "status_code", Value: sortValue}, {Key: "create_time", Value: -1}})
	case "contentLength":
		opts.SetSort(bson.D{{Key: "content_length", Value: sortValue}, {Key: "create_time", Value: -1}})
	case "contentWords":
		opts.SetSort(bson.D{{Key: "content_words", Value: sortValue}, {Key: "create_time", Value: -1}})
	case "contentLines":
		opts.SetSort(bson.D{{Key: "content_lines", Value: sortValue}, {Key: "create_time", Value: -1}})
	case "duration":
		opts.SetSort(bson.D{{Key: "duration", Value: sortValue}, {Key: "create_time", Value: -1}})
	default:
		opts.SetSort(bson.D{{Key: "create_time", Value: -1}, {Key: "_id", Value: -1}})
	}

	cursor, err := m.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var docs []DirScanResult
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}

// FindByID 按 _id 取单条结果（含 request/response 大字段，供详情按需加载）
func (m *DirScanResultModel) FindByID(ctx context.Context, id string) (*DirScanResult, error) {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return nil, err
	}
	var doc DirScanResult
	if err := m.coll.FindOne(ctx, bson.M{"_id": oid}).Decode(&doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// CountByFilter 根据条件统计
func (m *DirScanResultModel) CountByFilter(ctx context.Context, filter bson.M) (int64, error) {
	return m.coll.CountDocuments(ctx, filter)
}

// EstimatedCount 快速估算集合总文档数（O(1)）
func (m *DirScanResultModel) EstimatedCount(ctx context.Context) (int64, error) {
	return m.coll.EstimatedDocumentCount(ctx)
}

// FindByTaskId 根据任务ID查询
func (m *DirScanResultModel) FindByTaskId(ctx context.Context, taskId string) ([]DirScanResult, error) {
	return m.FindByFilter(ctx, bson.M{"main_task_id": taskId}, 0, 0)
}

var ErrInvalidDirectoryIDs = ErrInvalidRecordIDs

// Delete 删除单条记录
func (m *DirScanResultModel) Delete(ctx context.Context, id string) error {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil || oid.IsZero() {
		return ErrInvalidDirectoryIDs
	}
	result, err := m.coll.DeleteOne(ctx, bson.M{"_id": oid})
	if err == nil && result.DeletedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

// DeleteByIds 在写入前校验整批编号。已不存在的记录不计入实际删除数。
func (m *DirScanResultModel) DeleteByIds(ctx context.Context, ids []string) (int64, error) {
	oids, err := ParseRecordIDs(ids)
	if err != nil {
		return 0, err
	}
	result, err := m.coll.DeleteMany(ctx, bson.M{"_id": bson.M{"$in": oids}})
	if err != nil {
		return 0, err
	}
	return result.DeletedCount, nil
}

// DeleteByFilter 根据条件删除
func (m *DirScanResultModel) DeleteByFilter(ctx context.Context, filter bson.M) (int64, error) {
	result, err := m.coll.DeleteMany(ctx, filter)
	if err != nil {
		return 0, err
	}
	return result.DeletedCount, nil
}

// DeleteMany 批量删除（兼容JSFinder风格）
func (m *DirScanResultModel) DeleteMany(ctx context.Context, filter bson.M) (int64, error) {
	res, err := m.coll.DeleteMany(ctx, filter)
	if err != nil {
		return 0, err
	}
	return res.DeletedCount, nil
}

// Stat 统计信息
func (m *DirScanResultModel) Stat(ctx context.Context) (map[string]int64, error) {
	filter := bson.M{}

	total, err := m.coll.CountDocuments(ctx, filter)
	if err != nil {
		return nil, err
	}

	pipeline := []bson.M{
		{"$match": filter},
		{"$group": bson.M{
			"_id":   "$status_code",
			"count": bson.M{"$sum": 1},
		}},
	}

	cursor, err := m.coll.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	stat := map[string]int64{"total": total}
	var results []struct {
		Id    int   `bson:"_id"`
		Count int64 `bson:"count"`
	}
	if err = cursor.All(ctx, &results); err != nil {
		return nil, err
	}
	for _, r := range results {
		switch {
		case r.Id >= 200 && r.Id < 300:
			stat["status_2xx"] += r.Count
		case r.Id >= 300 && r.Id < 400:
			stat["status_3xx"] += r.Count
		case r.Id >= 400 && r.Id < 500:
			stat["status_4xx"] += r.Count
		case r.Id >= 500:
			stat["status_5xx"] += r.Count
		}
	}
	return stat, nil
}
