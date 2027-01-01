package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/workerkey"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"
)

const (
	workerOnlineThreshold = 45 * time.Second
)

// 直连 Redis 的 Worker 可能与 API 不在同一时区，旧心跳只提供本地时间。
func workerSampleTime(sampledAt, updateTime string) time.Time {
	if sampled, err := time.Parse(time.RFC3339, sampledAt); err == nil {
		return sampled
	}
	sampled, _ := time.ParseInLocation(time.DateTime, updateTime, time.Local)
	return sampled
}

type WorkerListLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewWorkerListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *WorkerListLogic {
	return &WorkerListLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

type WorkerStatus struct {
	WorkerName         string          `json:"workerName"`
	IP                 string          `json:"ip"`
	CPULoad            float64         `json:"cpuLoad"`
	MemUsed            float64         `json:"memUsed"`
	TaskStartedNumber  int             `json:"taskStartedNumber"`
	TaskExecutedNumber int             `json:"taskExecutedNumber"`
	Concurrency        int             `json:"concurrency"`
	RunningTasks       int             `json:"runningTasks"`
	UpdateTime         string          `json:"updateTime"`
	SampledAt          string          `json:"sampledAt"`
	Tools              map[string]bool `json:"tools"`
}

func (l *WorkerListLogic) WorkerList() (resp *types.WorkerListResp, err error) {
	rdb := l.svcCtx.RedisClient

	// 异步通知所有Worker上报最新状态（fire-and-forget，不阻塞响应）
	go rdb.Publish(context.Background(), "cscan:worker:query", "refresh")
	return l.StoredWorkerList()
}

// StoredWorkerList reads cached status without publishing a worker refresh.
func (l *WorkerListLogic) StoredWorkerList() (*types.WorkerListResp, error) {
	rdb := l.svcCtx.RedisClient
	// 直接从Redis获取Worker状态（使用 SCAN 避免 KEYS 阻塞 Redis 单线程）
	var keys []string
	var cursor uint64
	for {
		batch, nextCursor, err := rdb.Scan(l.ctx, cursor, "cscan:worker:*", 100).Result()
		if err != nil {
			return &types.WorkerListResp{Code: 500, Msg: "查询失败"}, nil
		}
		keys = append(keys, batch...)
		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}

	list := make([]types.Worker, 0, len(keys))
	for _, key := range keys {
		if !workerkey.ValidName(strings.TrimPrefix(key, "cscan:worker:")) {
			continue
		}

		data, err := rdb.Get(l.ctx, key).Result()
		if err != nil {
			continue
		}

		var status WorkerStatus
		if err := json.Unmarshal([]byte(data), &status); err != nil {
			continue
		}

		// 名称也用于选择记录，私密名称不能用脱敏占位符替换后交给页面。
		if !workerkey.ValidName(status.WorkerName) || !publicSettingText(status.WorkerName) {
			continue
		}
		if !publicSettingText(status.IP) {
			status.IP = ""
		}
		if !publicSettingText(status.UpdateTime) {
			status.UpdateTime = ""
		}
		for name := range status.Tools {
			if !publicSettingText(name) {
				delete(status.Tools, name)
			}
		}

		// 根据最后更新时间判断在线状态
		// 心跳间隔30秒，如果45秒内有更新则认为在线
		workerStatus := "offline"
		if time.Since(workerSampleTime(status.SampledAt, status.UpdateTime)) < workerOnlineThreshold {
			workerStatus = "running"
		}

		// 计算正在执行的任务数
		runningCount := status.TaskStartedNumber - status.TaskExecutedNumber
		if runningCount < 0 {
			runningCount = 0
		}

		// 计算健康状态
		healthStatus := "healthy"
		if status.CPULoad > 85 || status.MemUsed > 90 {
			healthStatus = "overloaded"
		} else if status.CPULoad > 70 || status.MemUsed > 75 {
			healthStatus = "warning"
		}

		list = append(list, types.Worker{
			Name:         status.WorkerName,
			IP:           status.IP,
			CPULoad:      status.CPULoad,
			MemUsed:      status.MemUsed,
			TaskCount:    status.TaskExecutedNumber,
			RunningCount: runningCount,
			Concurrency:  status.Concurrency,
			Status:       workerStatus,
			UpdateTime:   status.UpdateTime,
			Tools:        status.Tools,
			HealthStatus: healthStatus,
		})
	}

	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return &types.WorkerListResp{
		Code: 0,
		Msg:  "success",
		List: list,
	}, nil
}

// WorkerRenameLogic Worker重命名逻辑
type WorkerRenameLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewWorkerRenameLogic(ctx context.Context, svcCtx *svc.ServiceContext) *WorkerRenameLogic {
	return &WorkerRenameLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *WorkerRenameLogic) WorkerRename(req *types.WorkerRenameReq) (resp *types.WorkerRenameResp, err error) {
	if req.OldName == "" || req.NewName == "" {
		return &types.WorkerRenameResp{Code: 400, Msg: "Worker名称不能为空"}, nil
	}
	if req.OldName == req.NewName {
		return &types.WorkerRenameResp{Code: 400, Msg: "新旧名称相同"}, nil
	}

	// WorkerName participates in leased execution ownership and is immutable
	// for one process lifetime. Renaming Redis/UI state in place would split the
	// heartbeat, scheduler, and WebSocket identities, so require a drained
	// restart with the new configured name instead.
	l.Logger.Infof("[WorkerRename] Rejected runtime rename from %s to %s; restart required", req.OldName, req.NewName)
	return &types.WorkerRenameResp{Code: 409, Msg: "运行时重命名不受支持，请停止并排空 Worker 后使用新名称重启"}, nil
}

// WorkerRestartLogic Worker重启逻辑
type WorkerRestartLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewWorkerRestartLogic(ctx context.Context, svcCtx *svc.ServiceContext) *WorkerRestartLogic {
	return &WorkerRestartLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *WorkerRestartLogic) WorkerRestart(req *types.WorkerRestartReq) (resp *types.WorkerRestartResp, err error) {
	if !workerkey.ValidName(req.Name) {
		return &types.WorkerRestartResp{Code: 400, Msg: "节点名称无效"}, nil
	}

	rdb := l.svcCtx.RedisClient

	// 检查Worker是否存在
	workerKey := fmt.Sprintf("cscan:worker:%s", req.Name)
	_, err = rdb.Get(l.ctx, workerKey).Result()
	if err != nil && err != redis.Nil {
		return &types.WorkerRestartResp{Code: 503, Msg: "无法读取节点状态"}, nil
	}
	if err != nil {
		return &types.WorkerRestartResp{Code: 404, Msg: "Worker不存在或已离线"}, nil
	}

	// 1. 设置重启控制命令到 Redis（Worker 心跳时会读取）
	ctrlKey := fmt.Sprintf("cscan:worker:control:%s", req.Name)
	controlData := map[string]bool{"reload": true}
	controlJson, _ := json.Marshal(controlData)
	rdb.Set(l.ctx, ctrlKey, controlJson, 5*time.Minute) // 5分钟过期
	l.Logger.Infof("[WorkerRestart] Set reload command for worker: %s", req.Name)

	// 2. 同时通过 WebSocket 发送重启命令（如果 Worker 已连接）
	restartMsg := fmt.Sprintf(`{"action":"restart","workerName":"%s"}`, req.Name)
	rdb.Publish(l.ctx, "cscan:worker:control", restartMsg)

	// 3. 删除Redis中的Worker状态数据，让Worker重启后重新注册
	rdb.Del(l.ctx, workerKey)
	l.Logger.Infof("[WorkerRestart] Deleted worker data: %s", req.Name)

	return &types.WorkerRestartResp{Code: 0, Msg: "重启命令已发送"}, nil
}

// WorkerSetConcurrencyLogic Worker设置并发数逻辑
type WorkerSetConcurrencyLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewWorkerSetConcurrencyLogic(ctx context.Context, svcCtx *svc.ServiceContext) *WorkerSetConcurrencyLogic {
	return &WorkerSetConcurrencyLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *WorkerSetConcurrencyLogic) WorkerSetConcurrency(req *types.WorkerSetConcurrencyReq) (resp *types.WorkerSetConcurrencyResp, err error) {
	if !workerkey.ValidName(req.Name) {
		return &types.WorkerSetConcurrencyResp{Code: 400, Msg: "节点名称无效"}, nil
	}

	if req.Concurrency < 1 || req.Concurrency > 100 {
		return &types.WorkerSetConcurrencyResp{Code: 400, Msg: "并发数必须在1-100之间"}, nil
	}

	rdb := l.svcCtx.RedisClient

	// 检查Worker是否存在
	workerKey := fmt.Sprintf("cscan:worker:%s", req.Name)
	_, err = rdb.Get(l.ctx, workerKey).Result()
	if err != nil && err != redis.Nil {
		return &types.WorkerSetConcurrencyResp{Code: 503, Msg: "无法读取节点状态"}, nil
	}
	if err != nil {
		return &types.WorkerSetConcurrencyResp{Code: 404, Msg: "Worker不存在或已离线"}, nil
	}

	// 持久化期望并发数（无TTL），Worker重启后通过心跳响应恢复
	desiredKey := fmt.Sprintf("cscan:worker:desired_concurrency:%s", req.Name)
	if err := rdb.Set(l.ctx, desiredKey, req.Concurrency, 0).Err(); err != nil {
		l.Logger.Errorf("[WorkerSetConcurrency] Failed to persist desired concurrency: %v", err)
		return &types.WorkerSetConcurrencyResp{Code: 500, Msg: "保存并发数配置失败"}, nil
	}

	// 通过Pub/Sub发送设置并发数命令
	setConcurrencyMsg := fmt.Sprintf(`{"action":"setConcurrency","workerName":"%s","concurrency":%d}`, req.Name, req.Concurrency)
	rdb.Publish(l.ctx, "cscan:worker:control", setConcurrencyMsg)
	l.Logger.Infof("[WorkerSetConcurrency] Sent setConcurrency command to worker: %s, concurrency: %d", req.Name, req.Concurrency)

	return &types.WorkerSetConcurrencyResp{Code: 0, Msg: "设置命令已发送"}, nil
}
