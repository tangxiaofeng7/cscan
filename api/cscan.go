package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"cscan/api/internal/config"
	"cscan/api/internal/handler"
	"cscan/api/internal/handler/task"
	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/internal/onlineapi"
	"cscan/pkg"

	"cscan/internal/scheduler"
	"cscan/pkg/utils"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
)

var configFile = flag.String("f", "etc/cscan.yaml", "the config file")

func main() {
	flag.Parse()

	var c config.Config

	conf.MustLoad(*configFile, &c)

	// H-13 修复：必须在任何 logx 调用之前初始化 logger，否则日志可能丢失或格式错误
	logx.MustSetup(c.Log)
	logx.DisableStat()

	// 安装日志过滤器：抑制 Worker 高频轮询接口的 access log
	// Worker 空闲时会每秒多次轮询 /api/v1/worker/task/check 和 /api/v1/worker/heartbeat，
	// 产生大量无意义的 [HTTP] access log，污染日志文件。
	// 通过包装 logx.Writer，过滤掉这些高频路径的正常 Info 级别日志（错误日志保留）。
	originalWriter := logx.Reset()
	filteredWriter := pkg.NewFilteredLogWriter(originalWriter, []string{
		"/api/v1/worker/task/check",
		"/api/v1/worker/heartbeat",
		"/api/v1/worker/task/control",
	})
	logx.SetWriter(filteredWriter)

	// 从环境变量加载 JWT secret（优先级高于配置文件）
	c.LoadSecretFromEnv()
	if c.Auth.AccessSecret == "" {
		// 开发模式豁免：以下任一条件成立时，允许使用随机 secret，方便本地调试：
		//   1) 显式声明 CSCAN_DEV=1
		//   2) 配置文件 Mode: dev
		//   3) 通过 `go run` 启动（本地开发最常见方式，自动豁免，无需手动设置环境变量）
		// 生产环境（Docker 镜像内以编译二进制运行，且已注入 CSCAN_JWT_SECRET）不满足上述条件，
		// 若未配置 secret 则拒绝启动——历史事故表明，随机 secret 会导致 API 重启后所有 token 失效，
		// 且每次重启 secret 不同，多副本部署时 token 互相不认。
		if isLocalDev(c) {
			c.Auth.AccessSecret = uuid.New().String()
			logx.Info("WARNING: running in DEV mode, using auto-generated JWT secret (NOT suitable for production)")
		} else {
			logx.Error("JWT secret not configured. Set CSCAN_JWT_SECRET environment variable.")
			logx.Error("For local development, either set CSCAN_DEV=1, set Mode: dev, or run via `go run` to allow auto-generated secret.")
			os.Exit(1)
		}
	}

	fmt.Println(`
   ______ _____  ______          _   _ 
  / ____/ ____|/ __ \ \        / / | \ | |
 | |   | (___ | |  | \ \  /\  / /|  \| |
 | |    \___ \| |  | |\ \/  \/ / | .  |
 | |________) | |__| | \  /\  /  | |\  |
  \_____|_____/ \____/   \/  \/   |_| \_| 
                                         `)
	fmt.Println("---------------------------------------------------------")
	logx.Info("CScan API Service Starting")
	logx.Infof("Config loaded from: %s", *configFile)
	fmt.Println("---------------------------------------------------------")
	// 创建服务上下文
	svcCtx, err := svc.NewServiceContext(c)
	if err != nil {
		logx.Error("Failed to initialize service")
		os.Exit(1)
	}
	defer svcCtx.Close()

	// 创建HTTP服务器
	server, err := handler.NewHTTPServer(c.RestConf)
	if err != nil {
		svcCtx.Close()
		logx.Must(err)
	}
	defer server.Stop()

	closeRoutes := handler.RegisterHandlers(server, svcCtx)
	defer closeRoutes()

	// 创建任务调度器服务（复用svcCtx中已有的Scheduler实例，避免创建重复实例）
	schedulerSvc := scheduler.NewSchedulerService(svcCtx.Scheduler, svcCtx.RedisClient, svcCtx.SyncMethods, &cronTaskSourceAdapter{model: svcCtx.CronTaskModel})
	go schedulerSvc.Start()

	// 启动定时任务执行消息订阅
	go startCronExecuteSubscriber(svcCtx, schedulerSvc.GetScheduler())

	// Repair durable PAUSE/STOP delivery independently of request lifetime.
	go startControlIntentReconciliation(svcCtx)

	// 启动孤儿任务恢复后台任务（每 5 分钟检查一次）
	go startOrphanedTaskRecovery(svcCtx)

	logx.Infof("CScan API is running at: %s:%d", c.Host, c.Port)
	logx.Infof("Environment: %s | LogLevel: %s", c.Mode, c.Log.Level)
	server.Start()
}

// CronTaskType 定时任务类型
const (
	CronTaskTypeScan        = "scan"         // 资产扫描任务
	CronTaskTypeSpaceEngine = "space_engine" // 空间引擎拉取任务
)

