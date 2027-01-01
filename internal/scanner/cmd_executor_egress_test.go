package scanner

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"cscan/internal/egress"
	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

// TestHelperProcess 把 "--" 之后的参数原样打印，用来断言执行器实际启动的命令行；
// 设置 CSC_EGRESS_HELPER_STDERR 时改为在 stderr 上回显参数并以非零状态退出。
func TestHelperProcess(t *testing.T) {
	if os.Getenv("CSCAN_EGRESS_HELPER") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			if os.Getenv("CSCAN_EGRESS_HELPER_STDERR") == "1" {
				fmt.Fprintf(os.Stderr, "dial %s failed\nProxy-Authorization: Basic cHJpdmF0ZS1maXh0dXJl\n", os.Args[i+1:])
				os.Exit(2)
			}
			json.NewEncoder(os.Stdout).Encode(os.Args[i+1:])
			os.Exit(0)
		}
	}
	os.Exit(2)
}

// routeTo 返回经指定地址出站的上下文。
func routeTo(addr, scheme, user, pass string) context.Context {
	host, service, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(service)
	route := egress.NewRoute(egress.Candidate{NodeID: "node", Name: "Office", Protocol: scheme, Host: host, Port: port, Username: user, Password: pass})
	return egress.WithRoute(context.Background(), route)
}

// helperExecutor 用测试二进制代替外部工具，让它按指定工具名决定出口参数。
func helperExecutor(tool string) *CmdExecutor {
	executor := NewCmdExecutor(os.Args[0], 0, time.Minute)
	executor.tool = tool
	return executor
}

var helperEnv = append(os.Environ(), "CSCAN_EGRESS_HELPER=1")

func helperArgs(tail ...string) []string {
	return append([]string{"-test.run=^TestHelperProcess$", "--"}, tail...)
}

func helperOutput(t *testing.T, output string) []string {
	t.Helper()
	var args []string
	require.NoError(t, json.Unmarshal([]byte(strings.TrimSpace(output)), &args))
	return args
}

func TestCmdExecutorInjectsEgressArgs(t *testing.T) {
	proxy := egresstest.NewHTTP(t, "", "")
	ctx := routeTo(proxy.Address(), "http", "team", "private-fixture")
	want := []string{"https://target.example", "-proxy", "http://team:private-fixture@" + proxy.Address()}

	t.Run("Execute", func(t *testing.T) {
		result, err := helperExecutor("nuclei").Execute(ctx, helperArgs("https://target.example"), ExecuteOpts{Env: helperEnv})
		require.NoError(t, err)
		require.Equal(t, want, helperOutput(t, result.Stdout))
	})
	t.Run("StreamLines", func(t *testing.T) {
		var lines []string
		handler := func(line string) (bool, error) {
			lines = append(lines, line)
			return true, nil
		}
		err := helperExecutor("nuclei").StreamLines(ctx, helperArgs("https://target.example"), handler, ExecuteOpts{Env: helperEnv})
		require.NoError(t, err)
		require.Len(t, lines, 1)
		require.Equal(t, want, helperOutput(t, lines[0]))
	})
	// 每次启动前都与代理完成一次握手，握手只访问代理本身。
	require.Len(t, proxy.Requests(), 2)
	for _, request := range proxy.Requests() {
		require.Equal(t, "GET", request.Method)
		require.Equal(t, egresstest.Basic("team", "private-fixture"), request.Auth)
	}

	t.Run("tools that cannot use the exit are refused", func(t *testing.T) {
		// HTTP 代理下这些工具没有代理能力：不得原样启动而直连，必须拒绝。
		for _, tool := range []string{"nmap", "masscan", "fingerprintx", "dnsx", "naabu"} {
			result, err := helperExecutor(tool).Execute(ctx, helperArgs("target"), ExecuteOpts{Env: helperEnv})
			require.Error(t, err, tool)
			require.Contains(t, result.Stderr, "无法经扫描出口工作", tool)
			require.Empty(t, result.Stdout, tool)
			err = helperExecutor(tool).StreamLines(ctx, helperArgs("target"), func(string) (bool, error) { return true, nil }, ExecuteOpts{Env: helperEnv})
			require.Error(t, err, tool)
		}
	})
	t.Run("socks5 exit carries naabu and dnsx", func(t *testing.T) {
		proxy := egresstest.NewSocks(t, "", "")
		socks := routeTo(proxy.Address(), "socks5", "", "")
		result, err := helperExecutor("naabu").Execute(socks, helperArgs("target"), ExecuteOpts{Env: helperEnv})
		require.NoError(t, err)
		require.Equal(t, []string{"target", "-proxy", proxy.Address(), "-dns-order", "p"}, helperOutput(t, result.Stdout))
		result, err = helperExecutor("dnsx").Execute(socks, helperArgs("target"), ExecuteOpts{Env: helperEnv})
		require.NoError(t, err)
		require.Equal(t, []string{"target", "-proxy", "socks5://" + proxy.Address()}, helperOutput(t, result.Stdout))
	})
	t.Run("no route keeps the command line", func(t *testing.T) {
		result, err := helperExecutor("nuclei").Execute(context.Background(), helperArgs("target"), ExecuteOpts{Env: helperEnv})
		require.NoError(t, err)
		require.Equal(t, []string{"target"}, helperOutput(t, result.Stdout))
	})
}

