package logic

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

const dashboardSummaryCacheKey = "dashboard_summary"

func InvalidateDashboardSummary(store *svc.ServiceContext) {
	if store.QueryCache != nil {
		store.QueryCache.Delete(dashboardSummaryCacheKey)
	}
}

// DashboardSummaryLogic Dashboard 统一汇总（替代前端 10 个并发请求）
type DashboardSummaryLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewDashboardSummaryLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DashboardSummaryLogic {
	return &DashboardSummaryLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// DashboardSummary 返回 Dashboard 首屏所需的全部统计数据
func (l *DashboardSummaryLogic) DashboardSummary() (*types.DashboardSummaryResp, error) {
	cached, err := l.svcCtx.QueryCache.GetOrSetIf(dashboardSummaryCacheKey, 60*time.Second, func() (interface{}, bool, error) {
		summary := l.buildSummary()
		return summary, len(summary.Unavailable) == 0, nil
	})
	if err != nil {
		return nil, err
	}
	if r, ok := cached.(*types.DashboardSummaryResp); ok {
		return r, nil
	}
	return l.buildSummary(), nil
}

// The dashboard and task summary share mutually exclusive status groups.
func addDashboardTaskCount(resp *types.DashboardSummaryResp, status string, count int) {
	resp.TaskTotal += count
	switch status {
	case model.TaskStatusSuccess:
		resp.TaskSuccess += count
		resp.TaskCompleted += count
	case model.TaskStatusLegacyCompleted:
		resp.TaskLegacyCompleted += count
		resp.TaskCompleted += count
	case model.TaskStatusPartial:
		resp.TaskPartial += count
	case model.TaskStatusStarted:
		resp.TaskRunning += count
	case model.TaskStatusFailure:
		resp.TaskFailed += count
	case model.TaskStatusPending, model.TaskStatusCreated:
		resp.TaskPending += count
	case model.TaskStatusPaused:
		resp.TaskPaused += count
	case model.TaskStatusStopped:
		resp.TaskStopped += count
	case model.TaskStatusRevoked:
		resp.TaskRevoked += count
	default:
		resp.TaskUnverified += count
	}
}

type dashboardTaskCount struct {
	Status    string `bson:"_id"`
	Evaluated bool   `bson:"evaluated"`
	Count     int    `bson:"count"`
}

// 全部读完后再累加，避免把游标中断前的部分计数当成完整结果。
func (l *DashboardSummaryLogic) taskCounts(coll *mongo.Collection, match bson.M) ([]dashboardTaskCount, error) {
	var pipeline []bson.M
	if match != nil {
		pipeline = append(pipeline, bson.M{"$match": match})
	}
	// Hide archived tasks from the work queue, retaining their assessment evidence.
	group := bson.M{"_id": "$status", "count": bson.M{"$sum": bson.M{"$cond": bson.A{
		bson.M{"$eq": bson.A{"$archived", true}}, 0, 1,
	}}}}
	if match == nil {
		// 仅存在任务或导入记录不足以证明已评估。
		group["evaluated"] = bson.M{"$max": bson.M{"$and": bson.A{
			bson.M{"$eq": bson.A{"$status", model.TaskStatusSuccess}},
			model.CompleteRiskAssessmentExpr("$scan_summary"),
		}}}
	}
	pipeline = append(pipeline, bson.M{"$group": group})
	cursor, err := coll.Aggregate(l.ctx, pipeline)
	if err != nil {
		return nil, err
	}
	var rows []dashboardTaskCount
	if err := cursor.All(l.ctx, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func (l *DashboardSummaryLogic) recorder(resp *types.DashboardSummaryResp) func(string, error) {
	// 只记录分区和错误类型。底层错误可能带有查询数据或连接信息。
	return func(section string, err error) {
		if err != nil && !slices.Contains(resp.Unavailable, section) {
			l.Errorf("dashboard summary %s: %T", section, err)
			resp.Unavailable = append(resp.Unavailable, section)
		}
	}
}

func (l *DashboardSummaryLogic) fillTaskSummary(resp *types.DashboardSummaryResp, now time.Time) {
	taskModel := l.svcCtx.GetMainTaskModel()
	record := l.recorder(resp)
	taskResults, err := l.taskCounts(taskModel.Collection(), nil)
	record("tasks", err)
	for _, row := range taskResults {
		addDashboardTaskCount(resp, row.Status, row.Count)
		resp.Evaluated = resp.Evaluated || row.Evaluated
	}

	// 近 7 天趋势。失败日期保留 nil，成功但无任务的日期明确返回 0。
	trendDays := make([]string, 7)
	trendCompleted := make([]*int, 7)
	trendSuccess := make([]*int, 7)
	trendLegacyCompleted := make([]*int, 7)
	trendPartial := make([]*int, 7)
	trendFailed := make([]*int, 7)
	for i := 6; i >= 0; i-- {
		day := now.AddDate(0, 0, -i)
		dayStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location())
		dayEnd := dayStart.AddDate(0, 0, 1)
		idx := 6 - i
		trendDays[idx] = day.Format("01-02")

		rows, err := l.taskCounts(taskModel.Collection(), bson.M{
			"status":      bson.M{"$in": []string{model.TaskStatusSuccess, model.TaskStatusLegacyCompleted, model.TaskStatusPartial, model.TaskStatusFailure}},
			"update_time": bson.M{"$gte": dayStart, "$lt": dayEnd},
		})
		if err != nil {
			record("trend", err)
			continue
		}
		var counts types.DashboardSummaryResp
		for _, row := range rows {
			addDashboardTaskCount(&counts, row.Status, row.Count)
		}
		trendCompleted[idx] = &counts.TaskCompleted
		trendSuccess[idx] = &counts.TaskSuccess
		trendLegacyCompleted[idx] = &counts.TaskLegacyCompleted
		trendPartial[idx] = &counts.TaskPartial
		trendFailed[idx] = &counts.TaskFailed
	}
	resp.TaskTrendDays = trendDays
	resp.TaskTrendCompleted = trendCompleted
	resp.TaskTrendSuccess = trendSuccess
	resp.TaskTrendLegacyCompleted = trendLegacyCompleted
	resp.TaskTrendPartial = trendPartial
	resp.TaskTrendFailed = trendFailed
}

func (l *DashboardSummaryLogic) buildSummary() *types.DashboardSummaryResp {
	resp := &types.DashboardSummaryResp{
		Code: 0,
		Msg:  "success",
	}
	record := l.recorder(resp)

	assetModel := l.svcCtx.GetAssetModel()
	vulModel := l.svcCtx.GetVulModel()

	// 1. 资产概览（复用 AggregateOverviewStats）
	overview, err := assetModel.AggregateOverviewStats(l.ctx)
	record("assetOverview", err)
	if overview != nil {
		resp.AssetTotal = int(overview.TotalAsset)
		resp.AssetNew = int(overview.NewCount)
	}

	// 2. 去重端口数
	portCount, err := assetModel.DistinctPortCount(l.ctx)
	record("portCount", err)
	resp.PortCount = int(portCount)

	// 3. IP/域名/站点统计
	ipCount, err := assetModel.DistinctIPCount(l.ctx, bson.M{})
	record("ipCount", err)
	resp.IPCount = int(ipCount)

	domainCount, err := assetModel.DistinctDomainCount(l.ctx, bson.M{"$or": inventoryDomainConditions()})
	record("domainCount", err)
	resp.DomainCount = domainCount

	siteCount, err := assetModel.Count(l.ctx, siteRecordFilter(nil))
	record("siteCount", err)
	resp.SiteCount = int(siteCount)

	// 4. 漏洞统计（复用 AggregateStats）
	now := time.Now()
	vulStats, err := vulModel.AggregateStats(l.ctx, now)
	record("vuln", err)
	if vulStats != nil {
		resp.VulnTotal = int(vulStats.Total)
		resp.VulnOpen = int(vulStats.Open)
		resp.VulnFixed = int(vulStats.Fixed)
		resp.VulnIgnored = int(vulStats.Ignored)
		resp.VulnAccepted = int(vulStats.Accepted)
		resp.VulnDeferred = int(vulStats.Deferred)
		resp.VulnFalsePositive = int(vulStats.FalsePositive)
		resp.VulnOpenCritical = int(vulStats.OpenCritical)
		resp.VulnOpenHigh = int(vulStats.OpenHigh)
		resp.VulnOpenMedium = int(vulStats.OpenMedium)
		resp.VulnOpenLow = int(vulStats.OpenLow)
		resp.VulnOpenInfo = int(vulStats.OpenInfo)
		resp.VulnOpenUnknown = int(vulStats.OpenUnknown)
	}

	l.fillTaskSummary(resp, now)

	// 7. Worker 统计（从 Redis 获取）
	workerKeys, err := l.svcCtx.RedisClient.Keys(l.ctx, "cscan:worker:*").Result()
	record("workers", err)
	var workerOnline, workerOffline int
	for _, key := range workerKeys {
		if key == "cscan:worker:install_key" || key == "cscan:worker:load" ||
			strings.Contains(key, ":desired_concurrency:") ||
			strings.Contains(key, ":instance:") ||
			strings.Contains(key, ":control:") ||
			strings.Contains(key, ":register:") {
			continue
		}
		data, err := l.svcCtx.RedisClient.Get(l.ctx, key).Result()
		if err == redis.Nil {
			// 从枚举到读取之间心跳可能自然过期。
			continue
		}
		if err != nil {
			record("workers", err)
			break
		}
		var status struct {
			UpdateTime string `json:"updateTime"`
			SampledAt  string `json:"sampledAt"`
		}
		if err := json.Unmarshal([]byte(data), &status); err != nil {
			record("workers", err)
			break
		}
		sampled := workerSampleTime(status.SampledAt, status.UpdateTime)
		if sampled.IsZero() {
			continue
		}
		if time.Since(sampled) < workerOnlineThreshold {
			workerOnline++
		} else {
			workerOffline++
		}
	}
	if !slices.Contains(resp.Unavailable, "workers") {
		resp.WorkerOnline = workerOnline
		resp.WorkerOffline = workerOffline
	}

	// 8. Top 数据（复用 asset stat 的聚合逻辑）
	portStats, err := assetModel.AggregatePort(l.ctx, 10)
	record("topPorts", err)
	for _, s := range portStats {
		resp.TopPorts = append(resp.TopPorts, types.StatItem{
			Name:  intToStr(s.Port),
			Count: s.Count,
		})
	}

	serviceStats, err := assetModel.Aggregate(l.ctx, "service", 10)
	record("topService", err)
	for _, s := range serviceStats {
		resp.TopService = append(resp.TopService, types.StatItem{
			Name:  s.Field,
			Count: s.Count,
		})
	}

	appStats, err := assetModel.AggregateApp(l.ctx, 10)
	record("topApp", err)
	for _, s := range appStats {
		resp.TopApp = append(resp.TopApp, types.StatItem{
			Name:  s.Field,
			Count: s.Count,
		})
	}

	// 9. 目录扫描统计
	dirscanTotal, err := l.svcCtx.GetDirScanResultModel().CountByFilter(l.ctx, bson.M{})
	record("dirScans", err)
	resp.DirScans = int(dirscanTotal)

	// 10. 资产分组总数
	groupCount, err := l.svcCtx.MongoDB.Collection("asset_target_meta").CountDocuments(l.ctx, bson.M{"archived": bson.M{"$ne": true}})
	record("groups", err)
	resp.Groups = int(groupCount)

	// 11. 工作台变化（资产+风险）
	local := now.In(reportLocation)
	cutoff := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, reportLocation).AddDate(0, 0, -6)
	assetChanges, err := assetModel.AggregateChangesStats(l.ctx, cutoff)
	record("asset", err)
	if assetChanges != nil {
		resp.AssetChanges = &types.AssetChanges{
			Total:       assetChanges.Total,
			NewInWindow: assetChanges.NewInWindow,
			ByCategory:  assetChanges.ByCategory,
		}
		if assetChanges.Total > 0 {
			resp.AssetChanges.GrowthRate = float64(assetChanges.NewInWindow*100) / float64(assetChanges.Total)
		}
	}

	// Risk list filters use a rolling window. Only first-inventory counts
	// are grouped into the same Shanghai calendar days as periodic reports.
	riskChanges, err := vulModel.AggregateChangesStats(l.ctx, now.AddDate(0, 0, -7))
	record("risk", err)
	if riskChanges != nil {
		resp.RiskChanges = &types.RiskChanges{
			Open:          riskChanges.Open,
			NewInWindow:   riskChanges.NewInWindow,
			FixedInWindow: riskChanges.FixedInWindow,
			BySeverity:    riskChanges.BySeverity,
		}
		resp.RiskChanges.NetChange = riskChanges.NewInWindow - riskChanges.FixedInWindow
	}

	if resp.AssetTotal > 0 && resp.Evaluated {
		resp.EvaluatedAssets, err = l.evaluatedAssets()
		record("coverage", err)
	}
	resp.GeneratedAt = time.Now().Format(time.RFC3339)
	return resp
}

func intToStr(i int) string {
	if i == 0 {
		return "0"
	}
	digits := []byte{}
	for i > 0 {
		digits = append([]byte{byte('0' + i%10)}, digits...)
		i /= 10
	}
	return string(digits)
}

func (l *DashboardSummaryLogic) evaluatedAssets() (int, error) {
	// The exact captured asset, report file and task execution must all agree.
	cur, err := l.svcCtx.MongoDB.Collection("asset").Aggregate(l.ctx, []bson.M{
		{"$match": model.AssetAssessmentEvidenceFilter()},
		{"$match": bson.M{"assessment_ref.key": bson.M{"$type": "string"}, "$expr": bson.M{"$eq": bson.A{"$assessment_ref.observed_task", "$taskId"}}}},
		{"$group": bson.M{"_id": "$assessment_ref.key", "n": bson.M{"$sum": 1}}},
		{"$lookup": bson.M{"from": "task_report_evidence.files", "localField": "_id", "foreignField": "_id", "as": "snapshot"}},
		{"$unwind": "$snapshot"},
		{"$match": bson.M{"snapshot.metadata.reconciled": true}},
		{"$lookup": bson.M{"from": "maintask", "localField": "snapshot.metadata.task_id", "foreignField": "_id", "as": "assessment"}},
		{"$unwind": "$assessment"},
		{"$match": bson.M{"$expr": bson.M{"$and": bson.A{
			bson.M{"$eq": bson.A{"$assessment.end_time", "$snapshot.metadata.end_time"}},
			bson.M{"$eq": bson.A{"$assessment.scan_summary.assets", "$snapshot.metadata.assets"}},
			bson.M{"$eq": bson.A{bson.M{"$ifNull": bson.A{"$assessment.scan_summary.vulnerabilities", 0}}, "$snapshot.metadata.vulnerabilities"}},
			bson.M{"$eq": bson.A{"$assessment.scan_summary.vulnerability_conclusion", "$snapshot.metadata.conclusion"}},
			bson.M{"$eq": bson.A{bson.M{"$ifNull": bson.A{"$assessment.dispatch_generation", ""}}, "$snapshot.metadata.generation"}},
		}}}},
		{"$match": bson.M{"assessment.status": model.TaskStatusSuccess,
			"$expr": model.CompleteRiskAssessmentExpr("$assessment.scan_summary")}},
		{"$group": bson.M{"_id": nil, "n": bson.M{"$sum": "$n"}}},
	})
	if err != nil {
		return 0, err
	}
	defer cur.Close(l.ctx)
	var row struct{ N int }
	if !cur.Next(l.ctx) {
		return 0, cur.Err()
	}
	if err := cur.Decode(&row); err != nil {
		return 0, err
	}
	return row.N, nil
}
