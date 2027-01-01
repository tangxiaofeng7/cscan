package worker

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"cscan/internal/logprivacy"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	mongoLogBatchSize     = 500 // 批量上传条数
	mongoLogFlushInterval = 2 * time.Second
	mongoLogInsertTimeout = 10 * time.Second
	mongoLogMaxBackoff    = 30 * time.Second
	mongoLogCloseTimeout  = 5 * time.Second
	maxStructuredFields   = 32
	maxStructuredText     = 256
	maxStructuredList     = 16
	// maxLogMsgBytes 单条日志正文上限。远小于分段记录上限，避免超大正文被读取端
	// 当作损坏丢弃，也防止个别超长日志撑大内存与数据库文档。
	maxLogMsgBytes = 64 << 10
)

const (
	EventPocTemplateLoad = "poc_template_load"
	EventPhaseComplete   = "phase_complete"
	EventTaskFinalized   = "task_finalized"
)

// mongoLogDoc Worker 日志 MongoDB 文档。新增结构化字段均为可选，旧消费者
// 继续只读取 level/msg/create_time 等字段即可。
type mongoLogDoc struct {
	// Id 在产生日志时确定，重复上传同一条日志会因主键冲突被忽略。
	Id         primitive.ObjectID     `bson:"_id" json:"id"`
	Worker     string                 `bson:"worker" json:"worker"`
	TaskId     string                 `bson:"task_id,omitempty" json:"taskId,omitempty"`
	Level      string                 `bson:"level" json:"level"`
	Msg        string                 `bson:"msg" json:"msg"`
	CreateTime time.Time              `bson:"create_time" json:"createTime"`
	Seq        int64                  `bson:"seq" json:"seq"`
	Incident   string                 `bson:"incident,omitempty" json:"incident,omitempty"`
	Event      string                 `bson:"event,omitempty" json:"event,omitempty"`
	Phase      string                 `bson:"phase,omitempty" json:"phase,omitempty"`
	Outcome    string                 `bson:"outcome,omitempty" json:"outcome,omitempty"`
	Fields     map[string]interface{} `bson:"fields,omitempty" json:"fields,omitempty"`
}

// MongoLogger 先把日志写入本地分段，再由后台协程批量上传 MongoDB。
// 数据库变慢或中断时日志留在本地，恢复后续传；进程异常退出时由下一个进程续传。
type MongoLogger struct {
	coll       *mongo.Collection
	workerName string // protected by mu during concurrent rename and logging
	run        *RunDir
	spool      *logSpool
	wake       chan struct{}
	ctx        context.Context // 关闭时取消，中断在途上传
	cancel     context.CancelFunc
	closeOnce  sync.Once
	wg         sync.WaitGroup
	seq        atomic.Int64

	mu      sync.Mutex
	dropped map[string]*logGap // 本地空间不足时未保存的日志，按任务统计
	corrupt bool               // 本地有分段或记录损坏、部分日志无法恢复，节点级标记
}

type logGap struct {
	count    int
	from, to time.Time
}

// NewMongoLogger 创建日志写入器，日志暂存在 run 目录中。
func NewMongoLogger(db *mongo.Database, workerName string, run *RunDir) (*MongoLogger, error) {
	spool, err := openLogSpool(run.path, defaultSpoolLimits)
	if err != nil {
		return nil, fmt.Errorf("open log spool: %w", err)
	}
	m := &MongoLogger{
		coll:       db.Collection("worker_log"),
		workerName: workerName,
		run:        run,
		spool:      spool,
		wake:       make(chan struct{}, 1),
		dropped:    make(map[string]*logGap),
	}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.wg.Add(1)
	go m.uploadLoop()
	return m, nil
}

// Write 写入一条兼容文本日志。
func (m *MongoLogger) Write(level, taskId, msg string) {
	m.WriteEvent(level, taskId, msg, "", "", "", nil)
}

