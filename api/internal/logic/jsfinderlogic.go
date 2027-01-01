package logic

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
)

const (
	// jsfinderListCacheTTL 列表结果缓存时长，平衡刷新延迟与重复扫描开销
	jsfinderListCacheTTL = 30 * time.Second
)

// jsfinderListProjection 列表查询投影：排除大字段，
// request/response/curl_command/result/extracted_results 等大字段剥离后单行内存占用大幅下降，
// 跨 ws 合并 + 内存分页可移除硬上限，从而修复"深页取空"问题；大字段由 /jsfinder/detail 按需加载。
var jsfinderListProjection = bson.M{
	"request":           0,
	"response":          0,
	"curl_command":      0,
	"result":            0,
	"extracted_results": 0,
}

// JSFinderConfigLogic JSFinder 配置逻辑
type JSFinderConfigLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewJSFinderConfigLogic(ctx context.Context, svcCtx *svc.ServiceContext) *JSFinderConfigLogic {
	return &JSFinderConfigLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Get 获取 JSFinder 配置（不存在则返回内置默认值）
func (l *JSFinderConfigLogic) Get() (*types.JSFinderConfigResp, error) {
	m := model.NewJSFinderConfigModel(l.svcCtx.MongoDB)
	doc, err := m.Get(l.ctx)
	if err != nil {
		l.Errorf("[JSFinderConfig] Get error: %v", err)
		return &types.JSFinderConfigResp{Code: 500, Msg: "获取JSFinder配置失败"}, nil
	}

	updateTime := ""
	if !doc.UpdateTime.IsZero() {
		updateTime = doc.UpdateTime.Format("2006-01-02 15:04:05")
	}

	return &types.JSFinderConfigResp{
		Code: 0,
		Msg:  "success",
		Data: &types.JSFinderConfig{
			HighRiskRoutes:       doc.HighRiskRoutes,
			AuthRequiredKeywords: doc.AuthRequiredKeywords,
			SensitiveKeywords:    doc.SensitiveKeywords,
			DomainBlacklist:      doc.DomainBlacklist,
			UpdateTime:           updateTime,
		},
	}, nil
}

// Save 保存 JSFinder 配置
func (l *JSFinderConfigLogic) Save(req *types.JSFinderConfigSaveReq) (*types.JSFinderConfigResp, error) {
	m := model.NewJSFinderConfigModel(l.svcCtx.MongoDB)

	doc := &model.JSFinderConfig{
		HighRiskRoutes:       sanitizeJSFinderList(req.HighRiskRoutes),
		AuthRequiredKeywords: sanitizeJSFinderList(req.AuthRequiredKeywords),
		SensitiveKeywords:    sanitizeJSFinderList(req.SensitiveKeywords),
		DomainBlacklist:      sanitizeJSFinderList(req.DomainBlacklist),
		UpdateTime:           time.Now(),
	}

	if err := m.Save(l.ctx, doc); err != nil {
		l.Errorf("[JSFinderConfig] Save error: %v", err)
		return &types.JSFinderConfigResp{Code: 500, Msg: "保存JSFinder配置失败"}, nil
	}

	return &types.JSFinderConfigResp{
		Code: 0,
		Msg:  "保存成功",
		Data: &types.JSFinderConfig{
			HighRiskRoutes:       doc.HighRiskRoutes,
			AuthRequiredKeywords: doc.AuthRequiredKeywords,
			SensitiveKeywords:    doc.SensitiveKeywords,
			DomainBlacklist:      doc.DomainBlacklist,
			UpdateTime:           doc.UpdateTime.Format("2006-01-02 15:04:05"),
		},
	}, nil
}

// Reset 重置为内置默认值
func (l *JSFinderConfigLogic) Reset() (*types.JSFinderConfigResp, error) {
	m := model.NewJSFinderConfigModel(l.svcCtx.MongoDB)

	def := model.NewDefaultJSFinderConfig()
	if err := m.Save(l.ctx, def); err != nil {
		l.Errorf("[JSFinderConfig] Reset error: %v", err)
		return &types.JSFinderConfigResp{Code: 500, Msg: "重置JSFinder配置失败"}, nil
	}

	return &types.JSFinderConfigResp{
		Code: 0,
		Msg:  "重置成功",
		Data: &types.JSFinderConfig{
			HighRiskRoutes:       def.HighRiskRoutes,
			AuthRequiredKeywords: def.AuthRequiredKeywords,
			SensitiveKeywords:    def.SensitiveKeywords,
			DomainBlacklist:      def.DomainBlacklist,
			UpdateTime:           def.UpdateTime.Format("2006-01-02 15:04:05"),
		},
	}, nil
}

// sanitizeJSFinderList 去除空字符串与首尾空格，保留顺序与重复（用户自管去重）
func sanitizeJSFinderList(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		t := strings.TrimSpace(s)
		if t == "" {
			continue
		}
		out = append(out, t)
	}
	return out
}

type JSFinderLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewJSFinderLogic(ctx context.Context, svcCtx *svc.ServiceContext) *JSFinderLogic {
	return &JSFinderLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// SaveJSFinderResult 保存 JSFinder 扫描结果
func (l *JSFinderLogic) SaveJSFinderResult(req *types.SaveJSFinderResultReq) error {
	if len(req.Results) == 0 {
		return nil
	}

	modelResults := make([]*model.JSFinderResult, 0, len(req.Results))
	for _, r := range req.Results {
		modelResults = append(modelResults, &model.JSFinderResult{
			MainTaskId:       req.MainTaskId,
			Authority:        r.Authority,
			Host:             r.Host,
			Port:             r.Port,
			URL:              r.URL,
			Severity:         r.Severity,
			VulName:          r.VulName,
			Result:           r.Result,
			Tags:             r.Tags,
			MatcherName:      r.MatcherName,
			ExtractedResults: r.ExtractedResults,
			CurlCommand:      r.CurlCommand,
			Request:          r.Request,
			Response:         r.Response,
		})
	}

	m := l.svcCtx.GetJSFinderResultModel()
	// 确保索引存在
	_ = m.EnsureIndexes(l.ctx)

	// 使用 UpsertMany 替代 InsertMany：重复扫描时更新 update_time，避免产生重复脏数据
	// 修复：UpsertMany 失败时必须向上返回错误，使 API 返回非 0 code，
	// 否则 worker 会误以为保存成功而静默丢数据。UpsertMany 为幂等操作，重试安全。
	if err := m.UpsertMany(l.ctx, modelResults); err != nil {
		l.Logger.Errorf("SaveJSFinderResult UpsertMany Error: %v", err)
		return err
	}

	return nil
}

// GetJSFinderList 获取 JSFinder 结果列表（带 30s 缓存）
func (l *JSFinderLogic) GetJSFinderList(req *types.JSFinderListReq) (*types.JSFinderListResp, error) {
	req.Page, req.PageSize = normalizeListPage(req.Page, req.PageSize)
	if l.svcCtx.QueryCache == nil {
		return l.getJSFinderListUncached(req)
	}
	queryKey, _ := json.Marshal(req)
	cacheKey := "jsfinder_list:" + string(queryKey)

	cached, err := l.svcCtx.QueryCache.GetOrSetWithTTL(cacheKey, jsfinderListCacheTTL, func() (interface{}, error) {
		return l.getJSFinderListUncached(req)
	})
	if err != nil {
		// The cache propagates the loader error. Replaying the query would hide the first failure.
		return nil, err
	}
	if r, ok := cached.(*types.JSFinderListResp); ok && r != nil {
		return r, nil
	}
	return l.getJSFinderListUncached(req)
}

func jsFinderListFilter(req *types.JSFinderListReq) (bson.M, error) {
	// 使用 $and 数组组合所有条件，避免多个 $or 互相覆盖
	var andConditions []bson.M

	if req.TargetId != "" {
		targetType, targetValue, err := model.DecodeTargetID(req.TargetId)
		if err != nil {
			return nil, xerr.NewParamError("目标编号无效")
		}
		andConditions = append(andConditions, bson.M{"host": hostFilterForTarget(targetType, targetValue)})
	}
	if req.Authority != "" {
		andConditions = append(andConditions, bson.M{"authority": primitive.Regex{Pattern: regexp.QuoteMeta(req.Authority), Options: "i"}})
	}
	if req.Query != "" {
		keyword := primitive.Regex{Pattern: regexp.QuoteMeta(req.Query), Options: "i"}
		andConditions = append(andConditions, bson.M{"$or": []bson.M{
			{"url": keyword},
			{"vul_name": keyword},
			{"host": keyword},
			{"authority": keyword},
		}})
	}

	if req.Severity != "" {
		andConditions = append(andConditions, bson.M{"severity": req.Severity})
	}

	if req.Tags != "" {
		andConditions = append(andConditions, bson.M{"tags": req.Tags})
	}

	if len(req.TagsAny) > 0 {
		andConditions = append(andConditions, bson.M{"tags": bson.M{"$in": req.TagsAny}})
	}

	if req.MatcherName != "" {
		andConditions = append(andConditions, bson.M{"matcher_name": req.MatcherName})
	}

	if req.SensitiveOnly {
		andConditions = append(andConditions, model.SensitiveJSFilter())
	}

	if len(andConditions) == 0 {
		return bson.M{}, nil
	}
	return bson.M{"$and": andConditions}, nil
}

// getJSFinderListUncached 无缓存版本：实际查询逻辑
func (l *JSFinderLogic) getJSFinderListUncached(req *types.JSFinderListReq) (*types.JSFinderListResp, error) {
	filter, err := jsFinderListFilter(req)
	if err != nil {
		return nil, err
	}

	if req.Page < 1 {
		req.Page = 1
	}
	if req.PageSize < 1 {
		req.PageSize = 10
	}

	m := l.svcCtx.GetJSFinderResultModel()

	var total int64
	var allResults []*model.JSFinderResult

	if len(filter) == 0 {
		total, err = m.EstimatedCount(l.ctx)
	} else {
		total, err = m.Count(l.ctx, filter)
	}
	if err != nil {
		return nil, xerr.NewServerError("结果统计失败")
	}

	opt := options.Find().
		SetSkip(int64((req.Page - 1) * req.PageSize)).
		SetLimit(int64(req.PageSize)).
		SetSort(bson.D{{Key: "create_time", Value: -1}, {Key: "_id", Value: -1}}).
		SetProjection(jsfinderListProjection)

	allResults, err = m.Find(l.ctx, filter, opt)
	if err != nil {
		return nil, xerr.NewServerError("结果查询失败")
	}

	respList := make([]*types.JSFinderResult, 0, len(allResults))
	for _, r := range allResults {
		respList = append(respList, JSFinderItem(r))
	}

	return &types.JSFinderListResp{
		Code:     0,
		Msg:      "success",
		Page:     req.Page,
		PageSize: req.PageSize,
		Total:    total,
		List:     respList,
	}, nil
}

// GetJSFinderDetail 按 id 取单条 JSFinder 结果（含 request/response/curl_command 大字段）。
// 列表查询已投影剥离这些大字段，详情按需回填。
func (l *JSFinderLogic) GetJSFinderDetail(req *types.JSFinderDetailReq) (*types.JSFinderDetailResp, error) {
	id := strings.TrimSpace(req.Id)
	if id == "" {
		return &types.JSFinderDetailResp{Code: 400, Msg: "id 不能为空"}, nil
	}
	if _, err := primitive.ObjectIDFromHex(id); err != nil {
		return &types.JSFinderDetailResp{Code: 400, Msg: "记录编号无效"}, nil
	}

	doc, err := l.svcCtx.GetJSFinderResultModel().FindByID(l.ctx, id)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		l.Errorf("JSFinder record lookup failed (%T)", err)
		return &types.JSFinderDetailResp{Code: 503, Msg: "记录暂时无法读取，请稍后重试"}, nil
	}
	if doc == nil {
		return &types.JSFinderDetailResp{Code: 404, Msg: "未找到该 JSFinder 结果"}, nil
	}
	return &types.JSFinderDetailResp{Code: 0, Msg: "success", Data: JSFinderItem(doc)}, nil
}

