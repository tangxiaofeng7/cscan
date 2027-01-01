package model

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	workerLogScanLimit = 10000
	workerLogPageBytes = 8 << 20
)

type WorkerLogPage struct {
	Logs       []WorkerLog
	HasMore    bool
	NextBefore string
	Partial    bool // 达到扫描预算，尚未确认后面是否还有匹配项
}

var (
	legacyTaskCrash = regexp.MustCompile(`^(?:\[Sub-[0-9]+\] )?执行节点异常退出，本次执行中断，任务将重新派发。原因：`)
	legacyLogGap    = regexp.MustCompile(`^\d\d:\d\d:\d\d 至 \d\d:\d\d:\d\d 之间缺少 \d+ 条日志：本地日志空间不足，未能保存$`)
	logTimeFormat   = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?(?:Z|[+-](?:[01]\d|2[0-3]):[0-5]\d)$`)
)

// IncidentKind 只对未带标记的旧记录按上报格式识别，普通报错不算节点崩溃。
func (l WorkerLog) IncidentKind() string {
	switch l.Incident {
	case WorkerLogIncidentCrash, WorkerLogIncidentGap:
		return l.Incident
	case "":
		switch strings.ToUpper(l.Level) {
		case "ERROR":
			if strings.HasPrefix(l.Msg, "节点上次运行异常退出：") || strings.HasPrefix(l.Msg, "崩溃输出：\n") || legacyTaskCrash.MatchString(l.Msg) {
				return WorkerLogIncidentCrash
			}
			if l.Msg == "本地有日志损坏，部分日志无法恢复" {
				return WorkerLogIncidentGap
			}
		case "WARN":
			if legacyLogGap.MatchString(l.Msg) {
				return WorkerLogIncidentGap
			}
		}
	}
	return ""
}

// 游标只包含 MongoDB 的三个排序键，避免 JS 的整数精度损失。二进制定长，
// 毫秒时间与序号各 8 字节，ObjectID 12 字节。
func (l WorkerLog) cursor() string {
	var key [28]byte
	binary.BigEndian.PutUint64(key[:8], uint64(l.CreateTime.UnixMilli()))
	binary.BigEndian.PutUint64(key[8:16], uint64(l.Seq))
	copy(key[16:], l.Id[:])
	return base64.RawURLEncoding.EncodeToString(key[:])
}

func decodeWorkerLogCursor(s string) (WorkerLog, error) {
	enc := base64.RawURLEncoding.Strict()
	if len(s) != enc.EncodedLen(28) {
		return WorkerLog{}, errors.New("invalid worker log cursor")
	}
	key, err := enc.DecodeString(s)
	if err != nil || len(key) != 28 {
		return WorkerLog{}, errors.New("invalid worker log cursor")
	}
	var l WorkerLog
	l.CreateTime = time.UnixMilli(int64(binary.BigEndian.Uint64(key[:8]))).UTC()
	l.Seq = int64(binary.BigEndian.Uint64(key[8:16]))
	copy(l.Id[:], key[16:])
	if l.Id.IsZero() || l.Seq < 0 || l.CreateTime.Year() < 1 || l.CreateTime.Year() > 9999 {
		return WorkerLog{}, errors.New("invalid worker log cursor")
	}
	return l, nil
}

func (q WorkerLogFilter) ValidatePage() error {
	_, err := q.pageFilter()
	return err
}

func (q WorkerLogFilter) pageFilter() (bson.M, error) {
	if q.Incident != "" && q.Incident != WorkerLogIncidentCrash && q.Incident != WorkerLogIncidentGap {
		return nil, errors.New("invalid worker log incident")
	}
	if utf8.RuneCountInString(q.Search) > 1024 {
		return nil, errors.New("worker log search too long")
	}
	filter := bson.M{}
	if q.Worker != "" {
		filter["worker"] = q.Worker
	}
	bounds := bson.M{}
	if q.Date != "" {
		date, err := time.ParseInLocation(time.DateOnly, q.Date, time.Local)
		if err != nil || q.StartTime != "" || q.EndTime != "" {
			return nil, errors.New("invalid worker log date")
		}
		bounds["$gte"] = date
		bounds["$lt"] = date.AddDate(0, 0, 1)
	}
	// BSON 只保存毫秒；[start,end) 两端都向上取整，避免把区间外的记录算进来。
	var start time.Time
	if q.StartTime != "" {
		ts, err := time.Parse(time.RFC3339Nano, q.StartTime)
		if err != nil || !logTimeFormat.MatchString(q.StartTime) {
			return nil, errors.New("invalid worker log start time")
		}
		start = ts
		bounds["$gte"] = ts.Add(time.Millisecond - 1).Truncate(time.Millisecond)
	}
	if q.EndTime != "" {
		end, err := time.Parse(time.RFC3339Nano, q.EndTime)
		if err != nil || !logTimeFormat.MatchString(q.EndTime) || (q.StartTime != "" && !start.Before(end)) {
			return nil, errors.New("invalid worker log time range")
		}
		bounds["$lt"] = end.Add(time.Millisecond - 1).Truncate(time.Millisecond)
	}
	if q.Before != "" {
		last, err := decodeWorkerLogCursor(q.Before)
		if err != nil {
			return nil, err
		}
		ts := last.CreateTime
		bounds["$lte"] = ts
		filter["$or"] = []bson.M{
			{"create_time": bson.M{"$lt": ts}},
			{"create_time": ts, "seq": bson.M{"$lt": last.Seq}},
			{"create_time": ts, "seq": last.Seq, "_id": bson.M{"$lt": last.Id}},
		}
	}
	if len(bounds) > 0 {
		filter["create_time"] = bounds
	}
	return filter, nil
}

func (m *WorkerLogModel) pageOptions(q WorkerLogFilter, lines int) *options.FindOptions {
	limit := workerLogScanLimit + 1
	if q.Search == "" && q.Incident == "" && q.IncludeDebug && (q.Level == "" || q.Level == "all") {
		limit = lines + 1
	}
	opts := options.Find().SetSort(workerLogOrder()).
		SetBatchSize(int32(min(lines+1, 256))).SetLimit(int64(limit)).
		SetProjection(bson.M{"worker": 1, "task_id": 1, "level": 1, "msg": 1, "incident": 1, "seq": 1, "create_time": 1})
	// 游标的多个范围可能诱使查询优化器混用 TTL 并做阻塞排序，显式使用完整排序索引。
	// 启动时未能建好索引则交回优化器选择，保证旧部署在升级中仍能查看日志。
	if m.pageIndexesOK {
		opts.SetHint(workerLogIndex(q.Worker != ""))
	}
	return opts
}

// ReadWorkerLogPage 仅让 MongoDB 按索引范围读取一段连续记录。级别、事件和
// 子串都在扫描预算内筛选，避免无匹配项时遍历全库；对旧日志先脱敏再搜索与返回。
func (m *WorkerLogModel) ReadWorkerLogPage(ctx context.Context, q WorkerLogFilter, lines int) (WorkerLogPage, error) {
	filter, err := q.pageFilter()
	if err != nil {
		return WorkerLogPage{}, err
	}
	if !publicLogLabel(q.Worker) || !publicLogLabel(q.Level) {
		return WorkerLogPage{}, nil
	}
	if lines <= 0 {
		lines = 500
	}
	lines = min(lines, workerLogScanLimit)
	cur, err := m.coll.Find(ctx, filter, m.pageOptions(q, lines))
	if err != nil {
		return WorkerLogPage{}, err
	}
	defer cur.Close(ctx)
	cur.SetBatchSize(256) // 小页首次只取 lines+1；匹配稀疏时避免大量往返。
	page := WorkerLogPage{Logs: make([]WorkerLog, 0, min(lines, 256))}
	term := strings.ToLower(q.Search)
	var previous WorkerLog
	var scanned, size int
	remaining := workerLogPageBytes - 256 // 为响应外层字段及续查游标预留空间。
	for cur.Next(ctx) {
		if err := ctx.Err(); err != nil {
			return WorkerLogPage{}, err
		}
		// 很早的日志未限制单条大小，至少读取一条以保证游标始终能前进。
		size += len(cur.Current)
		if scanned == workerLogScanLimit || (scanned > 0 && size > workerLogPageBytes) {
			page.Partial, page.HasMore = true, true
			break
		}
		var entry WorkerLog
		if err := cur.Decode(&entry); err != nil {
			return WorkerLogPage{}, err
		}
		scanned++
		if q.matchEntry(&entry, term) {
			if len(page.Logs) == lines {
				page.HasMore = true
				break
			}
			// 转义后的 JSON（例如含大量尖括号的正文）可能比 BSON 大得多。
			encoded, err := json.Marshal(entry)
			if err != nil {
				return WorkerLogPage{}, err
			}
			remaining -= len(encoded) + 1
			if remaining < 0 && len(page.Logs) > 0 {
				page.Partial, page.HasMore = true, true
				break
			}
			page.Logs = append(page.Logs, entry)
		}
		previous = entry
	}
	if err := cur.Err(); err != nil {
		return WorkerLogPage{}, err
	}
	if page.HasMore {
		// 跳过已检查的不匹配记录，但下一页必须包含刚才多读的第一条匹配项。
		page.NextBefore = previous.cursor()
	}
	slices.Reverse(page.Logs)
	return page, nil
}

func (q WorkerLogFilter) matchEntry(l *WorkerLog, term string) bool {
	if q.Level != "" && q.Level != "all" {
		if !strings.EqualFold(l.Level, q.Level) {
			return false
		}
	} else if !q.IncludeDebug && strings.EqualFold(l.Level, workerLogDebugLevel) {
		return false
	}
	// 排除普通日志后再处理正文，减少专查崩溃/缺口时的开销。旧消息可能整条被隐去，
	// 最终只能按用户可见的内容判断事件类型及关键词。
	if q.Incident != "" && q.Incident != l.IncidentKind() {
		return false
	}
	l.redactForRead()
	if q.Incident != "" && q.Incident != l.Incident {
		return false
	}
	return term == "" || strings.Contains(strings.ToLower(l.Msg), term) ||
		strings.Contains(strings.ToLower(l.Worker), term) || strings.Contains(strings.ToLower(l.TaskId), term) ||
		strings.Contains(strings.ToLower(l.Level), term)
}
