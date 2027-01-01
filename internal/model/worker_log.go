package model

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"cscan/internal/logprivacy"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// 日志保留期：DEBUG 仅 3 天（局部 TTL 索引），其余级别 30 天（全量 TTL 索引）。
// DEBUG 同时被两个索引覆盖，按最短的 3 天过期。
const (
	workerLogDebugRetentionSeconds = 3 * 24 * 3600
	workerLogRetentionSeconds      = 30 * 24 * 3600
	workerLogLegacyTTLIndex        = "create_time_1" // 旧的 7 天全量 TTL 索引名
	workerLogDebugLevel            = "DEBUG"         // 与 Worker 写入的级别一致

	WorkerLogIncidentCrash = "crash"
	WorkerLogIncidentGap   = "gap"
)

// WorkerLog Worker 日志文档（直写 MongoDB；DEBUG 保留 3 天，其余 30 天）
type WorkerLog struct {
	Id         primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Worker     string             `bson:"worker" json:"worker"`
	TaskId     string             `bson:"task_id,omitempty" json:"taskId,omitempty"`
	Level      string             `bson:"level" json:"level"`
	Msg        string             `bson:"msg" json:"msg"`
	Incident   string             `bson:"incident,omitempty" json:"incident,omitempty"`
	CreateTime time.Time          `bson:"create_time" json:"createTime"`
	Seq        int64              `bson:"seq" json:"seq"`
}

// WorkerLogModel Worker 日志集合操作
type WorkerLogModel struct {
	coll          *mongo.Collection
	pageIndexesOK bool
}

// NewWorkerLogModel 创建 Worker 日志模型，同时建立/升级索引
func NewWorkerLogModel(db *mongo.Database) *WorkerLogModel {
	coll := db.Collection("worker_log")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return &WorkerLogModel{coll: coll, pageIndexesOK: ensureWorkerLogIndexes(ctx, coll)}
}

// ensureWorkerLogIndexes 建立/升级日志索引：DEBUG 保留 3 天、其余 30 天，并保留查询复合索引。
func ensureWorkerLogIndexes(ctx context.Context, coll *mongo.Collection) bool {
	// ttl_all 使用降序键 {create_time:-1}，与旧的升序 7 天索引 create_time_1 键不同、可并存，
	// 因而能"先建新、确认成功后再删旧"：升级期间始终有全量 TTL，不会出现无过期的空窗。
	if _, err := coll.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "create_time", Value: -1}}, Options: options.Index().
			SetName("ttl_all").SetExpireAfterSeconds(workerLogRetentionSeconds)},
		{Keys: bson.D{{Key: "create_time", Value: 1}}, Options: options.Index().
			SetName("ttl_debug").SetExpireAfterSeconds(workerLogDebugRetentionSeconds).
			SetPartialFilterExpression(bson.M{"level": workerLogDebugLevel})},
		{Keys: workerLogOrder()},
		{Keys: workerLogIndex(true)},
		{Keys: bson.D{{Key: "task_id", Value: 1}, {Key: "create_time", Value: -1}, {Key: "seq", Value: -1}}},
	}); err != nil {
		// 建新失败就保留旧的 7 天全量 TTL（日志仍会过期），记录错误待下次启动重试，绝不先删旧。
		logx.Errorf("[WorkerLog] 建立日志索引失败，保留旧 TTL 待下次重试: %T", err)
		return false
	}
	if err := dropWorkerLogLegacyTTL(ctx, coll); err != nil {
		logx.Errorf("[WorkerLog] 删除旧 TTL 索引失败: %T", err)
	}
	return true
}

// dropWorkerLogLegacyTTL 删除旧的 7 天全量 TTL 索引；索引不存在（全新部署或已升级）视为成功。
func dropWorkerLogLegacyTTL(ctx context.Context, coll *mongo.Collection) error {
	_, err := coll.Indexes().DropOne(ctx, workerLogLegacyTTLIndex)
	if err == nil {
		return nil
	}
	var cmdErr mongo.CommandError
	if errors.As(err, &cmdErr) && cmdErr.Code == 27 { // IndexNotFound：全新部署或已升级
		return nil
	}
	return err
}

// InsertMany 批量插入日志
func (m *WorkerLogModel) InsertMany(ctx context.Context, logs []interface{}) error {
	if len(logs) == 0 {
		return nil
	}
	_, err := m.coll.InsertMany(ctx, logs, options.InsertMany().SetOrdered(false))
	return err
}

// LogLevelFilter applies before the database limit, including for task logs.
type LogLevelFilter struct {
	Level        string `json:"level"`
	IncludeDebug bool   `json:"includeDebug"`
}

func quoteLogLiteral(text string) string {
	// BSON stores a regex pattern as a C string. Escape an embedded NUL
	// after quoting user syntax so a literal backslash remains literal.
	return strings.ReplaceAll(regexp.QuoteMeta(text), "\x00", `\x00`)
}

