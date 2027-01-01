package logic

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/internal/onlineapi"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// onlineImportTaskState 在线导入任务状态
type onlineImportTaskState struct {
	mu           sync.RWMutex
	ownerID      string
	tokenID      string
	TaskId       string    `json:"taskId"`
	Status       string    `json:"status"` // running/completed/partial/failed
	Total        int       `json:"total"`
	Completed    int       `json:"completed"`
	Imported     int       `json:"imported"`
	Skipped      int       `json:"skipped"`
	Failed       int       `json:"failed"`
	Repaired     int       `json:"repaired"`
	FailedPage   int       `json:"failedPage,omitempty"`
	Estimated    bool      `json:"estimated"`
	ErrorMsg     string    `json:"errorMsg,omitempty"`
	Platform     string    `json:"platform"`
	ImportType   string    `json:"importType"` // current/all
	StartTime    time.Time `json:"startTime"`
	EndTime      time.Time `json:"endTime,omitempty"`
	TotalFetched int       `json:"totalFetched"` // ImportAll专用
	TotalPages   int       `json:"totalPages"`   // ImportAll专用
}

// onlineImportTasks 全局任务存储（taskId -> *onlineImportTaskState）
var onlineImportTasks sync.Map

func init() {
	// 定期清理已完成/失败超过 1 小时的导入任务，防止内存泄漏
	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			cutoff := time.Now().Add(-1 * time.Hour)
			onlineImportTasks.Range(func(key, value any) bool {
				state := value.(*onlineImportTaskState)
				state.mu.RLock()
				shouldDelete := !state.EndTime.IsZero() && state.EndTime.Before(cutoff)
				state.mu.RUnlock()
				if shouldDelete {
					onlineImportTasks.Delete(key)
				}
				return true
			})
		}
	}()
}

// OnlineAPILogic 在线API逻辑
type OnlineAPILogic struct {
	ctx context.Context
	svc *svc.ServiceContext
}

func NewOnlineAPILogic(ctx context.Context, svc *svc.ServiceContext) *OnlineAPILogic {
	return &OnlineAPILogic{ctx: ctx, svc: svc}
}

const invalidProviderTotal = "第三方响应缺少有效的结果总数"

// Only the status-only diagnostic from readProviderJSON is public. Never
// include a status text, provider response body or URL appended to it.
var providerHTTPStatus = regexp.MustCompile(`^第三方请求失败 \(HTTP [3-5][0-9]{2}\)$`)

// 搜索响应和异步导入进度共用公开诊断。只接受客户端定义的完整分类，
// 不把底层错误、请求地址或第三方正文拼入返回值。
func onlineProviderFailure(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "第三方请求已取消"
	case errors.Is(err, context.DeadlineExceeded):
		return "第三方请求超时"
	}
	raw := err.Error()
	if providerHTTPStatus.MatchString(raw) {
		return raw
	}
	for _, reason := range [...]string{
		"第三方请求超时", "第三方域名解析失败", "第三方响应读取失败", "第三方响应解析失败", "第三方响应状态异常",
		"FOFA 请求构造失败", "FOFA 配额不足", "FOFA 拒绝请求", "FOFA 请求过于频繁 (45012)",
		"Hunter 请求构造失败", "Hunter 配额不足", "Hunter 拒绝请求",
		"Quake 请求构造失败", "Quake 配额不足", "Quake 拒绝请求",
	} {
		if raw == reason {
			return reason
		}
	}
	return "第三方请求失败"
}

