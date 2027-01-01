package logic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"cscan/api/internal/logic/common"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/internal/scheduler"
	"cscan/pkg/utils"
	"cscan/pkg/xerr"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

type MainTaskListLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// hasAnyScanPhaseEnabled 检查任务配置中是否至少启用了一项扫描阶段
// 扫描阶段包括：子域名扫描/端口扫描/端口识别/指纹识别/弱口令扫描/目录扫描/JS扫描/漏洞扫描
func hasAnyScanPhaseEnabled(taskConfig map[string]interface{}) bool {
	phases := []string{"domainscan", "portscan", "portidentify", "fingerprint", "brutescan", "dirscan", "jsfinder", "pocscan"}
	for _, phase := range phases {
		section, ok := taskConfig[phase].(map[string]interface{})
		if !ok {
			continue
		}
		if enable, ok := section["enable"].(bool); ok && enable {
			return true
		}
	}
	return false
}

func NewMainTaskListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MainTaskListLogic {
	return &MainTaskListLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// 列表筛选、状态来源和工作台统计共用原始状态集合。历史 COMPLETED 是已有记录。
var recordedMainTaskStatuses = []string{
	model.TaskStatusCreated, model.TaskStatusPending, model.TaskStatusStarted,
	model.TaskStatusPaused, model.TaskStatusSuccess, model.TaskStatusPartial,
	model.TaskStatusFailure, model.TaskStatusRevoked, model.TaskStatusStopped,
	model.TaskStatusLegacyCompleted,
}

// mainTaskDisplayStatus 保留历史响应的 status 值。进度推断只用于显示，不能作为成功凭据。
func mainTaskDisplayStatus(t *model.MainTask) (status, source string) {
	if t.Status != "" {
		if slices.Contains(recordedMainTaskStatuses, t.Status) {
			return t.Status, "recorded"
		}
		return t.Status, "unknown"
	}
	if t.Progress >= 100 || (t.SubTaskCount > 0 && t.SubTaskDone >= t.SubTaskCount) {
		return model.TaskStatusSuccess, "inferred"
	}
	if t.Progress > 0 || t.SubTaskDone > 0 {
		return model.TaskStatusStarted, "inferred"
	}
	return model.TaskStatusCreated, "inferred"
}

func (l *MainTaskListLogic) MainTaskList(req *types.MainTaskListReq) (resp *types.MainTaskListResp, err error) {
	// 设置查询超时
	ctx, cancel := context.WithTimeout(l.ctx, 10*time.Second)
	defer cancel()

	// 构建查询条件
	filter := bson.M{"archived": bson.M{"$ne": true}}
	if req.Archived {
		filter["archived"] = true
	}
	if req.Name != "" {
		// 修复 M-18：转义用户输入中的正则元字符，防止 ReDoS 和意外匹配
		filter["name"] = bson.M{"$regex": regexp.QuoteMeta(req.Name), "$options": "i"}
	}
	if req.Status == "UNVERIFIED" {
		// $nin 同时包含字段缺失、空值与未识别枚举，不使用进度推断后的值。
		filter["status"] = bson.M{"$nin": recordedMainTaskStatuses}
	} else if req.Status != "" {
		filter["status"] = req.Status
	}
	if req.OrgId != "" {
		filter["org_id"] = req.OrgId
	}
	filter = constrainTokenRows(ctx, filter)
	taskModel := l.svcCtx.GetMainTaskModel()

	// 保留名称、组织和状态条件，标签候选独立于当前页和已选标签。
	var availableTags []string
	values, tagErr := taskModel.Collection().Distinct(ctx, "tags", filter)
	if tagErr == nil {
		availableTags = make([]string, 0, len(values))
		for _, value := range values {
			if tag, ok := value.(string); ok && strings.TrimSpace(tag) != "" {
				availableTags = append(availableTags, tag)
			}
		}
		sort.Strings(availableTags)
	} else {
		l.Logger.Errorf("MainTaskList: tag options unavailable: %T", tagErr)
	}
	if len(req.Tags) > 0 {
		filter["tags"] = bson.M{"$in": req.Tags}
	}

	// 查询总数
	total, err := taskModel.Count(ctx, filter)
	if err != nil {
		return &types.MainTaskListResp{Code: 500, Msg: "查询失败"}, nil
	}

	page, pageSize := model.NormalizePage(req.Page, req.PageSize)

	// 查询列表
	tasks, err := taskModel.FindRecordPage(ctx, filter, page, pageSize)
	if err != nil {
		return &types.MainTaskListResp{Code: 500, Msg: "查询失败"}, nil
	}

	// 转换响应
	list := make([]types.MainTask, 0, len(tasks))

	// 批量获取Redis进度数据，减少Redis调用次数
	progressMap := make(map[string]map[string]interface{})
	if l.svcCtx.RedisClient != nil {
		taskIds := make([]string, 0, len(tasks))
		for _, t := range tasks {
			if t.Status == "STARTED" || t.Status == "PENDING" {
				taskIds = append(taskIds, t.TaskId)
			}
		}

		// 使用Pipeline批量获取
		if len(taskIds) > 0 {
			pipe := l.svcCtx.RedisClient.Pipeline()
			cmds := make(map[string]*redis.StringCmd)
			for _, taskId := range taskIds {
				mainKey := fmt.Sprintf("cscan:task:progress:%s", taskId)
				cmds[taskId] = pipe.Get(ctx, mainKey)
			}
			pipe.Exec(ctx)

			for taskId, cmd := range cmds {
				if data, err := cmd.Result(); err == nil && data != "" {
					var progressData map[string]interface{}
					if json.Unmarshal([]byte(data), &progressData) == nil {
						progressMap[taskId] = progressData
					}
				}
			}
		}
	}

	for _, t := range tasks {
		progress := t.Progress
		currentPhase := t.CurrentPhase
		subTaskDone := t.SubTaskDone
		status, statusSource := mainTaskDisplayStatus(&t)

		// 如果任务正在执行中或等待执行，尝试从Redis获取实时进度和当前阶段
		if (status == "STARTED" || status == "PENDING") && l.svcCtx.RedisClient != nil {
			// 使用批量获取的数据
			if progressData, ok := progressMap[t.TaskId]; ok {
				if phase, ok := progressData["currentPhase"].(string); ok && phase != "" {
					currentPhase = phase
				}
			}

			// 基于子任务完成数计算进度
			subTaskCount := t.SubTaskCount
			if subTaskCount <= 0 {
				subTaskCount = 1 // 兼容旧任务
			}

			// 进度 = 已完成子任务数 / 总子任务数 * 100
			if subTaskCount > 0 {
				progress = subTaskDone * 100 / subTaskCount
				// 确保进度不超过100%（防止异常数据）
				if progress > 100 {
					progress = 100
				}
				// 未全部完成时最多显示99%
				if progress > 99 && subTaskDone < subTaskCount {
					progress = 99
				}
			}
		}

		// 格式化开始时间和结束时间
		startTime := ""
		endTime := ""
		if t.StartTime != nil {
			startTime = t.StartTime.Local().Format("2006-01-02 15:04:05")
		}
		if t.EndTime != nil {
			endTime = t.EndTime.Local().Format("2006-01-02 15:04:05")
		}

		list = append(list, types.MainTask{
			Archivable:   canArchiveTask(&t),
			Archived:     t.Archived,
			OrgId:        t.OrgId,
			Id:           t.Id.Hex(),
			TaskId:       t.TaskId, // UUID，用于日志查询
			Name:         t.Name,
			Target:       t.Target,
			Config:       t.Config,
			ProfileId:    t.ProfileId,
			ProfileName:  t.ProfileName,
			Tags:         t.Tags,
			Status:       status,
			StatusSource: statusSource,
			CurrentPhase: currentPhase,
			Progress:     progress,
			Result:       t.Result,
			IsCron:       t.IsCron,
			CronRule:     t.CronRule,
			CreateTime:   t.CreateTime.Local().Format("2006-01-02 15:04:05"),
			StartTime:    startTime,
			EndTime:      endTime,
			SubTaskCount: t.SubTaskCount,
			SubTaskDone:  subTaskDone,
			ScanSummary:  t.ScanSummary,
		})
	}

	return &types.MainTaskListResp{
		Code:          0,
		Msg:           "success",
		Total:         int(total),
		List:          list,
		AvailableTags: availableTags,
	}, nil
}

type MainTaskDetailLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMainTaskDetailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MainTaskDetailLogic {
	return &MainTaskDetailLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// MainTaskDetail 按 id 查询单个任务详情，复用列表的状态推断与实时进度逻辑。
func (l *MainTaskDetailLogic) MainTaskDetail(req *types.MainTaskDetailReq) (*types.MainTaskDetailResp, error) {
	if _, err := primitive.ObjectIDFromHex(req.Id); err != nil {
		return &types.MainTaskDetailResp{Code: 400, Msg: "任务编号格式错误"}, nil
	}

	ctx, cancel := context.WithTimeout(l.ctx, 10*time.Second)
	defer cancel()

	task, err := l.svcCtx.GetMainTaskModel().FindById(ctx, req.Id)
	if err != nil {
		l.Logger.Errorf("MainTaskDetail: query failed: %T", err)
		return &types.MainTaskDetailResp{Code: 500, Msg: "查询失败"}, nil
	}
	if task == nil || !tokenAllowsRow(ctx, task.OrgId) {
		return &types.MainTaskDetailResp{Code: 404, Msg: "任务不存在"}, nil
	}

	t := *task
	progress := t.Progress
	currentPhase := t.CurrentPhase
	subTaskDone := t.SubTaskDone
	status, statusSource := mainTaskDisplayStatus(&t)

	// 执行中/等待中：从 Redis 取实时 currentPhase 并按子任务重算进度
	if (status == "STARTED" || status == "PENDING") && l.svcCtx.RedisClient != nil {
		mainKey := fmt.Sprintf("cscan:task:progress:%s", t.TaskId)
		if data, err := l.svcCtx.RedisClient.Get(ctx, mainKey).Result(); err == nil && data != "" {
			var progressData map[string]interface{}
			if json.Unmarshal([]byte(data), &progressData) == nil {
				if phase, ok := progressData["currentPhase"].(string); ok && phase != "" {
					currentPhase = phase
				}
			}
		}
		subTaskCount := t.SubTaskCount
		if subTaskCount <= 0 {
			subTaskCount = 1
		}
		if subTaskCount > 0 {
			progress = subTaskDone * 100 / subTaskCount
			if progress > 100 {
				progress = 100
			}
			if progress > 99 && subTaskDone < subTaskCount {
				progress = 99
			}
		}
	}

	startTime := ""
	endTime := ""
	if t.StartTime != nil {
		startTime = t.StartTime.Local().Format("2006-01-02 15:04:05")
	}
	if t.EndTime != nil {
		endTime = t.EndTime.Local().Format("2006-01-02 15:04:05")
	}

	return &types.MainTaskDetailResp{
		Code: 0,
		Msg:  "success",
		Data: types.MainTask{
			Archivable:   canArchiveTask(&t),
			Archived:     t.Archived,
			OrgId:        t.OrgId,
			Id:           t.Id.Hex(),
			TaskId:       t.TaskId,
			Name:         t.Name,
			Target:       t.Target,
			Config:       t.Config,
			ProfileId:    t.ProfileId,
			ProfileName:  t.ProfileName,
			Tags:         t.Tags,
			Status:       status,
			StatusSource: statusSource,
			CurrentPhase: currentPhase,
			Progress:     progress,
			Result:       t.Result,
			IsCron:       t.IsCron,
			CronRule:     t.CronRule,
			CreateTime:   t.CreateTime.Local().Format("2006-01-02 15:04:05"),
			StartTime:    startTime,
			EndTime:      endTime,
			SubTaskCount: t.SubTaskCount,
			SubTaskDone:  subTaskDone,
			ScanSummary:  t.ScanSummary,

			DraftRevision:  &t.DraftRevision,
			ArchiveHistory: taskArchiveHistory(&t),
		},
	}, nil
}

type MainTaskCreateLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMainTaskCreateLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MainTaskCreateLogic {
	return &MainTaskCreateLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *MainTaskCreateLogic) validateDraftMetadata(req *types.MainTaskCreateReq) *types.BaseRespWithId {
	if failure := l.validateDraftName(req); failure != nil {
		return failure
	}
	if failure := l.validateOrgIdFormat(req.OrgId); failure != nil {
		return failure
	}
	return l.validateOrgId(req.OrgId)
}

func (l *MainTaskCreateLogic) validateDraftName(req *types.MainTaskCreateReq) *types.BaseRespWithId {
	if strings.TrimSpace(req.Name) == "" {
		return &types.BaseRespWithId{Code: 400, Msg: "任务名称不能为空"}
	}
	return nil
}

// validateOrgId 核对组织存在且启用；未指定组织或格式非法时先由 validateOrgIdFormat 拦截
func (l *MainTaskCreateLogic) validateOrgId(orgId string) *types.BaseRespWithId {
	if orgId == "" {
		return nil
	}
	org, err := l.svcCtx.OrganizationModel.FindById(l.ctx, orgId)
	if err != nil {
		return &types.BaseRespWithId{Code: 500, Msg: "无法核对组织"}
	}
	if org == nil || org.Status != model.StatusEnable {
		return &types.BaseRespWithId{Code: 400, Msg: "组织不可用"}
	}
	return nil
}

// validateOrgIdFormat 按组织 ID 字符串核对格式，不访问数据库
func (l *MainTaskCreateLogic) validateOrgIdFormat(orgId string) *types.BaseRespWithId {
	if orgId == "" {
		return nil
	}
	id, err := primitive.ObjectIDFromHex(orgId)
	if err != nil || id.IsZero() || id.Hex() != orgId {
		return &types.BaseRespWithId{Code: 400, Msg: "组织不可用"}
	}
	return nil
}

// taskConfigReservedKeys 由请求字段或调度器权威决定，客户端/模板/profile 配置不得覆盖
var taskConfigReservedKeys = map[string]bool{
	"target": true, "name": true, "orgId": true, "workers": true, "batchSize": true,
}

// overlayTaskConfig 把来源配置的扫描阶段字段合并进任务配置，剥离权威字段
func overlayTaskConfig(dst, src map[string]interface{}) {
	for k, v := range src {
		if taskConfigReservedKeys[k] || strings.HasPrefix(k, "subTask") {
			continue
		}
		dst[k] = v
	}
}

// overlayTaskConfigJSON 解析配置 JSON 后合并；无效 JSON 视为空配置（模板/profile 由管理端维护）
func overlayTaskConfigJSON(dst map[string]interface{}, raw string) {
	if raw == "" {
		return
	}
	var src map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &src); err != nil {
		return
	}
	overlayTaskConfig(dst, src)
}

func (l *MainTaskCreateLogic) MainTaskCreate(req *types.MainTaskCreateReq) (resp *types.BaseRespWithId, err error) {
	if addsBlankTag(nil, req.Tags) {
		return &types.BaseRespWithId{Code: 400, Msg: "不能新增空白标签"}, nil
	}
	// 校验目标格式
	if req.Target == "" {
		return &types.BaseRespWithId{Code: 400, Msg: "扫描目标不能为空"}, nil
	}
	// 纯输入校验先于任何 I/O：目标格式/规模、组织 ID 格式、草稿名称均不访问数据库
	if failure := l.validateOrgIdFormat(req.OrgId); failure != nil {
		return failure, nil
	}
	if validationErrors := common.ValidateTargetsPolicy(req.Target, common.PolicyFromConfig(l.svcCtx.Config.ScanPolicy)); len(validationErrors) > 0 {
		return &types.BaseRespWithId{Code: 400, Msg: common.FormatValidationErrors(validationErrors)}, nil
	}
	if req.SaveAsDraft {
		if failure := l.validateDraftName(req); failure != nil {
			return failure, nil
		}
	}
	if refusal := targetScopeRefusal(l.ctx, l.svcCtx, req.Target); refusal != "" {
		return &types.BaseRespWithId{Code: 400, Msg: refusal}, nil
	}
	// 组织归属对所有任务核对：不存在或已停用的组织不能承载新任务
	if failure := l.validateOrgId(req.OrgId); failure != nil {
		return failure, nil
	}

	taskModel := l.svcCtx.GetMainTaskModel()

	// 构建任务配置。目标/名称/组织/Worker 以请求字段为权威：客户端或模板配置中的同名字段一律剥离
	taskConfig := map[string]interface{}{}
	profileName := "自定义配置"
	if req.Config != "" {
		var directConfig map[string]interface{}
		if err := json.Unmarshal([]byte(req.Config), &directConfig); err != nil {
			return &types.BaseRespWithId{Code: 400, Msg: "扫描配置不是有效的 JSON 对象"}, nil
		}
		overlayTaskConfig(taskConfig, directConfig)
	} else if req.TemplateId != "" {
		// 从扫描配置模板获取配置
		template, err := l.svcCtx.ScanTemplateModel.FindById(l.ctx, req.TemplateId)
		if err != nil {
			l.Logger.Errorf("MainTaskCreate: find template failed: %T", err)
			return &types.BaseRespWithId{Code: 500, Msg: "查询模板失败"}, nil
		}
		if template == nil {
			return &types.BaseRespWithId{Code: 400, Msg: "扫描模板不存在"}, nil
		}
		profileName = template.Name
		overlayTaskConfigJSON(taskConfig, template.Config)
		// 增加模板使用计数
		l.svcCtx.ScanTemplateModel.IncrUseCount(l.ctx, req.TemplateId)
	} else if req.ProfileId != "" {
		// 从 profile 获取配置（兼容旧版）
		profile, err := l.svcCtx.ProfileModel.FindById(l.ctx, req.ProfileId)
		if err != nil {
			l.Logger.Errorf("MainTaskCreate: find profile failed: %T", err)
			return &types.BaseRespWithId{Code: 500, Msg: "查询任务配置失败"}, nil
		}
		if profile == nil {
			return &types.BaseRespWithId{Code: 400, Msg: "任务配置不存在"}, nil
		}
		profileName = profile.Name
		overlayTaskConfigJSON(taskConfig, profile.Config)
	}
	taskConfig["target"] = req.Target
	taskConfig["name"] = req.Name
	if req.OrgId != "" {
		taskConfig["orgId"] = req.OrgId
	}
	if len(req.Workers) > 0 {
		taskConfig["workers"] = req.Workers
	}

	// 注入自定义POC和标签映射
	taskConfig = common.InjectPocConfig(l.ctx, l.svcCtx, taskConfig, l.Logger)

	// 校验：至少启用一项扫描配置
	if !hasAnyScanPhaseEnabled(taskConfig) {
		return &types.BaseRespWithId{Code: 400, Msg: "请至少启用一项扫描配置（子域名扫描、端口扫描、端口识别、指纹识别、目录扫描、漏洞扫描、弱口令扫描或JS扫描）"}, nil
	}
	if err := common.ValidateScanPorts(taskConfig); err != nil {
		return &types.BaseRespWithId{Code: 400, Msg: err.Error()}, nil
	}

	configBytes, _ := json.Marshal(taskConfig)

	// 创建主任务
	taskId := uuid.New().String()
	task := &model.MainTask{
		TaskId:      taskId,
		Name:        req.Name,
		Target:      req.Target,
		ProfileId:   req.ProfileId,
		ProfileName: profileName,
		OrgId:       req.OrgId,
		Tags:        req.Tags,
		Config:      string(configBytes),
		Status:      model.TaskStatusCreated,
		CreatedBy:   middleware.GetUserId(l.ctx),
	}

	if err := taskModel.Insert(l.ctx, task); err != nil {
		l.Logger.Errorf("MainTaskCreate: insert failed: %T", err)
		return &types.BaseRespWithId{Code: 500, Msg: "创建任务失败"}, nil
	}
	InvalidateDashboardSummary(l.svcCtx)

	// The web form asks before starting. A draft must not enqueue work or
	// create pending target records while that confirmation is outstanding.
	if req.SaveAsDraft {
		return &types.BaseRespWithId{Code: 0, Msg: "任务草稿已保存", Id: task.Id.Hex()}, nil
	}

	// 任务创建即登记顶层目标（pending），资产空间搜索立即可见
	l.svcCtx.GetAssetTargetMetaModel().RegisterScanTargets(l.ctx, utils.SplitTargetTokens(req.Target), "pending")

	l.Logger.Infof("Task created: taskId=%s", taskId)

	// 使用 TaskBuilder 统一处理任务启动逻辑
	builder := common.NewTaskBuilder(l.ctx, l.svcCtx)
	batchCount, err := builder.BuildAndPushSubTasks(task, taskConfig)
	if err != nil {
		l.Logger.Errorf("MainTaskCreate: failed to start task %s: %v", taskId, err)
		// 注意：任务已创建但启动失败，用户可以在前端点击重试/开始
	} else {
		l.Logger.Infof("Task created and started: taskId=%s, batches=%d", taskId, batchCount)
	}

	return &types.BaseRespWithId{Code: 0, Msg: "任务创建成功", Id: task.Id.Hex()}, nil
}

type TaskProfileListLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewTaskProfileListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *TaskProfileListLogic {
	return &TaskProfileListLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *TaskProfileListLogic) TaskProfileList() (resp *types.TaskProfileListResp, err error) {
	profiles, err := l.svcCtx.ProfileModel.FindAll(l.ctx)
	if err != nil {
		return &types.TaskProfileListResp{Code: 500, Msg: "查询失败"}, nil
	}

	list := make([]types.TaskProfile, 0, len(profiles))
	for _, p := range profiles {
		if p.ManagementRestricted() {
			list = append(list, types.TaskProfile{Id: p.Id.Hex(), Name: "[redacted]", Restricted: true})
			continue
		}
		list = append(list, types.TaskProfile{
			Id:          p.Id.Hex(),
			Name:        p.Name,
			Description: p.Description,
			Config:      p.Config,
		})
	}

	return &types.TaskProfileListResp{
		Code: 0,
		Msg:  "success",
		List: list,
	}, nil
}

// TaskProfileSaveLogic
type TaskProfileSaveLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewTaskProfileSaveLogic(ctx context.Context, svcCtx *svc.ServiceContext) *TaskProfileSaveLogic {
	return &TaskProfileSaveLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *TaskProfileSaveLogic) TaskProfileSave(req *types.TaskProfileSaveReq) (resp *types.BaseResp, err error) {
	var config map[string]json.RawMessage
	if strings.TrimSpace(req.Name) == "" || json.Unmarshal([]byte(req.Config), &config) != nil || len(config) == 0 {
		return &types.BaseResp{Code: 400, Msg: "请填写名称和有效的配置对象"}, nil
	}
	profile := &model.TaskProfile{
		Name:        req.Name,
		Description: req.Description,
		Config:      req.Config,
	}
	if profile.ManagementRestricted() {
		return &types.BaseResp{Code: 400, Msg: "配置不能包含凭据或脱敏占位符"}, nil
	}

	if req.Id != "" {
		if id, err := primitive.ObjectIDFromHex(req.Id); err != nil || id.IsZero() {
			return &types.BaseResp{Code: 400, Msg: "配置编号无效"}, nil
		}
		current, err := l.svcCtx.ProfileModel.FindById(l.ctx, req.Id)
		if err != nil {
			return &types.BaseResp{Code: 500, Msg: "查询失败"}, nil
		}
		if current == nil {
			return &types.BaseResp{Code: 404, Msg: "任务配置不存在"}, nil
		}
		err = l.svcCtx.ProfileModel.Update(l.ctx, current, profile)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return &types.BaseResp{Code: 409, Msg: "任务配置受保护或已变化，请刷新后重试"}, nil
		}
		if err != nil {
			return &types.BaseResp{Code: 500, Msg: "更新失败"}, nil
		}
	} else {
		// 新增
		err = l.svcCtx.ProfileModel.Insert(l.ctx, profile)
		if err != nil {
			return &types.BaseResp{Code: 500, Msg: "创建失败"}, nil
		}
	}

	return &types.BaseResp{Code: 0, Msg: "保存成功"}, nil
}

