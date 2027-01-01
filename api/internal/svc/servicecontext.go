package svc

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"cscan/api/internal/config"
	svcsync "cscan/api/internal/svc/sync"
	"cscan/internal/model"
	"cscan/internal/scheduler"
	"cscan/pkg/cache"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type ServiceContext struct {
	closeOnce   sync.Once
	Config      config.Config
	MongoClient *mongo.Client
	MongoDB     *mongo.Database
	RedisClient *redis.Client
	// WorkerDefaultKey 默认 Worker 认证密钥（来自环境变量 CSCAN_WORKER_KEY）。
	// 与 Redis install_key 独立，互不影响。为空时仅校验 Redis install_key。
	WorkerDefaultKey        string
	UserModel               *model.UserModel
	UserTokenModel          *model.UserTokenModel
	ExecutorTaskModel       *model.ExecutorTaskModel
	OrganizationModel       *model.OrganizationModel
	ProfileModel            *model.TaskProfileModel
	TagMappingModel         *model.TagMappingModel
	CustomPocModel          *model.CustomPocModel
	NucleiTemplateModel     *model.NucleiTemplateModel
	FingerprintModel        *model.FingerprintModel
	HttpServiceMappingModel *model.HttpServiceMappingModel
	HttpServiceModel        *model.HttpServiceModel // 新的HTTP服务设置模型
	ActiveFingerprintModel  *model.ActiveFingerprintModel
	CommandHistoryModel     *model.CommandHistoryModel
	NotifyConfigModel       *model.NotifyConfigModel
	ScanTemplateModel       *model.ScanTemplateModel
	CronTaskModel           *model.CronTaskModel
	WeakpassDictModel       *model.WeakpassDictModel
	SubfinderProviderModel  *model.SubfinderProviderModel
	TechIconModel           *model.TechIconModel
	RoleModel               *model.RoleModel

	// 技术栈图标元数据（wappalyzergo 内嵌指纹解析出的 名称→图标文件名 映射）
	TechIconMeta *TechIconMeta

	// 调度器
	Scheduler *scheduler.Scheduler

	// 同步服务
	SyncMethods *svcsync.SyncMethods

	// 扫描结果服务
	ScanResultService *ScanResultService
	HistoryService    *HistoryService

	// Docker 容器服务(可选;docker.sock 不可达时为 nil,容器接口返回 503)
	DockerService interface {
		ListCscanContainers(context.Context) ([]ContainerInfo, error)
		FetchLogs(context.Context, string, string, string) ([]ContainerLogLine, error)
	}

	// 容器日志采集器(后台写本地文件,可选)
	LogCollector *LogCollector

	// Worker 日志读取器（从 MongoDB worker_log 集合读取）
	WorkerLogReader *WorkerLogReader

	// 缓存的模板元数据（并发安全）
	templateMu         sync.RWMutex
	TemplateCategories []string
	TemplateTags       []string
	TemplateStats      map[string]int

	// 查询聚合结果缓存（filterOptions/iconStat/appStat/siteStat/vulStat/assetStat/orgMap）
	// 短 TTL（30~60s）+ singleflight 防击穿，扫描完成可主动失效
	QueryCache *cache.LocalCache
}