func (l *OnlineAPILogic) Search(req *types.OnlineSearchReq) (*types.OnlineSearchResp, error) {
	// 获取API配置
	configModel := model.NewAPIConfigModel(l.svc.MongoDB)
	config, err := configModel.FindPlatformCredentials(l.ctx, req.Platform, l.svc.Config.AIConfigKey)
	if err != nil {
		logx.Errorf("OnlineAPI Search: find config failed: %T", err)
		return &types.OnlineSearchResp{Code: 500, Msg: "查询API配置失败"}, nil
	}
	if config == nil {
		return &types.OnlineSearchResp{Code: 404, Msg: "没有已启用的平台配置"}, nil
	}

	var results []types.OnlineSearchResult
	var total int

	switch req.Platform {
	case "fofa":
		client := onlineapi.NewFofaClient(config.Key, config.Version)
		req.Page, req.PageSize = model.NormalizePage(req.Page, req.PageSize)
		result, err := client.Search(l.ctx, req.Query, req.Page, req.PageSize)
		if err != nil {
			return &types.OnlineSearchResp{Code: 500, Msg: "查询失败: " + onlineProviderFailure(err)}, nil
		}
		total = result.Size
		assets := client.ParseResults(result)
		for _, a := range assets {
			results = append(results, types.OnlineSearchResult{
				Host: a.Host, IP: a.IP, Port: a.Port, Protocol: a.Protocol,
				Domain: a.Domain, Title: a.Title, Server: a.Server,
				Country: a.Country, City: a.City, Banner: a.Banner,
				ICP: a.ICP, Product: a.Product, OS: a.OS,
			})
		}
	case "hunter":
		client := onlineapi.NewHunterClient(config.Key)
		// Hunter API page_size 最大为100
		hunterPageSize := req.PageSize
		if hunterPageSize > 100 {
			hunterPageSize = 100
		}
		result, err := client.Search(l.ctx, req.Query, req.Page, hunterPageSize, "", "")
		if err != nil {
			return &types.OnlineSearchResp{Code: 500, Msg: "查询失败: " + onlineProviderFailure(err)}, nil
		}
		total, err = onlineapi.ReportedTotal(result.Data.Total)
		if err != nil {
			return &types.OnlineSearchResp{Code: 500, Msg: invalidProviderTotal}, nil
		}
		for _, a := range result.Data.Arr {
			component := ""
			if len(a.Component) > 0 {
				component = a.Component[0].Name
			}
			results = append(results, types.OnlineSearchResult{
				Host: a.URL, IP: a.IP, Port: a.Port, Protocol: a.Protocol,
				Domain: a.Domain, Title: a.WebTitle, Server: component,
				Country: a.Country, City: a.City, Banner: a.Banner,
				ICP: a.Number, Product: component, OS: a.OS,
			})
		}
	case "quake":
		client := onlineapi.NewQuakeClient(config.Key)
		result, err := client.Search(l.ctx, req.Query, req.Page, req.PageSize)
		if err != nil {
			return &types.OnlineSearchResp{Code: 500, Msg: "查询失败: " + onlineProviderFailure(err)}, nil
		}
		// 检查是否配额用尽
		if result.Data.IsExhausted {
			return &types.OnlineSearchResp{Code: 403, Msg: "Quake API 配额已用尽，无法获取更多数据"}, nil
		}
		total, err = onlineapi.ReportedTotal(result.Meta.Pagination.Total)
		if err != nil {
			return &types.OnlineSearchResp{Code: 500, Msg: invalidProviderTotal}, nil
		}
		for _, a := range result.Data.Items {
			results = append(results, types.OnlineSearchResult{
				Host: a.Service.HTTP.Host, IP: a.IP, Port: a.Port, Protocol: a.Service.Name,
				Title: a.Service.HTTP.Title, Server: a.Service.HTTP.Server,
				Country: a.Location.CountryCN, City: a.Location.CityCN,
			})
		}
	default:
		return &types.OnlineSearchResp{Code: 400, Msg: "不支持的平台"}, nil
	}

	return &types.OnlineSearchResp{Code: 0, Msg: "success", Total: total, List: results}, nil
}

