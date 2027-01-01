package model

import (
	"context"
	"regexp"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// CronTaskType 定时任务类型
type CronTaskType string

const (
	CronTaskTypeScan        CronTaskType = "scan"         // 资产扫描定时任务（选择顶层资产或手动输入目标）
	CronTaskTypeSpaceEngine CronTaskType = "space_engine" // 空间引擎定时拉取任务（Fofa/Hunter/Quake）
)

// CronTaskTargetMode 目标选择模式（仅用于 scan 类型）
type CronTaskTargetMode string

const (
	CronTargetModeManual CronTaskTargetMode = "manual" // 手动输入目标
	CronTargetModeAsset  CronTaskTargetMode = "asset"  // 选择顶层资产
)

// CronTaskConfigSource 扫描配置来源（仅用于 scan 类型）
type CronTaskConfigSource string

const (
	CronConfigSourceTemplate CronTaskConfigSource = "template" // 使用扫描模板
	CronConfigSourceCustom   CronTaskConfigSource = "custom"   // 自定义配置
)

// CronTask 定时任务（MongoDB持久化模型）
type CronTask struct {
	Id           primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	CronTaskId   string             `bson:"cron_task_id" json:"cronTaskId"` // 业务ID（UUID，用于跨服务引用）
	Name         string             `bson:"name" json:"name"`
	TaskType     string             `bson:"task_type" json:"taskType"`         // scan / space_engine
	ScheduleType string             `bson:"schedule_type" json:"scheduleType"` // cron / once
	CronSpec     string             `bson:"cron_spec" json:"cronSpec"`
	ScheduleTime string             `bson:"schedule_time" json:"scheduleTime"`
	Status       string             `bson:"status" json:"status"` // enable / disable
	LastRunTime  string             `bson:"last_run_time" json:"lastRunTime"`
	NextRunTime  string             `bson:"next_run_time" json:"nextRunTime"`
	CreateTime   time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime   time.Time          `bson:"update_time" json:"updateTime"`

	// ===== 扫描任务特有字段 (task_type=scan) =====
	// 目标选择
	TargetMode          string   `bson:"target_mode,omitempty" json:"targetMode"`                    // manual / asset
	Target              string   `bson:"target,omitempty" json:"target"`                             // 手动输入的目标（换行分隔）
	AssetIds            []string `bson:"asset_ids,omitempty" json:"assetIds"`                        // 选择的顶层资产ID列表（AssetTargetMeta._id）
	OrgId               string   `bson:"org_id,omitempty" json:"orgId"`                              // 选择的组织ID（用于按组织筛选资产）
	EnableSubdomainPull bool     `bson:"enable_subdomain_pull,omitempty" json:"enableSubdomainPull"` // 同步拉取所有子域名

	// 扫描配置
	ConfigSource string `bson:"config_source,omitempty" json:"configSource"` // template / custom
	TemplateId   string `bson:"template_id,omitempty" json:"templateId"`     // 扫描模板ID
	Config       string `bson:"config,omitempty" json:"config"`              // 自定义配置JSON（或模板展开后的配置）

	// ===== 空间引擎任务特有字段 (task_type=space_engine) =====
	Platform   string `bson:"platform,omitempty" json:"platform"`      // fofa / hunter / quake
	Query      string `bson:"query,omitempty" json:"query"`            // 查询语句
	MaxResults int    `bson:"max_results,omitempty" json:"maxResults"` // 单次拉取上限
}

// ManagementRestricted 以完整记录判断，截取的预览可能缺少指明凭据类型的字段。
func (c *CronTask) ManagementRestricted() bool {
	for _, value := range []string{c.Name, c.TaskType, c.ScheduleType, c.CronSpec, c.ScheduleTime,
		c.Status, c.LastRunTime, c.NextRunTime, c.TargetMode, c.Target, c.OrgId, c.ConfigSource,
		c.TemplateId, c.Platform, c.Query} {
		if PrivateSetting(value) {
			return true
		}
	}
	for _, id := range c.AssetIds {
		if PrivateSetting(id) {
			return true
		}
	}
	return c.Config != "" && RestrictedConfig(c.Config)
}

// CronTaskModel 定时任务数据模型
type CronTaskModel struct {
	coll *mongo.Collection
}

// NewCronTaskModel 创建定时任务模型
func NewCronTaskModel(db *mongo.Database) *CronTaskModel {
	coll := db.Collection("cron_task")

	// 创建索引
	indexes := []mongo.IndexModel{
		{Keys: bson.D{{Key: "cron_task_id", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "task_type", Value: 1}}},
		{Keys: bson.D{{Key: "status", Value: 1}}},
		{Keys: bson.D{{Key: "create_time", Value: -1}}},
	}
	if err := ensureIndexes(coll, indexes); err != nil {
		logx.Errorf("[CronTaskModel] create indexes failed for %s: %T", coll.Name(), err)
	}

	return &CronTaskModel{coll: coll}
}

// Insert 插入定时任务
func (m *CronTaskModel) Insert(ctx context.Context, doc *CronTask) error {
	if doc.Id.IsZero() {
		doc.Id = primitive.NewObjectID()
	}
	now := time.Now()
	doc.CreateTime = now
	doc.UpdateTime = now
	_, err := m.coll.InsertOne(ctx, doc)
	return err
}

// FindByCronTaskId 根据业务ID查找
func (m *CronTaskModel) FindByCronTaskId(ctx context.Context, cronTaskId string) (*CronTask, error) {
	var doc CronTask
	err := m.coll.FindOne(ctx, bson.M{"cron_task_id": cronTaskId}).Decode(&doc)
	if err != nil {
		if err == mongo.ErrNoDocuments {
			return nil, nil
		}
		return nil, err
	}
	return &doc, nil
}

// FindTasks 查找定时任务（支持关键字过滤和任务类型过滤）
func (m *CronTaskModel) FindTasks(ctx context.Context, keyword string, taskType string, page, pageSize int) ([]CronTask, int64, error) {
	page, pageSize = NormalizePage(page, pageSize)
	// 普通等值也会匹配数组中的类型。计数和搜索分页前排除归属不明的类型，
	// 未指定类型时仍可读取旧版缺失字段的记录。
	filter := bson.M{"$expr": bson.M{"$in": bson.A{
		bson.M{"$type": "$task_type"}, bson.A{"string", "null", "missing"},
	}}}
	order := bson.D{{Key: "create_time", Value: -1}, {Key: "_id", Value: 1}}
	if taskType != "" {
		filter["task_type"] = taskType
	}
	if keyword != "" {
		escapedKeyword := regexp.QuoteMeta(keyword)
		filter["$or"] = bson.A{
			bson.M{"name": primitive.Regex{Pattern: escapedKeyword, Options: "i"}},
			bson.M{"target": primitive.Regex{Pattern: escapedKeyword, Options: "i"}},
			bson.M{"query": primitive.Regex{Pattern: escapedKeyword, Options: "i"}},
		}
		return publicSearchPage(ctx, m.coll, filter, order, page, pageSize, (*CronTask).ManagementRestricted)
	}

	total, err := m.coll.CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, err
	}

	opts := options.Find()
	if page > 0 && pageSize > 0 {
		opts.SetSkip(int64((page - 1) * pageSize))
		opts.SetLimit(int64(pageSize))
	}
	opts.SetSort(order)

	cursor, err := m.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, 0, err
	}
	defer cursor.Close(ctx)

	var docs []CronTask
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, 0, err
	}
	return docs, total, nil
}

