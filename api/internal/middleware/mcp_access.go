package middleware

import (
	"slices"

	"cscan/internal/model"
)

// Discovery, grant review and execution must agree. A management menu alone
// does not authorize task or inventory data, including aggregate counts.
func MCPAllowedTools(role *model.Role, tools []string, detailTransport bool) []string {
	out := make([]string, 0, len(tools))
	if role == nil || (role.Name != model.RoleSuperadmin &&
		(role.Name != model.RoleAdmin || !slices.Contains(role.MenuPaths, "/settings-mcp"))) {
		return out
	}
	permits := func(path string) bool {
		rule, exists := consoleRules["POST /api/v1/"+path]
		return exists && rule.permits(role)
	}
	if !permits("organization/list") {
		return out
	}
	assets, tasks := permits("asset/list"), permits("task/list")
	for _, tool := range model.MCPTools() {
		if !slices.Contains(tools, tool) {
			continue
		}
		var permitted bool
		switch tool {
		case "list_projects":
			permitted = true
		case "list_projects_data", "get_project":
			permitted = assets
		case "list_tasks":
			permitted = tasks
		case "get_task":
			permitted = tasks && permits("task/detail")
		case "get_inventory_summary", "count_assets":
			permitted = assets && tasks
		case "list_assets":
			permitted = detailTransport && assets && tasks
		case "get_asset_detail":
			permitted = slices.Contains(out, "list_assets") && permits("asset/detail")
		default:
			permitted = permitsAdditionalMCP(role, tool)
		}
		if permitted {
			out = append(out, tool)
		}
	}
	return out
}