func NewServiceContext(c config.Config) (*ServiceContext, error) {
	// MongoDB连接
	logx.Info("Connecting to MongoDB")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 配置MongoDB连接池和超时
	clientOptions := options.Client().
		ApplyURI(c.Mongo.Uri).
		SetMaxPoolSize(100).                         // 最大连接数
		SetMinPoolSize(5).                           // 最小连接数（修复 D2：原 10，避免小内存机器预占过多连接）
		SetMaxConnIdleTime(30 * time.Second).        // 空闲连接超时
		SetConnectTimeout(10 * time.Second).         // 连接超时
		SetServerSelectionTimeout(30 * time.Second). // 服务器选择超时（修复 D2：原 10s，DNS 抖动时易触发连接池被清空）
		SetHeartbeatInterval(10 * time.Second).      // 心跳间隔（修复 D2：更快探测到死连接，及时重建连接）
		SetRetryReads(true).                         // 瞬时故障自动重试（修复 D2）
		SetRetryWrites(true)                         // 瞬时故障自动重试（修复 D2）

	mongoClient, err := mongo.Connect(ctx, clientOptions)
	if err != nil {
		return nil, errors.New("MongoDB connection failed")
	}

	// 测试 MongoDB 连接
	if err := mongoClient.Ping(ctx, nil); err != nil {
		_ = mongoClient.Disconnect(ctx)
		return nil, errors.New("MongoDB ping failed")
	}
	logx.Info("MongoDB connected successfully")

	mongoDB := mongoClient.Database(c.Mongo.DbName)
	// Existing deployments may predate the unique constraints. Never remove
	// conflicting records automatically or serve writes without the indexes.
	indexCtx, finishIndexes := context.WithTimeout(context.Background(), 30*time.Second)
	indexErr := model.EnsureUserIndexes(indexCtx, mongoDB)
	finishIndexes()
	if indexErr != nil {
		_ = mongoClient.Disconnect(context.Background())
		if mongo.IsDuplicateKeyError(indexErr) {
			return nil, errors.New("duplicate users prevent startup: check usernames, superadmin and first_deploy before retrying")
		}
		return nil, errors.New("cannot ensure user indexes: check existing indexes and database permissions")
	}

	// Redis连接 - 使用go-zero配置，增加连接池和超时设置
	logx.Info("Connecting to Redis")
	rdb := redis.NewClient(&redis.Options{
		Addr:         c.Redis.Host,
		Password:     c.Redis.Pass,
		DB:           0,
		PoolSize:     100,             // 连接池大小
		MinIdleConns: 10,              // 最小空闲连接数
		MaxRetries:   3,               // 最大重试次数
		DialTimeout:  5 * time.Second, // 连接超时
		ReadTimeout:  3 * time.Second, // 读超时
		WriteTimeout: 3 * time.Second, // 写超时
		PoolTimeout:  4 * time.Second, // 连接池超时
	})

	// 测试 Redis 连接
	redisCtx, finishPing := context.WithTimeout(context.Background(), 10*time.Second)
	pingErr := rdb.Ping(redisCtx).Err()
	finishPing()
	if pingErr != nil {
		_ = rdb.Close()
		_ = mongoClient.Disconnect(context.Background())
		return nil, errors.New("Redis ping failed")
	}
	logx.Info("Redis connected successfully")

	svcCtx := &ServiceContext{
		Config:                  c,
		MongoClient:             mongoClient,
		MongoDB:                 mongoDB,
		RedisClient:             rdb,
		WorkerDefaultKey:        os.Getenv("CSCAN_WORKER_KEY"),
		UserModel:               model.NewUserModel(mongoDB),
		UserTokenModel:          model.NewUserTokenModel(mongoDB),
		ExecutorTaskModel:       model.NewExecutorTaskModel(mongoDB),
		OrganizationModel:       model.NewOrganizationModel(mongoDB),
		ProfileModel:            model.NewTaskProfileModel(mongoDB),
		TagMappingModel:         model.NewTagMappingModel(mongoDB),
		CustomPocModel:          model.NewCustomPocModel(mongoDB),
		NucleiTemplateModel:     model.NewNucleiTemplateModel(mongoDB),
		FingerprintModel:        model.NewFingerprintModel(mongoDB),
		HttpServiceMappingModel: model.NewHttpServiceMappingModel(mongoDB),
		HttpServiceModel:        model.NewHttpServiceModel(mongoDB),
		ActiveFingerprintModel:  model.NewActiveFingerprintModel(mongoDB),
		CommandHistoryModel:     model.NewCommandHistoryModel(mongoDB),
		NotifyConfigModel:       model.NewNotifyConfigStore(mongoDB, c.Redis.Pass),
		ScanTemplateModel:       model.NewScanTemplateModel(mongoDB),
		CronTaskModel:           model.NewCronTaskModel(mongoDB),
		WeakpassDictModel:       model.NewWeakpassDictModel(mongoDB),
		SubfinderProviderModel:  model.NewSubfinderProviderModel(mongoDB),
		TechIconModel:           model.NewTechIconModel(mongoDB),
		RoleModel:               model.NewRoleModel(mongoDB),
		TechIconMeta:            NewTechIconMeta(),
		Scheduler:               scheduler.NewScheduler(rdb),
		ScanResultService:       NewScanResultService(mongoDB),
		HistoryService:          NewHistoryService(mongoDB),
		TemplateCategories:      []string{},
		TemplateTags:            []string{},
		TemplateStats:           map[string]int{},
		QueryCache:              cache.NewLocalCache(60 * time.Second),
	}

	ready := false
	defer func() {
		if !ready {
			svcCtx.Close()
		}
	}()

	// Establish the executor-task natural key before either API or direct
	// workers can persist pause snapshots. Historical duplicates are merged
	// deterministically by the migration; any unresolved integrity error blocks
	// startup instead of leaving snapshot selection nondeterministic.
	executorMigrationCtx, executorMigrationCancel := context.WithTimeout(context.Background(), 35*time.Minute)
	err = svcCtx.ExecutorTaskModel.MigrateAndEnsureUniqueIndex(executorMigrationCtx)
	executorMigrationCancel()
	if err != nil {
		return nil, fmt.Errorf("migrate executor task snapshots: %w", err)
	}

	auditCtx, auditCancel := context.WithTimeout(context.Background(), 15*time.Second)
	auditErr := model.EnsureMCPIndexes(auditCtx, mongoDB)
	auditCancel()
	if auditErr != nil {
		return nil, fmt.Errorf("initialize MCP audit indexes: %w", auditErr)
	}
	grantCtx, grantCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	grantErr := model.FreezeLegacyMCPGrants(grantCtx, mongoDB)
	grantCancel()
	if grantErr != nil {
		return nil, fmt.Errorf("preserve existing MCP grant limits: %w", grantErr)
	}

	// Security migration: plaintext PATs written by older versions must not
	// remain recoverable in MongoDB. This is idempotent and startup-blocking.
	migrationCtx, migrationCancel := context.WithTimeout(context.Background(), 10*time.Second)
	removedPlainTokens, err := svcCtx.UserTokenModel.RemoveLegacyPlainTokens(migrationCtx)
	migrationCancel()
	if err != nil {
		return nil, fmt.Errorf("remove legacy plaintext PATs: %w", err)
	}
	if removedPlainTokens > 0 {
		logx.Infof("[UserToken] removed plaintext from %d legacy PAT records", removedPlainTokens)
	}

	// 初始化 Docker 服务(可选,失败仅记录告警)
	if ds, err := NewDockerService(c.Docker); err != nil {
		logx.Error("[Docker] service unavailable")
	} else {
		svcCtx.DockerService = ds
	}

	// 初始化容器日志采集器(可选,后台持续写入本地文件)
	if lc, err := NewLogCollector(c.Docker, c.Docker.LogDir, c.Docker.RetentionDays); err != nil {
		logx.Error("[LogCollector] unavailable")
	} else {
		svcCtx.LogCollector = lc
		lc.Start()
	}

	// 初始化 Worker 日志读取器（从 MongoDB 读取）
	svcCtx.WorkerLogReader = NewWorkerLogReader(svcCtx.MongoDB)

	// 初始化同步服务
	svcCtx.SyncMethods = svcsync.NewSyncMethods(
		svcCtx.NucleiTemplateModel,
		svcCtx.FingerprintModel,
		svcCtx.CustomPocModel,
		svcCtx.ActiveFingerprintModel,
		model.NewDirScanDictModel(svcCtx.MongoDB),
		model.NewSubdomainDictModel(svcCtx.MongoDB),
	)

	// 设置HTTP服务模型（用于启动时导入）
	svcCtx.SyncMethods.SetHttpServiceModel(svcCtx.HttpServiceModel)

	// 设置黑名单模型（用于启动时导入默认黑名单）
	svcCtx.SyncMethods.SetBlacklistModel(model.NewBlacklistConfigModel(svcCtx.MongoDB))

	// 设置弱口令字典模型（用于启动时导入默认字典）
	svcCtx.SyncMethods.SetWeakpassDictModel(svcCtx.WeakpassDictModel)

	// 初始化内置扫描模板
	svcsync.InitBuiltinTemplates(svcCtx.ScanTemplateModel)

	// 解析技术栈图标元数据（内嵌指纹数据，失败仅降级图标功能，不影响启动）
	svcCtx.TechIconMeta.Load()

	// 初始化 JSFinder 全局配置（不存在则写入内置默认值）
	svcsync.InitJSFinderConfig(model.NewJSFinderConfigModel(svcCtx.MongoDB))

	// 为已存在的内置模板补全 jsfinder 字段（标准扫描默认开启）
	svcsync.MigrateBuiltinTemplatesAddJSFinder(svcCtx.ScanTemplateModel)

	// 先校验角色名唯一索引再初始化内置角色，失败仅告警不阻塞启动。
	roleCtx, roleCancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := svcCtx.RoleModel.EnsureBuiltInRoles(roleCtx); err != nil {
		logx.Errorf("[Role] init built-in roles failed: %T", err)
	}
	roleCancel()

	ready = true
	return svcCtx, nil
}