// FindAll 查找所有定时任务（调度器启动时加载，内部按 status 过滤是否启动）
func (m *CronTaskModel) FindAll(ctx context.Context) ([]CronTask, error) {
	cursor, err := m.coll.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "create_time", Value: -1}}))
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var docs []CronTask
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}

// UpdateByCronTaskId 根据业务ID更新
func (m *CronTaskModel) UpdateByCronTaskId(ctx context.Context, cronTaskId string, update bson.M) error {
	setDoc := make(bson.M, len(update))
	for k, v := range update {
		setDoc[k] = v
	}
	setDoc["update_time"] = time.Now()
	_, err := m.coll.UpdateOne(ctx, bson.M{"cron_task_id": cronTaskId}, bson.M{"$set": setDoc})
	return err
}

// DeleteByCronTaskId 区分本次删除、此前已不存在和写入结果未确认。
func (m *CronTaskModel) DeleteByCronTaskId(ctx context.Context, cronTaskId string) (bool, error) {
	result, err := m.coll.DeleteOne(ctx, bson.M{"cron_task_id": cronTaskId})
	if err != nil {
		return false, err
	}
	return result.DeletedCount == 1, nil
}

// BatchDeleteByCronTaskIds 批量删除
func (m *CronTaskModel) BatchDeleteByCronTaskIds(ctx context.Context, cronTaskIds []string) (int64, error) {
	result, err := m.coll.DeleteMany(ctx, bson.M{"cron_task_id": bson.M{"$in": cronTaskIds}})
	if err != nil {
		return 0, err
	}
	return result.DeletedCount, nil
}