// WriteEvent writes the same human-readable message with optional structured
// facts. The persisted fields pass through a strict per-event allowlist.
func (m *MongoLogger) WriteEvent(level, taskId, msg, event, phase, outcome string, fields map[string]interface{}) {
	if m == nil {
		return
	}
	// 配额检查放在这一层：缺口记录与崩溃上报改走 appendRecord，可越过配额尽量落盘。
	doc := mongoLogDoc{
		CreateTime: time.Now(), Level: level, TaskId: taskId, Msg: msg,
		Event: event, Phase: phase, Outcome: outcome, Fields: fields,
	}
	if !m.spool.admits(level) || !m.appendRecord(doc) {
		m.countDropped(taskId, doc.CreateTime)
	}
}

// appendRecord 落盘一条日志，返回是否成功写入本地分段。不检查配额：普通写入先经 WriteEvent 的
// 配额判断，缺口记录与崩溃上报则特意越过配额，确保这些关键记录尽量保留。失败时不记录缺口，
// 由调用方决定如何计账（缺口记录自身写失败则原样放回待重报）。
func (m *MongoLogger) appendRecord(doc mongoLogDoc) bool {
	doc.Id = primitive.NewObjectID()
	m.mu.Lock()
	doc.Worker = m.workerName
	m.mu.Unlock()
	doc.Seq = m.seq.Add(1)
	doc.Msg = capLogMsg(logprivacy.Text(doc.Msg))
	doc.Event, doc.Phase, doc.Outcome, doc.Fields = sanitizeStructuredEvent(doc.Event, doc.Phase, doc.Outcome, doc.Fields)
	record, err := bson.Marshal(doc)
	if err == nil {
		err = m.spool.append(record)
	}
	if err != nil {
		return false
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
	return true
}

// capLogMsg 在不切断 UTF-8 字符的前提下，把超长正文截断到上限以内。
func capLogMsg(msg string) string {
	if len(msg) <= maxLogMsgBytes {
		return msg
	}
	cut := maxLogMsgBytes
	for cut > 0 && !utf8.RuneStart(msg[cut]) {
		cut--
	}
	return msg[:cut] + "...[truncated]"
}

func (m *MongoLogger) countDropped(taskId string, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	gap := m.dropped[taskId]
	if gap == nil {
		gap = &logGap{from: at}
		m.dropped[taskId] = gap
	}
	gap.count++
	gap.to = at
}

// markCorrupt 标记本地有日志损坏、部分日志无法恢复。损坏条数无法准确得知（一个损坏分段
// 可能含多条），故只置标记，恢复后统一提示一次，既不编造条数，也不与"空间不足"缺口混淆。
func (m *MongoLogger) markCorrupt() {
	m.mu.Lock()
	m.corrupt = true
	m.mu.Unlock()
}

// reportDropped 在空间恢复后，于相应任务的日志中注明缺失的时段和条数。
// force 为 true（关闭时）即使仍超配额也照常上报，避免缺口计数随进程退出而丢失。
func (m *MongoLogger) reportDropped(force bool) {
	// 缺口记录按 WARN 级写入，本地空间仍超该级阈值时暂不上报（force 关闭时例外）。
	if !force && !m.spool.admits(LevelWarn) {
		return
	}
	m.mu.Lock()
	dropped := m.dropped
	m.dropped = make(map[string]*logGap)
	corrupt := m.corrupt
	m.corrupt = false
	m.mu.Unlock()

	// 损坏只提示一次，不写条数或时间（接管旧目录时检测时间并非日志产生时间，写出会误导）。
	if corrupt && !m.appendRecord(mongoLogDoc{
		CreateTime: time.Now(), Level: LevelError, Incident: model.WorkerLogIncidentGap, Msg: "本地有日志损坏，部分日志无法恢复",
	}) {
		m.markCorrupt()
	}
	for taskId, gap := range dropped {
		msg := fmt.Sprintf("%s 至 %s 之间缺少 %d 条日志：本地日志空间不足，未能保存",
			gap.from.Format(time.TimeOnly), gap.to.Format(time.TimeOnly), gap.count)
		// 写失败时原样放回并保留累计计数，待下次再报。
		if !m.appendRecord(mongoLogDoc{
			CreateTime: gap.to, Level: LevelWarn, TaskId: taskId, Incident: model.WorkerLogIncidentGap, Msg: msg,
		}) {
			m.mergeGap(taskId, gap)
		}
	}
}

// mergeGap 把一条缺口并回待上报集合，保留累计计数与时间范围。
func (m *MongoLogger) mergeGap(taskId string, gap *logGap) {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing := m.dropped[taskId]
	if existing == nil {
		m.dropped[taskId] = gap
		return
	}
	existing.count += gap.count
	if gap.from.Before(existing.from) {
		existing.from = gap.from
	}
	if gap.to.After(existing.to) {
		existing.to = gap.to
	}
}

// SetWorkerName 更新 worker 名称（rename 后调用）。
func (m *MongoLogger) SetWorkerName(name string) {
	if m != nil {
		m.mu.Lock()
		m.workerName = name
		m.mu.Unlock()
	}
}

// Close 停止上传并返回。未能上传的日志保留在本地，由下一个进程续传。
func (m *MongoLogger) Close() {
	if m == nil {
		return
	}
	m.closeOnce.Do(func() {
		// 先移除运行标记：有序停机即使收尾上传因数据库挂起而超时被杀，也不会被下次启动误判为崩溃。
		m.run.clearStarted()
		m.cancel()
		m.wg.Wait()
		m.run.finish(m.spool.close())
	})
}

func (m *MongoLogger) uploadLoop() {
	defer m.wg.Done()
	m.adoptLeftovers()
	ticker := time.NewTicker(mongoLogFlushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.wake:
			// 稍等片刻凑成一批，避免逐条上传。
			select {
			case <-time.After(mongoLogFlushInterval / 10):
			case <-m.ctx.Done():
			}
		case <-ticker.C:
		case <-m.ctx.Done():
			ctx, cancel := context.WithTimeout(context.Background(), mongoLogCloseTimeout)
			m.reportDropped(true)         // 先把累计缺口落盘，避免收尾上传阻塞到超时被杀而丢失
			_ = m.uploadAll(ctx, m.spool) // 清空积压并上传缺口记录
			m.reportDropped(true)         // 再记录本次上传中发现的损坏
			_ = m.uploadAll(ctx, m.spool)
			cancel()
			return
		}
		if m.drain(m.spool) {
			m.reportDropped(false)
		}
	}
}