func (f LogLevelFilter) apply(filter bson.M) {
	if f.Level != "" && f.Level != "all" {
		// MongoDB 的 $ 也匹配末尾换行之前的位置，精确选择必须到字符串末尾。
		filter["level"] = primitive.Regex{Pattern: "^" + quoteLogLiteral(f.Level) + `\z`, Options: "i"}
	} else if !f.IncludeDebug {
		filter["level"] = bson.M{"$not": primitive.Regex{Pattern: "^DEBUG$", Options: "i"}}
	}
}

// ReadTail 按时间取最新 N 条，worker 为空时在所有节点上统一排序、限量。
func (m *WorkerLogModel) ReadTail(ctx context.Context, worker, date string, lines int, level LogLevelFilter) ([]WorkerLog, error) {
	return m.ReadFilteredTail(ctx, WorkerLogFilter{Worker: worker, Date: date, LogLevelFilter: level}, lines)
}

type WorkerLogFilter struct {
	LogLevelFilter
	Worker      string `json:"worker"`
	Date        string `json:"date"`
	Search      string `json:"search"`
	SearchLevel bool   `json:"-"`
	Paged       bool   `json:"paged"`
	Before      string `json:"before"`
	StartTime   string `json:"startTime"`
	EndTime     string `json:"endTime"`
	Incident    string `json:"incident"`
}

// workerLogOrder 在同一毫秒、同一序号（重启或不同节点）时仍能确定唯一顺序。
func workerLogOrder() bson.D {
	return bson.D{{Key: "create_time", Value: -1}, {Key: "seq", Value: -1}, {Key: "_id", Value: -1}}
}

func workerLogIndex(single bool) bson.D {
	if single {
		return append(bson.D{{Key: "worker", Value: 1}}, workerLogOrder()...)
	}
	return workerLogOrder()
}

// 日期必须是同一时区内的完整自然日，非法日期不能退化为查询所有记录。
func applyLogDate(filter bson.M, date string, loc *time.Location) error {
	if date == "" {
		return nil
	}
	start, err := time.ParseInLocation(time.DateOnly, date, loc)
	if err != nil {
		return err
	}
	filter["create_time"] = bson.M{"$gte": start, "$lt": start.AddDate(0, 0, 1)}
	return nil
}

func publicLogLabel(value string) bool {
	return value == "" || strings.IndexFunc(value, unicode.IsControl) < 0 && !PrivateSetting(value)
}

// 仅处理读取副本。隐去的标签不能作为筛选值，也不能参与搜索和计数。
func (entry *WorkerLog) redactForRead() {
	entry.Msg = logprivacy.Text(entry.Msg)
	if !publicLogLabel(entry.Worker) {
		entry.Worker = ""
	}
	if !publicLogLabel(entry.Level) {
		entry.Level = ""
	}
	if !publicLogLabel(entry.TaskId) {
		entry.TaskId = ""
	}
	entry.Incident = entry.IncidentKind()
}

// Only the visible text may influence returned rows, counts and cursors.
func (entry *WorkerLog) matchVisibleText(term string, searchLevel bool) bool {
	entry.redactForRead()
	return term == "" || strings.Contains(strings.ToLower(entry.Msg), term) ||
		strings.Contains(strings.ToLower(entry.Worker), term) ||
		(searchLevel && strings.Contains(strings.ToLower(entry.Level), term))
}

// ReadFilteredTail 旧日志可能包含敏感内容，先脱敏再匹配，最后限制返回条数。
func (m *WorkerLogModel) ReadFilteredTail(ctx context.Context, query WorkerLogFilter, lines int) ([]WorkerLog, error) {
	filter := bson.M{}
	if query.Worker != "" {
		filter["worker"] = query.Worker
	}
	query.apply(filter)
	if err := applyLogDate(filter, query.Date, time.Local); err != nil {
		return nil, err
	}
	if !publicLogLabel(query.Worker) || !publicLogLabel(query.Level) {
		return nil, nil
	}
	return m.readLogTail(ctx, filter, lines, query.Search, query.SearchLevel)
}

func (m *WorkerLogModel) readLogTail(ctx context.Context, filter bson.M, lines int, search string, searchLevel bool) ([]WorkerLog, error) {
	if lines <= 0 {
		lines = 500
	}
	lines = min(lines, workerLogScanLimit)
	opts := options.Find().SetSort(workerLogOrder())
	term := strings.ToLower(search)
	if term == "" {
		opts.SetLimit(int64(lines))
	} else {
		// Stream only until enough visible matches are found. Never buffer the entire log.
		opts.SetBatchSize(256)
	}
	cursor, err := m.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	result := make([]WorkerLog, 0, min(lines, 256))
	for len(result) < lines && cursor.Next(ctx) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var entry WorkerLog
		if err := cursor.Decode(&entry); err != nil {
			return nil, err
		}
		if !entry.matchVisibleText(term, searchLevel) {
			continue
		}
		result = append(result, entry)
	}
	if err := cursor.Err(); err != nil {
		return nil, err
	}
	// 反转为正序
	slices.Reverse(result)
	return result, nil
}

