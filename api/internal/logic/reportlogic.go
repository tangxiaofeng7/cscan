package logic

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/xuri/excelize/v2"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// ReportDetailLogic 报告详情
type ReportDetailLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReportDetailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReportDetailLogic {
	return &ReportDetailLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ReportDetailLogic) ReportDetail(req *types.ReportDetailReq) (*types.ReportDetailResp, error) {
	data, err := l.preview(req)
	if err != nil {
		code, msg := ReportErrorStatus(err)
		return &types.ReportDetailResp{Code: code, Msg: msg}, nil
	}
	return &types.ReportDetailResp{Msg: "success", Data: data}, nil
}

func (l *ReportDetailLogic) preview(req *types.ReportDetailReq) (*types.ReportData, error) {
	var taskID string
	if req.TaskId != "" {
		oid, err := reportObjectID(req.TaskId)
		if err != nil {
			return nil, err
		}
		taskID = oid.Hex()
	}
	if req.VersionId != "" {
		if req.Refresh || req.Current {
			return nil, reportError{400, "不能刷新历史版本"}
		}
		id, err := reportObjectID(req.VersionId)
		if err != nil {
			return nil, err
		}
		return readTaskVersion(l.ctx, l.svcCtx, taskID, id)
	}
	if taskID == "" {
		return nil, reportError{400, "缺少任务 ID"}
	}
	task, err := l.svcCtx.GetMainTaskModel().FindById(l.ctx, taskID)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, reportError{404, "任务不存在"}
	}

	if req.Current && req.Refresh {
		return nil, reportError{400, "当前台账不能生成报告版本"}
	}
	var data *types.ReportData
	if !req.Current {
		evidence, err := model.ReadTaskReportEvidence(l.ctx, l.svcCtx.MongoDB, task)
		if err != nil {
			// A broken snapshot must never be silently replaced by live data.
			return nil, err
		}
		if evidence != nil {
			data = reportFromEvidence(taskID, evidence)
			if !evidence.Reconciled {
				return data, nil
			}
		}
	}
	if data == nil {
		data = l.ledger(task, req.Current)
		if req.Current || !publishableTask(task.Status) || len(data.Unavailable) > 0 || task.EndTime != nil {
			return data, nil
		}
		// Older tasks without an end timestamp support a labelled reference
		// copy only. They must never be described as a completion snapshot.
	}
	current, err := l.svcCtx.GetMainTaskModel().FindById(l.ctx, taskID)
	if err != nil {
		return nil, err
	}
	if current == nil || current.Status != task.Status || current.DispatchGeneration != task.DispatchGeneration ||
		!current.UpdateTime.Equal(task.UpdateTime) || (current.EndTime == nil) != (task.EndTime == nil) ||
		(current.EndTime != nil && !current.EndTime.Equal(*task.EndTime)) {
		return nil, reportError{409, "任务状态已变化，请重新加载"}
	}
	// Derived rankings may contain ties. Hash the complete source rows instead.
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, part := range []any{task.DispatchGeneration, task.EndTime, data.Source, data.EvidenceState, data.EvidenceAt,
		data.VulnerabilityConclusion, data.TaskName, data.Status, data.Target, data.CreateTime, data.Assets, data.Vuls, data.DirScans} {
		if err := enc.Encode(part); err != nil {
			return nil, err
		}
	}
	data.Revision = hex.EncodeToString(h.Sum(nil))
	return l.publishTaskReport(data, req.Refresh)
}