// CronExecuteMessage 定时任务执行消息（统一格式，兼容资产扫描与空间引擎拉取）
type CronExecuteMessage struct {
	// 通用字段
	TaskType   string `json:"taskType"`   // 任务类型：scan / space_engine
	CronTaskId string `json:"cronTaskId"` // 定时任务ID
	TaskName   string `json:"taskName"`   // 任务名称
	RunId      string `json:"runId"`      // 一次触发的唯一标识：订阅端在多实例间去重

	// 资产扫描任务字段（taskType=scan）
	Target string `json:"target"`
	Config string `json:"config"`

	TargetMode          string   `json:"targetMode"` // manual / asset
	AssetIds            []string `json:"assetIds"`
	OrgId               string   `json:"orgId,omitempty"`
	EnableSubdomainPull bool     `json:"enableSubdomainPull"` // 是否启用子域名拉取
	ConfigSource        string   `json:"configSource"`        // 配置来源：default / template / custom
	TemplateId          string   `json:"templateId"`          // 模板ID（configSource=template 时使用）

	// 空间引擎拉取任务字段（taskType=space_engine）
	Platform   string `json:"platform"`   // 平台：fofa/hunter/quake
	Query      string `json:"query"`      // 查询语句
	MaxResults int    `json:"maxResults"` // 最大结果数
}

// startCronExecuteSubscriber 启动定时任务执行消息订阅（含自动重连）。
// 订阅两个频道：
//   - "cscan:cron:execute_scan"  -> 资产扫描任务，调用 createAndPushCronTask
//   - "cscan:cron:execute_space" -> 空间引擎拉取任务，调用 createAndPushSpaceEngineTask
func startCronExecuteSubscriber(svcCtx *svc.ServiceContext, sched *scheduler.Scheduler) {
	ctx := context.Background()
	retryDelay := 5 * time.Second
	maxRetryDelay := 60 * time.Second
	// 空间引擎并发限制（最多同时 5 个，防止内存和 API 配额耗尽）
	spaceEngineSem := make(chan struct{}, 5)

	for {
		pubsub := svcCtx.RedisClient.Subscribe(ctx, "cscan:cron:execute_scan", "cscan:cron:execute_space")

		logx.Info("Cron execute subscriber started (channels: execute_scan, execute_space)")

		ch := pubsub.Channel()
		for msg := range ch {
			// 成功接收消息说明连接正常，重置退避延迟
			retryDelay = 5 * time.Second

			var execMsg CronExecuteMessage
			if err := json.Unmarshal([]byte(msg.Payload), &execMsg); err != nil {
				logx.Errorf("Failed to parse cron execute message: %v", err)
				continue
			}
			// 执行频道为广播：每个 API 实例都会收到同一条消息，仅第一个抢占到 runId 的实例处理
			if !claimCronExecution(ctx, svcCtx.RedisClient, execMsg.RunId) {
				continue
			}

			// 修复 M-19：空间引擎任务包含长时间分页拉取（可能数分钟），必须在独立 goroutine 中执行，
			// 否则会阻塞 Pub/Sub 消费循环，期间其他消息无法消费，Pub/Sub 断连或缓冲溢出会丢任务。
			// 普通扫描任务本身只做入队（快速完成），可直接执行。
			msgCopy := execMsg // 闭包捕获副本
			switch msg.Channel {
			case "cscan:cron:execute_space":
				msgCopy.TaskType = CronTaskTypeSpaceEngine
				logx.Infof("Received space-engine cron message: cronTaskId=%s, platform=%s", msgCopy.CronTaskId, msgCopy.Platform)
				go func(m CronExecuteMessage) {
					spaceEngineSem <- struct{}{}        // 获取并发槽
					defer func() { <-spaceEngineSem }() // 释放并发槽
					if err := createAndPushSpaceEngineTask(ctx, svcCtx, sched, &m); err != nil {
						logx.Errorf("Failed to create space-engine task: %v", err)
					}
				}(msgCopy)
			case "cscan:cron:execute_scan":
				fallthrough
			default:
				// 兼容旧消息：若未指定 taskType 则默认为 scan
				if msgCopy.TaskType == "" {
					msgCopy.TaskType = CronTaskTypeScan
				}
				if msgCopy.TaskType == CronTaskTypeSpaceEngine {
					logx.Infof("Received space-engine cron message (from scan channel, taskType override): cronTaskId=%s", msgCopy.CronTaskId)
					go func(m CronExecuteMessage) {
						spaceEngineSem <- struct{}{}
						defer func() { <-spaceEngineSem }()
						if err := createAndPushSpaceEngineTask(ctx, svcCtx, sched, &m); err != nil {
							logx.Errorf("Failed to create space-engine task: %v", err)
						}
					}(msgCopy)
				} else {
					logx.Infof("Received scan cron message: cronTaskId=%s, taskName=%s", msgCopy.CronTaskId, msgCopy.TaskName)
					// 扫描任务入队是快速操作，直接执行
					if err := createAndPushCronTask(ctx, svcCtx, sched, &msgCopy); err != nil {
						logx.Errorf("Failed to create cron task: %v", err)
					}
				}
			}
		}
		pubsub.Close()
		logx.Errorf("[CronExecuteSubscriber] Redis subscription disconnected, reconnecting in %v...", retryDelay)
		time.Sleep(retryDelay)
		// 指数退避，最大60秒
		if retryDelay < maxRetryDelay {
			retryDelay = retryDelay * 2
			if retryDelay > maxRetryDelay {
				retryDelay = maxRetryDelay
			}
		}
	}
}

// claimCronExecution 以 runId 在 Redis 中抢占一次触发的处理权。旧版发布者的消息没有 runId，按原样处理；
// Redis 故障时拒绝处理，宁可少执行一次也不重复下发任务
func claimCronExecution(ctx context.Context, rdb *redis.Client, runId string) bool {
	if runId == "" {
		return true
	}
	claimed, err := rdb.SetNX(ctx, "cscan:cron:exec:"+runId, 1, 10*time.Minute).Result()
	if err != nil {
		logx.Errorf("[CronExecuteSubscriber] Failed to claim cron run %s: %v", runId, err)
		return false
	}
	if !claimed {
		logx.Infof("[CronExecuteSubscriber] Cron run %s already claimed by another instance", runId)
	}
	return claimed
}