var legacyDirSummary = regexp.MustCompile(`(?s)^(路径: .*? \| 状态码: \d+) \| AI研判: `)

// JSFinderItem maps an authorized result, including any loaded detail fields.
func JSFinderItem(doc *model.JSFinderResult) *types.JSFinderResult {
	result := doc.Result
	// 旧版同步的目录记录把结论拼入了结果文本。只裁掉这类记录的附注，保留原始存档。
	if slices.Contains(doc.Tags, "dirscan") {
		if match := legacyDirSummary.FindStringSubmatch(result); match != nil {
			result = match[1]
		}
	}
	return &types.JSFinderResult{
		Id:               doc.Id.Hex(),
		MainTaskId:       doc.MainTaskId,
		TaskName:         doc.TaskName,
		Authority:        doc.Authority,
		Host:             doc.Host,
		Port:             doc.Port,
		URL:              doc.URL,
		Severity:         doc.Severity,
		VulName:          doc.VulName,
		Result:           result,
		Tags:             doc.Tags,
		MatcherName:      doc.MatcherName,
		ExtractedResults: doc.ExtractedResults,
		CurlCommand:      doc.CurlCommand,
		Request:          doc.Request,
		Response:         doc.Response,
		CreateTime:       inventoryResultTime(doc.CreateTime),
		UpdateTime:       inventoryResultTime(doc.UpdateTime),
	}
}