func (l *ReportDetailLogic) publishTaskReport(data *types.ReportData, refresh bool) (*types.ReportData, error) {
	taskID := data.TaskId
	meta := model.ReportVersion{
		Kind: taskReportKind, TaskID: taskID, TaskName: data.TaskName, Status: data.Status,
		AssetCount: data.AssetCount, VulCount: data.VulCount, DirScanCount: data.DirScanCount,
	}
	if !refresh {
		previous, err := readTaskVersion(l.ctx, l.svcCtx, taskID, primitive.NilObjectID)
		if err == nil && previous.Revision == data.Revision {
			return previous, nil
		}
		if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
			return nil, err
		}
		meta.AutoRevision = data.Revision
	}
	var existing model.ExistingReportRevision
	if err := saveReport(l.ctx, l.svcCtx, &data.ReportVersionInfo, meta, data); errors.As(err, &existing) {
		previous, err := readTaskVersion(l.ctx, l.svcCtx, taskID, existing.ID)
		if err != nil {
			return nil, err
		}
		if previous.Revision != data.Revision {
			return nil, model.ErrReportVersionMismatch
		}
		return previous, nil
	}
	return data, nil
}

func reportFromEvidence(taskID string, e *model.TaskReportEvidence) *types.ReportData {
	data := &types.ReportData{
		TaskId: taskID, TaskName: e.Name, Status: e.Status, Target: e.Target, CreateTime: reportTime(e.CreatedAt),
		EvidenceAt: reportTime(e.EndedAt), EvidenceState: "captured", VulnerabilityConclusion: e.Conclusion,
	}
	data.Source = "execution"
	if !e.Reconciled {
		data.EvidenceState = "incomplete"
		data.VulnerabilityConclusion = model.VulnerabilityConclusionNotEvaluated
	}
	setReportAssets(data, e.Assets)
	setReportVuls(data, e.Vuls)
	setReportDirs(data, e.Dirs)
	return data
}

// A manual edit is not evidence of a business link. Only legacy imports
// used taskId for that link before business_task_id was introduced.
func manualAssetLedgerLink(a *model.Asset, task *model.MainTask) bool {
	if a.BusinessTaskID == nil {
		return a.Source == "import"
	}
	link := *a.BusinessTaskID
	for _, id := range []string{task.Id.Hex(), task.TaskId} {
		if id == "" {
			continue
		}
		if link == id {
			return true
		}
		// Match the same numbered child suffixes as ReportTaskFilter.
		if suffix, ok := strings.CutPrefix(link, id+"-"); ok && suffix != "" && strings.Trim(suffix, "0123456789") == "" {
			return true
		}
	}
	return false
}

func (l *ReportDetailLogic) ledger(task *model.MainTask, current bool) *types.ReportData {
	now := time.Now()
	data := &types.ReportData{
		TaskId: task.Id.Hex(), TaskName: task.Name, Status: task.Status, Target: task.Target,
		CreateTime: reportTime(task.CreateTime), VulnerabilityConclusion: model.VulnerabilityConclusionNotEvaluated,
		EvidenceState: "preview",
	}
	data.Source, data.GeneratedAt = "current", reportTime(now)
	filter := model.ReportTaskFilter("taskId", task)
	if current {
		data.EvidenceState = "ledger"
		filter = bson.M{"$or": bson.A{filter, model.ReportTaskFilter("business_task_id", task)}}
	} else {
		if publishableTask(task.Status) || task.Status == model.TaskStatusLegacyCompleted {
			data.EvidenceState = "unverified"
		}
		filter = bson.M{"$and": bson.A{filter, model.AssetAssessmentEvidenceFilter()}}
	}
	assets, err := l.svcCtx.GetAssetModel().FindForReport(l.ctx, filter)
	if err != nil {
		l.Errorf("report assets failed: %T", err)
		data.Unavailable = append(data.Unavailable, "assets")
	} else {
		setReportAssets(data, assets)
		if current {
			for i := range assets {
				data.Assets[i].Manual = manualAssetLedgerLink(&assets[i], task)
			}
		}
	}
	vuls, err := l.svcCtx.GetVulModel().Find(l.ctx, model.ReportTaskFilter("task_id", task), 0, 0)
	if err != nil {
		l.Errorf("report vulnerabilities failed: %T", err)
		data.Unavailable = append(data.Unavailable, "vuls")
	} else {
		setReportVuls(data, vuls)
		if current {
			for i := range vuls {
				data.Vuls[i].Status = model.EffectiveVulStatus(&vuls[i], now)
			}
		}
	}
	dirs, err := l.svcCtx.GetDirScanResultModel().FindByFilterWithSortAndProjection(l.ctx,
		model.ReportTaskFilter("main_task_id", task), 0, 0, "", "", bson.M{"request": 0, "response": 0})
	if err != nil {
		l.Errorf("report directories failed: %T", err)
		data.Unavailable = append(data.Unavailable, "dirScans")
	} else {
		setReportDirs(data, dirs)
	}
	return data
}