// TaskProfileDeleteLogic
type TaskProfileDeleteLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewTaskProfileDeleteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *TaskProfileDeleteLogic {
	return &TaskProfileDeleteLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *TaskProfileDeleteLogic) TaskProfileDelete(req *types.TaskProfileDeleteReq) (resp *types.BaseResp, err error) {
	if id, err := primitive.ObjectIDFromHex(req.Id); err != nil || id.IsZero() {
		return &types.BaseResp{Code: 400, Msg: "配置编号无效"}, nil
	}
	err = l.svcCtx.ProfileModel.Delete(l.ctx, req.Id)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return &types.BaseResp{Code: 404, Msg: "任务配置不存在"}, nil
	}
	if err != nil {
		return &types.BaseResp{Code: 500, Msg: "删除失败"}, nil
	}
	return &types.BaseResp{Code: 0, Msg: "删除成功"}, nil
}

// 兼容旧客户端。删除接口只会归档，不清理主记录或任何关联数据。
type MainTaskDeleteLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMainTaskDeleteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MainTaskDeleteLogic {
	return &MainTaskDeleteLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *MainTaskDeleteLogic) MainTaskDelete(req *types.MainTaskDeleteReq) (*types.BaseResp, error) {
	return SetTaskArchive(l.ctx, l.svcCtx, []string{req.Id}, true), nil
}