func (s *onlineImportTaskState) Run(work func() (int, string, error)) {
	code, msg := 500, "导入过程发生异常"
	defer func() {
		if recover() != nil {
			code, msg = 500, "导入过程发生异常"
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.EndTime = time.Now()
		if code == 0 && s.Failed == 0 {
			s.Status = "completed"
			return
		}
		s.Status, s.ErrorMsg = "failed", msg
		if s.Imported+s.Skipped+s.Repaired > 0 {
			s.Status = "partial"
		}
	}()
	if result, message, err := work(); err == nil {
		code, msg = result, message
	}
}

func (l *OnlineAPILogic) importRows(store *model.OnlineAssetStore, state *onlineImportTaskState, rows []types.OnlineSearchResult, platform, source string) {
	for _, a := range rows {
		asset := onlineapi.BuildAsset(a.Host, a.IP, a.Domain, a.Protocol, a.Title, a.Server, a.Country, a.City, a.Banner, a.Product, a.Port, platform)
		asset.Source = source
		outcome := model.OnlineAssetSkipped
		var err error
		if asset.Host != "" {
			outcome, err = store.Insert(l.ctx, asset, "")
		}
		state.mu.Lock()
		state.Completed++
		switch {
		case err != nil:
			state.Failed++
		case outcome == model.OnlineAssetCreated:
			state.Imported++
		case outcome == model.OnlineAssetRepaired:
			state.Repaired++
		default:
			state.Skipped++
		}
		state.mu.Unlock()
	}
}

func (s *onlineImportTaskState) summary() *types.BaseResp {
	s.mu.RLock()
	defer s.mu.RUnlock()
	resp := &types.BaseResp{Msg: fmt.Sprintf("新增 %d 条，补齐 %d 条，跳过 %d 条（空主机/已存在）", s.Imported, s.Repaired, s.Skipped)}
	if s.Failed > 0 || s.FailedPage > 0 {
		resp.Code = 500
		if s.Imported+s.Skipped+s.Repaired > 0 {
			resp.Code = 206
		}
		if s.Failed > 0 {
			resp.Msg += fmt.Sprintf("，%d 条资产或关联记录保存失败，请重试", s.Failed)
		}
		if s.FailedPage > 0 {
			resp.Msg += "，" + s.ErrorMsg
		}
	}
	return resp
}

// Import 导入当前页资产（同步执行，由handler异步调用并上报进度）
func (l *OnlineAPILogic) Import(req *types.OnlineImportReq, state *onlineImportTaskState) (*types.BaseResp, error) {
	l.importRows(model.NewOnlineAssetStore(l.svc.MongoDB), state, req.Assets, req.Platform, "onlineapi")
	l.svc.QueryCache.Clear()
	return state.summary(), nil
}

// ImportAll 导入全部资产（自动遍历所有页面，同步执行，由handler异步调用并上报进度）
func (l *OnlineAPILogic) ImportAll(req *types.OnlineImportAllReq, state *onlineImportTaskState) (*types.OnlineImportAllResp, error) {
	configModel := model.NewAPIConfigModel(l.svc.MongoDB)
	config, err := configModel.FindPlatformCredentials(l.ctx, req.Platform, l.svc.Config.AIConfigKey)
	if err != nil {
		logx.Errorf("OnlineAPI ImportAll: find config failed: %T", err)
		return &types.OnlineImportAllResp{Code: 500, Msg: "查询API配置失败"}, nil
	}
	if config == nil {
		return &types.OnlineImportAllResp{Code: 404, Msg: "没有已启用的平台配置"}, nil
	}

	store := model.NewOnlineAssetStore(l.svc.MongoDB)
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 500
	}

	// 各平台单次最大条数限制：
	// - FOFA: 单次最大500（高级会员上限），API QPS限制1次/秒，需要足够间隔
	// - Hunter: 官方限制单次最大100
	// - Quake: 官方限制单次最大100
	switch req.Platform {
	case "fofa":
		if pageSize > 500 {
			pageSize = 500
		}
	case "hunter", "quake":
		if pageSize > 100 {
			pageSize = 100
		}
	}

	totalFetched := 0
	currentPage := 1
	// Only a provider total can determine whether a page is missing. The
	// number submitted by the browser is an estimate for display only.
	providerTotal := -1
	failPage := func(page int, reason string) {
		state.mu.Lock()
		defer state.mu.Unlock()
		state.FailedPage = page
		state.ErrorMsg = fmt.Sprintf("第 %d 页未能完整导入，%s", page, reason)
	}
	// FOFA请求重试参数（QPS限制1次/秒，错误码45012=请求过快）
	const maxRateLimitRetries = 3
	const rateLimitWait = 2 * time.Second

PageLoop:
	for {
		var results []types.OnlineSearchResult
		var rawResultCount int // API 原始返回条数（解析前）

		switch req.Platform {
		case "fofa":
			client := onlineapi.NewFofaClient(config.Key, config.Version)
			var result *onlineapi.FofaResult
			var err error
			// FOFA限流重试：遇到45012错误等待后重试
			for retry := 0; retry <= maxRateLimitRetries; retry++ {
				result, err = client.Search(l.ctx, req.Query, currentPage, pageSize)
				if err != nil {
					errStr := err.Error()
					// 45012 = 请求速度过快，等待后重试
					if strings.Contains(errStr, "45012") && retry < maxRateLimitRetries {
						logx.Infof("ImportAll fofa page=%d rate limited (45012), waiting %v before retry %d", currentPage, rateLimitWait, retry+1)
						time.Sleep(rateLimitWait)
						continue
					}
					failPage(currentPage, onlineProviderFailure(err))
					break PageLoop
				}
				break
			}
			if result.Results == nil {
				failPage(currentPage, "响应缺少结果列表")
				break PageLoop
			}
			// v5 的 size 是当前页条数，不能用于核对总量。
			if currentPage == 1 && config.Version != "v5" && result.Size > 0 {
				providerTotal = result.Size
			}
			rawResultCount = len(result.Results)
			assets := client.ParseResults(result)
			for _, a := range assets {
				results = append(results, types.OnlineSearchResult{
					Host: a.Host, IP: a.IP, Port: a.Port, Protocol: a.Protocol,
					Domain: a.Domain, Title: a.Title, Server: a.Server,
					Country: a.Country, City: a.City, Banner: a.Banner,
					ICP: a.ICP, Product: a.Product, OS: a.OS,
				})
			}
		case "hunter":
			client := onlineapi.NewHunterClient(config.Key)
			result, err := client.Search(l.ctx, req.Query, currentPage, pageSize, "", "")
			if err != nil {
				failPage(currentPage, onlineProviderFailure(err))
				break PageLoop
			}
			if result.Data.Arr == nil {
				failPage(currentPage, "响应缺少结果列表")
				break PageLoop
			}
			if currentPage == 1 {
				providerTotal, err = onlineapi.ReportedTotal(result.Data.Total)
				if err != nil {
					failPage(currentPage, invalidProviderTotal)
					break PageLoop
				}
			}
			rawResultCount = len(result.Data.Arr)
			for _, a := range result.Data.Arr {
				var components []string
				for _, c := range a.Component {
					components = append(components, c.Name)
				}
				component := strings.Join(components, ",")
				results = append(results, types.OnlineSearchResult{
					Host: a.URL, IP: a.IP, Port: a.Port, Protocol: a.Protocol,
					Domain: a.Domain, Title: a.WebTitle, Server: component,
					Country: a.Country, City: a.City, Banner: a.Banner,
					ICP: a.Number, Product: component, OS: a.OS,
				})
			}
		case "quake":
			client := onlineapi.NewQuakeClient(config.Key)
			result, err := client.Search(l.ctx, req.Query, currentPage, pageSize)
			if err != nil {
				failPage(currentPage, onlineProviderFailure(err))
				break PageLoop
			}
			if result.Data.IsExhausted {
				failPage(currentPage, "第三方未返回列表，请核对配额")
				break PageLoop
			}
			if result.Data.Items == nil {
				failPage(currentPage, "响应缺少结果列表")
				break PageLoop
			}
			if currentPage == 1 {
				providerTotal, err = onlineapi.ReportedTotal(result.Meta.Pagination.Total)
				if err != nil {
					failPage(currentPage, invalidProviderTotal)
					break PageLoop
				}
			}
			rawResultCount = len(result.Data.Items)
			for _, a := range result.Data.Items {
				results = append(results, types.OnlineSearchResult{
					Host: a.Service.HTTP.Host, IP: a.IP, Port: a.Port, Protocol: a.Service.Name,
					Title: a.Service.HTTP.Title, Server: a.Service.HTTP.Server,
					Country: a.Location.CountryCN, City: a.Location.CityCN,
				})
			}
		default:
			return &types.OnlineImportAllResp{Code: 400, Msg: "不支持的平台"}, nil
		}

		totalFetched += rawResultCount
		state.mu.Lock()
		if providerTotal >= 0 {
			state.Total, state.Estimated = providerTotal, false
		}
		state.TotalFetched = totalFetched
		if rawResultCount > 0 {
			state.TotalPages = currentPage
		}
		state.mu.Unlock()
		l.importRows(store, state, results, req.Platform, "onlineapi-"+req.Platform)

		if len(results) != rawResultCount {
			failPage(currentPage, fmt.Sprintf("%d 条记录解析失败", rawResultCount-len(results)))
			break
		}
		if providerTotal >= 0 && totalFetched > providerTotal {
			failPage(currentPage, "返回数量与总数不一致")
			break
		}
		if totalFetched == providerTotal {
			break
		}
		if rawResultCount < pageSize {
			if providerTotal > totalFetched {
				failPage(currentPage, "返回数量不足")
			}
			break
		}
		if req.MaxPages > 0 && currentPage >= req.MaxPages {
			failPage(currentPage+1, "达到导入页数上限")
			break
		}

		currentPage++

		// 分页请求间添加足够延迟，避免触发API限流
		// - FOFA: QPS限制1次/秒，至少间隔1秒
		// - Hunter/Quake: 间隔1秒保险
		time.Sleep(1500 * time.Millisecond)
	}

	// 失效统计缓存，确保 Dashboard 与列表页数据一致
	if totalFetched > 0 {
		l.svc.QueryCache.Clear()
	}
	summary := state.summary()
	return &types.OnlineImportAllResp{
		Code:         summary.Code,
		Msg:          summary.Msg,
		TotalFetched: totalFetched,
		TotalImport:  state.Imported,
		TotalPages:   state.TotalPages,
	}, nil
}