// Close 在初始化中断或服务关闭时只释放一次共享资源。
func (s *ServiceContext) Close() {
	s.closeOnce.Do(func() {
		if s.QueryCache != nil {
			s.QueryCache.Stop()
		}
		if s.LogCollector != nil {
			s.LogCollector.Stop()
		}
		if docker, ok := s.DockerService.(interface{ Close() }); ok {
			docker.Close()
		}
		if s.RedisClient != nil {
			if err := s.RedisClient.Close(); err != nil {
				logx.Errorf("[Shutdown] close Redis: %T", err)
			}
		}
		if s.MongoClient != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.MongoClient.Disconnect(ctx); err != nil {
				logx.Errorf("[Shutdown] disconnect MongoDB: %T", err)
			}
		}
	})
}

// ConsoleRole reads a fresh snapshot for authorization. A stale administrator
// flag from a previous request must never survive a demotion. Only the built-in
// recovery role has unconditional access to the complete console.
func (s *ServiceContext) ConsoleRole(ctx context.Context, name string) (*model.Role, error) {
	role, err := s.RoleForAssignment(ctx, name)
	if err != nil || role == nil || name == model.RoleSuperadmin {
		return role, err
	}
	role.MenuPaths = model.AssignableMenuPaths(role.Name, role.IsSuperadmin, role.MenuPaths)
	return role, nil
}

