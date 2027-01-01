package model

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// JSFinderResult JSFinder 扫描结果
type JSFinderResult struct {
	Id               primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	MainTaskId       string             `bson:"main_task_id,omitempty" json:"mainTaskId,omitempty"`
	TaskName         string             `bson:"task_name,omitempty" json:"taskName,omitempty"`
	Authority        string             `bson:"authority" json:"authority"`
	Host             string             `bson:"host" json:"host"`
	Port             int                `bson:"port" json:"port"`
	URL              string             `bson:"url" json:"url"`
	Severity         string             `bson:"severity" json:"severity"`
	VulName          string             `bson:"vul_name" json:"vulName"`
	Result           string             `bson:"result" json:"result"`
	Tags             []string           `bson:"tags" json:"tags"`
	MatcherName      string             `bson:"matcher_name,omitempty" json:"matcherName,omitempty"`
	ExtractedResults []string           `bson:"extracted_results,omitempty" json:"extractedResults,omitempty"`
	CurlCommand      string             `bson:"curl_command,omitempty" json:"curlCommand,omitempty"`
	Request          string             `bson:"request,omitempty" json:"request,omitempty"`
	Response         string             `bson:"response,omitempty" json:"response,omitempty"`
	CreateTime       time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime       time.Time          `bson:"update_time" json:"updateTime"`
}

// JSFinder labels saved findings by severity. Plain file and URL records
// have no risk tag and must not inflate the Sensitive Information tab.
func JSFinderRiskTags() []string {
	return []string{"high-risk", "risk", "sensitive", "info-leak"}
}

func SensitiveJSFilter() bson.M {
	return bson.M{"tags": bson.M{"$elemMatch": bson.M{"$in": JSFinderRiskTags()}}}
}

// JSFinderResultModel JSFinder 结果模型
type JSFinderResultModel struct {
	coll *mongo.Collection
}

// NewJSFinderResultModel creates a new JSFinderResultModel
func NewJSFinderResultModel(db *mongo.Database) *JSFinderResultModel {
	coll := db.Collection("jsfinder")
	return &JSFinderResultModel{coll: coll}
}

// InsertMany 批量插入（保留以兼容旧调用方，新代码建议使用 UpsertMany）
func (m *JSFinderResultModel) InsertMany(ctx context.Context, results []*JSFinderResult) error {
	if len(results) == 0 {
		return nil
	}
	docs := make([]interface{}, len(results))
	now := time.Now()
	for i, r := range results {
		if r.Id.IsZero() {
			r.Id = primitive.NewObjectID()
		}
		if r.CreateTime.IsZero() {
			r.CreateTime = now
		}
		r.UpdateTime = now
		docs[i] = r
	}
	opts := options.InsertMany().SetOrdered(false)
	_, err := m.coll.InsertMany(ctx, docs, opts)
	return err
}

// UpsertMany 批量 upsert：按唯一键（main_task_id, authority, url, vul_name, result）匹配，
// 已存在则仅刷新 update_time 并更新可变字段，
// 不存在则插入新记录。防止循环扫描导致重复脏数据。
func (m *JSFinderResultModel) UpsertMany(ctx context.Context, results []*JSFinderResult) error {
	if len(results) == 0 {
		return nil
	}
	now := time.Now()

	// 为避免单次批量过大，每 200 条分批执行
	const batchSize = 200
	for start := 0; start < len(results); start += batchSize {
		end := start + batchSize
		if end > len(results) {
			end = len(results)
		}
		batch := results[start:end]

		var models []mongo.WriteModel
		for _, r := range batch {
			if r.CreateTime.IsZero() {
				r.CreateTime = now
			}
			// 唯一键过滤条件
			filter := bson.M{
				"main_task_id": r.MainTaskId,
				"authority":    r.Authority,
				"url":          r.URL,
				"vul_name":     r.VulName,
				"result":       r.Result,
			}

			// $setOnInsert：仅插入时设置的不可变字段（不可与 $set 字段重叠，否则 MongoDB 报冲突）
			setOnInsert := bson.M{
				"_id":         primitive.NewObjectID(),
				"create_time": r.CreateTime,
			}
			// 仅更新本次上报的数据，保留历史标记。
			set := bson.M{
				"update_time": now,
				// 这些字段在重新扫描时可能变化，覆盖更新
				"host":              r.Host,
				"port":              r.Port,
				"severity":          r.Severity,
				"tags":              r.Tags,
				"matcher_name":      r.MatcherName,
				"extracted_results": r.ExtractedResults,
				"curl_command":      r.CurlCommand,
				"request":           r.Request,
				"response":          r.Response,
				"task_name":         r.TaskName,
			}

			update := bson.M{
				"$setOnInsert": setOnInsert,
				"$set":         set,
			}

			model := mongo.NewUpdateOneModel().
				SetFilter(filter).
				SetUpdate(update).
				SetUpsert(true)
			models = append(models, model)
		}

		opts := options.BulkWrite().SetOrdered(false)
		if _, err := m.coll.BulkWrite(ctx, models, opts); err != nil {
			// Ordered=false 时部分失败不影响其他条目，记录日志但不中断
			return err
		}
	}
	return nil
}