// createAndPushCronTask 创建定时任务的 MainTask 并推送到队列
func createAndPushCronTask(ctx context.Context, svcCtx *svc.ServiceContext, sched *scheduler.Scheduler, msg *CronExecuteMessage) error {
	// === 目标实时解析（执行时获取最新资产） ===
	finalTarget := msg.Target

	if msg.OrgId != "" && (msg.TargetMode != "asset" || len(msg.AssetIds) == 0) {
		return errors.New("组织计划缺少可核对的台账记录")
	}
	if msg.TargetMode == "asset" && len(msg.AssetIds) > 0 {
		resolved, err := task.ResolveAssetTargets(ctx, svcCtx, msg.AssetIds, msg.OrgId)
		if err != nil {
			return fmt.Errorf("核对计划台账失败: %w", err)
		}
		// Scoped records may only use the verified selection. A cached copy
		// can be stale and normally duplicates the selected targets.
		if msg.OrgId == "" && strings.TrimSpace(finalTarget) != "" {
			resolved = strings.TrimSpace(resolved) + "\n" + strings.TrimSpace(finalTarget)
		}
		finalTarget = resolved
	}

	if strings.TrimSpace(finalTarget) == "" {
		return fmt.Errorf("no valid targets resolved for cron task %s", msg.CronTaskId)
	}

	// === 配置处理：如果是模板模式，实时展开最新模板配置 ===
	finalConfig := msg.Config
	if msg.ConfigSource == "template" && msg.TemplateId != "" {
		tmpl, err := svcCtx.ScanTemplateModel.FindById(ctx, msg.TemplateId)
		if err != nil || tmpl == nil {
			logx.Errorf("Failed to load template %s for cron task %s: %v, using stored config", msg.TemplateId, msg.CronTaskId, err)
		} else if tmpl.Config != "" {
			finalConfig = tmpl.Config
			logx.Infof("Cron task %s: loaded latest template config for template %s", msg.CronTaskId, msg.TemplateId)
		}
	}

	// === 处理 enableSubdomainPull：从数据库拉取已存在的子域名加入目标列表 ===
	// 注意：这不是开启子域名爆破扫描，而是把数据库中已有的子域名资产也加入扫描目标
	if msg.EnableSubdomainPull {
		// 收集根域名（从已解析的目标中提取域名类型的目标）
		var rootDomains []string
		domainSet := make(map[string]struct{})
		for _, t := range strings.Split(finalTarget, "\n") {
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			// 如果不是IP，认为是域名，提取根域名
			if !isIPAddress(t) {
				root := extractRootDomain(t)
				if root != "" {
					if _, exists := domainSet[root]; !exists {
						domainSet[root] = struct{}{}
						rootDomains = append(rootDomains, root)
					}
				}
			}
		}

		if len(rootDomains) > 0 {
			// 从 Asset 集合中查询属于这些根域名的子域名（host 字段）；组织计划只取本组织资产
			assetModel := svcCtx.GetAssetModel()
			subdomainHosts, err := assetModel.FindSubdomainHostsByRootDomain(ctx, rootDomains, msg.OrgId, model.MaxSubdomainPullHosts)
			if err != nil {
				logx.Errorf("Failed to query subdomains for roots %v: %v", rootDomains, err)
			} else if len(subdomainHosts) > 0 {
				if len(subdomainHosts) >= model.MaxSubdomainPullHosts {
					logx.Errorf("Cron task %s: subdomain pull capped at %d hosts, remaining inventory skipped",
						msg.CronTaskId, model.MaxSubdomainPullHosts)
				}
				// 将子域名追加到目标列表（去重：已经在finalTarget中的不重复添加）
				existingTargets := make(map[string]struct{})
				for _, t := range strings.Split(finalTarget, "\n") {
					existingTargets[strings.TrimSpace(strings.ToLower(t))] = struct{}{}
				}
				var addedSubdomains []string
				for _, sd := range subdomainHosts {
					if _, exists := existingTargets[strings.ToLower(sd)]; !exists {
						addedSubdomains = append(addedSubdomains, sd)
					}
				}
				if len(addedSubdomains) > 0 {
					finalTarget = strings.TrimSpace(finalTarget) + "\n" + strings.Join(addedSubdomains, "\n")
					logx.Infof("Cron task %s: enableSubdomainPull pulled %d existing subdomains from DB (added %d new)",
						msg.CronTaskId, len(subdomainHosts), len(addedSubdomains))
				}
			}
		}
	}

	// 保留历史扩展字段的数值精度，同时拒绝多个 JSON 值。
	var taskConfig map[string]interface{}
	decoder := json.NewDecoder(strings.NewReader(finalConfig))
	decoder.UseNumber()
	if !json.Valid([]byte(finalConfig)) || decoder.Decode(&taskConfig) != nil || taskConfig == nil {
		return errors.New("计划配置必须是对象")
	}
	var requestedBatchSize int
	if raw, provided := taskConfig["batchSize"]; provided && raw != nil {
		size, ok := raw.(json.Number)
		if !ok {
			return errors.New("计划批次大小必须是非负整数")
		}
		var err error
		requestedBatchSize, err = strconv.Atoi(size.String())
		if err != nil || requestedBatchSize < 0 {
			return errors.New("计划批次大小必须是非负整数")
		}
	}
	if msg.OrgId != "" {
		taskConfig["orgId"] = msg.OrgId
		taskConfig["target"] = finalTarget
		encoded, err := json.Marshal(taskConfig)
		if err != nil {
			return fmt.Errorf("保存计划归属失败: %w", err)
		}
		finalConfig = string(encoded)
	} else if owner := taskConfig["orgId"]; owner != nil && owner != "" {
		return errors.New("计划配置包含未经核对的组织归属")
	}

	// 生成新的任务ID
	newTaskId := uuid.New().String()

	// 创建新的 MainTask
	taskModel := svcCtx.GetMainTaskModel()
	newTask := &model.MainTask{
		TaskId:   newTaskId,
		Name:     fmt.Sprintf("%s (定时)", msg.TaskName),
		OrgId:    msg.OrgId,
		Target:   finalTarget,
		Config:   finalConfig,
		Status:   model.TaskStatusCreated,
		IsCron:   true,
		CronRule: msg.CronTaskId,
	}

	if err := taskModel.Insert(ctx, newTask); err != nil {
		return fmt.Errorf("failed to insert main task: %v", err)
	}
	logic.InvalidateDashboardSummary(svcCtx)

	logx.Infof("Created cron main task: taskId=%s, name=%s", newTaskId, newTask.Name)

	// 计算子任务数量（基于目标数量和启用的模块数）
	targets := strings.Split(finalTarget, "\n")
	var validTargets []string
	for _, t := range targets {
		t = strings.TrimSpace(t)
		if t != "" {
			validTargets = append(validTargets, t)
		}
	}

	// 计算启用的模块数（与 worker/worker.go 中的模块执行逻辑保持一致）
	// 规则：所有模块（含 portscan）必须显式 enable == true 才计数
	enabledModules := utils.CountEnabledModules(taskConfig)

	// 用于自动 batch 计算时避免除零；真实计数 enabledModules 在 subTaskCount 中单独使用
	modulesForBatching := enabledModules
	if modulesForBatching == 0 {
		modulesForBatching = 1
	}

	// 自动计算最佳批次大小
	// 子任务总数控制在 10~30 范围内，避免碎片化或过度聚合
	const (
		minSubTasks = 10
		maxSubTasks = 30
		minBatch    = 20
		maxBatch    = 200
	)
	targetCount := len(validTargets)
	optimalBatches := (minSubTasks + maxSubTasks) / 2 / modulesForBatching
	if optimalBatches < 1 {
		optimalBatches = 1
	}
	batchSize := targetCount / optimalBatches
	if batchSize < 1 {
		batchSize = 1
	}
	if batchSize < minBatch {
		batchSize = minBatch
	}
	if batchSize > maxBatch {
		batchSize = maxBatch
	}
	if targetCount <= minBatch {
		batchSize = targetCount
	}

	// 6/29 OOM 修复：针对"大目标 × 多模块"场景降低 batchSize
	// 当 targets × modules > 10000（如 2741×7=19187）时，单批 200 目标 × 7 模块
	// 会让 worker 单批任务内存压力过大（JSFinder 抓取外链累积响应缓冲）
	// 此类场景下降低单批到 50 目标，避免触发 worker OOM
	totalScanUnits := targetCount * enabledModules
	oomUnsafe := totalScanUnits > 10000
	if oomUnsafe && batchSize > 50 {
		batchSize = 50
		logx.Infof("Cron task %s: large scale (targets=%d × modules=%d = %d > 10000), reducing batchSize to %d",
			newTaskId, targetCount, enabledModules, totalScanUnits, batchSize)
	}

	// 如果用户显式设置了 batchSize > 0，优先使用
	// 修复 M1：但若处于 OOM 不安全场景且用户值 > 50，强制限制为 50，避免 OOM 保护被静默绕过
	if bs := requestedBatchSize; bs > 0 {
		if oomUnsafe && bs > 50 {
			logx.Errorf("Cron task %s: user batchSize=%d exceeds safe limit (50) for large scale (%d units), overriding to 50",
				newTaskId, int(bs), totalScanUnits)
		} else {
			batchSize = bs
		}
	}
	logx.Infof("Cron task %s: auto-calculated batchSize=%d (targets=%d, modules=%d)", newTaskId, batchSize, targetCount, enabledModules)

	var batches []string
	for i := 0; i < len(validTargets); i += batchSize {
		end := i + batchSize
		if end > len(validTargets) {
			end = len(validTargets)
		}
		batches = append(batches, strings.Join(validTargets[i:end], "\n"))
	}
	if len(batches) == 0 {
		batches = []string{finalTarget}
	}

	// subTaskCount = 批次数 × (启用模块数 + 1)
	// 与 worker 端 expectedTaskIncr = CountEnabledModules + 1 口径一致（每模块 1 次 + 最终"完成" 1 次）。
	// 进度 = done / subTaskCount × 100。两侧口径必须一致，否则会出现 done > count 倒挂。
	// 无任何模块启用时，subTaskCount = 批次数。
	subTaskCount := len(batches) * (enabledModules + 1)
	if enabledModules == 0 {
		subTaskCount = len(batches)
	}

	// Build the complete Cron manifest in memory before exposing any child.
	var workers []string
	if w, ok := taskConfig["workers"].([]interface{}); ok {
		for _, value := range w {
			if workerName, ok := value.(string); ok {
				workers = append(workers, workerName)
			}
		}
	}
	publicationTime := newTask.CreateTime
	if publicationTime.IsZero() {
		publicationTime = newTask.Id.Timestamp()
	}
	stableCreateTime := publicationTime.Local().Format("2006-01-02 15:04:05")
	dispatchGeneration := uuid.NewString()
	schedTasks := make([]*scheduler.TaskInfo, 0, len(batches))
	definitions := make([]model.ExecutorTask, 0, len(batches))
	for i, batch := range batches {
		subConfig := make(map[string]interface{}, len(taskConfig)+3)
		for key, value := range taskConfig {
			subConfig[key] = value
		}
		subConfig["target"] = batch
		subConfig["subTaskIndex"] = i
		subConfig["subTaskTotal"] = len(batches)
		subConfigBytes, err := json.Marshal(subConfig)
		if err != nil {
			return fmt.Errorf("failed to marshal cron batch %d: %w", i, err)
		}
		subTaskID := newTaskId
		if len(batches) > 1 {
			subTaskID = newTaskId + "-" + strconv.Itoa(i)
		}
		schedTasks = append(schedTasks, &scheduler.TaskInfo{
			TaskId:             subTaskID,
			MainTaskId:         newTask.Id.Hex(),
			TaskName:           newTask.Name,
			Config:             string(subConfigBytes),
			Priority:           scheduler.PriorityBackground,
			CreateTime:         stableCreateTime,
			Workers:            workers,
			DispatchGeneration: dispatchGeneration,
		})
		definitions = append(definitions, model.ExecutorTask{
			TaskId:             subTaskID,
			MainTaskId:         newTask.Id.Hex(),
			TaskName:           newTask.Name,
			Config:             string(subConfigBytes),
			Priority:           scheduler.PriorityBackground,
			DispatchGeneration: dispatchGeneration,
		})
	}
	if err := model.NewTaskDispatchManifestModel(svcCtx.MongoDB).Persist(
		ctx, newTask.Id.Hex(), dispatchGeneration, model.DispatchIntentInitial, publicationTime, definitions,
	); err != nil {
		return fmt.Errorf("failed to persist immutable cron manifest: %w", err)
	}

	// Claim the durable ACTIVE generation before exposing any Redis work.
	now := time.Now()
	claimed, err := taskModel.ClaimDispatch(ctx, newTask.Id.Hex(), model.TaskStatusCreated,
		dispatchGeneration, model.DispatchIntentInitial, bson.M{
			"sub_task_count":       subTaskCount,
			"sub_task_done":        0,
			"batch_count":          len(batches),
			"start_time":           now,
			"dispatch_create_time": publicationTime,
		})
	if err != nil {
		return fmt.Errorf("failed to claim cron dispatch: %w", err)
	}
	newTask.DispatchGeneration = claimed.DispatchGeneration
	newTask.DispatchIntent = claimed.DispatchIntent
	newTask.DispatchCreateTime = claimed.DispatchCreateTime
	newTask.Status = claimed.Status

	if err := svcCtx.GetExecutorTaskModel().ActivateDispatchDefinitions(
		ctx, newTask.Id.Hex(), dispatchGeneration, publicationTime, definitions,
	); err != nil {
		return fmt.Errorf("failed to activate claimed cron dispatch: %w", err)
	}

	taskInfoData, err := json.Marshal(map[string]interface{}{
		"mainTaskId":         newTask.Id.Hex(),
		"subTaskCount":       subTaskCount,
		"batchCount":         len(batches),
		"enabledModules":     enabledModules,
		"dispatchGeneration": dispatchGeneration,
	})
	if err != nil {
		return fmt.Errorf("failed to marshal cron task metadata: %w", err)
	}
	svcCtx.RedisClient.Set(ctx, "cscan:task:info:"+newTaskId, taskInfoData, 24*time.Hour)

	markerKey := fmt.Sprintf("cscan:task:publish:%s:%s", newTask.Id.Hex(), dispatchGeneration)
	if err := sched.PushTaskBatchOnce(ctx, schedTasks, markerKey); err != nil {
		return fmt.Errorf("failed to atomically publish cron task: %w", err)
	}

	logx.Infof("Cron task created and pushed: taskId=%s, generation=%s, batches=%d, subTaskCount=%d", newTaskId, dispatchGeneration, len(batches), subTaskCount)
	return nil
}