// ===== 导入任务进度/结果查询 =====

// SubmitImportTask 在发布回执前绑定提交者。只持有身份编号，不保留请求或凭据。
func SubmitImportTask(ctx context.Context, platform, importType string, total int) *onlineImportTaskState {
	owner := middleware.GetUserId(ctx)
	if owner == "" {
		return nil
	}
	taskId := uuid.New().String()
	state := &onlineImportTaskState{
		ownerID:    owner,
		tokenID:    middleware.GetTokenId(ctx),
		TaskId:     taskId,
		Status:     "running",
		Platform:   platform,
		ImportType: importType,
		Total:      total,
		Estimated:  importType == "all",
		StartTime:  time.Now(),
	}
	onlineImportTasks.Store(taskId, state)
	return state
}

// GetImportTaskProgress 获取导入任务进度
func (l *OnlineAPILogic) GetImportTaskProgress(req *types.OnlineImportTaskProgressReq) (*types.OnlineImportTaskProgressResp, error) {
	return l.GetImportTaskResult(&types.OnlineImportTaskResultReq{TaskId: req.TaskId})
}

// GetImportTaskResult 获取导入任务结果
func (l *OnlineAPILogic) GetImportTaskResult(req *types.OnlineImportTaskResultReq) (*types.OnlineImportTaskResultResp, error) {
	if req.TaskId == "" {
		return &types.OnlineImportTaskResultResp{Code: 400, Msg: "任务ID不能为空"}, nil
	}
	if id, err := uuid.Parse(req.TaskId); err != nil || id == uuid.Nil || id.String() != req.TaskId {
		return &types.OnlineImportTaskResultResp{Code: 400, Msg: "任务ID无效"}, nil
	}
	owner := middleware.GetUserId(l.ctx)
	if owner == "" {
		return &types.OnlineImportTaskResultResp{Code: 401, Msg: "未认证"}, nil
	}

	missing := &types.OnlineImportTaskResultResp{Code: 404, Msg: "任务不存在或已过期"}
	v, ok := onlineImportTasks.Load(req.TaskId)
	if !ok {
		return missing, nil
	}
	state := v.(*onlineImportTaskState)
	state.mu.RLock()
	defer state.mu.RUnlock()
	if owner != state.ownerID || middleware.GetTokenId(l.ctx) != state.tokenID {
		return missing, nil
	}
	platform, kind, diagnostic := state.Platform, state.ImportType, state.ErrorMsg
	if platform != "fofa" && platform != "hunter" && platform != "quake" {
		platform = ""
	}
	if kind != "all" && kind != "current" {
		kind = ""
	}
	if !publicSettingText(diagnostic) {
		diagnostic = "导入未完成"
	}
	return &types.OnlineImportTaskResultResp{
		Code:         0,
		TaskId:       state.TaskId,
		Status:       state.Status,
		Total:        state.Total,
		Completed:    state.Completed,
		Imported:     state.Imported,
		Skipped:      state.Skipped,
		Repaired:     state.Repaired,
		Failed:       state.Failed,
		FailedPage:   state.FailedPage,
		Remaining:    max(state.Failed, state.Total-state.Imported-state.Skipped-state.Repaired),
		Estimated:    state.Estimated,
		ErrorMsg:     diagnostic,
		Platform:     platform,
		ImportType:   kind,
		StartTime:    state.StartTime.Local().Format("2006-01-02 15:04:05.000"),
		EndTime:      formatOptTime(state.EndTime),
		TotalFetched: state.TotalFetched,
		TotalPages:   state.TotalPages,
	}, nil
}