// ReadByTaskId 按 taskId 过滤日志（按时间正序返回）
func (m *WorkerLogModel) ReadByTaskId(ctx context.Context, worker, taskId, date string, lines int) ([]WorkerLog, error) {
	filter := bson.M{"worker": worker, "task_id": taskId}
	if err := applyLogDate(filter, date, time.Local); err != nil {
		return nil, err
	}
	if !publicLogLabel(worker) || !publicLogLabel(taskId) {
		return nil, nil
	}
	return m.readLogTail(ctx, filter, lines, "", false)
}

func taskLogPattern(id string) string {
	return "^" + quoteLogLiteral(id) + `(-[0-9]+)?\z`
}

// ReadByTaskIdAll 跨所有日期和 Worker 按 taskId 查询日志（匹配主任务ID及子任务ID），按时间正序返回
func (m *WorkerLogModel) ReadByTaskIdAll(ctx context.Context, taskId string, lines int) ([]WorkerLog, error) {
	if !publicLogLabel(taskId) {
		return nil, nil
	}
	// 前缀匹配主任务ID及其子任务ID（taskId-0, taskId-1, ...）
	filter := bson.M{"task_id": bson.M{"$regex": taskLogPattern(taskId)}}
	return m.readLogTail(ctx, filter, lines, "", false)
}

// TaskLogQuery 先筛选所有仍在保留期内的记录，再按时间取页。
type TaskLogQuery struct {
	TaskID, Search, Level, Worker string
	IncludeDebug                  bool
	Page, Limit                   int
	AfterSeq                      int64
	AfterTime, AfterID            string
}

func (q TaskLogQuery) ValidCursor() bool {
	if q.AfterTime == "" {
		return q.AfterID == "" && q.AfterSeq == 0
	}
	if _, err := time.Parse(time.RFC3339Nano, q.AfterTime); err != nil || q.Page > 1 || q.AfterSeq < 0 {
		return false
	}
	if q.AfterID == "" {
		return q.AfterSeq == 0
	}
	_, err := primitive.ObjectIDFromHex(q.AfterID)
	return err == nil
}

func (q TaskLogQuery) filter() bson.M {
	filter := bson.M{"task_id": bson.M{"$regex": taskLogPattern(q.TaskID)}}
	if q.Worker != "" {
		filter["worker"] = q.Worker
	}
	LogLevelFilter{Level: q.Level, IncludeDebug: q.IncludeDebug}.apply(filter)
	// 仅作候选预筛。查询脱敏占位符时，旧记录的原文可能根本不含关键词。
	if q.Search != "" && !strings.Contains(logprivacy.Omitted, strings.ToLower(q.Search)) {
		keyword := primitive.Regex{Pattern: quoteLogLiteral(q.Search), Options: "i"}
		filter["$or"] = []bson.M{{"msg": keyword}, {"worker": keyword}, {"level": keyword}}
	}
	if q.AfterTime != "" {
		ts, _ := time.Parse(time.RFC3339Nano, q.AfterTime)
		later := bson.M{"create_time": bson.M{"$gt": ts}}
		if q.AfterID == "" && q.AfterSeq == 0 {
			filter["create_time"] = later["create_time"]
		} else {
			after := []bson.M{later, {"create_time": ts, "seq": bson.M{"$gt": q.AfterSeq}}}
			if q.AfterID != "" {
				oid, _ := primitive.ObjectIDFromHex(q.AfterID)
				after = append(after, bson.M{"create_time": ts, "seq": q.AfterSeq, "_id": bson.M{"$gt": oid}})
			}
			filter["$and"] = []bson.M{{"$or": after}}
		}
	}
	return filter
}

