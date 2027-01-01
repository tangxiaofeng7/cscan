package logic

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type VulListLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewVulListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *VulListLogic {
	return &VulListLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// 复验标签由执行状态、结论和待核实标志共同决定。旧记录可能缺少这些字段。
func vulReverifyFilter(value string) (bson.M, error) {
	idle := bson.M{"reverify_status": bson.M{"$in": bson.A{nil, model.ReverifyStatusIdle}}, "verify_pending": bson.M{"$ne": true}}
	running := bson.M{"reverify_status": model.ReverifyStatusReverifying}
	confirmed := bson.M{"reverify_status": model.ReverifyStatusDone, "verify_pending": bson.M{"$ne": true}}
	switch value {
	case "idle":
		return idle, nil
	case model.ReverifyStatusReverifying:
		return running, nil
	case model.ReverifyConclusionFixed, model.ReverifyConclusionStillVuln:
		confirmed["reverify_conclusion"] = value
		return confirmed, nil
	case model.ReverifyConclusionUnreachable, model.ReverifyConclusionReachableUntested:
		return bson.M{"reverify_conclusion": value, "$nor": bson.A{idle, running}}, nil
	case "pending", model.ReverifyConclusionInconclusive:
		confirmed["reverify_conclusion"] = bson.M{"$in": bson.A{model.ReverifyConclusionFixed, model.ReverifyConclusionStillVuln}}
		exclude := bson.A{idle, running, confirmed}
		if value == model.ReverifyConclusionInconclusive {
			exclude = append(exclude, bson.M{"reverify_conclusion": bson.M{"$in": bson.A{model.ReverifyConclusionUnreachable, model.ReverifyConclusionReachableUntested}}})
		}
		return bson.M{"$nor": exclude}, nil
	default:
		return nil, xerr.NewParamError("复验状态无效")
	}
}

// vulListFilter 同时用于表格、统计与分页导出。
func vulListFilter(req *types.VulListReq) (bson.M, error) {
	filter := bson.M{}
	if req.Query != "" {
		q := regexp.QuoteMeta(req.Query)
		filter["$or"] = []bson.M{
			{"authority": bson.M{"$regex": q, "$options": "i"}},
			{"host": bson.M{"$regex": q, "$options": "i"}},
			{"url": bson.M{"$regex": q, "$options": "i"}},
			{"pocfile": bson.M{"$regex": q, "$options": "i"}},
			{"vul_name": bson.M{"$regex": q, "$options": "i"}},
		}
	}
	if req.Timeline && req.Authority != "" {
		filter["authority"] = req.Authority
	} else if req.Authority != "" {
		authQuery := req.Authority
		if strings.HasPrefix(authQuery, "http://") {
			authQuery = strings.TrimPrefix(authQuery, "http://")
		} else if strings.HasPrefix(authQuery, "https://") {
			authQuery = strings.TrimPrefix(authQuery, "https://")
		}
		authQuery = regexp.QuoteMeta(authQuery)
		filter["authority"] = bson.M{"$regex": authQuery, "$options": "i"}
	}
	if req.Severity != "" {
		filter["$expr"] = bson.M{"$eq": bson.A{model.NormalizedVulSeverityExpr(), model.NormalizeVulSeverity(req.Severity)}}
	}
	if req.Source != "" {
		filter["source"] = req.Source
	}
	// 支持按host和port筛选（用于资产详情页查询漏洞）
	if req.Host != "" {
		filter["host"] = req.Host
	}
	if req.TargetId != "" {
		targetType, targetValue, decodeErr := model.DecodeTargetID(req.TargetId)
		if decodeErr != nil {
			return nil, xerr.NewParamError("目标编号无效")
		}
		appendBSONAndCondition(filter, bson.M{"host": hostFilterForTarget(targetType, targetValue)})
	}
	if req.Port > 0 || (req.Timeline && req.Host != "") {
		filter["port"] = req.Port
	}
	// Phase 5: 敏感信息/敏感目录页面通过下列 3 个字段做服务端固定过滤。
	if req.IsRisk != nil {
		if *req.IsRisk {
			filter["is_risk"] = true
		} else {
			filter["is_risk"] = bson.M{"$ne": true}
		}
	}
	if req.RiskSource != "" {
		filter["risk_source"] = req.RiskSource
	}
	// T1.3: 按生命周期状态过滤（不传时行为不变）
	if req.Status == model.VulStatusOpen {
		// 与工作台口径一致，缺失状态或未明确处置的记录均需处理。
		filter["status"] = bson.M{"$nin": []string{model.VulStatusFixed, model.VulStatusIgnored, model.VulStatusFalsePositive}}
	}
	if req.Status == model.VulStatusFixed || req.Status == "marked_fixed" {
		filter["status"] = model.VulStatusFixed
		appendBSONAndCondition(filter, bson.M{"$expr": bson.M{"$eq": bson.A{model.MarkedFixedExpr(), req.Status == "marked_fixed"}}})
	} else if req.Status != "" {
		appendBSONAndCondition(filter, bson.M{"$expr": bson.M{"$eq": bson.A{model.EffectiveVulStatusExpr(time.Now()), req.Status}}})
	}
	// “复验无结论”包含目标不可达、未执行和无法判定，兼容缺少 verify_pending 的早期记录。
	reviews := []string{req.ReverifyStatus}
	if req.VerifyPending {
		reviews = append(reviews, "pending")
	}
	for _, review := range reviews {
		if review == "" {
			continue
		}
		condition, err := vulReverifyFilter(review)
		if err != nil {
			return nil, err
		}
		appendBSONAndCondition(filter, condition)
	}
	// T4.3: 快速筛选——"🆕 新发现"：first_seen_time 在窗口内（口径与 dashboard/changes 的 riskNewInWindow 一致，默认 7 天）
	if req.IsNew {
		days := req.FirstSeenWithinDays
		if days <= 0 {
			days = 7
		}
		cutoff := time.Now().AddDate(0, 0, -days)
		filter["first_seen_time"] = bson.M{"$gte": cutoff}
	}
	if req.CriticalOrHigh {
		appendBSONAndCondition(filter, bson.M{"$expr": bson.M{"$in": bson.A{model.NormalizedVulSeverityExpr(), bson.A{"critical", "high"}}}})
	}
	if req.HighRiskOnly {
		appendBSONAndCondition(filter, bson.M{"$or": highRiskVulnerabilityClause()})
	}
	if len(req.KeywordAny) > 0 {
		orClauses := make([]bson.M, 0, len(req.KeywordAny)*2)
		for _, kw := range req.KeywordAny {
			if kw == "" {
				continue
			}
			escaped := regexp.QuoteMeta(kw)
			orClauses = append(orClauses,
				bson.M{"vul_name": bson.M{"$regex": escaped, "$options": "i"}},
				bson.M{"tags": bson.M{"$regex": escaped, "$options": "i"}},
			)
		}
		if len(orClauses) > 0 {
			appendBSONAndCondition(filter, bson.M{"$or": orClauses})
		}
	}
	return filter, nil
}

func displayVulStatus(status string) string {
	if status == model.VulStatusFixed || status == model.VulStatusIgnored {
		return status
	}
	return model.VulStatusOpen
}

func (l *VulListLogic) VulList(req *types.VulListReq) (resp *types.VulListResp, err error) {
	filter, err := vulListFilter(req)
	if err != nil {
		return nil, err
	}

	var total int64
	var vuls []model.Vul

	req.Page, req.PageSize = normalizeListPage(req.Page, req.PageSize)
	vulModel := l.svcCtx.GetVulModel()

	// 查询总数
	total, err = vulModel.Count(l.ctx, filter)
	if err != nil {
		return &types.VulListResp{Code: 500, Msg: "查询失败"}, nil
	}

	// 查询列表
	if req.Sort == "severity" {
		vuls, err = vulModel.FindBySeveritySort(l.ctx, filter, req.Page, req.PageSize)
	} else {
		vuls, err = vulModel.Find(l.ctx, filter, req.Page, req.PageSize)
	}
	if err != nil {
		return &types.VulListResp{Code: 500, Msg: "查询失败"}, nil
	}

	// 转换响应
	list := make([]types.Vul, 0, len(vuls))
	for _, v := range vuls {
		vul := types.Vul{
			Id:               v.Id.Hex(),
			Authority:        v.Authority,
			Url:              v.Url,
			PocFile:          v.PocFile,
			Source:           v.Source,
			Severity:         model.NormalizeVulSeverity(v.Severity),
			Result:           v.Result,
			VulName:          v.VulName,
			Tags:             v.Tags,
			CreateTime:       v.CreateTime.Local().Format("2006-01-02 15:04:05"),
			UpdateTime:       v.UpdateTime.Local().Format("2006-01-02 15:04:05"),
			ScanCount:        v.ScanCount,
			MatcherName:      v.MatcherName,
			ExtractedResults: v.ExtractedResults,
			// T1.3: 状态字段
			Status:         model.EffectiveVulStatus(&v, time.Now()),
			Disposition:    v.Disposition,
			VerifyPending:  v.VerifyPending,
			FixedAt:        formatTimeIfNotZero(v.FixedAt),
			LastVerifiedAt: formatTimeIfNotZero(v.LastVerifiedAt),
			// 单条复验状态与结论
			ReverifyStatus:     v.ReverifyStatus,
			ReverifyConclusion: v.ReverifyConclusion,
			ReverifyAt:         formatTimeIfNotZero(v.ReverifyAt),
			ReverifyBy:         v.ReverifyBy,
			ReverifyMessage:    v.ReverifyMessage,
		}
		// 新增字段 - 时间追踪
		if !v.FirstSeenTime.IsZero() {
			vul.FirstSeenTime = v.FirstSeenTime.Local().Format("2006-01-02 15:04:05")
		}
		if !v.LastSeenTime.IsZero() {
			vul.LastSeenTime = v.LastSeenTime.Local().Format("2006-01-02 15:04:05")
		}
		if req.Timeline {
			for _, event := range v.ResolutionEvents {
				if event.At.IsZero() || event.Status == "" {
					continue
				}
				vul.ResolutionEvents = append(vul.ResolutionEvents, types.RiskTimelineEvent{
					Status: event.Status, At: event.At.Local().Format(time.DateTime),
				})
			}
		}
		list = append(list, vul)
	}

	return &types.VulListResp{
		Code:     0,
		Msg:      "success",
		Page:     req.Page,
		PageSize: req.PageSize,
		Total:    int(total),
		List:     list,
	}, nil
}

// VulLogic 漏洞管理逻辑
type VulLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewVulLogic(ctx context.Context, svcCtx *svc.ServiceContext) *VulLogic {
	return &VulLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func InvalidateVulStats(store *svc.ServiceContext) {
	if store.QueryCache != nil {
		store.QueryCache.Delete("vul_stat")
		store.QueryCache.Delete(dashboardSummaryCacheKey)
	}
}

func (l *VulLogic) VulDelete(req *types.VulDeleteReq) (resp *types.VulDeleteResp, err error) {
	return l.deleteRisks([]string{req.Id}), nil
}

func (l *VulLogic) VulBatchDelete(req *types.VulBatchDeleteReq) (resp *types.VulDeleteResp, err error) {
	return l.deleteRisks(req.Ids), nil
}

func (l *VulLogic) deleteRisks(ids []string) *types.VulDeleteResp {
	result := func(code int, msg string, deleted int64) *types.VulDeleteResp {
		return &types.VulDeleteResp{
			BaseResp:     types.BaseResp{Code: code, Msg: msg},
			DeletedCount: deleted, RequestedCount: len(ids),
		}
	}
	if len(ids) == 0 {
		return result(400, "请选择要删除的风险记录", 0)
	}
	if _, err := model.ParseRecordIDs(ids); err != nil {
		return result(400, "记录标识无效或重复，未执行删除", 0)
	}
	// A write can fail after earlier records have already been removed.
	defer InvalidateVulStats(l.svcCtx)
	deleted, err := l.svcCtx.GetVulModel().BatchDelete(l.ctx, ids)
	if err != nil {
		l.Errorf("[VulDelete] risk cleanup interrupted (%d/%d): %T", deleted, len(ids), err)
		return result(500, fmt.Sprintf("清理中断，已确认删除 %d/%d 条，请刷新核对剩余记录", deleted, len(ids)), deleted)
	}
	if deleted == 0 {
		return result(404, "选中的风险记录已不存在，本次未删除记录", 0)
	}
	if deleted != int64(len(ids)) {
		return result(207, fmt.Sprintf("部分记录已不存在，已删除 %d/%d 条，请刷新核对", deleted, len(ids)), deleted)
	}
	return result(0, fmt.Sprintf("成功删除 %d 条记录", deleted), deleted)
}

// VulStatLogic 漏洞统计逻辑
type VulStatLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewVulStatLogic(ctx context.Context, svcCtx *svc.ServiceContext) *VulStatLogic {
	return &VulStatLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *VulStatLogic) VulStat(req *types.VulListReq) (resp *types.VulStatResp, err error) {
	filter, err := vulListFilter(req)
	if err != nil {
		return nil, err
	}
	load := func() (interface{}, error) {
		now := time.Now()

		vulModel := l.svcCtx.GetVulModel()
		stats, statErr := vulModel.AggregateFilteredStats(l.ctx, now, filter)
		if statErr != nil {
			l.Logger.Errorf("[VulStat] aggregation failed: %T", statErr)
			return nil, statErr
		}

		return &types.VulStatResp{
			Code:        0,
			Msg:         "success",
			Total:       int(stats.Total),
			Critical:    int(stats.Critical),
			High:        int(stats.High),
			Medium:      int(stats.Medium),
			Low:         int(stats.Low),
			Info:        int(stats.Info),
			Unknown:     int(stats.Unknown),
			Week:        int(stats.Week),
			Month:       int(stats.Month),
			Open:        int(stats.Open),
			Fixed:       int(stats.Fixed - stats.MarkedFixed),
			MarkedFixed: int(stats.MarkedFixed),
			Ignored:     int(stats.Ignored),
			Accepted:    int(stats.Accepted), Deferred: int(stats.Deferred), FalsePositive: int(stats.FalsePositive),
			OpenCritical: int(stats.OpenCritical),
			OpenHigh:     int(stats.OpenHigh),
			OpenMedium:   int(stats.OpenMedium),
			OpenLow:      int(stats.OpenLow),
			OpenInfo:     int(stats.OpenInfo),
			OpenUnknown:  int(stats.OpenUnknown),
		}, nil
	}
	// 仅缓存无筛选的全局数据，避免目标或查询条件串用全局快照。
	var cached interface{}
	var cacheErr error
	if len(filter) == 0 && l.svcCtx.QueryCache != nil {
		cached, cacheErr = l.svcCtx.QueryCache.GetOrSetWithTTL("vul_stat", 60*time.Second, load)
	} else {
		cached, cacheErr = load()
	}
	if cacheErr != nil {
		return &types.VulStatResp{Code: 500, Msg: "统计查询失败"}, nil
	}
	if r, ok := cached.(*types.VulStatResp); ok {
		return r, nil
	}
	return &types.VulStatResp{Code: 500, Msg: "统计查询失败"}, nil
}

// VulDetailLogic 漏洞详情逻辑
type VulDetailLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewVulDetailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *VulDetailLogic {
	return &VulDetailLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *VulDetailLogic) VulDetail(req *types.VulDetailReq) (resp *types.VulDetailResp, err error) {
	if req.Id == "" {
		return &types.VulDetailResp{Code: 400, Msg: "漏洞ID不能为空"}, nil
	}

	if _, err := primitive.ObjectIDFromHex(req.Id); err != nil {
		return &types.VulDetailResp{Code: 400, Msg: "记录编号无效"}, nil
	}
	vul, err := l.svcCtx.GetVulModel().FindById(l.ctx, req.Id)
	if err != nil {
		// Database messages may contain connection details or private data.
		l.Errorf("stored record lookup failed (%T)", err)
		return &types.VulDetailResp{Code: 503, Msg: "记录暂时无法读取，请稍后重试"}, nil
	}
	if vul == nil {
		return &types.VulDetailResp{Code: 404, Msg: "漏洞不存在"}, nil
	}

	return &types.VulDetailResp{
		Code: 0, Msg: "success", Data: VulnerabilityItem(vul, time.Now()),
	}, nil
}

// VulnerabilityItem builds the console and MCP view from an already scoped record.
// Use the same review date as the caller's status filter.
func VulnerabilityItem(vul *model.Vul, now time.Time) *types.VulDetail {
	detail := &types.VulDetail{
		Id:         vul.Id.Hex(),
		Authority:  vul.Authority,
		Host:       vul.Host,
		Port:       vul.Port,
		Url:        vul.Url,
		PocFile:    vul.PocFile,
		Source:     vul.Source,
		Severity:   model.NormalizeVulSeverity(vul.Severity),
		Result:     vul.Result,
		VulName:    vul.VulName,
		Tags:       vul.Tags,
		CreateTime: vul.CreateTime.Local().Format("2006-01-02 15:04:05"),
		UpdateTime: vul.UpdateTime.Local().Format("2006-01-02 15:04:05"),
		// 知识库信息
		CvssScore:   vul.CvssScore,
		CveId:       vul.CveId,
		CweId:       vul.CweId,
		Remediation: vul.Remediation,
		References:  vul.References,
		// 时间追踪
		ScanCount: vul.ScanCount,
		// T1.3: 状态字段
		Status:           model.EffectiveVulStatus(vul, now),
		Disposition:      vul.Disposition,
		VerifyPending:    vul.VerifyPending,
		FixedAt:          formatTimeIfNotZero(vul.FixedAt),
		LastVerifiedAt:   formatTimeIfNotZero(vul.LastVerifiedAt),
		FixConfirmSource: vul.FixConfirmSource,
		// 单条复验状态与结论
		ReverifyStatus:     vul.ReverifyStatus,
		ReverifyConclusion: vul.ReverifyConclusion,
		ReverifyAt:         formatTimeIfNotZero(vul.ReverifyAt),
		ReverifyBy:         vul.ReverifyBy,
		ReverifyMessage:    vul.ReverifyMessage,
	}

	// 时间追踪字段
	if !vul.FirstSeenTime.IsZero() {
		detail.FirstSeenTime = vul.FirstSeenTime.Local().Format("2006-01-02 15:04:05")
	}
	if !vul.LastSeenTime.IsZero() {
		detail.LastSeenTime = vul.LastSeenTime.Local().Format("2006-01-02 15:04:05")
	}

	// 证据链
	if vul.MatcherName != "" || len(vul.ExtractedResults) > 0 || vul.CurlCommand != "" || vul.Request != "" || vul.Response != "" {
		detail.Evidence = &types.VulEvidence{
			MatcherName:       vul.MatcherName,
			ExtractedResults:  vul.ExtractedResults,
			CurlCommand:       vul.CurlCommand,
			Request:           vul.Request,
			Response:          vul.Response,
			ResponseTruncated: vul.ResponseTruncated,
		}
	}

	return detail
}

// VulUpdateStatusLogic 漏洞状态批量更新（T1.3）
type VulUpdateStatusLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewVulUpdateStatusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *VulUpdateStatusLogic {
	return &VulUpdateStatusLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// VulUpdateStatus 校验整批编号和处置依据，返回实际修改条数。
func (l *VulUpdateStatusLogic) VulUpdateStatus(req *types.VulUpdateStatusReq) (resp *types.VulUpdateStatusResp, err error) {
	if len(req.Ids) == 0 {
		return &types.VulUpdateStatusResp{Code: 400, Msg: "请选择要更新的漏洞"}, nil
	}
	if _, err := model.ParseRecordIDs(req.Ids); err != nil {
		return &types.VulUpdateStatusResp{Code: 400, Msg: "漏洞ID无效或重复"}, nil
	}
	decision := model.RiskDisposition{Actor: middleware.GetUserId(l.ctx), Owner: req.Owner, Remark: req.Remark, ReviewDate: req.ReviewDate, ApprovalRef: req.ApprovalRef}
	now := time.Now()
	if err := decision.Validate(req.Status, now); err != nil {
		return &types.VulUpdateStatusResp{Code: 400, Msg: err.Error()}, nil
	}
	// 批量写入中断时，部分记录的状态可能已经改变。
	defer InvalidateVulStats(l.svcCtx)
	totalUpdated, err := l.svcCtx.GetVulModel().RecordDisposition(l.ctx, req.Ids, req.Status, decision, now)
	if err != nil {
		l.Logger.Errorf("[VulUpdateStatus] update failed: %T", err)
		return &types.VulUpdateStatusResp{
			Code:    500,
			Msg:     "状态更新失败，请刷新后核对",
			Updated: int(totalUpdated),
		}, nil
	}

	return &types.VulUpdateStatusResp{
		Code:    0,
		Msg:     "success",
		Updated: int(totalUpdated),
	}, nil
}
