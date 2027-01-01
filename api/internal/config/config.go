package config

import (
	"os"

	"github.com/zeromicro/go-zero/core/stores/redis"
	"github.com/zeromicro/go-zero/rest"
)

type Config struct {
	rest.RestConf
	Auth struct {
		AccessSecret string `json:",optional"` // 可留空，由 CSCAN_JWT_SECRET 注入
		AccessExpire int64
	}
	Mongo struct {
		Uri    string
		DbName string
	}
	Redis        redis.RedisConf
	Docker       DockerConfig     `json:",optional"`
	ScanPolicy   ScanPolicyConfig `json:",optional"`
	MCPPublicURL string           `json:",optional"`
	AIConfigKey  string           `json:"-"`
}

// ScanPolicyConfig bounds the scope a single scan task may cover. Zero values keep the
// defaults in common.DefaultTargetPolicy. Prefix and span bounds are clamped to the
// scanner's per-range expansion limit so an accepted target is always fully scanned.
type ScanPolicyConfig struct {
	MaxTargets    int `json:",optional"` // non-comment target lines per task
	MinIPv4Prefix int `json:",optional"` // rejects IPv4 CIDRs broader than this prefix (floor /20)
	MinIPv6Prefix int `json:",optional"` // rejects IPv6 CIDRs broader than this prefix (floor /116)
	MaxRangeSpan  int `json:",optional"` // max addresses in an a.b.c.d-e.f.g.h range (cap 4096)
}

// DockerConfig Docker 守护连接与容器发现配置
type DockerConfig struct {
	Host            string   `json:",optional"`
	ContainerPrefix string   `json:",optional"`
	ImageRegistry   string   `json:",optional"`
	ExtraNames      []string `json:",optional"`
	LogDir          string   `json:",optional"` // 容器日志本地存储目录,默认 log/containers
	RetentionDays   int      `json:",optional"` // 日志保留天数,默认 7
}

// LoadSecretFromEnv 从环境变量加载敏感与基础设施配置，优先级高于配置文件。
// 对齐 12-factor：容器部署时所有可变配置经环境变量注入，无需 envsubst 渲染模板，
// 也避免密码中的特殊字符（@:/ 等）在模板替换时破坏连接串。
func (c *Config) LoadSecretFromEnv() {
	if v := os.Getenv("CSCAN_MCP_PUBLIC_URL"); v != "" {
		c.MCPPublicURL = v
	}
	if v := os.Getenv("CSCAN_JWT_SECRET"); v != "" {
		c.Auth.AccessSecret = v
	}
	// Resolve before cscan.go generates an ephemeral development JWT secret.
	// Never encrypt persistent settings with a key that disappears on restart.
	c.AIConfigKey = os.Getenv("CSCAN_AI_CONFIG_KEY")
	if c.AIConfigKey == "" {
		c.AIConfigKey = c.Auth.AccessSecret
	}
	if v := os.Getenv("CSCAN_MONGO_URI"); v != "" {
		c.Mongo.Uri = v
	}
	if v := os.Getenv("CSCAN_MONGO_DB"); v != "" {
		c.Mongo.DbName = v
	}
	if v := os.Getenv("CSCAN_REDIS_HOST"); v != "" {
		c.Redis.Host = v
	}
	if v := os.Getenv("CSCAN_REDIS_PASSWORD"); v != "" {
		c.Redis.Pass = v
	}
}
