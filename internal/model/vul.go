package model

import (
	"context"
	"errors"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// 漏洞生命周期状态（T1.3）：status 字段缺失视为 open（待修复）
const (
	VulStatusOpen    = "open"
	VulStatusFixed   = "fixed"
	VulStatusIgnored = "ignored"
)

// 修复确认来源（fix_confirm_source）
const (
	VulFixSourceRescan = "auto:rescan"
	VulFixSourceProbe  = "auto:probe"
	VulFixSourceManual = "manual"
)

// 风险来源（risk_source）：由扫描器产出并经落库层按 Source 归一化写入（T3.3 打通传输链）。
//   - auto:weakpass   弱口令（brutescan 产出）
//   - auto:cert-expiry 证书到期（certcheck 双路产出）
//   - auto:info-leak   敏感信息泄露（jsfinder/dirscan 产出，T3.4 复验）
//   - auto:takeover    子域接管（subdomain_bruteforce 产出）
const (
	VulRiskSourceWeakPass   = "auto:weakpass"
	VulRiskSourceCertExpiry = "auto:cert-expiry"
	VulRiskSourceInfoLeak   = "auto:info-leak"
	VulRiskSourceTakeover   = "auto:takeover"
)

type Vul struct {
	// Timeline reads expose only state and time, never the decision's private notes.
	ResolutionEvents []struct {
		Status   string           `bson:"status"`
		At       time.Time        `bson:"at"`
		Decision *RiskDisposition `bson:"decision,omitempty"`
	} `bson:"resolution_events,omitempty" json:"-"`
	Disposition *RiskDisposition   `bson:"disposition,omitempty" json:"disposition,omitempty"`
	Id          primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Authority   string             `bson:"authority" json:"authority"`
	Host        string             `bson:"host" json:"host"`
	Port        int                `bson:"port" json:"port"`
	Url         string             `bson:"url" json:"url"`
	PocFile     string             `bson:"pocfile" json:"pocFile"`
	Source      string             `bson:"source" json:"source"`
	Severity    string             `bson:"severity" json:"severity"` // 严重级别: critical/high/medium/low/info/unknown
	Extra       string             `bson:"extra" json:"extra"`
	Result      string             `bson:"result" json:"result"`
	TaskId      string             `bson:"task_id" json:"taskId"`
	VulName     string             `bson:"vul_name,omitempty" json:"vulName,omitempty"`
	Tags        []string           `bson:"tags,omitempty" json:"tags,omitempty"`
	CreateTime  time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime  time.Time          `bson:"update_time" json:"updateTime"`

	// 漏洞知识库关联字段
	CvssScore   float64  `bson:"cvss_score,omitempty" json:"cvssScore,omitempty"`
	CveId       string   `bson:"cve_id,omitempty" json:"cveId,omitempty"`
	CweId       string   `bson:"cwe_id,omitempty" json:"cweId,omitempty"`
	Remediation string   `bson:"remediation,omitempty" json:"remediation,omitempty"`
	References  []string `bson:"references,omitempty" json:"references,omitempty"`

	// 证据链字段
	MatcherName       string   `bson:"matcher_name,omitempty" json:"matcherName,omitempty"`
	ExtractedResults  []string `bson:"extracted_results,omitempty" json:"extractedResults,omitempty"`
	CurlCommand       string   `bson:"curl_command,omitempty" json:"curlCommand,omitempty"`
	Request           string   `bson:"request,omitempty" json:"request,omitempty"`
	Response          string   `bson:"response,omitempty" json:"response,omitempty"`
	ResponseTruncated bool     `bson:"response_truncated,omitempty" json:"responseTruncated,omitempty"`

	// 时间追踪字段
	FirstSeenTime time.Time `bson:"first_seen_time,omitempty" json:"firstSeenTime,omitempty"`
	LastSeenTime  time.Time `bson:"last_seen_time,omitempty" json:"lastSeenTime,omitempty"`
	ScanCount     int       `bson:"scan_count,omitempty" json:"scanCount,omitempty"`

	// 风险层标记：is_risk=true 时该漏洞计入"风险"视角，false 时仅在暴露面视角展示
	// 缺失字段视为 false（暴露面视角默认）；risk 层查询显式 filter is_risk=true
	IsRisk         bool      `bson:"is_risk,omitempty" json:"isRisk,omitempty"`
	RiskAssessedAt time.Time `bson:"risk_assessed_at,omitempty" json:"riskAssessedAt,omitempty"`
	RiskSource     string    `bson:"risk_source,omitempty" json:"riskSource,omitempty"` // manual / auto:cvss / auto:weakpass / auto:info-leak

	// 漏洞生命周期状态机（T1.3）：status 缺失视为 open（待修复）
	Status           string    `bson:"status,omitempty" json:"status,omitempty"`                       // open / fixed / ignored
	FixedAt          time.Time `bson:"fixed_at,omitempty" json:"fixedAt,omitempty"`                    // 标记已修复的时间
	LastVerifiedAt   time.Time `bson:"last_verified_at,omitempty" json:"lastVerifiedAt,omitempty"`     // 最近一次复验确认时间
	FixConfirmSource string    `bson:"fix_confirm_source,omitempty" json:"fixConfirmSource,omitempty"` // auto:rescan / auto:probe / manual

	// 复验待确认标记（T3.3）：复验时目标不可达（连不上）时置位，表示"无法确认是否已修复"，
	// 区别于已确认修复（status=fixed）。不可达不得误判为已修复。
	VerifyPending bool `bson:"verify_pending,omitempty" json:"verifyPending,omitempty"`

	// ==================== 单条漏洞复验（人工触发，worker 执行复测，T-复验闭环） ====================
	// 复验状态机：
	//   ""(空)         = 未复验/空闲
	//   "reverifying"  = 复验任务已下发，worker 复测中
	//   "done"         = 复验完成（结论见 reverify_conclusion）
	//   "failed"       = 未能确认结果，保留原处置
	ReverifyStatus string `bson:"reverify_status,omitempty" json:"reverifyStatus,omitempty"`
	ReverifyTaskID string `bson:"reverify_task_id,omitempty" json:"-"`
	// 复验结论（worker 复测后写入）：
	//   "fixed"               = 复测未发现漏洞，已修复
	//   "still_vuln"          = 复测仍能复现，漏洞依然存在
	//   "unreachable"         = 目标不可达，无法确认是否修复（verify_pending 置位）
	//   "reachable_untested"  = 目标可达但无可用复测模板，无法确认是否修复
	//   "inconclusive"        = 执行失败或证据不足，待确认
	ReverifyConclusion string    `bson:"reverify_conclusion,omitempty" json:"reverifyConclusion,omitempty"`
	ReverifyMessage    string    `bson:"reverify_message,omitempty" json:"reverifyMessage,omitempty"`
	ReverifyAt         time.Time `bson:"reverify_at,omitempty" json:"reverifyAt,omitempty"`              // 最近一次复验时间（下发或完成）
	ReverifyBy         string    `bson:"reverify_by,omitempty" json:"reverifyBy,omitempty"`              // 复验发起/执行人
	LastReverifyTime   time.Time `bson:"last_reverify_time,omitempty" json:"lastReverifyTime,omitempty"` // 最近一次人工复验时间
}

// 单条漏洞复验状态（reverify_status）常量
const (
	ReverifyStatusIdle        = "" // 未复验
	ReverifyStatusReverifying = "reverifying"
	ReverifyStatusDone        = "done"
	ReverifyStatusFailed      = "failed"
)

// 单条漏洞复验结论（reverify_conclusion）常量
const (
	ReverifyExclusionsUnavailable       = "exclusions_unavailable"
	ReverifyEgressUnavailable           = "egress_unavailable"
	ReverifyConclusionFixed             = "fixed"
	ReverifyConclusionStillVuln         = "still_vuln"
	ReverifyConclusionUnreachable       = "unreachable"
	ReverifyConclusionReachableUntested = "reachable_untested"
	ReverifyConclusionInconclusive      = "inconclusive"
)

// VulReverifyResult worker 复测完成后回传的复验结论
type VulReverifyResult struct {
	TaskID     string
	Conclusion string    // 见 ReverifyConclusion* 常量
	Reviewer   string    // 复验发起/执行人
	Message    string    // 复测说明（如模板名/错误信息）
	ReverifyAt time.Time // 复测完成时间
	Evidence   *TaskPhaseSummary
}

func CompleteReverifyEvidence(e *TaskPhaseSummary) bool {
	return e != nil && e.Phase == "poc" && e.Status == TaskPhaseComplete && len(e.ReasonCodes) == 0 &&
		e.Coverage == (TaskPhaseCoverage{Input: 1, Attempted: 1, Succeeded: 1})
}

// ReverifyOutcome 单条复验必须有一次完整、无异常的执行记录。仅传结果文本的
// 旧回执、无结果或相互矛盾的计数都不能改写风险处置。
func ReverifyOutcome(e *TaskPhaseSummary) (string, string) {
	const pending = ReverifyConclusionInconclusive
	if e == nil || e.Phase != "poc" {
		return pending, "缺少复验证据，待确认"
	}
	for _, code := range e.ReasonCodes {
		switch code {
		case ReverifyExclusionsUnavailable:
			return pending, "排除配置无法确认，未执行复验"
		case ReverifyEgressUnavailable:
			return pending, "扫描出口不可用，未执行复验"
		case "timeout":
			return pending, "复验超时，待确认"
		case "parse_error":
			return pending, "复验结果解析失败，待确认"
		case "template_unavailable":
			return pending, "复验模板不可用，待确认"
		case "tool_unavailable":
			return pending, "复验工具不可用，待确认"
		case "missing_target":
			return pending, "缺少复验目标，待确认"
		case "canceled":
			return pending, "复验已取消，待确认"
		}
	}
	switch {
	case e.Coverage.TimedOut > 0:
		return pending, "复验超时，待确认"
	case e.Status == TaskPhaseCanceled:
		return pending, "复验已取消，待确认"
	case e.Status == TaskPhaseFailed || e.Coverage.Failed > 0:
		return pending, "复验执行失败，待确认"
	case !CompleteReverifyEvidence(e):
		return pending, "复验覆盖不完整，待确认"
	case e.VulnerabilityConclusion == VulnerabilityConclusionNoFindings && e.Vulnerabilities == 0:
		return ReverifyConclusionFixed, "复验完整且未再发现该风险"
	case e.VulnerabilityConclusion == VulnerabilityConclusionFindings && e.Vulnerabilities > 0:
		return ReverifyConclusionStillVuln, "复验仍发现该风险"
	default:
		return pending, "复验证据与结论不一致，待确认"
	}
}

type VulModel struct {
	coll *mongo.Collection
}

func NewVulModel(db *mongo.Database) *VulModel {
	coll := db.Collection("vul")
	// T1.3: 新增 status / risk_source 维度索引，支撑漏洞状态机统计与复验查询（T3.3/T3.4）。
	indexes := []mongo.IndexModel{
		{Keys: bson.D{{Key: "status", Value: 1}, {Key: "severity", Value: 1}}},
		{Keys: bson.D{{Key: "status", Value: 1}, {Key: "first_seen_time", Value: -1}}},
		{Keys: bson.D{{Key: "risk_source", Value: 1}, {Key: "status", Value: 1}}},
		// 覆盖 Upsert 过滤键，扫描写入逐条 upsert 不再全表扫描
		{Keys: bson.D{{Key: "host", Value: 1}, {Key: "port", Value: 1},
			{Key: "pocfile", Value: 1}, {Key: "url", Value: 1}}},
	}
	if err := ensureIndexes(coll, indexes); err != nil {
		logx.Errorf("[VulModel] ensureIndexes failed for %s: %T", coll.Name(), err)
	}
	return &VulModel{
		coll: coll,
	}
}

func (m *VulModel) Insert(ctx context.Context, doc *Vul) error {
	if doc.Id.IsZero() {
		doc.Id = primitive.NewObjectID()
	}
	now := time.Now()
	doc.CreateTime = now
	doc.UpdateTime = now
	_, err := m.coll.InsertOne(ctx, doc)
	return err
}

func (m *VulModel) FindById(ctx context.Context, id string) (*Vul, error) {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return nil, err
	}
	var doc Vul
	err = m.coll.FindOne(ctx, bson.M{"_id": oid}).Decode(&doc)
	if err != nil {
		if err == mongo.ErrNoDocuments {
			return nil, nil
		}
		return nil, err
	}
	return &doc, nil
}