type MainTaskBatchDeleteLogic = MainTaskDeleteLogic

func NewMainTaskBatchDeleteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MainTaskBatchDeleteLogic {
	return NewMainTaskDeleteLogic(ctx, svcCtx)
}

func (l *MainTaskDeleteLogic) MainTaskBatchDelete(req *types.MainTaskBatchDeleteReq) (*types.BaseResp, error) {
	return SetTaskArchive(l.ctx, l.svcCtx, req.Ids, true), nil
}

// MainTaskRetryLogic 重新执行任务
type MainTaskRetryLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMainTaskRetryLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MainTaskRetryLogic {
	return &MainTaskRetryLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *MainTaskRetryLogic) MainTaskRetry(req *types.MainTaskRetryReq) (resp *types.BaseRespWithId, err error) {
	taskModel := l.svcCtx.GetMainTaskModel()
	oldTask, err := taskModel.FindById(l.ctx, req.Id)
	if err != nil {
		l.Logger.Errorf("MainTaskRetry: find task failed, id=%s, error=%v", req.Id, err)
		return &types.BaseRespWithId{Code: 500, Msg: "查询任务失败"}, nil
	}
	if oldTask == nil {
		return &types.BaseRespWithId{Code: 400, Msg: "任务不存在"}, nil
	}
	if oldTask.Archived {
		return &types.BaseRespWithId{Code: 409, Msg: "已归档任务为只读，请先恢复"}, nil
	}
	// 重试会复制并启动一个新任务：排队中/执行中的任务必须走等待或停止，否则同一目标被并发重复扫描
	if !canRetryTask(oldTask.Status) {
		l.Logger.Infof("MainTaskRetry: rejected, id=%s status=%s", req.Id, oldTask.Status)
		return &types.BaseRespWithId{
			Code: xerr.TaskStatusError,
			Msg:  fmt.Sprintf("%s：%s 任务不能重试", xerr.GetMsg(xerr.TaskStatusError), oldTask.Status),
		}, nil
	}

	// 构建任务配置
	taskConfig := map[string]interface{}{
		"target": oldTask.Target,
	}

	// 优先使用任务自带的Config（资产管理下发的任务），否则从ProfileId获取
	if oldTask.Config != "" {
		// 任务自带配置（资产管理下发的任务）
		var savedConfig map[string]interface{}
		if err := json.Unmarshal([]byte(oldTask.Config), &savedConfig); err == nil {
			for k, v := range savedConfig {
				taskConfig[k] = v
			}
		}
	} else if oldTask.ProfileId != "" {
		// 从配置模板获取（任务管理创建的任务）
		profile, err := l.svcCtx.ProfileModel.FindById(l.ctx, oldTask.ProfileId)
		if err != nil {
			l.Logger.Errorf("MainTaskRestart: find profile failed, profileId=%s, error=%v", oldTask.ProfileId, err)
			return &types.BaseRespWithId{Code: 500, Msg: "查询任务配置失败"}, nil
		}
		if profile == nil {
			return &types.BaseRespWithId{Code: 400, Msg: "任务配置不存在"}, nil
		}
		if profile.Config != "" {
			var profileConfig map[string]interface{}
			if err := json.Unmarshal([]byte(profile.Config), &profileConfig); err == nil {
				for k, v := range profileConfig {
					taskConfig[k] = v
				}
			}
		}
	} else {
		return &types.BaseRespWithId{Code: 400, Msg: "任务配置不存在"}, nil
	}

	// 注入自定义POC和标签映射
	taskConfig = common.InjectPocConfig(l.ctx, l.svcCtx, taskConfig, l.Logger)
	configBytes, _ := json.Marshal(taskConfig)

	// 创建新任务（而不是复用旧任务）
	newTaskId := uuid.New().String()
	newTask := &model.MainTask{
		TaskId:      newTaskId,
		Name:        oldTask.Name + " (重试)",
		Target:      oldTask.Target,
		ProfileId:   oldTask.ProfileId,
		ProfileName: oldTask.ProfileName,
		OrgId:       oldTask.OrgId,
		Tags:        oldTask.Tags,
		Config:      string(configBytes),
		Status:      model.TaskStatusCreated, // 设置初始状态
		CreatedBy:   middleware.GetUserId(l.ctx),
	}

	if err := taskModel.Insert(l.ctx, newTask); err != nil {
		l.Logger.Errorf("MainTaskRetry: insert new task failed, error=%v", err)
		return &types.BaseRespWithId{Code: 500, Msg: "创建新任务失败"}, nil
	}
	InvalidateDashboardSummary(l.svcCtx)

	// 使用 TaskBuilder 统一处理任务启动逻辑
	builder := common.NewTaskBuilder(l.ctx, l.svcCtx)
	batchCount, err := builder.BuildAndPushSubTasks(newTask, taskConfig)
	if err != nil {
		l.Logger.Errorf("MainTaskRetry: failed to start task %s: %v", newTaskId, err)
	} else {
		l.Logger.Infof("MainTaskRetry: task %s started with %d batches", newTaskId, batchCount)
	}

	return retryTaskResponse(newTask.Id.Hex(), err), nil
}

