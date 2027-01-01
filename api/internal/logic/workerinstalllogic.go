package logic

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/workerkey"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"
)

// WorkerInstallLogic Worker安装逻辑
type WorkerInstallLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewWorkerInstallLogic(ctx context.Context, svcCtx *svc.ServiceContext) *WorkerInstallLogic {
	return &WorkerInstallLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// generateInstallKey 生成安装密钥
// 修复 C-22：原忽略 rand.Read 错误，若 crypto/rand 故障 bytes 为全零，
// 将生成可预测的 "0000000000000000"。现检查错误，失败时 panic（启动期安全）。
func generateInstallKey() string {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		// crypto/rand 故障属于严重系统问题，安全敏感场景应快速失败
		logx.Errorf("[WorkerInstall] crypto/rand failed: %v", err)
		panic(fmt.Sprintf("crypto/rand failed during install key generation: %v", err))
	}
	return hex.EncodeToString(bytes)[:16]
}

const workerInstallKey = "cscan:worker:install_key"

// 只有确认键不存在时允许首次创建。并发创建时读取首个写入的值，不能隐式轮换。
func (l *WorkerInstallLogic) loadInstallKey() (string, error) {
	rdb := l.svcCtx.RedisClient
	key, err := rdb.Get(l.ctx, workerInstallKey).Result()
	if !errors.Is(err, redis.Nil) {
		return key, err
	}
	key = generateInstallKey()
	created, err := rdb.SetNX(l.ctx, workerInstallKey, key, 0).Result()
	if err != nil {
		return "", err
	}
	if !created {
		return rdb.Get(l.ctx, workerInstallKey).Result()
	}
	l.Logger.Info("[WorkerInstall] Generated new install key")
	return key, nil
}

// GetInstallCommand 获取Worker安装命令
func (l *WorkerInstallLogic) GetInstallCommand(req *types.WorkerInstallCommandReq) (*types.WorkerInstallCommandResp, error) {
	installKey, err := l.loadInstallKey()
	if err != nil || installKey == "" {
		return &types.WorkerInstallCommandResp{Code: 503, Msg: "无法获取有效的安装密钥"}, nil
	}

	// 构建API服务地址
	// 优先使用请求参数中的主机名，端口始终使用配置中的 API 端口
	serverAddr := req.ServerAddr
	// 移除 serverAddr 中的协议前缀，统一处理；https 入口经反代提供 TLS，下载地址沿用该协议
	scheme := "http"
	serverAddrClean := serverAddr
	if len(serverAddrClean) > 8 && serverAddrClean[:8] == "https://" {
		serverAddrClean = serverAddrClean[8:]
		scheme = "https"
	} else if len(serverAddrClean) > 7 && serverAddrClean[:7] == "http://" {
		serverAddrClean = serverAddrClean[7:]
	}
	// Worker 默认拒绝明文传输安装密钥；非 TLS 地址必须随命令显式放行
	allowPlaintext := scheme == "http"

	// 从配置中获取 API 服务端口
	apiPort := l.svcCtx.Config.Port
	if apiPort == 0 {
		apiPort = 8888 // 默认端口
	}

	// 如果前端没有传地址，或者只传了主机名，则使用配置中的端口
	if serverAddrClean == "" {
		serverAddrClean = fmt.Sprintf("localhost:%d", apiPort)
	} else {
		// 提取主机名部分（去掉可能的端口），然后使用配置中的端口
		host := serverAddrClean
		if idx := len(host) - 1; idx > 0 {
			for i := len(host) - 1; i >= 0; i-- {
				if host[i] == ':' {
					host = host[:i]
					break
				}
				if host[i] == ']' || host[i] < '0' || host[i] > '9' {
					break
				}
			}
		}
		serverAddrClean = fmt.Sprintf("%s:%d", host, apiPort)
	}

	// 生成各平台的安装命令（单端口通信，只需 -k 和 -s 参数）
	commands := make(map[string]string)

	// Worker 默认拒绝经明文连接传输安装密钥，命令须显式放行（与 worker.ResolveServerAddr 一致）
	linuxEnv, psEnv, cmdEnv := "", "", ""
	if allowPlaintext {
		linuxEnv, psEnv, cmdEnv = "CSCAN_ALLOW_PLAINTEXT=1 ", `$env:CSCAN_ALLOW_PLAINTEXT="1"; `, "set CSCAN_ALLOW_PLAINTEXT=1 && "
	}

	// Linux安装命令
	commands["linux"] = fmt.Sprintf(
		`curl -fsSL %s://%s/api/v1/worker/download?os=linux -o cscan-worker && chmod +x cscan-worker && %s./cscan-worker -k %s -s %s`,
		scheme, serverAddrClean, linuxEnv, installKey, serverAddrClean,
	)

	// Linux一键安装（后台运行）
	commands["linux_daemon"] = fmt.Sprintf(
		`curl -fsSL %s://%s/api/v1/worker/download?os=linux -o cscan-worker && chmod +x cscan-worker && %snohup ./cscan-worker -k %s -s %s > /dev/null 2>&1 &`,
		scheme, serverAddrClean, linuxEnv, installKey, serverAddrClean,
	)

	// Windows安装命令（PowerShell）
	commands["windows"] = fmt.Sprintf(
		`Invoke-WebRequest -Uri "%s://%s/api/v1/worker/download?os=windows" -OutFile cscan-worker.exe; %s.\cscan-worker.exe -k %s -s %s`,
		scheme, serverAddrClean, psEnv, installKey, serverAddrClean,
	)

	// Windows安装命令（CMD + certutil）
	commands["windows_cmd"] = fmt.Sprintf(
		`certutil -urlcache -split -f %s://%s/api/v1/worker/download?os=windows cscan-worker.exe && %scscan-worker.exe -k %s -s %s`,
		scheme, serverAddrClean, cmdEnv, installKey, serverAddrClean,
	)

	// // macOS安装命令
	// commands["darwin"] = fmt.Sprintf(
	// 	`curl -fsSL http://%s/api/v1/worker/download?os=darwin -o cscan-worker && chmod +x cscan-worker && ./cscan-worker -k %s -s %s`,
	// 	serverAddrClean, installKey, serverAddrClean,
	// )

	// MongoDB 直连地址（供分布式 Worker 直连数据库）
	mongoURI := l.svcCtx.Config.Mongo.Uri
	if mongoURI == "" {
		mongoURI = "mongodb://localhost:27017/cscan"
	}

	// Redis 直连地址（供分布式 Worker 直连调度层）
	redisAddr := l.svcCtx.Config.Redis.Host
	if redisAddr == "" {
		redisAddr = "localhost:6379"
	}

	return &types.WorkerInstallCommandResp{
		Code:           0,
		Msg:            "success",
		InstallKey:     installKey,
		ServerAddr:     serverAddrClean,
		AllowPlaintext: allowPlaintext, // 前端据此在环境变量命令中补充 CSCAN_ALLOW_PLAINTEXT=1
		RpcAddr:        "",             // 已废弃，Worker 不再直接连接 RPC
		RedisAddr:      redisAddr,
		RedisPassword:  l.svcCtx.Config.Redis.Pass,
		MongoUri:       mongoURI,
		Commands:       commands,
	}, nil
}