func isAIPlatform(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), "ai")
}

func (l *OnlineAPILogic) ConfigList() (*types.APIConfigListResp, error) {
	configModel := model.NewAPIConfigModel(l.svc.MongoDB)
	docs, err := configModel.FindAll(l.ctx)
	if err != nil {
		return &types.APIConfigListResp{Code: 500, Msg: "查询失败"}, nil
	}

	list := make([]types.APIConfig, 0, len(docs))
	for _, doc := range docs {
		if isAIPlatform(doc.Platform) {
			continue
		}
		revision := doc.Revision
		if revision == "" {
			revision = model.InitialAPIConfigRevision
		}
		var key, secret string
		if doc.Key != "" || doc.SealedCredentials.HasKey {
			key = "****"
		}
		if doc.Secret != "" || doc.SealedCredentials.HasSecret {
			secret = "****"
		}
		list = append(list, types.APIConfig{
			Revision:   revision,
			Id:         doc.Id.Hex(),
			Platform:   doc.Platform,
			Key:        key,
			Secret:     secret,
			Version:    doc.Version,
			Status:     doc.Status,
			CreateTime: doc.CreateTime.Local().Format("2006-01-02 15:04:05"),
		})
	}

	return &types.APIConfigListResp{Code: 0, Msg: "success", List: list}, nil
}