func retryTaskResponse(id string, startErr error) *types.BaseRespWithId {
	if startErr != nil {
		return &types.BaseRespWithId{Code: 500, Msg: "新任务已创建，启动结果未确认，请查看新任务详情", Id: id}
	}
	return &types.BaseRespWithId{Code: 0, Msg: "新任务已创建，已提交启动请求", Id: id}
}

// canRetryTask 仅终态任务或尚未启动的任务可重试；未知状态一律拒绝
func canRetryTask(status string) bool {
	return status == model.TaskStatusCreated || model.IsTerminalTaskStatus(status)
}

// MainTaskStartLogic 启动任务
type MainTaskStartLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMainTaskStartLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MainTaskStartLogic {
	return &MainTaskStartLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *MainTaskStartLogic) MainTaskStart(req *types.MainTaskControlReq) (resp *types.BaseResp, err error) {
	l.Logger.Infof("[MainTaskStart] ========== START ==========")
	l.Logger.Infof("[MainTaskStart] id=%s", req.Id)

	taskModel := l.svcCtx.GetMainTaskModel()
	task, err := taskModel.FindById(l.ctx, req.Id)
	if err != nil {
		l.Logger.Errorf("MainTaskStart: find task failed, id=%s, error=%v", req.Id, err)
		return &types.BaseResp{Code: 500, Msg: "查询任务失败"}, nil
	}
	if task == nil {
		l.Logger.Errorf("MainTaskStart: task not found, id=%s", req.Id)
		return &types.BaseResp{Code: 400, Msg: "任务不存在"}, nil
	}

	l.Logger.Infof("MainTaskStart: found task, id=%s, taskId=%s, currentStatus='%s'", req.Id, task.TaskId, task.Status)

	// 检查状态：只有CREATED状态或空状态可以启动
	if task.Status != model.TaskStatusCreated && task.Status != "" {
		return &types.BaseResp{Code: 400, Msg: "只有待启动状态的任务可以启动，当前状态: " + task.Status}, nil
	}

	// 解析任务配置获取目标
	var taskConfig map[string]interface{}
	if err := json.Unmarshal([]byte(task.Config), &taskConfig); err != nil {
		return &types.BaseResp{Code: 500, Msg: "解析任务配置失败"}, nil
	}
	if !hasAnyScanPhaseEnabled(taskConfig) {
		return &types.BaseResp{Code: 400, Msg: "草稿没有启用任何扫描配置，无法启动"}, nil
	}

	// Debug: 打印配置中的orgId
	if orgId, ok := taskConfig["orgId"].(string); ok && orgId != "" {
		l.Logger.Infof("MainTaskStart: orgId in config = %s", orgId)
	} else {
		l.Logger.Infof("MainTaskStart: orgId not found in config")
	}

	// 使用 TaskBuilder 统一处理任务启动逻辑
	builder := common.NewTaskBuilder(l.ctx, l.svcCtx)
	batchCount, err := builder.BuildAndPushSubTasks(task, taskConfig)
	if err != nil {
		l.Logger.Errorf("MainTaskStart: failed to start task %s: %v", task.TaskId, err)
		return &types.BaseResp{Code: 500, Msg: "启动结果未确认。任务可能已排队，请勿重复提交。"}, nil
	}

	// 构建响应消息
	message := fmt.Sprintf("任务已启动，共拆分为 %d 个分片", batchCount)
	return &types.BaseResp{Code: 0, Msg: message}, nil
}