// 报告正文与汇总必须能互相印证。只核对存档里的明细，不能拿当前台账补历史数据。
func validReportFindings(data *types.ReportData) bool {
	if data.VulCount != len(data.Vuls) {
		return false
	}
	if data.VulStats != nil {
		counts := map[string]int{"critical": 0, "high": 0, "medium": 0, "low": 0, "info": 0, "unknown": 0}
		for _, row := range data.Vuls {
			counts[model.NormalizeVulSeverity(row.Severity)]++
		}
		for key, count := range data.VulStats {
			expected, known := counts[key]
			if !known || count != expected {
				return false
			}
		}
		for key, count := range counts {
			if count != data.VulStats[key] {
				return false
			}
		}
	}
	if data.Source != "execution" {
		return true
	}
	if !publishableTask(data.Status) {
		return false
	}
	switch data.VulnerabilityConclusion {
	case model.VulnerabilityConclusionFindings:
		return data.VulCount > 0
	case model.VulnerabilityConclusionNoFindings:
		return data.Status == model.TaskStatusSuccess && data.VulCount == 0
	case model.VulnerabilityConclusionPartiallyEvaluated, model.VulnerabilityConclusionNotEvaluated:
		return data.VulCount == 0
	default:
		return false
	}
}

func validReportSource(data *types.ReportData) bool {
	// Empty EvidenceState is the original, already saved ledger format.
	if data.Source == "current" {
		return data.EvidenceState == "" || data.EvidenceState == "unverified"
	}
	return data.Source == "execution" && data.EvidenceState == "captured" && strings.TrimSpace(data.EvidenceAt) != ""
}

func setReportAssets(data *types.ReportData, assets []model.Asset) {
	ports := map[int]int{}
	services, apps := map[string]int{}, map[string]int{}
	data.AssetCount = len(assets)
	data.Assets = make([]types.ReportAsset, 0, len(assets))
	for _, a := range assets {
		if a.Port > 0 {
			ports[a.Port]++
		}
		if a.Service != "" {
			services[a.Service]++
		}
		for _, app := range a.App {
			apps[app]++
		}
		data.Assets = append(data.Assets, types.ReportAsset{
			Authority: a.Authority, Host: a.Host, Port: a.Port, Service: a.Service, Title: a.Title, App: a.App,
			HttpStatus: a.HttpStatus, Server: a.Server, IconHash: a.IconHash, Screenshot: a.Screenshot, CreateTime: reportTime(a.CreateTime),
		})
	}
	data.TopPorts = sortMapToStatItemsInt(ports, 10)
	data.TopServices = sortMapToStatItems(services, 10)
	data.TopApps = sortMapToStatItems(apps, 10)
}

func setReportVuls(data *types.ReportData, vuls []model.Vul) {
	data.VulStats = map[string]int{"critical": 0, "high": 0, "medium": 0, "low": 0, "info": 0, "unknown": 0}
	data.VulCount = len(vuls)
	data.Vuls = make([]types.ReportVul, 0, len(vuls))
	for _, v := range vuls {
		sev := model.NormalizeVulSeverity(v.Severity)
		data.VulStats[sev]++
		data.Vuls = append(data.Vuls, types.ReportVul{
			Authority: v.Authority, Url: v.Url, PocFile: v.PocFile, Severity: sev, Result: v.Result, CreateTime: reportTime(v.CreateTime),
		})
	}
}