func (l *OnlineAPILogic) ConfigSave(req *types.APIConfigSaveReq) (*types.APIConfigSaveResp, error) {
	if isAIPlatform(req.Platform) {
		return &types.APIConfigSaveResp{Code: 400, Msg: "请在 AI 配置页面管理此项"}, nil
	}
	if req.Platform == "" || strings.TrimSpace(req.Platform) != req.Platform || (req.Id == "" && req.Revision != "") {
		return &types.APIConfigSaveResp{Code: 400, Msg: "配置标识无效"}, nil
	}
	if req.Revision != "" && req.Revision != model.InitialAPIConfigRevision {
		if _, err := primitive.ObjectIDFromHex(req.Revision); err != nil {
			return &types.APIConfigSaveResp{Code: 400, Msg: "配置版本无效"}, nil
		}
	}
	if req.Id == "" && strings.TrimSpace(req.Key) == "" {
		return &types.APIConfigSaveResp{Code: 400, Msg: "新增配置缺少必要字段"}, nil
	}
	// Empty fields retain the saved value. A display mask must never be
	// interpreted as an intentional replacement, even on legacy clients.
	for _, value := range []string{req.Key, req.Secret} {
		if invalidCredentialReplacement(value) {
			return &types.APIConfigSaveResp{Code: 400, Msg: "凭据不能仅含空白或使用脱敏占位符"}, nil
		}
	}
	configModel := model.NewAPIConfigModel(l.svc.MongoDB)

	revision := primitive.NewObjectID().Hex()
	status := req.Status
	if req.Id == "" && status == "" {
		status = model.StatusEnable
	}
	err := configModel.SavePlatformCredentials(l.ctx, l.svc.Config.AIConfigKey, req.Id, req.Revision, model.APIConfig{
		Revision: revision, Platform: req.Platform, Key: req.Key, Secret: req.Secret,
		Version: req.Version, Status: status,
	})
	if errors.Is(err, model.ErrPlatformCredentialsUnavailable) {
		return &types.APIConfigSaveResp{
			Code: 503, Reason: "CREDENTIAL_STORAGE_UNAVAILABLE",
			Msg: "无法保护或读取凭据，未保存。请联系管理员核对服务端加密密钥。",
		}, nil
	}
	if errors.Is(err, model.ErrAPIConfigConflict) {
		return &types.APIConfigSaveResp{Code: 409, Msg: "配置已变化，请重新核实"}, nil
	}
	if err != nil {
		return &types.APIConfigSaveResp{Code: 500, Msg: "保存失败"}, nil
	}
	return &types.APIConfigSaveResp{Code: 0, Msg: "保存成功", Revision: revision}, nil
}

func invalidCredentialReplacement(value string) bool {
	trimmed := strings.TrimSpace(value)
	return value != "" && (trimmed == "" || maskSecret(trimmed) == trimmed)
}

func maskSecret(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 8 || strings.IndexFunc(s, func(r rune) bool { return r < 0x21 || r > 0x7e }) >= 0 {
		return "****"
	}
	return s[:4] + "****" + s[len(s)-4:]
}

// formatOptTime 格式化可选时间字段；为零值返回空字符串（避免展示 0001-01-01）
func formatOptTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04:05.000")
}