// MainTaskPauseLogic 暂停任务
type MainTaskPauseLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMainTaskPauseLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MainTaskPauseLogic {
	return &MainTaskPauseLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *MainTaskPauseLogic) MainTaskPause(req *types.MainTaskControlReq) (resp *types.BaseResp, err error) {
	l.Logger.Infof("MainTaskPause: received request, id=%s", req.Id)

	taskModel := l.svcCtx.GetMainTaskModel()
	task, err := taskModel.FindById(l.ctx, req.Id)
	if err != nil {
		l.Logger.Errorf("MainTaskPause: find task failed, id=%s, error=%v", req.Id, err)
		return &types.BaseResp{Code: 500, Msg: "查询任务失败"}, nil
	}
	if task == nil {
		l.Logger.Errorf("MainTaskPause: task not found, id=%s", req.Id)
		return &types.BaseResp{Code: 400, Msg: "任务不存在"}, nil
	}

	l.Logger.Infof("MainTaskPause: found task, id=%s, taskId=%s, status='%s', progress=%d, subTaskCount=%d, subTaskDone=%d",
		req.Id, task.TaskId, task.Status, task.Progress, task.SubTaskCount, task.SubTaskDone)

	// Pause requires an already-claimed durable dispatch. A CREATED task has no
	// immutable executor manifest or generation to resume, so it must be started
	// rather than transitioned into an unrecoverable PAUSED state.
	if task.Status == model.TaskStatusCreated || task.Status == "" || task.DispatchGeneration == "" {
		return &types.BaseResp{Code: 400, Msg: "任务尚未启动，无法暂停"}, nil
	}
	canPause := task.Status == model.TaskStatusPending || task.Status == model.TaskStatusStarted
	if !canPause {
		if task.Status == model.TaskStatusPaused {
			return &types.BaseResp{Code: 400, Msg: "任务已经处于暂停状态"}, nil
		}
		return &types.BaseResp{Code: 400, Msg: "当前状态不可暂停: " + task.Status}, nil
	}

	intent := model.TaskControlIntent{
		IntentID:           uuid.NewString(),
		Action:             model.TaskControlActionPause,
		DispatchGeneration: task.DispatchGeneration,
		CreatedTime:        time.Now().UTC().Truncate(time.Millisecond),
	}
	committed, err := taskModel.CommitControlIntent(l.ctx, req.Id, task.DispatchGeneration,
		[]string{task.Status}, model.TaskStatusPaused, intent, nil)
	if err != nil {
		if errors.Is(err, model.ErrTaskDispatchConflict) {
			return &types.BaseResp{Code: 409, Msg: "任务状态或执行批次已发生变化"}, nil
		}
		return &types.BaseResp{Code: 500, Msg: "更新任务状态失败"}, nil
	}

	// Redis is a latency optimization after the durable CAS. A bounded,
	// request-independent pass publishes every exact canonical child and the
	// periodic reconciler repairs any failure.
	ReconcileControlIntentSoon(l.svcCtx, committed.Id.Hex())
	l.Logger.Infof("Task pause intent persisted: taskId=%s generation=%s intentId=%s",
		committed.TaskId, committed.DispatchGeneration, committed.ControlIntent.IntentID)
	return &types.BaseResp{Code: 0, Msg: "任务已暂停"}, nil
}