func (m *VulModel) Find(ctx context.Context, filter bson.M, page, pageSize int) ([]Vul, error) {
	page, pageSize = NormalizePage(page, pageSize)
	opts := options.Find()
	if page > 0 && pageSize > 0 {
		opts.SetSkip(int64((page - 1) * pageSize))
		opts.SetLimit(int64(pageSize))
	}
	opts.SetSort(bson.D{{Key: "create_time", Value: -1}, {Key: "_id", Value: -1}})
	// 列表场景排除超大字段（请求/响应/curl 命令），列表接口不需要这些证据链数据
	// 详情接口应使用 FindById 获取完整字段
	opts.SetProjection(bson.D{
		{Key: "request", Value: 0},
		{Key: "response", Value: 0},
		{Key: "curl_command", Value: 0},
	})

	cursor, err := m.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var docs []Vul
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}

func (m *VulModel) Count(ctx context.Context, filter bson.M) (int64, error) {
	return m.coll.CountDocuments(ctx, filter)
}

// FindBySeveritySort 按"严重度等级降序 + first_seen_time 降序 + create_time 降序"分页查询（T4.3）。
// 严重度为字符串，无法直接排序，故用 $addFields 计算 severity_rank（critical=5..info=1, 其他=0）后排序。
func (m *VulModel) FindBySeveritySort(ctx context.Context, filter bson.M, page, pageSize int) ([]Vul, error) {
	page, pageSize = NormalizePage(page, pageSize)
	severityRankStage := bson.D{
		{Key: "$switch", Value: bson.D{
			{Key: "branches", Value: bson.A{
				bson.D{{Key: "case", Value: bson.D{{Key: "$eq", Value: bson.A{"$severity", "critical"}}}}, {Key: "then", Value: 5}},
				bson.D{{Key: "case", Value: bson.D{{Key: "$eq", Value: bson.A{"$severity", "high"}}}}, {Key: "then", Value: 4}},
				bson.D{{Key: "case", Value: bson.D{{Key: "$eq", Value: bson.A{"$severity", "medium"}}}}, {Key: "then", Value: 3}},
				bson.D{{Key: "case", Value: bson.D{{Key: "$eq", Value: bson.A{"$severity", "low"}}}}, {Key: "then", Value: 2}},
				bson.D{{Key: "case", Value: bson.D{{Key: "$eq", Value: bson.A{"$severity", "info"}}}}, {Key: "then", Value: 1}},
			}},
			{Key: "default", Value: 0},
		}},
	}
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: filter}},
		{{Key: "$addFields", Value: bson.M{"severity": NormalizedVulSeverityExpr()}}},
		{{Key: "$addFields", Value: bson.D{
			{Key: "severity_rank", Value: severityRankStage},
		}}},
		{{Key: "$sort", Value: bson.D{
			{Key: "severity_rank", Value: -1},
			{Key: "first_seen_time", Value: -1},
			{Key: "create_time", Value: -1},
			{Key: "_id", Value: -1},
		}}},
	}
	if page > 0 && pageSize > 0 {
		pipeline = append(pipeline,
			bson.D{{Key: "$skip", Value: int64((page - 1) * pageSize)}},
			bson.D{{Key: "$limit", Value: int64(pageSize)}},
		)
	}
	pipeline = append(pipeline, bson.D{{Key: "$project", Value: bson.D{
		{Key: "request", Value: 0},
		{Key: "response", Value: 0},
		{Key: "curl_command", Value: 0},
		{Key: "severity_rank", Value: 0},
	}}})

	cursor, err := m.coll.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var docs []Vul
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}