// 开启审计后工具改经本机转发端口出站，凭据仍交给代理校验；端口随工具退出关闭。解析请求不审计，dnsx 直接使用代理。
func TestCmdExecutorRelaysAuditedTools(t *testing.T) {
	proxy := egresstest.NewSocks(t, "team", "private-fixture")
	ctx := routeTo(proxy.Address(), "socks5", "team", "private-fixture")
	auditTraffic(ctx)
	requireRelay := func(t *testing.T, output string) {
		t.Helper()
		args := helperOutput(t, output)
		require.Equal(t, []string{"target", "-proxy"}, args[:2])
		relay, err := url.Parse(args[2])
		require.NoError(t, err)
		require.Equal(t, "127.0.0.1", relay.Hostname())
		require.NotEqual(t, proxy.Address(), relay.Host)
		require.Equal(t, "team:private-fixture", relay.User.String())
		_, err = net.DialTimeout("tcp", relay.Host, 3*time.Second)
		require.Error(t, err, "the relay must close with the tool")
	}
	t.Run("Execute", func(t *testing.T) {
		result, err := helperExecutor("nuclei").Execute(ctx, helperArgs("target"), ExecuteOpts{Env: helperEnv})
		require.NoError(t, err)
		requireRelay(t, result.Stdout)
	})
	t.Run("StreamLines", func(t *testing.T) {
		var output string
		err := helperExecutor("nuclei").StreamLines(ctx, helperArgs("target"), func(line string) (bool, error) {
			output = line
			return true, nil
		}, ExecuteOpts{Env: helperEnv})
		require.NoError(t, err)
		requireRelay(t, output)
	})
	t.Run("dnsx", func(t *testing.T) {
		result, err := helperExecutor("dnsx").Execute(ctx, helperArgs("target"), ExecuteOpts{Env: helperEnv})
		require.NoError(t, err)
		require.Equal(t, []string{"target", "-proxy", "socks5://team:private-fixture@" + proxy.Address()}, helperOutput(t, result.Stdout))
	})
}

func TestRedactOutput(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"dial http://office:private-fixture@192.0.2.9:8080/ failed", "dial http://<redacted>@192.0.2.9:8080/ failed"},
		{"socks5h://office:private-fixture@[2001:db8::1]:1080", "socks5h://<redacted>@[2001:db8::1]:1080"},
		{"Proxy-Authorization: Basic cHJpdmF0ZQ==", "Proxy-Authorization: Basic <redacted>"},
		{"proxy 192.0.2.9:8080: connection refused", "proxy 192.0.2.9:8080: connection refused"},
		{"http://192.0.2.9:8080/path?x=1", "http://192.0.2.9:8080/path?x=1"},
	} {
		require.Equal(t, tc.want, redactOutput(tc.in), tc.in)
	}
}

// 工具出错时可能回显带凭据的启动参数；stderr 会被写进任务错误与日志，返回前必须脱敏。
func TestCmdExecutorRedactsToolStderr(t *testing.T) {
	tail := "http://office:private-fixture@192.0.2.9:8080"
	result, err := helperExecutor("nuclei").Execute(context.Background(), helperArgs(tail),
		ExecuteOpts{Env: append(os.Environ(), "CSCAN_EGRESS_HELPER=1", "CSCAN_EGRESS_HELPER_STDERR=1")})
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	require.Equal(t, 2, result.ExitCode)
	require.NotContains(t, result.Stderr, "private-fixture")
	require.NotContains(t, result.Stderr, "cHJpdmF0ZQ")
	require.Contains(t, result.Stderr, "http://<redacted>@192.0.2.9:8080")
}

func TestCmdExecutorRefusesUnhealthyEgress(t *testing.T) {
	ctx := routeTo(egresstest.ClosedAddr(t), "http", "", "")

	// 程序路径故意不存在：出口不可用时不会走到启动这一步。
	executor := helperExecutor("nuclei")
	executor.binaryPath = "cscan-missing-binary"
	var failure *egress.Error
	result, err := executor.Execute(ctx, helperArgs("target"), ExecuteOpts{Env: helperEnv})
	require.ErrorAs(t, err, &failure)
	require.Equal(t, egress.Unreachable, failure.Kind)
	require.Contains(t, result.Stderr, "代理不可达")

	err = executor.StreamLines(ctx, helperArgs("target"), func(string) (bool, error) { return true, nil }, ExecuteOpts{Env: helperEnv})
	require.ErrorAs(t, err, &failure)
	require.Equal(t, egress.Unreachable, failure.Kind)
}

func TestFormatCommandLineRedactsProxyCredentials(t *testing.T) {
	line := FormatCommandLine("naabu", []string{"-host", "192.0.2.1", "-proxy", "192.0.2.9:1080", "-proxy-auth", "office:private-fixture"})
	require.NotContains(t, line, "private-fixture")
	require.Contains(t, line, "<redacted>")
	for _, binary := range []string{"nuclei", "httpx", "subfinder", "feroxbuster"} {
		line = FormatCommandLine(binary, []string{"-proxy", "http://office:private-fixture@192.0.2.9:8080"})
		require.NotContains(t, line, "private-fixture", binary)
	}
	require.NotContains(t, FormatCommandLine("ffuf", []string{"-x", "socks5://office:private-fixture@192.0.2.9:1080"}), "private-fixture")
}
