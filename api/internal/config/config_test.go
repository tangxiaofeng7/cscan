package config

import (
	"os"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/core/conf"
)

func clearSecretEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"CSCAN_JWT_SECRET", "CSCAN_AI_CONFIG_KEY", "CSCAN_MONGO_URI", "CSCAN_MONGO_DB", "CSCAN_REDIS_HOST", "CSCAN_REDIS_PASSWORD"} {
		t.Setenv(k, "")
	}
}

func TestAIConfigKeySource(t *testing.T) {
	clearSecretEnv(t)
	var c Config
	c.LoadSecretFromEnv()
	c.Auth.AccessSecret = "temporary"
	if c.AIConfigKey != "" {
		t.Fatal("temporary JWT secrets must not protect persistent settings")
	}
	t.Setenv("CSCAN_JWT_SECRET", "persistent")
	c.LoadSecretFromEnv()
	if c.AIConfigKey != "persistent" {
		t.Fatal("missing stable fallback key")
	}
	t.Setenv("CSCAN_AI_CONFIG_KEY", "dedicated")
	c.LoadSecretFromEnv()
	if c.AIConfigKey != "dedicated" || c.Auth.AccessSecret != "persistent" {
		t.Fatal("dedicated key should not change JWT signing")
	}
}

// 随附配置要求密钥留空、由环境变量注入。go-zero 1.11 起 YAML 空值不再等同空字符串，
// 写成 `AccessSecret:` 的自定义配置也要能启动。
func TestShippedConfigAllowsBlankSecret(t *testing.T) {
	shipped, err := os.ReadFile("../../../docker/cscan-api.yaml")
	if err != nil {
		t.Fatal(err)
	}
	blank := strings.Replace(string(shipped), `AccessSecret: ""`, "AccessSecret:", 1)
	if blank == string(shipped) {
		t.Fatal("the shipped configuration no longer leaves the secret empty")
	}
	for name, content := range map[string]string{"empty string": string(shipped), "blank": blank} {
		var c Config
		if err := conf.LoadFromYamlBytes([]byte(content), &c); err != nil {
			t.Errorf("%s: %v", name, err)
		} else if c.Auth.AccessSecret != "" || c.Auth.AccessExpire != 86400 {
			t.Errorf("%s: unexpected auth settings", name)
		}
	}
}

// TestLoadSecretFromEnv 验证环境变量优先级高于配置文件默认值。
// 对齐 12-factor：所有可变配置经环境变量注入，部署无需 envsubst 渲染。
func TestLoadSecretFromEnv(t *testing.T) {
	clearSecretEnv(t)
	// 排列：env 变量名 → 设置值 → 期望覆盖到的配置字段
	cases := []struct {
		name, envKey, envVal, expectField string
		set                               func(c *Config) string
	}{
		{"JWT", "CSCAN_JWT_SECRET", "jwt-abc", "AccessSecret", func(c *Config) string { return c.Auth.AccessSecret }},
		{"MongoURI", "CSCAN_MONGO_URI", "mongodb://u:p@host:27017/db?authSource=admin", "Mongo.Uri", func(c *Config) string { return c.Mongo.Uri }},
		{"MongoDB", "CSCAN_MONGO_DB", "custom-db", "Mongo.DbName", func(c *Config) string { return c.Mongo.DbName }},
		{"RedisHost", "CSCAN_REDIS_HOST", "redis:6379", "Redis.Host", func(c *Config) string { return c.Redis.Host }},
		{"RedisPass", "CSCAN_REDIS_PASSWORD", "secret-pass", "Redis.Pass", func(c *Config) string { return c.Redis.Pass }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.envKey, tc.envVal)
			c := Config{}
			c.LoadSecretFromEnv()
			if got := tc.set(&c); got != tc.envVal {
				t.Fatalf("%s override failed", tc.expectField)
			}
		})
	}
}

// TestLoadSecretFromEnv_EmptyKeepsDefault 验证环境变量为空时不覆盖配置默认值。
func TestLoadSecretFromEnv_EmptyKeepsDefault(t *testing.T) {
	clearSecretEnv(t)
	c := Config{}
	c.Auth.AccessSecret = "preset-jwt"
	c.Mongo.Uri = "mongodb://preset:27017"
	c.Mongo.DbName = "preset-db"
	c.Redis.Host = "preset-redis:6379"
	c.Redis.Pass = "preset-pass"

	c.LoadSecretFromEnv()

	if c.Auth.AccessSecret != "preset-jwt" {
		t.Fatal("AccessSecret overwritten")
	}
	if c.Mongo.Uri != "mongodb://preset:27017" {
		t.Fatal("Mongo.Uri overwritten")
	}
	if c.Mongo.DbName != "preset-db" {
		t.Fatal("Mongo.DbName overwritten")
	}
	if c.Redis.Host != "preset-redis:6379" {
		t.Fatal("Redis.Host overwritten")
	}
	if c.Redis.Pass != "preset-pass" {
		t.Fatal("Redis.Pass overwritten")
	}
}