// createAndPushSpaceEngineTask 创建空间引擎拉取任务（Fofa/Hunter/Quake），
// 复用 onlineapilogic.ImportAll 的在线搜索+资产导入逻辑，并创建一条标记为 space_engine 来源的 MainTask。
// 该任务不入扫描队列，而是在主侧 API 进程中同步执行（定时触发通常在夜间，执行时间可接受）。
func createAndPushSpaceEngineTask(ctx context.Context, svcCtx *svc.ServiceContext, sched *scheduler.Scheduler, msg *CronExecuteMessage) error {
	platform := strings.ToLower(strings.TrimSpace(msg.Platform))
	if platform != "fofa" && platform != "hunter" && platform != "quake" {
		return fmt.Errorf("unsupported platform for space engine task: %s", msg.Platform)
	}
	if strings.TrimSpace(msg.Query) == "" {
		return fmt.Errorf("empty query for space engine task, cronTaskId=%s", msg.CronTaskId)
	}

	// 1) 获取 API 配置
	configModel := model.NewAPIConfigModel(svcCtx.MongoDB)
	apiCfg, err := configModel.FindPlatformCredentials(ctx, platform, svcCtx.Config.AIConfigKey)
	if err != nil || apiCfg == nil {
		return fmt.Errorf("api key not configured for platform=%s", platform)
	}

	// 2) 获取模型
	store := model.NewOnlineAssetStore(svcCtx.MongoDB)

	// 3) 分页拉取并导入资产
	pageSize := 100
	if platform == "hunter" || platform == "quake" {
		pageSize = 100
	}

	// maxResults: 0或负数表示不限制（拉取全部），正数表示最大条数
	maxResults := msg.MaxResults
	hasMaxLimit := maxResults > 0
	maxPages := 0 // 0 = 不限制页数
	if hasMaxLimit {
		maxPages = (maxResults + pageSize - 1) / pageSize
		if maxPages < 1 {
			maxPages = 1
		}
	}

	totalFetched := 0
	totalImport, repaired := 0, 0
	apiTotal := 0
	hasAPITotal := false
	currentPage := 1
	var lastErr error

	logx.Infof("Space-engine cron task started: cronTaskId=%s, platform=%s, maxResults=%d (limit=%v), pageSize=%d",
		msg.CronTaskId, platform, maxResults, hasMaxLimit, pageSize)

PageLoop:
	for {
		if hasMaxLimit && currentPage > maxPages {
			logx.Infof("Space-engine reached max pages limit: maxPages=%d, stopping", maxPages)
			break
		}
		// 如果有API返回的total，且已经拉完了，停止
		if hasAPITotal && totalFetched >= apiTotal {
			logx.Infof("Space-engine fetched all data: totalFetched=%d >= apiTotal=%d, stopping", totalFetched, apiTotal)
			break
		}

		// 修复 M-18：根据剩余额度裁剪本页请求数量，避免整页导入后超量
		// 原实现 ceil(maxResults/pageSize) 向上取整后整页请求，例如 maxResults=150、pageSize=100 时会请求 2 页共 200 条
		effectivePageSize := pageSize
		if hasMaxLimit {
			remaining := maxResults - totalFetched
			if remaining <= 0 {
				logx.Infof("Space-engine reached maxResults=%d limit before fetch (fetched=%d), stopping", maxResults, totalFetched)
				break
			}
			if remaining < effectivePageSize {
				effectivePageSize = remaining
			}
		}

		var results []struct {
			Host, IP, Domain, Protocol, Title, Server, Country, City, Banner, Product string
			Port                                                                      int
		}
		rawResultCount := 0

		switch platform {
		case "fofa":
			client := onlineapi.NewFofaClient(apiCfg.Key, apiCfg.Version)
			result, err := client.Search(ctx, msg.Query, currentPage, effectivePageSize)
			if err != nil {
				lastErr = fmt.Errorf("第 %d 页获取失败，%w", currentPage, err)
				break PageLoop
			}
			if result.Results == nil {
				lastErr = fmt.Errorf("第 %d 页缺少结果列表", currentPage)
				break PageLoop
			}
			if currentPage == 1 && result.Size > 0 {
				apiTotal = result.Size
				hasAPITotal = true
				logx.Infof("Space-engine fofa API reports total=%d results", apiTotal)
			}
			rawResultCount = len(result.Results)
			assets := client.ParseResults(result)
			for _, a := range assets {
				results = append(results, struct {
					Host, IP, Domain, Protocol, Title, Server, Country, City, Banner, Product string
					Port                                                                      int
				}{a.Host, a.IP, a.Domain, a.Protocol, a.Title, a.Server, a.Country, a.City, a.Banner, a.Product, a.Port})
			}
		case "hunter":
			client := onlineapi.NewHunterClient(apiCfg.Key)
			result, err := client.Search(ctx, msg.Query, currentPage, effectivePageSize, "", "")
			if err != nil {
				lastErr = fmt.Errorf("第 %d 页获取失败，%w", currentPage, err)
				break PageLoop
			}
			if result.Data.Arr == nil {
				lastErr = fmt.Errorf("第 %d 页缺少结果列表", currentPage)
				break PageLoop
			}
			if currentPage == 1 {
				apiTotal, err = onlineapi.ReportedTotal(result.Data.Total)
				if err != nil {
					lastErr = fmt.Errorf("第 %d 页获取失败，%w", currentPage, err)
					break PageLoop
				}
				hasAPITotal = true
				logx.Infof("Space-engine hunter API reports total=%d results", apiTotal)
			}
			rawResultCount = len(result.Data.Arr)
			for _, a := range result.Data.Arr {
				component := ""
				if len(a.Component) > 0 {
					component = a.Component[0].Name
				}
				results = append(results, struct {
					Host, IP, Domain, Protocol, Title, Server, Country, City, Banner, Product string
					Port                                                                      int
				}{a.URL, a.IP, a.Domain, a.Protocol, a.WebTitle, component, a.Country, a.City, a.Banner, component, a.Port})
			}
		case "quake":
			client := onlineapi.NewQuakeClient(apiCfg.Key)
			result, err := client.Search(ctx, msg.Query, currentPage, effectivePageSize)
			if err != nil {
				lastErr = fmt.Errorf("第 %d 页获取失败，%w", currentPage, err)
				break PageLoop
			}
			if result.Data.IsExhausted || result.Data.Items == nil {
				lastErr = fmt.Errorf("第 %d 页缺少结果列表，请核对配额", currentPage)
				break PageLoop
			}
			if currentPage == 1 {
				apiTotal, err = onlineapi.ReportedTotal(result.Meta.Pagination.Total)
				if err != nil {
					lastErr = fmt.Errorf("第 %d 页获取失败，%w", currentPage, err)
					break PageLoop
				}
				hasAPITotal = true
				logx.Infof("Space-engine quake API reports total=%d results", apiTotal)
			}
			rawResultCount = len(result.Data.Items)
			for _, a := range result.Data.Items {
				results = append(results, struct {
					Host, IP, Domain, Protocol, Title, Server, Country, City, Banner, Product string
					Port                                                                      int
				}{a.Service.HTTP.Host, a.IP, "", a.Service.Name, a.Service.HTTP.Title, a.Service.HTTP.Server, a.Location.CountryCN, a.Location.CityCN, "", "", a.Port})
			}
		}

		if rawResultCount == 0 {
			if hasAPITotal && totalFetched < apiTotal {
				lastErr = fmt.Errorf("第 %d 页返回数量不足", currentPage)
			}
			break
		}
		if len(results) != rawResultCount {
			lastErr = fmt.Errorf("第 %d 页有 %d 条记录解析失败", currentPage, rawResultCount-len(results))
			break
		}
		totalFetched += rawResultCount
		logx.Infof("Space-engine page=%d: got %d results (total fetched=%d)", currentPage, rawResultCount, totalFetched)

		// 导入当前页资产
		importedThisPage := 0
		for _, a := range results {
			// 修复 M-18：防御性截断：本页实际结果可能因 API 不支持精确分页而超出剩余额度
			if hasMaxLimit && totalFetched-rawResultCount+importedThisPage >= maxResults {
				logx.Infof("Space-engine truncating page results at maxResults=%d", maxResults)
				break
			}
			asset := onlineapi.BuildAsset(a.Host, a.IP, a.Domain, a.Protocol, a.Title, a.Server, a.Country, a.City, a.Banner, a.Product, a.Port, platform)
			asset.Source = "space_engine-" + platform
			if asset.Host == "" {
				continue
			}
			outcome, err := store.Insert(ctx, asset, msg.CronTaskId)
			if err != nil {
				lastErr = errors.New("资产或关联记录保存失败")
			} else if outcome == model.OnlineAssetCreated {
				totalImport++
			} else if outcome == model.OnlineAssetRepaired {
				repaired++
			}
			importedThisPage++
		}

		// 如果有限制且已达到上限，停止
		if hasMaxLimit && totalFetched >= maxResults {
			logx.Infof("Space-engine reached maxResults=%d limit (fetched=%d), stopping", maxResults, totalFetched)
			break
		}
		currentPage++
	}

	// 4) 记录结果日志
	logx.Infof("Space-engine cron task finished: cronTaskId=%s, platform=%s, fetched=%d, imported=%d, repaired=%d, apiTotal=%d, err=%v",
		msg.CronTaskId, platform, totalFetched, totalImport, repaired, apiTotal, lastErr)

	// 失效统计缓存，确保 Dashboard 与列表页数据一致
	if totalImport > 0 || repaired > 0 || lastErr != nil && totalFetched > 0 {
		svcCtx.QueryCache.Clear()
	}

	if lastErr != nil {
		return lastErr
	}
	return nil
}

