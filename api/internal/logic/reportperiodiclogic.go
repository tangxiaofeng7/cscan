package logic

import (
	"context"
	"strings"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/xuri/excelize/v2"
	"github.com/zeromicro/go-zero/core/logx"
)

// ReportPeriodicGenerateLogic 周期报告生成（日报/周报/月报）T5.1
type ReportPeriodicGenerateLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReportPeriodicGenerateLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReportPeriodicGenerateLogic {
	return &ReportPeriodicGenerateLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReportPeriodicGenerateLogic) PeriodicGenerate(req *types.ReportPeriodicGenerateReq) (*types.ReportPeriodicGenerateResp, error) {
	data, err := l.preview(req)
	if err != nil {
		code, msg := ReportErrorStatus(err)
		response := &types.ReportPeriodicGenerateResp{Code: code, Msg: msg}
		if err == errPeriodChanged {
			response.Reason = "period_changed"
		}
		return response, nil
	}
	return &types.ReportPeriodicGenerateResp{Msg: "success", Data: data}, nil
}

func (l *ReportPeriodicGenerateLogic) preview(req *types.ReportPeriodicGenerateReq) (*types.ReportPeriodicData, error) {
	period := strings.ToLower(strings.TrimSpace(req.Period))
	if req.VersionId != "" {
		return readPeriodicVersion(l.ctx, l.svcCtx, req.VersionId, period, req.End)
	}
	if period == "" {
		period = "weekly"
	}
	now := time.Now()
	window, err := reportPeriodRange(period, req.End, now)
	if err != nil {
		return nil, err
	}
	data := &types.ReportPeriodicData{
		Period: period, Start: window.start.Format(time.DateOnly), End: window.end.AddDate(0, 0, -1).Format(time.DateOnly),
		PrevStart: window.prevStart.Format(time.DateOnly), PrevEnd: window.prevEnd.AddDate(0, 0, -1).Format(time.DateOnly),
		TopItems: []types.ReportPeriodicItem{}, AssetBasis: "first_recorded",
	}
	data.GeneratedAt = reportTime(now)
	read, method, err := l.readPeriod(window)
	if err != nil {
		return nil, err
	}
	data.ReadConsistency = method
	cur, prev := read.current, read.previous
	data.NewAssets, data.NewVulns, data.Fixed = cur.assets, cur.vulns, cur.fixed
	data.NewVulnsBySeverity = types.ReportPeriodicSeverityStat{
		Critical: cur.severity["critical"], High: cur.severity["high"], Medium: cur.severity["medium"],
		Low: cur.severity["low"], Info: cur.severity["info"], Unknown: cur.severity["unknown"],
	}
	data.Unavailable = append(data.Unavailable, cur.missing...)
	if read.complete() {
		data.Trend = types.ReportPeriodicTrend{
			NewAssetsDelta: cur.assets - prev.assets, NewVulnsDelta: cur.vulns - prev.vulns, FixedDelta: cur.fixed - prev.fixed,
		}
	} else {
		data.Unavailable = append(data.Unavailable, "trend")
	}
	for _, v := range cur.top {
		data.TopItems = append(data.TopItems, types.ReportPeriodicItem{
			Key: v.Authority, Summary: v.VulName, Severity: v.Severity, RefType: "vul", CreateTime: reportTime(v.CreateTime),
			Status: model.EffectiveVulStatus(&v, now),
		})
	}
	saveReport(l.ctx, l.svcCtx, &data.ReportVersionInfo, model.ReportVersion{
		Kind: periodicReportKind, Period: period, Start: data.Start, End: data.End,
	}, data)
	if len(data.Unavailable) == 1 && data.Unavailable[0] == "consistency" {
		return nil, reportError{409, "周期统计与明细不一致，请重新生成"}
	}
	return data, nil
}

type periodCounters struct {
	top                  []model.Vul
	assets, vulns, fixed int64
	severity             map[string]int64
	missing              []string
}

func (l *ReportPeriodicGenerateLogic) periodCounters(start, end time.Time) periodCounters {
	return l.compareCounters(start, end, true)
}