// EstimatedCount 使用集合元数据快速估算文档总数（O(1)），仅适用于空 filter 场景
func (m *VulModel) EstimatedCount(ctx context.Context) (int64, error) {
	return m.coll.EstimatedDocumentCount(ctx)
}

type VulSeverityStats struct {
	Accepted      int64 `bson:"accepted"`
	Deferred      int64 `bson:"deferred"`
	FalsePositive int64 `bson:"falsePositive"`
	Unknown       int64
	OpenUnknown   int64
	Total         int64 `bson:"total"`
	Critical      int64 `bson:"critical"`
	High          int64 `bson:"high"`
	Medium        int64 `bson:"medium"`
	Low           int64 `bson:"low"`
	Info          int64 `bson:"info"`
	Week          int64 `bson:"week"`
	Month         int64 `bson:"month"`
	// T1.3: 生命周期状态计数（缺失 status 视为 open）
	Open        int64 `bson:"open"`
	Fixed       int64 `bson:"fixed"`
	MarkedFixed int64 `bson:"markedFixed"` // Fixed 中仅标记修复的记录
	Ignored     int64 `bson:"ignored"`
	// 按严重等级拆分的待处理（open）计数，用于安全评分仅计入未修复漏洞
	OpenCritical int64 `bson:"openCritical"`
	OpenHigh     int64 `bson:"openHigh"`
	OpenMedium   int64 `bson:"openMedium"`
	OpenLow      int64 `bson:"openLow"`
	OpenInfo     int64 `bson:"openInfo"`
}