// isIPAddress 判断字符串是否为IP地址
func isIPAddress(s string) bool {
	return net.ParseIP(s) != nil
}

// isLocalDev 判断是否处于本地开发模式，可豁免 JWT secret 强校验。
// 触发条件（满足任一即可）：
//   - 显式设置环境变量 CSCAN_DEV=1
//   - 配置文件 Mode: dev
//   - 进程由 `go run` 启动（临时二进制路径包含 "go-build"）
//
// 该判定仅用于开发期随机 secret 豁免，不影响任何业务逻辑；生产环境以 Docker
// 镜像中的编译二进制运行，路径不含 "go-build" 且已注入 CSCAN_JWT_SECRET，不会误判。
func isLocalDev(c config.Config) bool {
	if os.Getenv("CSCAN_DEV") == "1" {
		return true
	}
	if c.Mode == "dev" {
		return true
	}
	if isGoRun() {
		return true
	}
	return false
}

// isGoRun 通过可执行文件路径判断进程是否由 `go run` 启动。
// go run 会在系统临时目录下生成 go-build*/bNNN/exe/<name> 临时二进制并立即执行，
// 其路径恒定包含 "go-build"，可作为本地开发（而非生产编译二进制）的可靠信号。
func isGoRun() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(exe), "go-build")
}