// EnsureIndexes 确保索引存在
func (m *JSFinderResultModel) EnsureIndexes(ctx context.Context) error {
	// 兼容旧版唯一索引：删除仅含 4 字段的旧索引，重建含 result 的 5 字段版本
	cursor, err := m.coll.Indexes().List(ctx)
	if err == nil {
		defer cursor.Close(ctx)
		for cursor.Next(ctx) {
			var idx bson.M
			if cursor.Decode(&idx) == nil {
				if name, _ := idx["name"].(string); name != "" && name != "_id_" {
					if keys, ok := idx["key"].(bson.M); ok {
						if _, hasResult := keys["result"]; !hasResult {
							if _, hasMain := keys["main_task_id"]; hasMain {
								if _, hasAuth := keys["authority"]; hasAuth {
									if _, hasURL := keys["url"]; hasURL {
										if _, hasVul := keys["vul_name"]; hasVul {
											_, _ = m.coll.Indexes().DropOne(ctx, name)
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}

	indexes := []mongo.IndexModel{
		{Keys: bson.D{{Key: "host", Value: 1}}},
		{Keys: bson.D{{Key: "main_task_id", Value: 1}}},
		{Keys: bson.D{{Key: "severity", Value: 1}}},
		{Keys: bson.D{{Key: "url", Value: 1}}},
		// create_time 降序索引：JSFinder 列表按 create_time:-1 排序分页，避免 in-memory sort
		{Keys: bson.D{{Key: "create_time", Value: -1}}},
		{Keys: bson.D{{Key: "tags", Value: 1}}},
		// 唯一索引含 result 字段，允许同类型同来源的不同发现共存
		{
			Keys: bson.D{
				{Key: "main_task_id", Value: 1},
				{Key: "authority", Value: 1},
				{Key: "url", Value: 1},
				{Key: "vul_name", Value: 1},
				{Key: "result", Value: 1},
			},
			Options: options.Index().SetUnique(true),
		},
	}
	_, err = m.coll.Indexes().CreateMany(ctx, indexes)
	return err
}

// Find 查询列表
func (m *JSFinderResultModel) Find(ctx context.Context, filter bson.M, opt *options.FindOptions) ([]*JSFinderResult, error) {
	cursor, err := m.coll.Find(ctx, filter, opt)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var results []*JSFinderResult
	if err = cursor.All(ctx, &results); err != nil {
		return nil, err
	}
	return results, nil
}

// FindByID 按 _id 取单条 JSFinder 结果（含 request/response/curl_command 等大字段），
// 供详情按需加载：列表查询已投影排除大字段，详情走本方法避免全量回传。
func (m *JSFinderResultModel) FindByID(ctx context.Context, id string) (*JSFinderResult, error) {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return nil, err
	}
	var doc JSFinderResult
	if err := m.coll.FindOne(ctx, bson.M{"_id": oid}).Decode(&doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// Count 计数
func (m *JSFinderResultModel) Count(ctx context.Context, filter bson.M) (int64, error) {
	return m.coll.CountDocuments(ctx, filter)
}

// EstimatedCount 使用集合元数据快速估算文档总数（O(1)），仅适用于空 filter 场景
func (m *JSFinderResultModel) EstimatedCount(ctx context.Context) (int64, error) {
	return m.coll.EstimatedDocumentCount(ctx)
}

// DeleteMany 批量删除
func (m *JSFinderResultModel) DeleteMany(ctx context.Context, filter bson.M) (int64, error) {
	res, err := m.coll.DeleteMany(ctx, filter)
	if err != nil {
		return 0, err
	}
	return res.DeletedCount, nil
}