// MainTaskResumeLogic 继续任务
type MainTaskResumeLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMainTaskResumeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MainTaskResumeLogic {
	return &MainTaskResumeLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *MainTaskResumeLogic) MainTaskResume(req *types.MainTaskControlReq) (resp *types.BaseResp, err error) {
	l.Logger.Infof("MainTaskResume: id=%s", req.Id)

	taskModel := l.svcCtx.GetMainTaskModel()
	task, err := taskModel.FindById(l.ctx, req.Id)
	if err != nil {
		l.Logger.Errorf("MainTaskResume: find task failed, id=%s, error=%v", req.Id, err)
		return &types.BaseResp{Code: 500, Msg: "查询任务失败"}, nil
	}
	if task == nil {
		return &types.BaseResp{Code: 400, Msg: "任务不存在"}, nil
	}
	if task.Status != model.TaskStatusPaused {
		return &types.BaseResp{Code: 400, Msg: "只有已暂停的任务可以继续"}, nil
	}
	previousGeneration := task.DispatchGeneration
	var pauseIntent *model.TaskControlIntent
	if task.ControlIntent != nil {
		intentCopy := *task.ControlIntent
		if !intentCopy.IsValid() || intentCopy.Action != model.TaskControlActionPause ||
			intentCopy.DispatchGeneration != previousGeneration {
			return &types.BaseResp{Code: 409, Msg: "暂停控制意图已发生变化"}, nil
		}
		pauseIntent = &intentCopy
	}

	// Preparation is read-only. Any model/cache/config failure leaves PAUSED and
	// all control keys intact, so the same request can be retried safely.
	schedTasks, subTaskIDs, err := prepareResumeTaskPlan(l.ctx, l.svcCtx, task)
	if err != nil {
		l.Logger.Errorf("MainTaskResume: prepare resume plan failed: %v", err)
		return &types.BaseResp{Code: 409, Msg: "无法安全恢复任务: " + err.Error()}, nil
	}
	quiescent, err := l.svcCtx.Scheduler.IsTaskBatchQuiescent(l.ctx, subTaskIDs)
	if err != nil {
		l.Logger.Errorf("MainTaskResume: quiescence check failed: %v", err)
		return &types.BaseResp{Code: 500, Msg: "检查暂停提交状态失败"}, nil
	}
	if !quiescent {
		return &types.BaseResp{Code: 409, Msg: "任务仍在提交暂停快照，请稍后重试"}, nil
	}
	pauseControls := make([]scheduler.TaskControlEnvelope, 0, len(subTaskIDs))
	if pauseIntent != nil {
		for _, childID := range subTaskIDs {
			pauseControls = append(pauseControls, scheduler.TaskControlEnvelope{
				IntentID:           pauseIntent.IntentID,
				MainTaskID:         task.Id.Hex(),
				TaskID:             childID,
				Action:             scheduler.TaskControlActionPause,
				DispatchGeneration: previousGeneration,
				Timestamp:          pauseIntent.CreatedTime,
			})
		}
	}
	dispatchGeneration := uuid.NewString()
	dispatchTime := model.NextDispatchCreateTime(task.DispatchCreateTime)
	stableCreateTime := dispatchTime.Local().Format("2006-01-02 15:04:05")
	definitions := make([]model.ExecutorTask, 0, len(schedTasks))
	for _, schedTask := range schedTasks {
		schedTask.CreateTime = stableCreateTime
		schedTask.DispatchGeneration = dispatchGeneration
		definitions = append(definitions, model.ExecutorTask{
			TaskId:             schedTask.TaskId,
			MainTaskId:         task.Id.Hex(),
			TaskName:           schedTask.TaskName,
			Config:             schedTask.Config,
			Priority:           schedTask.Priority,
			DispatchGeneration: dispatchGeneration,
		})
	}
	if err := model.NewTaskDispatchManifestModel(l.svcCtx.MongoDB).Persist(
		l.ctx, task.Id.Hex(), dispatchGeneration, model.DispatchIntentResume, dispatchTime, definitions,
	); err != nil {
		l.Logger.Errorf("MainTaskResume: persist immutable resume manifest failed: %v", err)
		return &types.BaseResp{Code: 500, Msg: "持久化恢复批次失败"}, nil
	}

	// The new generation and retirement of the exact old PAUSE intent share one
	// Mongo CAS. An absent intent is allowed only when reconciliation already
	// acknowledged it; a racing STOP changes the status/intent and wins.
	claimed, err := taskModel.ClaimResumeDispatch(l.ctx, task.Id.Hex(), previousGeneration,
		dispatchGeneration, pauseIntent, bson.M{"dispatch_create_time": dispatchTime})
	if err != nil {
		l.Logger.Errorf("MainTaskResume: durable dispatch claim failed: %v", err)
		return &types.BaseResp{Code: 409, Msg: "任务状态已发生变化"}, nil
	}
	task.DispatchGeneration = claimed.DispatchGeneration
	task.DispatchIntent = claimed.DispatchIntent
	task.DispatchCreateTime = claimed.DispatchCreateTime
	task.Status = claimed.Status

	if err := l.svcCtx.GetExecutorTaskModel().ActivateDispatchDefinitions(
		l.ctx, task.Id.Hex(), dispatchGeneration, dispatchTime, definitions,
	); err != nil {
		l.Logger.Errorf("MainTaskResume: activate exact resume dispatch failed: %v", err)
		return &types.BaseResp{Code: 500, Msg: "恢复批次已认领，后台将安全重试"}, nil
	}

	markerKey := fmt.Sprintf("cscan:task:resume:%s:%s", task.Id.Hex(), dispatchGeneration)
	if err := l.svcCtx.Scheduler.ResumeTaskBatch(l.ctx, schedTasks, pauseControls, markerKey); err != nil {
		l.Logger.Errorf("MainTaskResume: atomic queue commit failed: %v", err)
		if errors.Is(err, scheduler.ErrTaskAlreadyProcessing) || errors.Is(err, scheduler.ErrTaskOperationBusy) {
			return &types.BaseResp{Code: 409, Msg: "任务仍有活动执行或提交操作；后台将安全重试"}, nil
		}
		return &types.BaseResp{Code: 500, Msg: "任务发布结果不确定，后台将安全重试"}, nil
	}

	l.Logger.Infof("MainTaskResume: task resumed successfully, taskId=%s, generation=%s, subTasks=%d", task.TaskId, dispatchGeneration, len(schedTasks))
	return &types.BaseResp{Code: 0, Msg: "任务已继续"}, nil
}