// drain 上传全部积压，失败时退避重试，直到完成或关闭。
func (m *MongoLogger) drain(spool *logSpool) bool {
	backoff := time.Second
	for {
		err := m.uploadAll(m.ctx, spool)
		if err == nil {
			if backoff > time.Second {
				logx.Info("[MongoLogger] 日志上传已恢复")
			}
			return true
		}
		if m.ctx.Err() != nil {
			return false
		}
		if backoff == time.Second {
			logx.Errorf("[MongoLogger] 日志上传中断，日志保留在本地: %v", err)
		}
		select {
		case <-time.After(backoff):
		case <-m.ctx.Done():
			return false
		}
		backoff = min(backoff*2, mongoLogMaxBackoff)
	}
}

func (m *MongoLogger) uploadAll(ctx context.Context, spool *logSpool) error {
	for {
		records, err := spool.next(mongoLogBatchSize)
		if errors.Is(err, errCorruptSegment) {
			// 损坏分段已被 next 封存并丢弃，标记损坏后继续读后续分段，不中断整体上传。
			m.markCorrupt()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		if err != nil {
			return err
		}
		if len(records) == 0 {
			return nil
		}
		if err := m.upload(ctx, records); err != nil {
			return err
		}
		spool.commit()
	}
}

func (m *MongoLogger) upload(ctx context.Context, records []bson.Raw) error {
	docs := make([]interface{}, 0, len(records))
	for _, record := range records {
		// 单条记录损坏（长度合法但内容残缺）会让整批永远失败：跳过它。
		if record.Validate() == nil {
			docs = append(docs, record)
		}
	}
	if len(docs) == 0 {
		// 整批都无法解码：标记损坏并视为完成，否则会永远卡住其后的日志。
		m.markCorrupt()
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, mongoLogInsertTimeout)
	defer cancel()
	_, err := m.coll.InsertMany(ctx, docs, options.InsertMany().SetOrdered(false))
	if mongo.IsDuplicateKeyError(err) && onlyDuplicates(err) {
		err = nil
	}
	if err != nil {
		// 未提交成功：先不标记损坏，待本批重试提交成功后再标记，避免每次重试重复提示。
		return err
	}
	if len(docs) < len(records) {
		m.markCorrupt() // 本批有记录损坏被跳过，提交成功后标记一次。
	}
	return nil
}

// onlyDuplicates 判断失败是否全部来自已上传过的日志。
func onlyDuplicates(err error) bool {
	bulk, ok := err.(mongo.BulkWriteException)
	if !ok || bulk.WriteConcernError != nil {
		return false
	}
	for _, failure := range bulk.WriteErrors {
		if failure.Code != 11000 {
			return false
		}
	}
	return true
}

// adoptLeftovers 续传已退出进程留下的日志，并记录它们的异常退出。
func (m *MongoLogger) adoptLeftovers() {
	for _, left := range m.run.leftovers() {
		spool, err := openLogSpool(left.path, defaultSpoolLimits)
		if err != nil {
			logx.Errorf("[MongoLogger] 无法读取遗留日志 %s: %v", left.path, err)
			_ = left.lock.Close()
			continue
		}
		reported := true
		if report := left.crashReport(); report != nil {
			// 崩溃现场写入本进程 spool（持久）后才删除遗留证据，避免同一次崩溃重复上报；
			// 未能全部落盘（如本地空间不足）时保留证据与整个目录，待下次接管重试，绝不丢失崩溃现场。
			if reported = m.writeCrash(report); reported {
				left.clearCrashEvidence()
			}
		}
		drained := m.drain(spool)
		left.discard(drained && reported)
		// 只有数据库不可用（drain 失败）才停止接管其余遗留目录。崩溃上报失败（如本地暂时写不进）
		// 不应连累其他遗留目录——先把别的传上去反而可能腾出空间，证据已随目录保留待下次重试。
		if !drained {
			return
		}
	}
}

// writeCrash 把异常退出写入节点日志和当时在执行的任务。原因与完整输出分开记录，
// 其中一条因含敏感内容被隐去时，另一条仍可用于排查。返回是否全部成功落盘：
// 任一条未能落盘（如本地空间不足）时返回 false，调用方据此保留崩溃证据待下次重试。
func (m *MongoLogger) writeCrash(report *crashReport) bool {
	appendCrash := func(taskID, msg string) bool {
		return m.appendRecord(mongoLogDoc{
			CreateTime: report.Time, Level: LevelError, TaskId: taskID, Incident: model.WorkerLogIncidentCrash, Msg: msg,
		})
	}
	ok := appendCrash("", "节点上次运行异常退出："+report.Reason)
	if report.Output != "" {
		ok = appendCrash("", "崩溃输出：\n"+report.Output) && ok
	}
	for _, task := range report.Tasks {
		mainID, prefix := taskLogScope(task)
		ok = appendCrash(mainID, prefix+"执行节点异常退出，本次执行中断，任务将重新派发。原因："+report.Reason) && ok
	}
	return ok
}

var structuredEventFields = map[string]map[string]struct{}{
	"naabu_parse_complete":  fieldSet("target", "process_outcome", "exit_code", "source", "file_bytes", "stdout_bytes", "parsed_bytes", "total_lines", "valid_lines", "invalid_lines", "duplicate_lines", "accepted_ports", "output_file_empty", "duration_ms", "reason_code", "error_detail"),
	"nmap_port_result":      fieldSet("host", "port", "outcome", "service", "error_code", "duration_ms", "error_detail"),
	"scheme_probe_complete": fieldSet("host", "port", "attempted_schemes", "selected_scheme", "evidence_kind", "http_outcome", "https_outcome", "conflict", "duration_ms", "reason_code"),
	"httpx_phase_complete":  fieldSet("input", "attempted", "succeeded", "timed_out", "failed", "no_output", "parse_failed", "zero_update", "status", "unconfirmed"),
	"fingerprint_decision":  fieldSet("host", "port", "fingerprint_id", "source", "confidence", "evidence_channels", "decision", "reason_code"),
	EventPocTemplateLoad:    fieldSet("group_key", "tags", "asset_count", "requested", "loaded", "invalid", "source", "outcome", "reason_code", "scanned_assets", "vulnerabilities"),
	EventPhaseComplete:      fieldSet("input", "attempted", "succeeded", "timed_out", "failed", "skipped", "uncovered", "unconfirmed", "zero_update", "status", "reason_codes", "assets", "vulnerabilities", "vulnerability_conclusion"),
	EventTaskFinalized:      fieldSet("outcome", "assets", "vulnerabilities", "incomplete_phases", "warning_codes", "vulnerability_conclusion", "complete"),
}

func fieldSet(keys ...string) map[string]struct{} {
	result := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		result[key] = struct{}{}
	}
	return result
}