func (l *ReportPeriodicGenerateLogic) compareCounters(start, end time.Time, withHighlights bool) periodCounters {
	var totals periodCounters
	record := func(section string, err error) {
		if err != nil {
			l.Errorf("report %s failed: %T", section, err)
			totals.missing = append(totals.missing, section)
		}
	}
	var err error
	totals.assets, err = l.svcCtx.GetAssetModel().CountFirstRecorded(l.ctx, start, end)
	record("newAssets", err)
	totals.fixed, err = l.svcCtx.GetVulModel().CountFixEvents(l.ctx, start, end)
	record("fixed", err)
	if withHighlights {
		totals.severity, totals.top, err = l.svcCtx.GetVulModel().PeriodRiskSummary(l.ctx, start, end)
		if err != nil {
			totals.missing = append(totals.missing, "topItems")
		}
	} else {
		totals.severity, err = l.svcCtx.GetVulModel().StatBySeverityInRange(l.ctx, start, end)
	}
	record("newVulns", err)
	for _, count := range totals.severity {
		totals.vulns += count
	}
	return totals
}

// Database intervals are [start,end) in Shanghai. The request and response
// use inclusive calendar dates. An empty date selects the last full period.
type periodRange struct{ prevStart, prevEnd, start, end time.Time }

func reportPeriodRange(period, endStr string, now time.Time) (periodRange, error) {
	local := now.In(reportLocation)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, reportLocation)
	day := today.AddDate(0, 0, -1)
	if endStr != "" {
		var err error
		day, err = time.ParseInLocation(time.DateOnly, endStr, reportLocation)
		if err != nil || day.Year() <= 1 {
			return periodRange{}, reportError{400, "无效的截止日期"}
		}
		if day.After(today) {
			return periodRange{}, reportError{400, "截止日期不能晚于上海时间当天"}
		}
	} else if period == "monthly" {
		day = time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, reportLocation).AddDate(0, 0, -1)
	}
	if period == "monthly" {
		start := time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, reportLocation)
		result := periodRange{prevStart: start.AddDate(0, -1, 0), prevEnd: start, start: start, end: start.AddDate(0, 1, 0)}
		// For a month still in progress, compare month-to-date with the
		// corresponding dates in the previous month, capped at its last day.
		if tomorrow := today.AddDate(0, 0, 1); result.end.After(tomorrow) {
			result.end = tomorrow
			if until := result.prevStart.AddDate(0, 0, today.Day()); until.Before(start) {
				result.prevEnd = until
			}
		}
		return result, nil
	}
	days := 1
	if period == "weekly" {
		days = 7
	} else if period != "daily" {
		return periodRange{}, reportError{400, "无效的统计周期"}
	}
	end := day.AddDate(0, 0, 1)
	start := end.AddDate(0, 0, -days)
	return periodRange{prevStart: start.AddDate(0, 0, -days), prevEnd: start, start: start, end: end}, nil
}

type ReportCertAlertsResp struct {
	Code        int                        `json:"code"`
	Msg         string                     `json:"msg"`
	GeneratedAt string                     `json:"generatedAt"`
	List        []types.ReportPeriodicItem `json:"list"`
}

// These are live reminders. They are never included in historical data or XLSX.
func ReportCertAlerts(ctx context.Context, svcCtx *svc.ServiceContext) *ReportCertAlertsResp {
	now := time.Now().In(reportLocation)
	certs, err := svcCtx.GetCertModel().ReportAlerts(ctx, now)
	if err != nil {
		logx.WithContext(ctx).Errorf("certificate reminders failed: %T", err)
		return &ReportCertAlertsResp{Code: 500, Msg: "证书提醒读取失败"}
	}
	return &ReportCertAlertsResp{Msg: "success", GeneratedAt: reportTime(now), List: certAlertItems(certs, now)}
}

func certAlertItems(certs []*model.Cert, now time.Time) []types.ReportPeriodicItem {
	items := []types.ReportPeriodicItem{}
	for _, c := range certs {
		if c == nil || c.NotAfter.IsZero() || c.NotAfter.After(now.AddDate(0, 0, 7)) || c.UpdateTime.After(now) {
			continue
		}
		summary, sev, status := "证书即将过期", "high", "expiring"
		if !c.NotAfter.After(now) {
			summary, sev, status = "证书已过期", "critical", "expired"
		}
		items = append(items, types.ReportPeriodicItem{
			RefType: "cert", Key: c.Authority, Summary: summary, Severity: sev, Status: status,
			CreateTime: reportTime(c.UpdateTime), ExpiresAt: reportTime(c.NotAfter),
		})
	}
	return items
}

