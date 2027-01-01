package middleware

import (
	"slices"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
)

func TestMCPAllowedTools(t *testing.T) {
	all := model.MCPTools()
	owner := &model.Role{Name: model.RoleSuperadmin}
	require.Equal(t, all, MCPAllowedTools(owner, all, true))
	remote := slices.Delete(slices.Clone(all), 7, 9)
	require.Equal(t, remote, MCPAllowedTools(owner, all, false))
	require.Empty(t, MCPAllowedTools(nil, all, true))
	require.Empty(t, MCPAllowedTools(owner, []string{"future", "get_asset_detail"}, true))
	admin := &model.Role{Name: model.RoleAdmin, MenuPaths: []string{"/settings-mcp"}}
	require.Equal(t, []string{"list_projects"}, MCPAllowedTools(admin, all, true))
	admin.MenuPaths = append(admin.MenuPaths, "/task")
	require.Equal(t, []string{"list_projects", "list_tasks", "get_task", "get_task_statistics",
		"get_task_progress", "get_task_log_totals"}, MCPAllowedTools(admin, all, true))
	admin.MenuPaths = append(admin.MenuPaths, "/asset-management/space-search")
	limited := MCPAllowedTools(admin, all, true)
	require.Subset(t, limited, model.LegacyMCPTools())
	require.Contains(t, limited, "get_inventory_quality")
	require.Contains(t, limited, "get_remediation_summary")
	surface := []string{"list_surface_services", "list_surface_directories", "list_surface_js",
		"list_surface_sensitive_info", "list_surface_vulnerabilities"}
	require.Equal(t, surface, MCPAllowedTools(admin, surface, false))
	for _, name := range surface {
		require.Equal(t, []string{name}, MCPAllowedTools(admin, []string{name}, false))
	}
	inventoryOnly := &model.Role{Name: model.RoleAdmin, MenuPaths: []string{"/settings-mcp", "/asset-management/space-search"}}
	require.Empty(t, MCPAllowedTools(inventoryOnly, surface, true))
	require.NotContains(t, limited, "get_report_summary")
	require.NotContains(t, limited, "get_certificate_alerts")
	require.NotContains(t, limited, "list_schedules")
	admin.MenuPaths = append(admin.MenuPaths, "/report", "/cron-task", "/dashboard", "/poc", "/fingerprint", "/settings-notify")
	// Search and chunk preview follow their own menus, separately from the job tools.
	withoutRecon := MCPAllowedTools(admin, all, true)
	require.NotContains(t, withoutRecon, model.MCPSearch)
	require.NotContains(t, withoutRecon, model.MCPChunkPreview)
	require.Contains(t, withoutRecon, model.MCPBatchResult)
	require.Contains(t, withoutRecon, model.MCPValidationResult)
	admin.MenuPaths = append(admin.MenuPaths, "/task/create", "/space-engine/online-search")
	require.Equal(t, slices.DeleteFunc(slices.Clone(all), func(name string) bool {
		return model.HasPlatformSummary([]string{name})
	}), MCPAllowedTools(admin, all, true))
	admin.MenuPaths = admin.MenuPaths[1:]
	require.Empty(t, MCPAllowedTools(admin, all, true))
}