// AggregateStats 聚合统计漏洞总数、严重级别分布以及近7/30天数量
func (m *VulModel) AggregateStats(ctx context.Context, now time.Time) (*VulSeverityStats, error) {
	return m.AggregateFilteredStats(ctx, now, nil)
}

// MarkedFixedExpr 与列表的灰色修复标签一致，不改变工作台和报告的处置口径。
func MarkedFixedExpr() bson.M {
	return bson.M{"$and": bson.A{
		bson.M{"$eq": bson.A{"$status", VulStatusFixed}},
		bson.M{"$or": bson.A{
			bson.M{"$eq": bson.A{"$verify_pending", true}},
			bson.M{"$in": bson.A{"$reverify_status", bson.A{ReverifyStatusReverifying, ReverifyStatusFailed}}},
			bson.M{"$and": bson.A{
				bson.M{"$eq": bson.A{"$reverify_status", ReverifyStatusDone}},
				bson.M{"$ne": bson.A{"$reverify_conclusion", ReverifyConclusionFixed}},
			}},
		}},
	}}
}

// AggregateFilteredStats 按与列表相同的条件汇总所有匹配记录，不受当前页影响。
func (m *VulModel) AggregateFilteredStats(ctx context.Context, now time.Time, filter bson.M) (*VulSeverityStats, error) {
	weekAgo := now.AddDate(0, 0, -7)
	monthAgo := now.AddDate(0, 0, -30)

	countIf := func(expr any) bson.M { return bson.M{"$sum": bson.M{"$cond": bson.A{expr, 1, 0}}} }
	eq := func(k, v string) bson.M { return bson.M{"$eq": bson.A{"$" + k, v}} }
	group := bson.M{"_id": nil, "total": bson.M{"$sum": 1},
		"week":  countIf(bson.M{"$gte": bson.A{"$create_time", weekAgo}}),
		"month": countIf(bson.M{"$gte": bson.A{"$create_time", monthAgo}})}
	for key, status := range map[string]string{"open": VulStatusOpen, "fixed": VulStatusFixed, "ignored": VulStatusIgnored, "accepted": VulStatusAccepted, "deferred": VulStatusDeferred, "falsePositive": VulStatusFalsePositive} {
		group[key] = countIf(eq("status", status))
	}
	group["markedFixed"] = countIf(MarkedFixedExpr())
	for level, key := range map[string]string{"critical": "openCritical", "high": "openHigh", "medium": "openMedium", "low": "openLow", "info": "openInfo"} {
		group[level] = countIf(eq("severity", level))
		group[key] = countIf(bson.M{"$and": bson.A{eq("severity", level), eq("status", VulStatusOpen)}})
	}
	pipeline := mongo.Pipeline{
		{{Key: "$addFields", Value: bson.M{"severity": NormalizedVulSeverityExpr(), "status": EffectiveVulStatusExpr(now)}}},
		{{Key: "$group", Value: group}},
	}
	if len(filter) != 0 {
		pipeline = append(mongo.Pipeline{{{Key: "$match", Value: filter}}}, pipeline...)
	}
	cursor, err := m.coll.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	stats := &VulSeverityStats{}
	if cursor.Next(ctx) {
		if err := cursor.Decode(stats); err != nil {
			return nil, err
		}
	}
	if err := cursor.Err(); err != nil {
		return nil, err
	}

	stats.Unknown = stats.Total - stats.Critical - stats.High - stats.Medium - stats.Low - stats.Info
	stats.OpenUnknown = stats.Open - stats.OpenCritical - stats.OpenHigh - stats.OpenMedium - stats.OpenLow - stats.OpenInfo
	return stats, nil
}