// RefreshInstallKey 刷新安装密钥
func (l *WorkerInstallLogic) RefreshInstallKey() (*types.WorkerRefreshKeyResp, error) {
	rdb := l.svcCtx.RedisClient

	// 生成新的安装密钥
	newKey := generateInstallKey()

	// 保存到Redis
	if err := rdb.Set(l.ctx, workerInstallKey, newKey, 0).Err(); err != nil {
		return &types.WorkerRefreshKeyResp{Code: 503, Msg: "安装密钥刷新失败"}, nil
	}

	l.Logger.Info("[WorkerInstall] Refreshed install key")

	return &types.WorkerRefreshKeyResp{
		Code:       0,
		Msg:        "安装密钥已刷新",
		InstallKey: newKey,
	}, nil
}

// ValidateInstallKey 验证安装密钥
// 双密钥接受：环境变量 CSCAN_WORKER_KEY（默认 Worker）或 Redis install_key（手动探针）。
// 区分 redis.Nil（未配置→401）与其他 Redis 错误（→503）。
func (l *WorkerInstallLogic) ValidateInstallKey(req *types.WorkerValidateKeyReq) (*types.WorkerValidateKeyResp, error) {
	valid, infraError := l.svcCtx.ValidateWorkerKey(l.ctx, req.InstallKey)
	if infraError {
		return &types.WorkerValidateKeyResp{
			Code:  503,
			Msg:   "认证服务暂时不可用",
			Valid: false,
		}, nil
	}
	if !valid {
		l.Logger.Error("[WorkerInstall] Invalid install key attempt")
		return &types.WorkerValidateKeyResp{
			Code:  401,
			Msg:   "安装密钥无效",
			Valid: false,
		}, nil
	}

	if !workerkey.ValidName(req.WorkerName) {
		return &types.WorkerValidateKeyResp{Code: 400, Msg: "节点名称无效"}, nil
	}

	// 记录Worker注册信息
	workerInfo, err := json.Marshal(map[string]string{
		"ip": req.WorkerIP, "os": req.WorkerOS, "arch": req.WorkerArch,
		"registerTime": time.Now().Format("2006-01-02 15:04:05"),
	})
	registerKey := fmt.Sprintf("cscan:worker:register:%s", req.WorkerName)
	if err != nil || l.svcCtx.RedisClient.Set(l.ctx, registerKey, workerInfo, 24*time.Hour).Err() != nil {
		return &types.WorkerValidateKeyResp{Code: 503, Msg: "节点注册信息保存失败"}, nil
	}

	l.Logger.Infof("[WorkerInstall] Worker registered: name=%s, ip=%s, os=%s, arch=%s",
		req.WorkerName, req.WorkerIP, req.WorkerOS, req.WorkerArch)

	return &types.WorkerValidateKeyResp{
		Code:  0,
		Msg:   "验证成功",
		Valid: true,
	}, nil
}
