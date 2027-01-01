package handler

import (
	"encoding/csv"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
)

// This inventory is for offline review only. A mapping describes a restricted
// business result, never an HTTP forwarding rule or a source of authority.
func TestMCPRouteCoverage(t *testing.T) {
	covered := map[string][]string{
		"POST /api/v1/organization/list": {"list_projects", "list_projects_data", "get_project"},
		"POST /api/v1/task/list":         {"list_tasks"},
		"POST /api/v1/task/detail":       {"get_task"},
		"POST /api/v1/asset/list":        {"get_inventory_summary", "count_assets", "list_assets"},
		"POST /api/v1/asset/detail":      {"get_asset_detail"},
		"GET /api/open/v1/assets":        {"list_assets"},
		"GET /api/open/v1/assets/:id":    {"get_asset_detail"},
	}
	var cfg rest.RestConf
	require.NoError(t, conf.FillDefault(&cfg))
	cfg.Name, cfg.DevServer.Enabled = "mcp-coverage", false
	server, err := rest.NewServer(cfg)
	require.NoError(t, err)
	t.Cleanup(server.Stop)
	// Route registration reads Redis options. The test makes no requests.
	s := &svc.ServiceContext{RedisClient: redis.NewClient(&redis.Options{Addr: "127.0.0.1:0"})}
	t.Cleanup(func() { _ = s.RedisClient.Close() })
	t.Cleanup(registerHTTPRoutes(server, s, nil))
	protected := map[string]bool{}
	for _, r := range registeredRoutes(t, s) {
		protected[r.Method+" "+r.Path] = true
	}
	catalog := map[string]types.UserTokenScopeRoute{}
	for _, routes := range middleware.TokenScopeRoutes(&model.Role{Name: model.RoleSuperadmin}) {
		for _, r := range routes {
			key := r.Method + " " + r.Path
			require.True(t, protected[key], key)
			catalog[key] = r
		}
	}
	all := map[string]bool{}
	for _, route := range server.Routes() {
		key := route.Method + " " + route.Path
		require.False(t, all[key], key)
		all[key] = true
	}
	for key := range protected {
		require.True(t, all[key], key)
	}
	tools := map[string]bool{}
	for key, names := range covered {
		require.True(t, catalog[key].OrgBound, key)
		for _, tool := range names {
			tools[tool] = true
		}
	}
	require.ElementsMatch(t, model.LegacyMCPTools(), slices.Collect(maps.Keys(tools)))
	restricted := map[string]string{}
	personal := map[string]string{}
	policies := middleware.MCPReadPolicies()
	for _, tool := range slices.Sorted(maps.Keys(policies)) {
		policy := policies[tool]
		require.False(t, tools[tool], tool)
		require.NotEmpty(t, policy.Routes, tool)
		require.NotEmpty(t, policy.Result, tool)
		for _, key := range append(slices.Clone(policy.Routes), policy.Also...) {
			require.True(t, all[key], key)
			require.Equal(t, []string{middleware.ActionRead}, catalog[key].Actions, key)
		}
		for _, key := range policy.Routes {
			// Multiple restricted projections can use the same console route.
			// Keep the tool names and their corresponding limits in stable order.
			require.NotContains(t, covered[key], tool)
			if model.IsPersonalTool(tool) {
				require.NotContains(t, covered, key)
				require.False(t, model.HasPlatformSummary([]string{tool}))
				require.Len(t, policy.Routes, 1)
				personal[key] = policy.Result
			} else {
				if len(covered[key]) > 0 {
					require.Contains(t, restricted, key)
					restricted[key] += " / "
				}
				restricted[key] += policy.Result
			}
			covered[key] = append(covered[key], tool)
		}
		tools[tool] = true
	}
	require.ElementsMatch(t, model.MCPTools(), slices.Collect(maps.Keys(tools)))
	require.ElementsMatch(t, model.MCPTools(), middleware.MCPAllowedTools(&model.Role{Name: model.RoleSuperadmin}, model.MCPTools(), true))
	// The five formerly withheld interfaces now return their native result.
	require.ElementsMatch(t, []string{
		"POST /api/v1/fingerprint/batchProgress", "POST /api/v1/fingerprint/batchResult",
		"POST /api/v1/poc/queryResult", "POST /api/v1/onlineapi/search", "POST /api/v1/task/chunk/preview",
	}, slices.Collect(maps.Keys(personal)))
	require.Len(t, restricted, 96)
	require.Equal(t, []string{"list_inventory_records", "list_surface_services"}, covered["POST /api/v1/asset/inventory"])
	require.Equal(t, []string{"list_review_records", "list_surface_directories"}, covered["POST /api/v1/dirscan/result/list"])
	require.Equal(t, []string{"list_review_records", "list_surface_js", "list_surface_sensitive_info"}, covered["POST /api/v1/jsfinder/list"])
	require.Equal(t, []string{"list_remediation_records", "list_surface_vulnerabilities"}, covered["POST /api/v1/vul/list"])
	rows := [][]string{{"方法", "路径", "原有入口", "普通令牌支持组织限制", "所需权限项数", "MCP 处置", "对应工具", "适用范围或保留原因"}}
	bounded, joint := 0, 0
	for _, key := range slices.Sorted(maps.Keys(all)) {
		method, path, _ := strings.Cut(key, " ")
		entry, bound, count := "独立入口", "—", "—"
		status, reason := "保留专用通道", "沿用原入口的身份和通信约定"
		names := covered[key]
		switch r, ok := catalog[key]; {
		case ok:
			entry, bound, count = "普通令牌目录", "否", strconv.Itoa(len(r.Actions))
			if r.OrgBound {
				bound = "是"
				bounded++
			}
			if len(r.Actions) > 1 {
				joint++
			}
			switch {
			case restricted[key] != "":
				status, reason = "受限适配", restricted[key]
			case personal[key] != "":
				status = "本人作业完整结果"
				if !strings.Contains(key, "/fingerprint/") && key != "POST /api/v1/poc/queryResult" {
					status = "本人原接口功能"
				}
				reason = personal[key]
			case len(names) > 0:
				status, reason = "已提供", "仅提供对应业务结果，限制组织和字段。资产原值限隔离网络内的手动导入记录"
			case !slices.Equal(r.Actions, []string{middleware.ActionRead}):
				reason = "需要操作授权或联合权限，现有查询工具不委派该操作"
			case strings.HasPrefix(path, "/api/v1/user/"), strings.HasPrefix(path, "/api/v1/worker/"),
				strings.HasPrefix(path, "/api/v1/container/"), strings.HasPrefix(path, "/api/v1/role/"):
				reason = "账号或运维管理数据保留原授权通道"
			default:
				t.Errorf("missing external API disposition for %s", key)
			}
		case protected[key]:
			entry, reason = "登录会话", "保留登录会话校验，不委派给外部凭据"
		case key == "POST /api/mcp":
			status, reason = "已提供", "统一协议入口，按每份凭据动态返回可用工具"
		case method == "GET" && strings.HasPrefix(path, "/api/mcp"):
			reason = "兼容路由，仅接受 POST，GET 返回 405"
		case path == "/api/mcp/:serviceId":
			reason = "仅供历史服务密钥使用，仍受原服务限制"
		}
		rows = append(rows, []string{method, path, entry, bound, count, status, strings.Join(names, ", "), reason})
	}
	t.Logf("routes=%d catalog=%d session=%d separate=%d organization-bound=%d joint=%d tools=%d restricted=%d personal=%d",
		len(all), len(catalog), len(protected)-len(catalog), len(all)-len(protected), bounded, joint, len(tools), len(restricted), len(personal))
	if t.Failed() {
		return
	}
	if path := os.Getenv("CSCAN_MCP_COVERAGE_FILE"); path != "" {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		require.NoError(t, err)
		out := csv.NewWriter(file)
		out.Comma = '\t'
		err = out.WriteAll(rows)
		require.NoError(t, file.Close())
		require.NoError(t, err)
	}
}