// NormalizedVulSeverityExpr keeps filtering and aggregation consistent with NormalizeVulSeverity.
func NormalizedVulSeverityExpr() bson.M {
	value := bson.M{"$convert": bson.M{"input": "$severity", "to": "string", "onError": "", "onNull": ""}}
	level := bson.M{"$toLower": bson.M{"$trim": bson.M{"input": value}}}
	known := bson.M{"$in": bson.A{"$$level", bson.A{"critical", "high", "medium", "low", "info"}}}
	return bson.M{"$let": bson.M{
		"vars": bson.M{"level": level},
		"in":   bson.M{"$cond": bson.A{known, "$$level", "unknown"}},
	}}
}

// VulChangeStats 工作台风险变化统计结果
type VulChangeStats struct {
	Open          int64
	NewInWindow   int64
	FixedInWindow int64
	BySeverity    map[string]int64
}

// AggregateChangesStats 统计待处理风险、窗口内新发现与已修复、新增按严重度分布（单次 $facet 聚合）
// 口径：open = 非 fixed 且非 ignored（缺失 status 视为 open）；新发现用 first_seen_time 窗口；
// 修复次数按保留记录中的状态转换事件统计，重新打开不撤销曾经的修复。
func (m *VulModel) AggregateChangesStats(ctx context.Context, cutoff time.Time) (*VulChangeStats, error) {
	pipeline := mongo.Pipeline{
		{{Key: "$facet", Value: bson.D{
			{Key: "open", Value: bson.A{
				bson.D{{Key: "$match", Value: bson.M{"history_only": bson.M{"$ne": true}, "$expr": bson.M{"$eq": bson.A{EffectiveVulStatusExpr(time.Now()), VulStatusOpen}}}}},
				bson.D{{Key: "$count", Value: "c"}},
			}},
			{Key: "newBySev", Value: bson.A{
				bson.D{{Key: "$match", Value: bson.D{{Key: "first_seen_time", Value: bson.D{{Key: "$gte", Value: cutoff}}}}}},
				bson.D{{Key: "$group", Value: bson.D{
					{Key: "_id", Value: NormalizedVulSeverityExpr()},
					{Key: "count", Value: bson.D{{Key: "$sum", Value: 1}}},
				}}},
			}},
			{Key: "fixed", Value: fixEventPipeline(cutoff, time.Time{}, "c")},
		}}},
	}

	cursor, err := m.coll.Aggregate(ctx, withRetainedDecisions(pipeline))
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	result := &VulChangeStats{BySeverity: map[string]int64{}}
	if cursor.Next(ctx) {
		var facet struct {
			Open []struct {
				C int64 `bson:"c"`
			} `bson:"open"`
			NewBySev []struct {
				ID    string `bson:"_id"`
				Count int64  `bson:"count"`
			} `bson:"newBySev"`
			Fixed []struct {
				C int64 `bson:"c"`
			} `bson:"fixed"`
		}
		if err := cursor.Decode(&facet); err != nil {
			return nil, err
		}
		if len(facet.Open) > 0 {
			result.Open = facet.Open[0].C
		}
		for _, s := range facet.NewBySev {
			result.BySeverity[s.ID] = s.Count
			result.NewInWindow += s.Count
		}
		if len(facet.Fixed) > 0 {
			result.FixedInWindow = facet.Fixed[0].C
		}
	}
	if err := cursor.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// CountByTaskId 根据任务ID统计漏洞数量
func (m *VulModel) CountByTaskId(ctx context.Context, taskId string) (int64, error) {
	return m.coll.CountDocuments(ctx, bson.M{"task_id": taskId})
}

func (m *VulModel) Delete(ctx context.Context, id string) (int64, error) {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil || oid.IsZero() {
		return 0, ErrInvalidRecordIDs
	}
	return DeleteVulsKeepingEvents(ctx, m.coll, bson.M{"_id": oid})
}

func (m *VulModel) DeleteByTaskId(ctx context.Context, taskId string) error {
	_, err := DeleteVulsKeepingEvents(ctx, m.coll, bson.M{"task_id": taskId})
	return err
}

// Upsert 插入或更新漏洞（基于 host+port+pocFile+url 去重）。
// 返回 UpdateResult 以便调用方通过 UpsertedCount 判定是否为本次新增（T1.1 diff 写入需要）。
// T1.3: 命中已存在且状态为 fixed 的漏洞时，自动复活为 open（修复后又复现的正确语义）；
// 其余状态（open/ignored）保持不变，不覆盖用户标记。新增漏洞默认 status=open。
func (m *VulModel) Upsert(ctx context.Context, doc *Vul) (*mongo.UpdateResult, error) {
	now := time.Now()
	filter := bson.M{
		"host":    doc.Host,
		"port":    doc.Port,
		"pocfile": doc.PocFile,
		"url":     doc.Url,
	}

	// 预查现有记录，用于修复态复活判断（T1.3）。查询失败不阻塞 upsert 主流程。
	var existing Vul
	hadExisting := false
	if rerr := m.coll.FindOne(ctx, filter).Decode(&existing); rerr == nil {
		hadExisting = true
	} else if rerr != mongo.ErrNoDocuments {
		logx.Errorf("[VulModel] Upsert pre-check failed: %v", rerr)
	}

	setFields := bson.M{
		"authority":   doc.Authority,
		"source":      doc.Source,
		"severity":    doc.Severity,
		"extra":       doc.Extra,
		"result":      doc.Result,
		"task_id":     doc.TaskId,
		"update_time": now,
		// 新增字段 - 漏洞知识库关联
		"cvss_score":  doc.CvssScore,
		"cve_id":      doc.CveId,
		"cwe_id":      doc.CweId,
		"remediation": doc.Remediation,
		"references":  doc.References,
		// 新增字段 - 证据链
		"matcher_name":       doc.MatcherName,
		"extracted_results":  doc.ExtractedResults,
		"curl_command":       doc.CurlCommand,
		"request":            doc.Request,
		"response":           doc.Response,
		"response_truncated": doc.ResponseTruncated,
		// 新增字段 - 漏洞名称和标签
		"vul_name": doc.VulName,
		"tags":     doc.Tags,
		// 新增字段 - 时间追踪
		"last_seen_time": now,
	}

	// T1.3: 修复态复活。固定状态被再次扫到 → 回到 open，并清空修复时间/来源。
	if hadExisting && shouldResurrect(existing.Status) {
		update := resolutionUpdate(VulStatusOpen, "", now)
		for k, v := range setFields {
			update["$set"].(bson.M)[k] = v
		}
		update["$inc"] = bson.M{"scan_count": 1}
		res, err := m.coll.UpdateOne(ctx, bson.M{"_id": existing.Id, "status": VulStatusFixed}, update)
		if err != nil || res.MatchedCount > 0 {
			return res, err
		}

	}

	update := bson.M{
		"$set": setFields,
		"$inc": bson.M{
			"scan_count": 1, // 新增：扫描计数
		},
		"$setOnInsert": bson.M{
			"_id":             primitive.NewObjectID(),
			"create_time":     now,
			"first_seen_time": now,           // 新增：首次发现时间
			"status":          VulStatusOpen, // T1.3: 新增漏洞默认 open
		},
	}
	opts := options.Update().SetUpsert(true)
	res, err := m.coll.UpdateOne(ctx, filter, update, opts)
	return res, err
}

func fixEventPipeline(start, end time.Time, key string) mongo.Pipeline {
	window := bson.M{"$gte": start}
	if !end.IsZero() {
		window["$lt"] = end
	}
	return mongo.Pipeline{
		{{Key: "$unwind", Value: "$resolution_events"}},
		{{Key: "$match", Value: bson.M{"resolution_events.status": VulStatusFixed, "resolution_events.at": window}}},
		{{Key: "$count", Value: key}},
	}
}

func (m *VulModel) CountFixEvents(ctx context.Context, start, end time.Time) (int64, error) {
	cur, err := m.coll.Aggregate(ctx, withRetainedDecisions(fixEventPipeline(start, end, "n")))
	if err != nil {
		return 0, err
	}
	defer cur.Close(ctx)
	var row struct{ N int64 }
	if cur.Next(ctx) {
		if err := cur.Decode(&row); err != nil {
			return 0, err
		}
	}
	return row.N, cur.Err()
}

// State and event are part of one atomic document update, also on standalone MongoDB.
func resolutionUpdate(status, source string, now time.Time) bson.M {
	set := bson.M{"status": status, "fix_confirm_source": source}
	update := bson.M{"$set": set, "$unset": bson.M{"disposition": ""}, "$push": bson.M{"resolution_events": bson.M{"status": status, "at": now}}}
	if status == VulStatusFixed {
		set["fixed_at"] = now
	} else {
		update["$unset"].(bson.M)["fixed_at"] = ""
	}
	return update
}

func (m *VulModel) changeResolution(ctx context.Context, ids []string, status, source string) (int64, error) {
	oids := toObjectIDs(ids)
	if len(oids) == 0 {
		return 0, nil
	}
	res, err := m.coll.UpdateMany(ctx, bson.M{"_id": bson.M{"$in": oids}, "status": bson.M{"$ne": status}}, resolutionUpdate(status, source, time.Now()))
	if err != nil {
		return 0, err
	}
	return res.ModifiedCount, nil
}

func (m *VulModel) MarkFixed(ctx context.Context, ids []string, source string) (int64, error) {
	return m.changeResolution(ctx, ids, VulStatusFixed, source)
}

func (m *VulModel) MarkOpen(ctx context.Context, ids []string, source string) (int64, error) {
	return m.changeResolution(ctx, ids, VulStatusOpen, source)
}

func (m *VulModel) MarkIgnored(ctx context.Context, ids []string) (int64, error) {
	return m.changeResolution(ctx, ids, VulStatusIgnored, "")
}

func resolutionCount() bson.M {
	return bson.M{"$size": bson.M{"$ifNull": bson.A{"$resolution_events", bson.A{}}}}
}

// MarkReverifyStarted 只为读取时的版本登记回执归属，避免排队后回执先于登记到达。
func (m *VulModel) MarkReverifyStarted(ctx context.Context, doc *Vul, taskID, reviewer string) error {
	if taskID == "" {
		return ErrReverifyConflict
	}
	filter := bson.M{"_id": doc.Id, "$expr": bson.M{"$eq": bson.A{resolutionCount(), len(doc.ResolutionEvents)}}}
	if doc.ReverifyTaskID != "" {
		filter["reverify_task_id"] = doc.ReverifyTaskID
	} else {
		filter["reverify_task_id"] = bson.M{"$exists": false}
	}
	now := time.Now()
	result, err := m.coll.UpdateOne(ctx, filter, bson.M{
		"$set": bson.M{
			"reverify_task_id":     taskID,
			"reverify_event_count": len(doc.ResolutionEvents),
			"reverify_status":      ReverifyStatusReverifying,
			"reverify_by":          reviewer,
			"reverify_at":          now,
			"last_reverify_time":   now,
			"reverify_conclusion":  "",
			"reverify_message":     "",
			"verify_pending":       false,
		},
	})
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		return ErrReverifyConflict
	}
	return nil
}