// extractRootDomain 从域名中提取根域名（简单实现：取最后两段）
func extractRootDomain(domain string) string {
	domain = strings.TrimSpace(domain)
	domain = strings.TrimSuffix(domain, ".")
	parts := strings.Split(domain, ".")
	if len(parts) < 2 {
		return ""
	}
	// 处理常见的二级域名后缀（.com.cn, .co.jp 等）
	suffixes := map[string]bool{
		"com.cn": true, "net.cn": true, "org.cn": true, "gov.cn": true, "edu.cn": true, "ac.cn": true,
		"co.uk": true, "org.uk": true, "me.uk": true,
		"co.jp": true, "ne.jp": true, "or.jp": true, "ac.jp": true,
		"com.hk": true, "org.hk": true, "edu.hk": true,
		"com.au": true, "net.au": true, "org.au": true, "co.nz": true, "net.nz": true,
		"co.za": true, "org.za": true, "co.in": true, "net.in": true, "org.in": true,
		"com.br": true, "com.mx": true, "com.tw": true, "com.sg": true,
	}
	if len(parts) >= 3 {
		twoLevel := parts[len(parts)-2] + "." + parts[len(parts)-1]
		if suffixes[twoLevel] && len(parts) >= 3 {
			return strings.Join(parts[len(parts)-3:], ".")
		}
	}
	return strings.Join(parts[len(parts)-2:], ".")
}