// RoleForAssignment retains the original menu array for the conditional
// reservation. Only AssignableMenuPaths may be used as effective grants.
func (s *ServiceContext) RoleForAssignment(ctx context.Context, name string) (*model.Role, error) {
	if name == model.RoleSuperadmin {
		return &model.Role{Name: name, IsSuperadmin: true, MenuPaths: model.MenuPathList()}, nil
	}
	if name == "" || s.RoleModel == nil {
		return nil, nil
	}
	queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	role, err := s.RoleModel.FindByName(queryCtx, name)
	if err != nil || role == nil {
		return nil, err
	}
	// Apply the same restrictions to historical grants and live requests.
	if role.Name == model.RoleUser {
		role.IsSuperadmin = false
	}
	return role, nil
}

func (s *ServiceContext) IsAdminRole(ctx context.Context, roleName string) bool {
	if roleName == model.RoleSuperadmin || roleName == model.RoleAdmin {
		return true
	}
	role, err := s.ConsoleRole(ctx, roleName)
	return err == nil && role != nil && role.IsSuperadmin
}

// An unavailable or deleted role has no menu grants. Self-service profile
// access remains available outside the managed menu tree.
func (s *ServiceContext) MenuPathsForRole(ctx context.Context, roleName string) []string {
	role, err := s.ConsoleRole(ctx, roleName)
	if err != nil {
		logx.Errorf("[Role] query menu paths failed: %T", err)
	}
	if err != nil || role == nil || role.MenuPaths == nil {
		return []string{}
	}
	return role.MenuPaths
}