var ErrReverifyConflict = errors.New("reverification record removed or superseded")

// FailPendingReverify 仅结束对应的等待状态，不改动人工处置、修复时间或历史事件。
func (m *VulModel) FailPendingReverify(ctx context.Context, oid primitive.ObjectID, taskID string) error {
	_, err := m.coll.UpdateOne(ctx, bson.M{
		"_id": oid, "reverify_task_id": taskID, "reverify_status": ReverifyStatusReverifying,
	}, reverifyFailedSet("复验未能确认，请核对最新处置"))
	return err
}

// FailPendingReverifyByTask ends the reverifying state of every vulnerability bound to
// taskID, for the case where the worker finished the task without delivering a conclusion.
func (m *VulModel) FailPendingReverifyByTask(ctx context.Context, taskID string) (int64, error) {
	result, err := m.coll.UpdateMany(ctx, bson.M{
		"reverify_task_id": taskID, "reverify_status": ReverifyStatusReverifying,
	}, reverifyFailedSet("复验任务未完成，请核对最新处置"))
	if err != nil {
		return 0, err
	}
	return result.ModifiedCount, nil
}

func reverifyFailedSet(message string) bson.M {
	return bson.M{"$set": bson.M{
		"reverify_status": ReverifyStatusFailed, "verify_pending": true,
		"reverify_conclusion": ReverifyConclusionInconclusive, "reverify_message": message,
	}}
}