// ReportPeriodicExportLogic 周期报告导出
type ReportPeriodicExportLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReportPeriodicExportLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReportPeriodicExportLogic {
	return &ReportPeriodicExportLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReportPeriodicExportLogic) PeriodicExport(req *types.ReportPeriodicExportReq) ([]byte, string, error) {
	data, err := readPeriodicVersion(l.ctx, l.svcCtx, req.VersionId, req.Period, req.End)
	if err != nil {
		return nil, "", err
	}
	xlsx, err := buildPeriodicXLSX(data)
	return xlsx, "report_" + data.Period + "_" + data.Start + "_" + data.End + "_" + data.VersionId + ".xlsx", err
}

func buildPeriodicXLSX(data *types.ReportPeriodicData) ([]byte, error) {
	if !validPeriodicData(data) || data.VersionId == "" || len(data.Unavailable) != 0 {
		return nil, reportError{409, "报告缺少完整版本，无法导出"}
	}
	f := excelize.NewFile()
	defer f.Close()
	assetLabel := "资产新增事件次数（旧版）"
	if data.AssetBasis == "first_recorded" {
		assetLabel = "首次入库资产数"
	}
	previous := "未记录"
	if data.PrevStart != "" {
		previous = data.PrevStart + " ~ " + data.PrevEnd
	}
	delta := func(value int64) any {
		if data.PrevStart == "" {
			return "未记录"
		}
		return value
	}
	rows := [][]any{
		{"周期报告", strings.ToUpper(data.Period)},
		{"统计区间（上海，含首尾）", data.Start + " ~ " + data.End},
		{"对比区间（上海，含首尾）", previous},
		{assetLabel, data.NewAssets},
		{"新增漏洞", data.NewVulns},
		{"  严重(critical)", data.NewVulnsBySeverity.Critical},
		{"  高危(high)", data.NewVulnsBySeverity.High},
		{"  中危(medium)", data.NewVulnsBySeverity.Medium},
		{"  低危(low)", data.NewVulnsBySeverity.Low},
		{"  提示(info)", data.NewVulnsBySeverity.Info},
		{"  未知(unknown)，需核实", data.NewVulnsBySeverity.Unknown},
		{"本期修复次数", data.Fixed},
		{"趋势-" + assetLabel + "环比", delta(data.Trend.NewAssetsDelta)},
		{"趋势-新增漏洞环比", delta(data.Trend.NewVulnsDelta)},
		{"趋势-已修复环比", delta(data.Trend.FixedDelta)},
		{"报告版本", data.VersionId},
		{"生成时间（上海）", data.GeneratedAt},
		{"数据来源", "按生成时保留的记录汇总"},
	}
	// Row 19 is reserved for the optional content check on every version.
	rows = appendReportContentCheck(rows, data.ContentCheck)
	if len(rows) == 18 {
		rows = append(rows, nil)
	}
	rows = append(rows, []any{"统计读取方式", periodReadLabel(data.ReadConsistency)})
	if err := writeReportOverview(f, rows); err != nil {
		return nil, err
	}
	if err := writeReportTable(f, "本期新增严重及高危前 10", []any{"类型", "目标", "摘要", "严重级别", "时间（上海）", "生成时处置状态"},
		data.TopItems, func(item types.ReportPeriodicItem) []any {
			at, _ := periodicItemTime(item.CreateTime) // checked by validPeriodicData
			return []any{item.RefType, item.Key, item.Summary, item.Severity, reportTime(at), reportDispositionLabel(item.Status)}
		}); err != nil {
		return nil, err
	}
	return serializeWorkbook(f, "B16", data.VersionId)
}

func reportDispositionLabel(status string) string {
	switch status {
	case model.VulStatusOpen:
		return "待处理"
	case model.VulStatusFixed:
		return "已修复"
	case model.VulStatusIgnored:
		return "已忽略，原因待确认"
	case model.VulStatusFalsePositive:
		return "误报"
	case model.VulStatusDeferred:
		return "暂缓"
	case model.VulStatusAccepted:
		return "已接受风险"
	default:
		return "未记录"
	}
}