const controlIntentCheckInterval = 10 * time.Second

func runControlIntentReconciliationPass(svcCtx *svc.ServiceContext) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	count, err := logic.ReconcileControlIntents(ctx, svcCtx)
	if err != nil {
		logx.Errorf("[ControlIntent] Reconciled %d durable control intent(s) with errors: %v", count, err)
	} else if count > 0 {
		logx.Infof("[ControlIntent] Reconciled %d durable control intent(s)", count)
	}
}

func startControlIntentReconciliation(svcCtx *svc.ServiceContext) {
	logx.Info("Control intent reconciliation background job started")
	runControlIntentReconciliationPass(svcCtx)
	ticker := time.NewTicker(controlIntentCheckInterval)
	defer ticker.Stop()
	for range ticker.C {
		runControlIntentReconciliationPass(svcCtx)
	}
}

const (
	orphanedTaskCheckInterval = 5 * time.Minute
	orphanedTaskThreshold     = 10 * time.Minute
)

func runOrphanedTaskRecoveryPass(svcCtx *svc.ServiceContext) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if count, err := logic.ReconcilePendingDispatches(ctx, svcCtx); err != nil {
		logx.Errorf("[DispatchReconcile] Reconciled %d pending dispatch(es) with errors: %v", count, err)
	} else if count > 0 {
		logx.Infof("[DispatchReconcile] Reconciled %d pending dispatch(es)", count)
	}
	if count, err := logic.ReconcileTaskCompletions(ctx, svcCtx); err != nil {
		logx.Errorf("[CompletionReconcile] Reconciled %d durable completion(s) with errors: %v", count, err)
	} else if count > 0 {
		logx.Infof("[CompletionReconcile] Reconciled %d durable completion(s)", count)
	}
	if _, err := logic.RecoverOrphanedByHeartbeat(ctx, svcCtx); err != nil {
		logx.Errorf("[OrphanedTaskRecovery] Heartbeat recovery failed: %v", err)
	}
	if _, err := logic.RecoverOrphanedTasks(ctx, svcCtx, orphanedTaskThreshold); err != nil {
		logx.Errorf("[OrphanedTaskRecovery] Stale parent recovery failed: %v", err)
	}
	if _, err := logic.RecoverStaleMongoTasks(ctx, svcCtx, 30*time.Minute); err != nil {
		logx.Errorf("[OrphanedTaskRecovery] Mongo fallback recovery failed: %v", err)
	}
	logic.CleanupStaleProcessingTasks(ctx, svcCtx, "")
}