func sanitizeStructuredEvent(event, phase, outcome string, fields map[string]interface{}) (string, string, string, map[string]interface{}) {
	allowed, ok := structuredEventFields[event]
	if !ok {
		return "", "", "", nil
	}
	phase = sanitizeStructuredIdentifier(phase)
	outcome = sanitizeStructuredIdentifier(outcome)
	clean := make(map[string]interface{}, minInt(len(fields), maxStructuredFields))
	for key, value := range fields {
		if len(clean) >= maxStructuredFields {
			break
		}
		if _, ok := allowed[key]; !ok {
			continue
		}
		if safe, ok := sanitizeStructuredValue(key, value); ok {
			clean[key] = safe
		}
	}
	if len(clean) == 0 {
		clean = nil
	}
	return event, phase, outcome, clean
}

func sanitizeStructuredValue(key string, value interface{}) (interface{}, bool) {
	switch typed := value.(type) {
	case string:
		if key == "error_detail" {
			return sanitizeErrorDetail(typed), true
		}
		if key == "target" {
			return sanitizeLogTarget(typed), true
		}
		return truncateStructuredText(logprivacy.Text(typed)), true
	case []string:
		if len(typed) > maxStructuredList {
			typed = typed[:maxStructuredList]
		}
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			result = append(result, truncateStructuredText(logprivacy.Text(item)))
		}
		return result, true
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return typed, true
	default:
		return nil, false
	}
}

func sanitizeStructuredIdentifier(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 64 {
		value = value[:64]
	}
	for _, r := range value {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-') {
			return "other"
		}
	}
	return value
}

func truncateStructuredText(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > maxStructuredText {
		return value[:maxStructuredText] + "...[truncated]"
	}
	return value
}

func sanitizeLogTarget(value string) string {
	value = strings.TrimSpace(value)
	parsed, err := url.Parse(value)
	if err == nil && parsed.Scheme != "" {
		parsed.User = nil
		parsed.RawQuery = ""
		parsed.Fragment = ""
		value = parsed.String()
	}
	return truncateStructuredText(logprivacy.Text(value))
}

func sanitizeErrorDetail(value string) string {
	if logprivacy.IsSensitive(value) {
		return "[redacted_sensitive_error]"
	}
	lower := strings.ToLower(value)
	for _, marker := range []string{"authorization", "cookie", "password", "passwd", "credential", "secret", "token", "api_key", "apikey"} {
		if strings.Contains(lower, marker) {
			return "[redacted_sensitive_error]"
		}
	}
	return truncateStructuredText(value)
}