func (m *WorkerLogModel) ReadTaskLogPage(ctx context.Context, q TaskLogQuery) ([]WorkerLog, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if q.Limit <= 0 {
		q.Limit = 100
	}
	if !q.ValidCursor() {
		return nil, 0, errors.New("invalid task log cursor")
	}
	if !publicLogLabel(q.TaskID) || !publicLogLabel(q.Level) || !publicLogLabel(q.Worker) {
		return nil, 0, nil
	}
	q.Limit = min(q.Limit, workerLogScanLimit)
	filter := q.filter()
	direction := -1 // 第一页为最新的一批，每页内部按时间正序显示。
	if q.AfterSeq > 0 || q.AfterTime != "" {
		direction = 1
	}
	sort := bson.D{{Key: "create_time", Value: direction}, {Key: "seq", Value: direction}, {Key: "_id", Value: direction}}
	opts := options.Find().SetSort(sort)
	if q.Search != "" {
		return m.searchTaskLogs(ctx, q, filter, opts)
	}
	total, err := m.coll.CountDocuments(ctx, filter)
	if err != nil || total == 0 {
		return nil, total, err
	}
	opts.SetLimit(int64(q.Limit))
	if q.Page > 1 {
		if int64(q.Page-1) > total/int64(q.Limit) {
			return nil, total, nil
		}
		opts.SetSkip(int64(q.Page-1) * int64(q.Limit))
	}
	cursor, err := m.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, 0, err
	}
	var logs []WorkerLog
	if err := cursor.All(ctx, &logs); err != nil {
		return nil, 0, err
	}
	for i := range logs {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		logs[i].redactForRead()
	}
	if direction == -1 {
		slices.Reverse(logs)
	}
	return logs, total, nil
}

// 旧数据的原文命中不能影响总数或分页。只保存所请求的一页，继续逐批读取以获得准确总数。
func (m *WorkerLogModel) searchTaskLogs(ctx context.Context, q TaskLogQuery, filter bson.M, opts *options.FindOptions) ([]WorkerLog, int64, error) {
	opts.SetBatchSize(256).SetProjection(bson.M{"worker": 1, "task_id": 1, "level": 1, "msg": 1, "incident": 1, "seq": 1, "create_time": 1})
	cursor, err := m.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, 0, err
	}
	defer cursor.Close(ctx)
	term := strings.ToLower(q.Search)
	page := int64(max(q.Page, 1) - 1)
	var total int64
	logs := make([]WorkerLog, 0, min(q.Limit, 256))
	for cursor.Next(ctx) {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		var entry WorkerLog
		if err := cursor.Decode(&entry); err != nil {
			return nil, 0, err
		}
		if !entry.matchVisibleText(term, true) {
			continue
		}
		// Divide instead of multiplying an untrusted page number by the limit.
		if total/int64(q.Limit) == page {
			logs = append(logs, entry)
		}
		total++
	}
	if err := cursor.Err(); err != nil {
		return nil, 0, err
	}
	if q.AfterTime == "" {
		slices.Reverse(logs)
	}
	return logs, total, nil
}

func (m *WorkerLogModel) latestLogTime(ctx context.Context, filter bson.M) (time.Time, error) {
	opts := options.FindOne().SetSort(bson.D{{Key: "create_time", Value: -1}}).
		SetProjection(bson.M{"create_time": 1, "_id": 0})
	var row WorkerLog
	if err := m.coll.FindOne(ctx, filter, opts).Decode(&row); err != nil {
		return time.Time{}, err
	}
	return row.CreateTime.Local(), nil
}

// ListDates 按本地自然日降序返回。每个有记录的日期只需通过索引读取一条，
// 逐日计算本地午夜，避免 UTC 分组或固定时差造成日期与实际筛选结果不一致。
func (m *WorkerLogModel) ListDates(ctx context.Context) ([]string, error) {
	dates := []string{}
	filter := bson.M{}
	for {
		latest, err := m.latestLogTime(ctx, filter)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return dates, nil
		}
		if err != nil {
			return nil, err
		}
		dates = append(dates, latest.Format(time.DateOnly))
		start := time.Date(latest.Year(), latest.Month(), latest.Day(), 0, 0, 0, 0, time.Local)
		filter["create_time"] = bson.M{"$lt": start}
	}
}

// ListWorkers 返回指定日期下的 Worker 列表
func (m *WorkerLogModel) ListWorkers(ctx context.Context, date string) ([]string, error) {
	matchFilter := bson.M{}
	if err := applyLogDate(matchFilter, date, time.Local); err != nil {
		return nil, err
	}
	pipeline := []bson.M{
		{"$match": matchFilter},
		{"$group": bson.M{"_id": "$worker"}},
		{"$sort": bson.M{"_id": 1}},
	}
	cursor, err := m.coll.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var results []struct {
		Id string `bson:"_id"`
	}
	if err := cursor.All(ctx, &results); err != nil {
		return nil, err
	}
	workers := make([]string, 0, len(results))
	for _, r := range results {
		if r.Id != "" && publicLogLabel(r.Id) {
			workers = append(workers, r.Id)
		}
	}
	return workers, nil
}

// FindLatestDate 返回最新日志日期
func (m *WorkerLogModel) FindLatestDate(ctx context.Context) (string, error) {
	latest, err := m.latestLogTime(ctx, bson.M{})
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return latest.Format(time.DateOnly), nil
}

// Clear 清空所有 Worker 日志
func (m *WorkerLogModel) Clear(ctx context.Context) error {
	_, err := m.coll.DeleteMany(ctx, bson.M{})
	return err
}
