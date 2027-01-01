package scanner

import (
	"time"
)

// ToolConfig 各 CLI 工具的固定配置
// 包含版本、路径、超时、内存限制、输出格式等元信息
type ToolConfig struct {
	Name           string
	BinaryName     string
	InstallCmd     string
	FixedVersion   string
	DefaultTimeout time.Duration
	// MemoryLimitMB 既是 Go 工具的软上限，也是并发限流的记账值，按实测峰值取整
	MemoryLimitMB int64
	JSONOutput    bool
	SilentOutput  bool
	// DisableUpdateCheck 工具支持 -duc/-disable-update-check 时置为 true，
	// 执行器会自动注入该参数，避免每次扫描访问 GitHub 检查新版本
	DisableUpdateCheck bool
	// Env 启动工具时追加的环境变量
	Env []string
}

// ToolConfigs 预置所有 CLI 工具的配置
var ToolConfigs = map[string]ToolConfig{
	"nuclei": {
		Name:               "nuclei",
		BinaryName:         "nuclei",
		InstallCmd:         "go install github.com/projectdiscovery/nuclei/v3/cmd/nuclei@v3.11.1",
		FixedVersion:       "v3.11.1",
		DefaultTimeout:     10 * time.Minute,
		MemoryLimitMB:      512,
		JSONOutput:         true,
		SilentOutput:       true,
		DisableUpdateCheck: true,
	},
	"httpx": {
		Name:               "httpx",
		BinaryName:         "httpx",
		InstallCmd:         "go install github.com/projectdiscovery/httpx/cmd/httpx@v1.13.1",
		FixedVersion:       "v1.13.1",
		DefaultTimeout:     5 * time.Minute,
		MemoryLimitMB:      512,
		JSONOutput:         true,
		SilentOutput:       true,
		DisableUpdateCheck: true,
	},
	"naabu": {
		Name:               "naabu",
		BinaryName:         "naabu",
		InstallCmd:         "go install github.com/projectdiscovery/naabu/v2/cmd/naabu@v2.8.0",
		FixedVersion:       "v2.8.0",
		DefaultTimeout:     15 * time.Minute,
		MemoryLimitMB:      512,
		JSONOutput:         true,
		SilentOutput:       true,
		DisableUpdateCheck: true,
	},
	"subfinder": {
		Name:               "subfinder",
		BinaryName:         "subfinder",
		InstallCmd:         "go install github.com/projectdiscovery/subfinder/v2/cmd/subfinder@v2.17.0",
		FixedVersion:       "v2.17.0",
		DefaultTimeout:     10 * time.Minute,
		MemoryLimitMB:      384,
		JSONOutput:         true,
		SilentOutput:       true,
		DisableUpdateCheck: true,
		// crtsh 数据源会绕过 -proxy 直连 crt.sh 的 PostgreSQL，慢查询还会拖过进程时限、丢掉全部结果。
		// 无效端口让它在联网之前就放弃这条路径，改用受 -proxy 约束的 HTTPS 接口。
		Env: []string{"PGPORT=disabled"},
	},
	"ffuf": {
		Name:           "ffuf",
		BinaryName:     "ffuf",
		InstallCmd:     "go install github.com/ffuf/ffuf/v2@v2.3.0",
		FixedVersion:   "v2.3.0",
		DefaultTimeout: 10 * time.Minute,
		MemoryLimitMB:  128,
		JSONOutput:     true,
		SilentOutput:   false,
	},
	"feroxbuster": {
		Name:           "feroxbuster",
		BinaryName:     "feroxbuster",
		InstallCmd:     "https://github.com/epi052/feroxbuster/releases/latest/download/x86_64-linux-feroxbuster.tar.gz",
		FixedVersion:   "latest",
		DefaultTimeout: 10 * time.Minute,
		MemoryLimitMB:  384,
		JSONOutput:     true,
		SilentOutput:   true,
	},
	"fingerprintx": {
		Name:           "fingerprintx",
		BinaryName:     "fingerprintx",
		InstallCmd:     "go install github.com/praetorian-inc/fingerprintx/cmd/fingerprintx@v1.1.19",
		FixedVersion:   "v1.1.19",
		DefaultTimeout: 3 * time.Minute,
		MemoryLimitMB:  256,
		JSONOutput:     true,
		SilentOutput:   false,
	},
	"dnsx": {
		Name:               "dnsx",
		BinaryName:         "dnsx",
		InstallCmd:         "go install github.com/projectdiscovery/dnsx/cmd/dnsx@v1.3.1",
		FixedVersion:       "v1.3.1",
		DefaultTimeout:     3 * time.Minute,
		MemoryLimitMB:      128,
		JSONOutput:         true,
		SilentOutput:       true,
		DisableUpdateCheck: true,
	},
}

// GetToolConfig 获取工具配置
func GetToolConfig(name string) (ToolConfig, bool) {
	cfg, ok := ToolConfigs[name]
	return cfg, ok
}

// NewExecutorForTool 按工具名从 ToolConfigs 构造 CmdExecutor
func NewExecutorForTool(name string) *CmdExecutor {
	cfg := ToolConfigs[name]
	return NewCmdExecutor(cfg.BinaryName, cfg.MemoryLimitMB, cfg.DefaultTimeout)
}

// presetForBinary 返回按二进制名匹配的固定注入参数与环境变量
func presetForBinary(binaryName string) (args, env []string) {
	for _, cfg := range ToolConfigs {
		if cfg.BinaryName != binaryName {
			continue
		}
		if cfg.DisableUpdateCheck {
			args = []string{"-duc"}
		}
		return args, cfg.Env
	}
	return nil, nil
}