// startOrphanedTaskRecovery 启动孤儿任务恢复后台任务
// 启动时立即运行一次，之后每五分钟重试未确认的发布和失联执行。
func startOrphanedTaskRecovery(svcCtx *svc.ServiceContext) {
	logx.Info("Orphaned task recovery background job started")
	runOrphanedTaskRecoveryPass(svcCtx)

	ticker := time.NewTicker(orphanedTaskCheckInterval)
	defer ticker.Stop()
	for range ticker.C {
		runOrphanedTaskRecoveryPass(svcCtx)
	}
}

// cronTaskSourceAdapter 适配器：将model.CronTaskModel适配为scheduler.CronTaskSource接口
type cronTaskSourceAdapter struct {
	model *model.CronTaskModel
}

func (a *cronTaskSourceAdapter) FindAllCronTasks(ctx context.Context) ([]scheduler.CronTaskData, error) {
	tasks, err := a.model.FindAll(ctx)
	if err != nil {
		return nil, err
	}

	result := make([]scheduler.CronTaskData, 0, len(tasks))
	for _, t := range tasks {
		result = append(result, scheduler.CronTaskData{
			CronTaskId:          t.CronTaskId,
			Name:                t.Name,
			TaskType:            t.TaskType,
			ScheduleType:        t.ScheduleType,
			CronSpec:            t.CronSpec,
			ScheduleTime:        t.ScheduleTime,
			Status:              t.Status,
			LastRunTime:         t.LastRunTime,
			NextRunTime:         t.NextRunTime,
			TargetMode:          t.TargetMode,
			Target:              t.Target,
			AssetIds:            t.AssetIds,
			OrgId:               t.OrgId,
			EnableSubdomainPull: t.EnableSubdomainPull,
			ConfigSource:        t.ConfigSource,
			TemplateId:          t.TemplateId,
			Config:              t.Config,
			Platform:            t.Platform,
			Query:               t.Query,
			MaxResults:          t.MaxResults,
		})
	}
	return result, nil
}

func (a *cronTaskSourceAdapter) FindCronTaskByCronTaskId(ctx context.Context, cronTaskId string) (*scheduler.CronTaskData, error) {
	t, err := a.model.FindByCronTaskId(ctx, cronTaskId)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, nil
	}
	return &scheduler.CronTaskData{
		CronTaskId:          t.CronTaskId,
		Name:                t.Name,
		TaskType:            t.TaskType,
		ScheduleType:        t.ScheduleType,
		CronSpec:            t.CronSpec,
		ScheduleTime:        t.ScheduleTime,
		Status:              t.Status,
		LastRunTime:         t.LastRunTime,
		NextRunTime:         t.NextRunTime,
		TargetMode:          t.TargetMode,
		Target:              t.Target,
		AssetIds:            t.AssetIds,
		OrgId:               t.OrgId,
		EnableSubdomainPull: t.EnableSubdomainPull,
		ConfigSource:        t.ConfigSource,
		TemplateId:          t.TemplateId,
		Config:              t.Config,
		Platform:            t.Platform,
		Query:               t.Query,
		MaxResults:          t.MaxResults,
	}, nil
}

func (a *cronTaskSourceAdapter) UpdateCronTaskRunInfo(ctx context.Context, cronTaskId string, lastRunTime, nextRunTime, status string) error {
	update := bson.M{
		"last_run_time": lastRunTime,
		"next_run_time": nextRunTime,
		"status":        status,
	}
	return a.model.UpdateByCronTaskId(ctx, cronTaskId, update)
}