// ApplyReverifyResult worker 复测完成后收尾：根据结论更新漏洞状态、复验结论与时间（T-复验闭环）。
//   - fixed:              置为 fixed（fix_confirm_source=auto:rescan），清 verify_pending
//   - still_vuln:         复测仍能复现 → 复活为 open（修复态被再次复现的正确语义），清 verify_pending
//   - unreachable:        目标不可达 → 仅置 verify_pending，不改 status（不误判为已修复）
//   - reachable_untested / inconclusive: 待确认，保留原状态和最近一次已确认时间
func (m *VulModel) ApplyReverifyResult(ctx context.Context, id string, r *VulReverifyResult) error {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return err
	}
	now := r.ReverifyAt
	if now.IsZero() {
		now = time.Now()
	}

	conclusion, message := ReverifyOutcome(r.Evidence)
	if conclusion != r.Conclusion && conclusion != ReverifyConclusionInconclusive {
		conclusion, message = ReverifyConclusionInconclusive, "复验证据与结论不一致，待确认"
	}
	switch r.Conclusion {
	case ReverifyConclusionUnreachable:
		conclusion, message = r.Conclusion, "目标不可达，待确认"
	case ReverifyConclusionReachableUntested:
		conclusion, message = r.Conclusion, "未执行复验，待确认"
	}
	setFields := bson.M{
		"reverify_status":     ReverifyStatusDone,
		"reverify_at":         now,
		"reverify_by":         r.Reviewer,
		"reverify_conclusion": conclusion,
		"reverify_message":    message,
		"last_reverify_time":  now,
	}

	switch conclusion {
	case ReverifyConclusionFixed:
		setFields["status"] = VulStatusFixed
		setFields["fixed_at"] = now
		setFields["fix_confirm_source"] = VulFixSourceRescan
		setFields["verify_pending"] = false
	case ReverifyConclusionStillVuln:
		setFields["status"] = VulStatusOpen
		setFields["fixed_at"] = time.Time{} // 清空修复时间（omitempty 下零值即视为未修复）
		setFields["fix_confirm_source"] = ""
		setFields["last_verified_at"] = now
		setFields["last_seen_time"] = now
		setFields["verify_pending"] = false
	default:
		setFields["reverify_status"] = ReverifyStatusFailed
		setFields["verify_pending"] = true
	}

	var update any = bson.M{"$set": setFields}
	if status, ok := setFields["status"].(string); ok {
		changed := bson.M{"$ne": bson.A{"$status", status}}
		for key, value := range setFields {
			setFields[key] = bson.M{"$literal": value}
		}
		for _, key := range []string{"fixed_at", "fix_confirm_source"} {
			setFields[key] = bson.M{"$cond": bson.A{changed, setFields[key], "$" + key}}
		}
		events := bson.M{"$ifNull": bson.A{"$resolution_events", bson.A{}}}
		appended := bson.M{"$concatArrays": bson.A{events, bson.A{bson.M{"status": status, "at": now}}}}
		setFields["resolution_events"] = bson.M{"$cond": bson.A{changed, appended, events}}
		setFields["disposition"] = bson.M{"$cond": bson.A{changed, "$$REMOVE", "$disposition"}}
		update = mongo.Pipeline{{{Key: "$set", Value: setFields}}}
	}
	// 旧版回执只有秒精度，允许同一秒内刚写入的开始标记。
	times := bson.A{
		bson.M{"reverify_at": bson.M{"$exists": false}},
		bson.M{"reverify_at": bson.M{"$lte": now}},
	}
	if now.Nanosecond() == 0 {
		times = append(times, bson.M{"reverify_status": ReverifyStatusReverifying, "reverify_at": bson.M{"$lt": now.Add(time.Second)}})
	}
	filter := bson.M{"_id": oid, "$or": times}
	if r.TaskID != "" {
		filter["reverify_task_id"] = r.TaskID
		filter["reverify_status"] = ReverifyStatusReverifying
		filter["$expr"] = bson.M{"$eq": bson.A{resolutionCount(), "$reverify_event_count"}}
		// 已登记的发起人由服务端保留。
		delete(setFields, "reverify_by")
	} else {
		// 旧回执只能落在未绑定任务的旧记录上，不能替代人工处置。
		filter["reverify_task_id"] = bson.M{"$exists": false}
		if _, confirmed := setFields["status"]; confirmed {
			filter["disposition"] = nil
			filter["status"] = bson.M{"$in": bson.A{nil, "", VulStatusOpen, VulStatusFixed}}
			filter["fix_confirm_source"] = bson.M{"$ne": VulFixSourceManual}
		}
	}
	result, err := m.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return err
	}
	if result.MatchedCount == 0 {
		if r.TaskID != "" {
			if err := m.FailPendingReverify(ctx, oid, r.TaskID); err != nil {
				return err
			}
		}
		return ErrReverifyConflict
	}
	return nil
}