// ValidateWorkerKey 校验 Worker 密钥（双密钥接受）。
// 优先匹配环境变量 CSCAN_WORKER_KEY（默认 Worker 用，纯内存比较，无外部依赖），
// 再匹配 Redis install_key（手动探针用，可刷新、UI 展示）。
// 返回 (valid, infraError)：infraError=true 表示 Redis 基础设施故障（调用方应返回 503）。
func (s *ServiceContext) ValidateWorkerKey(ctx context.Context, providedKey string) (valid bool, infraError bool) {
	if providedKey == "" {
		return false, false
	}

	// 1. 优先校验环境变量默认密钥（内存比较，永不产生 infraError）
	if s.WorkerDefaultKey != "" &&
		subtle.ConstantTimeCompare([]byte(providedKey), []byte(s.WorkerDefaultKey)) == 1 {
		return true, false
	}

	// 2. 再校验 Redis install_key（手动探针用）
	keyCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	storedKey, err := s.RedisClient.Get(keyCtx, "cscan:worker:install_key").Result()
	cancel()

	if err != nil {
		if errors.Is(err, redis.Nil) {
			// install_key 未配置：默认密钥也未命中 → 无效（401），非基础设施故障
			return false, false
		}
		// Redis 基础设施故障 → infraError（503）
		logx.Errorf("[WorkerAuth] Redis unavailable during worker key validation: %T", err)
		return false, true
	}
	if storedKey == "" {
		return false, false
	}
	if subtle.ConstantTimeCompare([]byte(providedKey), []byte(storedKey)) == 1 {
		return true, false
	}
	return false, false
}

func (s *ServiceContext) GetAssetModel() *model.AssetModel {
	return model.NewAssetModel(s.MongoDB)
}

func (s *ServiceContext) GetMainTaskModel() *model.MainTaskModel {
	return model.NewMainTaskModel(s.MongoDB)
}

func (s *ServiceContext) GetVulModel() *model.VulModel {
	return model.NewVulModel(s.MongoDB)
}

func (s *ServiceContext) GetAssetHistoryModel() *model.AssetHistoryModel {
	return model.NewAssetHistoryModel(s.MongoDB)
}

func (s *ServiceContext) GetAssetTargetMetaModel() *model.AssetTargetMetaModel {
	return model.NewAssetTargetMetaModel(s.MongoDB)
}

// GetDirScanResultModel 获取目录扫描结果模型
func (s *ServiceContext) GetDirScanResultModel() *model.DirScanResultModel {
	return model.NewDirScanResultModel(s.MongoDB)
}

// RefreshTemplateCache 刷新模板元数据缓存
func (s *ServiceContext) RefreshTemplateCache() {
	ctx := context.Background()

	categories, err := s.NucleiTemplateModel.GetCategories(ctx)
	if err == nil {
		s.templateMu.Lock()
		s.TemplateCategories = categories
		s.templateMu.Unlock()
	}

	tags := []string{}

	stats, err := s.NucleiTemplateModel.GetStats(ctx)
	if err == nil {
		s.templateMu.Lock()
		s.TemplateStats = stats
		s.templateMu.Unlock()
	}

	s.templateMu.Lock()
	s.TemplateTags = tags
	s.templateMu.Unlock()

	s.templateMu.RLock()
	logx.Infof("[NucleiCache] Refreshed: %d categories, stats: %v", len(s.TemplateCategories), s.TemplateStats)
	s.templateMu.RUnlock()
}

// SyncNucleiTemplates 同步Nuclei模板
func (s *ServiceContext) SyncNucleiTemplates() {
	s.SyncMethods.SyncLocalTemplates()
}

// SyncWappalyzerFingerprints 同步Wappalyzer指纹
func (s *ServiceContext) SyncWappalyzerFingerprints() {
	s.SyncMethods.SyncWappalyzerFingerprints()
}

// ImportCustomPocAndFingerprints 导入自定义POC和指纹
func (s *ServiceContext) ImportCustomPocAndFingerprints() {
	s.SyncMethods.ImportCustomPocAndFingerprints()
}

func (s *ServiceContext) GetJSFinderResultModel() *model.JSFinderResultModel {
	return model.NewJSFinderResultModel(s.MongoDB)
}

func (s *ServiceContext) GetCertModel() *model.CertModel {
	return model.NewCertModel(s.MongoDB)
}

func (s *ServiceContext) GetExecutorTaskModel() *model.ExecutorTaskModel {
	if s.ExecutorTaskModel != nil {
		return s.ExecutorTaskModel
	}
	return model.NewExecutorTaskModel(s.MongoDB)
}