// MainTaskStopLogic 停止任务
type MainTaskStopLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMainTaskStopLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MainTaskStopLogic {
	return &MainTaskStopLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *MainTaskStopLogic) MainTaskStop(req *types.MainTaskControlReq) (resp *types.BaseResp, err error) {
	taskModel := l.svcCtx.GetMainTaskModel()
	task, err := taskModel.FindById(l.ctx, req.Id)
	if err != nil {
		l.Logger.Errorf("MainTaskStop: find task failed, id=%s, error=%v", req.Id, err)
		return &types.BaseResp{Code: 500, Msg: "查询任务失败"}, nil
	}
	if task == nil {
		return &types.BaseResp{Code: 400, Msg: "任务不存在"}, nil
	}

	// 检查状态：STARTED, PAUSED, PENDING, CREATED 或空状态可以停止
	canStop := task.Status == model.TaskStatusStarted ||
		task.Status == model.TaskStatusPaused ||
		task.Status == model.TaskStatusPending ||
		task.Status == model.TaskStatusCreated ||
		task.Status == ""
	if !canStop {
		return &types.BaseResp{Code: 400, Msg: "当前状态不可停止"}, nil
	}

	now := time.Now().UTC()
	fields := bson.M{
		"result":   "任务已手动停止",
		"end_time": now,
	}
	// A never-dispatched task has no workers or generation to notify, so status
	// alone is the durable result and no control intent is created.
	if task.Status == model.TaskStatusCreated || task.Status == "" || task.DispatchGeneration == "" {
		transitioned, err := taskModel.TransitionDispatchStatus(l.ctx, req.Id, task.DispatchGeneration,
			[]string{task.Status}, model.TaskStatusStopped, fields)
		if err != nil {
			return &types.BaseResp{Code: 500, Msg: "更新任务状态失败"}, nil
		}
		if !transitioned {
			return &types.BaseResp{Code: 409, Msg: "任务状态或执行批次已发生变化"}, nil
		}
		return &types.BaseResp{Code: 0, Msg: "任务已停止"}, nil
	}

	intent := model.TaskControlIntent{
		IntentID:           uuid.NewString(),
		Action:             model.TaskControlActionStop,
		DispatchGeneration: task.DispatchGeneration,
		CreatedTime:        now.Truncate(time.Millisecond),
	}
	committed, err := taskModel.CommitControlIntent(l.ctx, req.Id, task.DispatchGeneration,
		[]string{model.TaskStatusPending, model.TaskStatusStarted, model.TaskStatusPaused},
		model.TaskStatusStopped, intent, fields)
	if err != nil {
		if errors.Is(err, model.ErrTaskDispatchConflict) {
			return &types.BaseResp{Code: 409, Msg: "任务状态或执行批次已发生变化"}, nil
		}
		return &types.BaseResp{Code: 500, Msg: "更新任务状态失败"}, nil
	}

	ReconcileControlIntentSoon(l.svcCtx, committed.Id.Hex())
	l.Logger.Infof("Task stop intent persisted: taskId=%s generation=%s intentId=%s",
		committed.TaskId, committed.DispatchGeneration, committed.ControlIntent.IntentID)
	return &types.BaseResp{Code: 0, Msg: "任务已停止"}, nil
}

// TaskStatLogic 任务统计逻辑
type TaskStatLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewTaskStatLogic(ctx context.Context, svcCtx *svc.ServiceContext) *TaskStatLogic {
	return &TaskStatLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *TaskStatLogic) TaskStat() (*types.TaskStatResp, error) {
	var data types.DashboardSummaryResp
	NewDashboardSummaryLogic(l.ctx, l.svcCtx).fillTaskSummary(&data, time.Now())
	return &types.TaskStatResp{
		Code: 0, Msg: "success", Unavailable: data.Unavailable,
		Total: data.TaskTotal, Completed: data.TaskCompleted, Partial: data.TaskPartial,
		Running: data.TaskRunning, Failed: data.TaskFailed, Pending: data.TaskPending,
		Paused: data.TaskPaused, Stopped: data.TaskStopped, Revoked: data.TaskRevoked, Unverified: data.TaskUnverified,
		TrendDays: data.TaskTrendDays, TrendCompleted: data.TaskTrendCompleted,
		TrendPartial: data.TaskTrendPartial, TrendFailed: data.TaskTrendFailed,
	}, nil
}