// CountByStatus 按状态统计漏洞数量（status 为空时返回全部）。
func (m *VulModel) CountByStatus(ctx context.Context, status string) (int64, error) {
	filter := bson.M{}
	if status != "" {
		filter["$expr"] = bson.M{"$eq": bson.A{EffectiveVulStatusExpr(time.Now()), status}}
	}
	return m.coll.CountDocuments(ctx, filter)
}

// toObjectIDs 将字符串 ID 列表转换为 ObjectID，跳过非法值。
func toObjectIDs(ids []string) []primitive.ObjectID {
	oids := make([]primitive.ObjectID, 0, len(ids))
	for _, id := range ids {
		if oid, err := primitive.ObjectIDFromHex(id); err == nil {
			oids = append(oids, oid)
		}
	}
	return oids
}

// shouldResurrect 判断命中已存在漏洞时是否应复活为 open（T1.3）。
// 仅当原状态为 fixed 时复活；open/ignored 保留用户标记。
func shouldResurrect(existingStatus string) bool {
	return existingStatus == VulStatusFixed
}

// DeleteByFilter 按条件批量删除漏洞
func (m *VulModel) DeleteByFilter(ctx context.Context, filter bson.M) (int64, error) {
	return DeleteVulsKeepingEvents(ctx, m.coll, filter)
}

// BatchDelete 批量删除漏洞
func (m *VulModel) BatchDelete(ctx context.Context, ids []string) (int64, error) {
	oids, err := ParseRecordIDs(ids)
	if err != nil {
		return 0, err
	}
	return DeleteVulsKeepingEvents(ctx, m.coll, bson.M{"_id": bson.M{"$in": oids}})
}

// FindByHostPort 根据host和port查找漏洞列表（用于风险评分计算）
func (m *VulModel) FindByHostPort(ctx context.Context, host string, port int) ([]Vul, error) {
	filter := bson.M{
		"host": host,
		"port": port,
	}
	opts := options.Find()
	opts.SetSort(bson.D{{Key: "create_time", Value: -1}})

	cursor, err := m.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	var docs []Vul
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}

// StatBySeverityInRange 统计指定时间范围内漏洞按严重级别的分布（周期报告 T5.1）。
// 使用聚合管道 $match + $group，避免全量拉取明细，支撑大区间万级数据快速统计。
func (m *VulModel) StatBySeverityInRange(ctx context.Context, start, end time.Time) (map[string]int64, error) {
	match := bson.M{}
	if !start.IsZero() || !end.IsZero() {
		tr := bson.M{}
		if !start.IsZero() {
			tr["$gte"] = start
		}
		if !end.IsZero() {
			tr["$lt"] = end
		}
		match["create_time"] = tr
	}
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: match}},
		{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: NormalizedVulSeverityExpr()},
			{Key: "count", Value: bson.D{{Key: "$sum", Value: 1}}},
		}}},
	}
	cur, err := m.coll.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	result := map[string]int64{}
	for cur.Next(ctx) {
		var row struct {
			ID    any   `bson:"_id"`
			Count int64 `bson:"count"`
		}
		if err := cur.Decode(&row); err != nil {
			return nil, err
		}
		sev, _ := row.ID.(string)
		result[NormalizeVulSeverity(sev)] += row.Count
	}
	if err := cur.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