func setReportDirs(data *types.ReportData, dirs []model.DirScanResult) {
	data.DirScanCount = len(dirs)
	data.DirScanStat = types.ReportDirScanStat{Total: len(dirs)}
	data.DirScans = make([]types.ReportDirScan, 0, len(dirs))
	for _, d := range dirs {
		switch d.StatusCode / 100 {
		case 2:
			data.DirScanStat.Status2xx++
		case 3:
			data.DirScanStat.Status3xx++
		case 4:
			data.DirScanStat.Status4xx++
		case 5:
			data.DirScanStat.Status5xx++
		}
		data.DirScans = append(data.DirScans, types.ReportDirScan{
			Authority: d.Authority, URL: d.URL, Path: d.Path, StatusCode: d.StatusCode,
			ContentLength: d.ContentLength, ContentType: d.ContentType, Title: d.Title, CreateTime: reportTime(d.CreateTime),
		})
	}
}

// ReportExportLogic 报告导出
type ReportExportLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewReportExportLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ReportExportLogic {
	return &ReportExportLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func writeReportTaskStatus(f *excelize.File, status string) error {
	// 保留 B5 的原始状态码，便于已有报表工具继续读取。
	if err := f.SetCellValue("概览", "B5", status); err != nil {
		return err
	}
	if status != model.TaskStatusPartial {
		return nil
	}
	if err := f.SetCellValue("概览", "C5", "部分完成，任务结果不完整，仅展示已获取的数据。"); err != nil {
		return err
	}
	return f.SetColWidth("概览", "C", "C", 54)
}

func (l *ReportExportLogic) ReportExport(req *types.ReportExportReq) ([]byte, string, error) {
	id, err := reportObjectID(req.VersionId)
	if err != nil {
		return nil, "", err
	}
	taskID := req.TaskId
	if taskID != "" {
		task, err := reportObjectID(taskID)
		if err != nil {
			return nil, "", err
		}
		taskID = task.Hex()
	}
	data, err := readTaskVersion(l.ctx, l.svcCtx, taskID, id)
	if err != nil {
		return nil, "", err
	}
	xlsx, err := buildTaskXLSX(data)
	if data.Source == "current" {
		return xlsx, "ledger_reference_" + data.VersionId + ".xlsx", err
	}
	return xlsx, "report_" + data.VersionId + ".xlsx", err
}

func publishableTask(status string) bool {
	return status == model.TaskStatusSuccess || status == model.TaskStatusPartial
}

func serializeWorkbook(book *excelize.File, cell, version string) ([]byte, error) {
	expected := make(map[string]string)
	for _, sheet := range book.GetSheetList() {
		dim, err := book.GetSheetDimension(sheet)
		if err != nil || !strings.HasPrefix(dim, "A1:") {
			return nil, reportError{500, "导出工作表范围无效"}
		}
		expected[sheet] = dim
	}
	buf, err := book.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return validateWorkbook(buf.Bytes(), cell, version, expected)
}

func validateWorkbook(raw []byte, cell, version string, expected map[string]string) ([]byte, error) {
	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if len(f.GetSheetList()) != len(expected) {
		return nil, reportError{500, "导出工作表数量不一致"}
	}
	for sheet, want := range expected {
		if got, err := f.GetSheetDimension(sheet); err != nil || got != want {
			return nil, reportError{500, "导出工作表范围不一致"}
		}
	}
	actual, err := f.GetCellValue("概览", cell)
	if err != nil || actual != version || version == "" {
		return nil, reportError{500, "导出文件版本校验失败"}
	}
	return raw, nil
}

func buildTaskXLSX(data *types.ReportData) ([]byte, error) {
	if !publishableTask(data.Status) || data.VersionId == "" || len(data.Unavailable) > 0 || !validReportSource(data) || !validReportFindings(data) {
		return nil, reportError{409, "报告缺少完整版本，无法导出"}
	}
	title, source := "台账参考版", "按生成时保留的记录整理，历史明细不全，无法还原任务结束时的结果"
	conclusionLabel, limit := "风险评估结论", ""
	conclusion := "缺少可核实的评估证据，记录数为零不能证明未发现风险"
	if data.Source == "execution" {
		title, source = "任务报告", "结束快照，按时间范围及资产、风险数量核对"
		conclusionLabel, limit = "原任务评估结论", "未逐条核对记录，无法排除等量替换"
		switch data.VulnerabilityConclusion {
		case model.VulnerabilityConclusionFindings:
			conclusion = "有风险发现，详见留存记录"
		case model.VulnerabilityConclusionNoFindings:
			if data.Status == model.TaskStatusSuccess && data.VulCount == 0 && len(data.Vuls) == 0 {
				conclusion = "在已评估范围内未发现风险"
			}
		case model.VulnerabilityConclusionPartiallyEvaluated:
			conclusion = "仅部分评估，不能得出整体结论"
		}
	}
	f := excelize.NewFile()
	defer f.Close()
	target := data.Target
	var targets []string
	if _, fits := reportCellText(target); !fits {
		// Preserve each non-empty line, including duplicate entries, in source order.
		for line := range strings.SplitSeq(target, "\n") {
			line = strings.TrimSuffix(line, "\r")
			if strings.TrimSpace(line) != "" {
				targets = append(targets, line)
			}
		}
		if len(targets) > 0 {
			target = fmt.Sprintf("共 %d 条，详见「扫描目标」工作表", len(targets))
		}
	}
	rows := [][]any{
		{title}, nil,
		{"任务名称", data.TaskName},
		{"扫描目标", target},
		{"任务状态"},
		{"创建时间", data.CreateTime},
		{"资产数量", data.AssetCount},
		{"漏洞数量", data.VulCount},
		{"目录扫描数量", data.DirScanCount},
		{"报告版本", data.VersionId},
		{"生成时间（上海）", data.GeneratedAt},
		{"数据来源", source},
		{"任务 ID", data.TaskId},
		{"未知等级（需核实）", data.VulStats["unknown"]},
		{conclusionLabel, conclusion, limit},
		{"执行结束时间（上海）", data.EvidenceAt},
	}
	if data.Source == "execution" && data.VulCount == 0 && len(data.Vuls) == 0 {
		rows = append(rows, []any{"留存记录说明", "快照中风险记录为零，无法据此证明当时没有风险"})
	}
	rows = appendReportContentCheck(rows, data.ContentCheck)
	if err := writeReportOverview(f, rows); err != nil {
		return nil, err
	}
	if limit != "" {
		if err := f.SetColWidth("概览", "C", "C", 54); err != nil {
			return nil, err
		}
	}
	if err := writeReportTaskStatus(f, data.Status); err != nil {
		return nil, err
	}
	if err := f.MergeCell("概览", "A1", "B1"); err != nil {
		return nil, err
	}
	if err := writeReportTable(f, "资产列表", []any{"地址", "主机", "端口", "服务", "标题", "应用", "状态码", "Server", "IconHash", "发现时间（上海）"},
		data.Assets, func(a types.ReportAsset) []any {
			return []any{a.Authority, a.Host, a.Port, a.Service, a.Title, strings.Join(a.App, ", "), a.HttpStatus, a.Server, a.IconHash, a.CreateTime}
		}); err != nil {
		return nil, err
	}
	if err := writeReportTable(f, "漏洞列表", []any{"地址", "URL", "POC", "严重级别", "结果", "发现时间（上海）"},
		data.Vuls, func(v types.ReportVul) []any {
			return []any{v.Authority, v.Url, v.PocFile, v.Severity, v.Result, v.CreateTime}
		}); err != nil {
		return nil, err
	}
	if err := writeReportTable(f, "目录扫描", []any{"目标", "URL", "路径", "状态码", "大小", "类型", "标题", "发现时间（上海）"},
		data.DirScans, func(d types.ReportDirScan) []any {
			return []any{d.Authority, d.URL, d.Path, d.StatusCode, d.ContentLength, d.ContentType, d.Title, d.CreateTime}
		}); err != nil {
		return nil, err
	}
	if len(targets) > 0 {
		if err := writeReportTable(f, "扫描目标", []any{"扫描目标"}, targets, func(target string) []any {
			return []any{target}
		}); err != nil {
			return nil, err
		}
	}
	return serializeWorkbook(f, "B10", data.VersionId)
}

var excelEscape = regexp.MustCompile(`^_x[0-9A-Fa-f]{4}_`)

// Excel decodes _xHHHH_ in shared strings. Escape the leading underscore
// even when two sequences share one, and apply Excelize's UTF-16 limit to
// the encoded value so that SetCellValue cannot silently truncate a row.
func reportCellText(s string) (string, bool) {
	var b strings.Builder
	start, units := 0, 0
	for i, r := range s {
		units += utf16.RuneLen(r)
		if r == '_' && excelEscape.MatchString(s[i:]) {
			b.WriteString(s[start:i])
			b.WriteString("_x005F_")
			start = i + 1
			units += 6
		}
		if units > excelize.TotalCellChars {
			return "", false
		}
	}
	if start == 0 {
		return s, true
	}
	b.WriteString(s[start:])
	return b.String(), true
}

func writeReportRow(f *excelize.File, sheet string, n int, values []any) error {
	if n > excelize.TotalRows {
		return reportError{422, "明细行数超出 Excel 限制，未生成文件"}
	}
	for col, v := range values {
		if s, ok := v.(string); ok {
			if v, ok = reportCellText(s); !ok {
				return reportError{422, "报告中有文本超出 Excel 单元格长度限制，未生成文件"}
			}
		}
		cell, err := excelize.CoordinatesToCellName(col+1, n)
		if err != nil {
			return err
		}
		if err := f.SetCellValue(sheet, cell, v); err != nil {
			return err
		}
	}
	return nil
}

// Streaming readers stop at the declared boundary even if more cells follow.
func setReportRange(f *excelize.File, sheet string, columns, rows int) error {
	last, err := excelize.CoordinatesToCellName(columns, rows)
	if err != nil {
		return err
	}
	return f.SetSheetDimension(sheet, "A1:"+last)
}

func writeReportOverview(f *excelize.File, rows [][]any) error {
	if err := f.SetSheetName("Sheet1", "概览"); err != nil {
		return err
	}
	if err := f.SetColWidth("概览", "A", "A", 26); err != nil {
		return err
	}
	if err := f.SetColWidth("概览", "B", "B", 60); err != nil {
		return err
	}
	width := 0
	for i, row := range rows {
		width = max(width, len(row))
		if err := writeReportRow(f, "概览", i+1, row); err != nil {
			return err
		}
	}
	title, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 16},
		Alignment: &excelize.Alignment{Horizontal: "center"},
	})
	if err != nil {
		return err
	}
	if err := f.SetCellStyle("概览", "A1", "B1", title); err != nil {
		return err
	}
	return setReportRange(f, "概览", width, len(rows))
}

func writeReportTable[T any](f *excelize.File, sheet string, headers []any, rows []T, values func(T) []any) error {
	if _, err := f.NewSheet(sheet); err != nil {
		return err
	}
	for i, header := range headers {
		width := 30.0
		switch header {
		case "URL", "结果", "摘要":
			width = 50
		case "标题", "POC":
			width = 40
		case "状态码", "端口", "大小", "严重级别", "类型", "服务":
			width = 15
		}
		col, err := excelize.ColumnNumberToName(i + 1)
		if err != nil {
			return err
		}
		if err := f.SetColWidth(sheet, col, col, width); err != nil {
			return err
		}
	}
	if err := writeReportRow(f, sheet, 1, headers); err != nil {
		return err
	}
	for i, row := range rows {
		cells := values(row)
		if len(cells) != len(headers) {
			return reportError{500, "导出明细列数不一致"}
		}
		if err := writeReportRow(f, sheet, i+2, cells); err != nil {
			return err
		}
	}
	return setReportRange(f, sheet, len(headers), len(rows)+1)
}