// MainTaskUpdateLogic 更新任务逻辑
type MainTaskUpdateLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewMainTaskUpdateLogic(ctx context.Context, svcCtx *svc.ServiceContext) *MainTaskUpdateLogic {
	return &MainTaskUpdateLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// 旧草稿里的空白标签允许保留或移除。新增的标签必须含有可见内容。
func addsBlankTag(stored, next []string) bool {
	if len(next) == 0 {
		return false
	}
	remaining := make(map[string]int)
	for _, tag := range stored {
		if strings.TrimSpace(tag) == "" {
			remaining[tag]++
		}
	}
	for _, tag := range next {
		if strings.TrimSpace(tag) == "" {
			if remaining[tag] == 0 {
				return true
			}
			remaining[tag]--
		}
	}
	return false
}

func (l *MainTaskUpdateLogic) MainTaskUpdate(req *types.MainTaskUpdateReq) (resp *types.BaseResp, err error) {
	// 旧文档的首次修订号明确为 0，缺少修订号的请求不能借用数据库中的当前值。
	if req.DraftRevision == nil || *req.DraftRevision < 0 || *req.DraftRevision == math.MaxInt64 {
		return &types.BaseResp{Code: 409, Msg: "缺少有效的草稿版本，请刷新后重新核对"}, nil
	}
	if id, err := primitive.ObjectIDFromHex(req.Id); err != nil || id.IsZero() {
		return &types.BaseResp{Code: 400, Msg: "任务编号格式错误"}, nil
	}
	// 旧客户端可能用空字符串表示不改名。显式提交的名称不能只有空白。
	name := strings.TrimSpace(req.Name)
	if req.Name != "" && name == "" {
		return &types.BaseResp{Code: 400, Msg: "任务名称不能只包含空白字符"}, nil
	}
	taskModel := l.svcCtx.GetMainTaskModel()

	// 如果更新了目标，校验目标格式
	if req.Target != "" {
		if validationErrors := common.ValidateTargetsPolicy(req.Target, common.PolicyFromConfig(l.svcCtx.Config.ScanPolicy)); len(validationErrors) > 0 {
			return &types.BaseResp{Code: 400, Msg: common.FormatValidationErrors(validationErrors)}, nil
		}
		if refusal := targetScopeRefusal(l.ctx, l.svcCtx, req.Target); refusal != "" {
			return &types.BaseResp{Code: 400, Msg: refusal}, nil
		}
	}

	// 获取任务
	task, err := taskModel.FindById(l.ctx, req.Id)
	if err != nil {
		l.Logger.Errorf("MainTaskUpdate: find task failed: %T", err)
		return &types.BaseResp{Code: 500, Msg: "查询任务失败"}, nil
	}
	if task == nil {
		l.Logger.Error("MainTaskUpdate: task not found")
		return &types.BaseResp{Code: 40001, Msg: "任务不存在"}, nil
	}

	// 只接受明确记录为草稿且未归档的任务，不能用展示层的推断状态判断。
	if task.Archived || task.Status != model.TaskStatusCreated {
		l.Logger.Info("MainTaskUpdate: task status not allowed")
		return &types.BaseResp{Code: 409, Msg: "仅可编辑未归档的任务草稿，请刷新后核对"}, nil
	}
	if *req.DraftRevision != task.DraftRevision {
		return &types.BaseResp{Code: 409, Msg: "草稿已被修改，本次更改未保存，请刷新后核对"}, nil
	}

	if addsBlankTag(task.Tags, req.Tags) {
		return &types.BaseResp{Code: 400, Msg: "不能新增空白标签"}, nil
	}

	// 构建更新字段
	update := bson.M{}

	if name != "" {
		update["name"] = name
	}

	if req.Target != "" {
		update["target"] = req.Target
	}

	if req.Tags != nil {
		update["tags"] = req.Tags
	}

	if req.ProfileId != "" {
		// 验证配置是否存在
		profile, err := l.svcCtx.ProfileModel.FindById(l.ctx, req.ProfileId)
		if err != nil {
			l.Logger.Errorf("MainTaskUpdate: find profile failed: %T", err)
			return &types.BaseResp{Code: 500, Msg: "查询任务配置失败"}, nil
		}
		if profile == nil {
			return &types.BaseResp{Code: 400, Msg: "任务配置不存在"}, nil
		}
		update["profile_id"] = req.ProfileId
		update["profile_name"] = profile.Name

		// 以已存草稿配置为底，只覆盖目标与 profile 的扫描阶段字段：
		// 组织、Worker 等任务级字段不能因切换配置而丢失
		taskConfig := map[string]interface{}{}
		if err := json.Unmarshal([]byte(task.Config), &taskConfig); err != nil || taskConfig == nil {
			taskConfig = map[string]interface{}{}
		}
		overlayTaskConfigJSON(taskConfig, profile.Config)
		if req.Target != "" {
			taskConfig["target"] = req.Target
		}
		if _, exists := taskConfig["target"]; !exists {
			taskConfig["target"] = task.Target
		}
		// 注入自定义POC和标签映射
		taskConfig = common.InjectPocConfig(l.ctx, l.svcCtx, taskConfig, l.Logger)
		configBytes, _ := json.Marshal(taskConfig)
		update["config"] = string(configBytes)
	} else if req.Target != "" {
		// 只修改草稿快照中的范围。保留模板生成时的配置、未知字段和原始数字精度。
		var taskConfig map[string]json.RawMessage
		if err := json.Unmarshal([]byte(task.Config), &taskConfig); err != nil || taskConfig == nil {
			return &types.BaseResp{Code: 400, Msg: "原草稿配置无效，无法更新范围，本次修改未保存"}, nil
		}
		taskConfig["target"], err = json.Marshal(req.Target)
		if err != nil {
			return &types.BaseResp{Code: 400, Msg: "无法保存草稿范围"}, nil
		}
		configBytes, err := json.Marshal(taskConfig)
		if err != nil {
			return &types.BaseResp{Code: 500, Msg: "无法保存草稿配置"}, nil
		}
		update["config"] = string(configBytes)
	}

	if len(update) == 0 {
		return &types.BaseResp{Code: 400, Msg: "没有需要更新的字段"}, nil
	}

	matched, err := taskModel.UpdateDraft(l.ctx, task.Id, *req.DraftRevision, update)
	if err != nil {
		l.Logger.Errorf("MainTaskUpdate: update failed: %T", err)
		return &types.BaseResp{Code: 500, Msg: "更新任务失败"}, nil
	}
	if !matched {
		return &types.BaseResp{Code: 409, Msg: "草稿内容、任务状态或归档信息已变更，本次更改未保存，请刷新后核对"}, nil
	}

	l.Logger.Info("MainTaskUpdate: task updated")
	return &types.BaseResp{Code: 0, Msg: "任务更新成功"}, nil
}

// GetTaskLogsLogic 获取任务日志逻辑
type GetTaskLogsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewGetTaskLogsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetTaskLogsLogic {
	return &GetTaskLogsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *GetTaskLogsLogic) GetTaskLogs(req *types.GetTaskLogsReq) (resp *types.GetTaskLogsResp, err error) {
	if req.TaskId == "" {
		return &types.GetTaskLogsResp{Code: 400, Msg: "任务ID不能为空", List: []types.TaskLogEntry{}}, nil
	}

	// 校验任务存在且当前用户有权限访问
	taskModel := l.svcCtx.GetMainTaskModel()
	task, taskErr := taskModel.FindByTaskId(l.ctx, req.TaskId)
	if taskErr != nil {
		l.Logger.Errorf("[GetTaskLogs] task lookup failed")
		return &types.GetTaskLogsResp{Code: 500, Msg: "查询任务失败", List: []types.TaskLogEntry{}}, nil
	}
	if task == nil {
		return &types.GetTaskLogsResp{Code: 404, Msg: "任务不存在", List: []types.TaskLogEntry{}}, nil
	}
	// 旧记录无法确认创建人时，仅管理员可以读取日志。
	currentUserId := middleware.GetUserId(l.ctx)
	currentRole := middleware.GetRole(l.ctx)
	if !l.svcCtx.IsAdminRole(l.ctx, currentRole) && (strings.TrimSpace(task.CreatedBy) == "" || task.CreatedBy != currentUserId) {
		return &types.GetTaskLogsResp{Code: 403, Msg: "无权访问该任务日志", List: []types.TaskLogEntry{}}, nil
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 10000 {
		limit = 10000
	}

	if l.svcCtx.WorkerLogReader == nil {
		return &types.GetTaskLogsResp{Code: 503, Msg: "日志读取器未初始化", List: []types.TaskLogEntry{}}, nil
	}

	query := model.TaskLogQuery{
		TaskID: req.TaskId, Search: req.Search, Level: req.Level, Worker: req.Worker,
		Page: req.Page, Limit: limit, IncludeDebug: req.IncludeDebug,
		AfterSeq: req.Cursor, AfterTime: req.AfterTime, AfterID: req.AfterID,
	}
	if !query.ValidCursor() {
		return &types.GetTaskLogsResp{Code: 400, Msg: "日志时间或游标无效", List: []types.TaskLogEntry{}}, nil
	}
	entries, total, readErr := l.svcCtx.WorkerLogReader.ReadTaskLogPage(l.ctx, query)
	if readErr != nil {
		l.Logger.Errorf("[GetTaskLogs] log read failed")
		return &types.GetTaskLogsResp{Code: 500, Msg: "读取日志失败", List: []types.TaskLogEntry{}}, nil
	}

	result := make([]types.TaskLogEntry, 0, len(entries))
	// An empty incremental page must not move the client back to the beginning.
	nextCursor, nextTime, nextID := req.Cursor, req.AfterTime, req.AfterID
	if len(entries) > 0 {
		last := entries[len(entries)-1]
		nextTime, nextID = last.Ts, last.ID
		nextCursor = last.Seq
	}
	for _, e := range entries {
		result = append(result, types.TaskLogEntry{
			Timestamp:  e.Ts,
			Level:      e.Level,
			WorkerName: e.Worker,
			TaskId:     e.TaskId,
			Message:    e.Msg,
		})
	}

	return &types.GetTaskLogsResp{Code: 0, Msg: "success", List: result, Total: total, NextTime: nextTime, NextID: nextID, NextCursor: nextCursor}, nil
}

// getMainTaskIdFromLog 从日志中的taskId提取主任务ID
func getMainTaskIdFromLog(taskId string) string {
	// 查找最后一个 "-" 后面是否是数字
	lastDash := strings.LastIndex(taskId, "-")
	if lastDash > 0 && lastDash < len(taskId)-1 {
		suffix := taskId[lastDash+1:]
		// 检查后缀是否全是数字
		isNumber := true
		for _, c := range suffix {
			if c < '0' || c > '9' {
				isNumber = false
				break
			}
		}
		if isNumber {
			return taskId[:lastDash]
		}
	}
	return taskId
}
