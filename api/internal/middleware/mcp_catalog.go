package middleware

import (
	"strings"

	"cscan/internal/model"
)

// These are permission dependencies and documentation for bounded results.
// No request is routed through this table. Source routes all require the
// corresponding menu permissions, including when several views are combined.
type MCPReadPolicy struct {
	Routes []string
	Also   []string
	Result string
}

func readPolicy(routes, also, result string) MCPReadPolicy {
	keys := func(paths string) []string {
		out := strings.Fields(paths)
		for i, path := range out {
			if strings.HasPrefix(path, "/") {
				out[i] = "GET " + path
			} else {
				out[i] = "POST /api/v1/" + path
			}
		}
		return out
	}
	return MCPReadPolicy{Routes: keys(routes), Also: keys(also), Result: result}
}

var additionalMCPReads = map[string]MCPReadPolicy{
	"list_surface_services": readPolicy("asset/inventory", "asset/list asset/detail task/list cert/list",
		"组织内服务地址、标题、技术栈、登记及风险，按记录编号可读服务详情"),
	"list_surface_directories": readPolicy("dirscan/result/list", "asset/list dirscan/result/detail task/list",
		"任务内目录地址、路径、标题和内容信息，按记录编号可读请求与响应"),
	"list_surface_js": readPolicy("jsfinder/list", "asset/list jsfinder/detail task/list",
		"任务内 JS 记录的地址、原始标签、结果和提取值，按记录编号可读详情"),
	"list_surface_sensitive_info": readPolicy("jsfinder/list", "asset/list jsfinder/detail task/list",
		"带风险标签的 JS 记录及提取原文，按记录编号可读详情"),
	"list_surface_vulnerabilities": readPolicy("vul/list", "asset/list vul/detail task/list",
		"任务内漏洞名称、位置、结果、有效处置和复验信息，按记录编号可读证据"),
	"get_inventory_quality": readPolicy("asset/stat", "asset/list",
		"组织台账总量、业务应用登记完整性及可筛选记录数，不接收外部目标"),
	"get_asset_distribution": readPolicy(`asset/app/list asset/app/stat asset/domain/list asset/domain/stat
		asset/ip/list asset/ip/stat asset/port/list asset/ports/stats asset/site/list asset/site/stat asset/filterOptions`, "asset/list",
		"按应用、域名、地址、端口、站点、标签或状态返回分组规模分布，不含分组原值"),
	"list_inventory_records": readPolicy("asset/inventory", "asset/list",
		"台账记录 ID、登记情况和汇总标记，不返回地址、响应和技术参数"),
	"list_inventory_groups": readPolicy("asset/groups asset/target/groups asset/target/list", "asset/list",
		"组织内台账分组及记录数量，不包含共享目标的全局字段"),
	"get_inventory_group": readPolicy("asset/target/assets asset/target/detail", "asset/list",
		"按组织内代表记录核对分组规模、登记情况和成员 ID"),
	"get_media_summary": readPolicy("asset/icon/list asset/icon/stat asset/media asset/screenshots asset/fingerprints/list", "asset/list",
		"仅统计图标、截图和分类覆盖，不返回图片、原文或技术清单"),
	"list_asset_history": readPolicy("asset/history assets/history", "asset/list asset/detail",
		"当前记录与历史版本均核对组织，仅返回版本时间和变更数量"),
	"compare_asset_versions": readPolicy("assets/compareVersions", "asset/list asset/history",
		"核对同一记录的两个历史版本，仅返回登记字段的变更标记"),
	"list_change_events": readPolicy("asset/diff/list asset/diff/stat", "asset/list task/list",
		"在已授权任务内分页统计变更类别和时间，排除目标、说明和原值"),
	"get_task_statistics": readPolicy("task/stat", "task/list", "按授权组织统计任务状态与归档数量"),
	"get_task_progress": readPolicy("task/chunk/progress", "task/list task/detail",
		"已保存的主任务进度、批次与子任务计数，不包含执行参数或实时队列"),
	"get_task_log_totals": readPolicy("task/logs", "task/list task/detail", "单任务日志级别计数，不含日志正文与节点名称"),
	"list_schedules":      readPolicy("task/cron/list", "", "仅列出明确归属的计划 ID、状态和时间"),
	"get_schedule":        readPolicy("task/cron/detail", "task/cron/list", "仅输出本组织的计划状态和时间，排除目标与配置"),
	"list_certificate_validity": readPolicy("cert/list /api/open/v1/certs", "asset/list task/list",
		"授权任务的证书有效期清单，不含主机、主体、SAN 或指纹"),
	"get_certificate_validity": readPolicy("cert/detail /api/open/v1/certs/:id", "asset/list task/list",
		"按同一组织、任务和证书 ID 核对有效期及自签状态"),
	"get_certificate_alerts": readPolicy("report/cert-alerts asset/target/certs", "asset/list task/list cert/list",
		"按任务内每个服务的最近证书计算过期和七日内到期提醒，不返回端点"),
	"get_remediation_summary": readPolicy("vul/stat", "asset/list task/list", "按当前有效状态统计待处理、已修复、已忽略、误报、接受风险和延期记录"),
	"list_remediation_records": readPolicy("vul/list /api/open/v1/vulns", "asset/list task/list",
		"按任务分页查看匿名整改状态与记录 ID，不含发现内容或位置"),
	"get_remediation_record": readPolicy("vul/detail /api/open/v1/vulns/:id", "asset/list task/list",
		"按任务和记录 ID 查看整改状态和修复确认时间，不返回证据或技术信息"),
	"get_record_coverage": readPolicy("assets/withScans assets/dirscans assets/vulnscans dirscan/result/stat asset/exposures", "asset/list task/list vul/list jsfinder/list",
		"统计任务内已留存的不同类别记录数量，不返回路径、原始请求或响应"),
	"list_review_records": readPolicy("dirscan/result/list jsfinder/list", "asset/list task/list",
		"已存目录和脚本记录的编号、更新时间，不含内容、URL 和敏感提取值"),
	"get_review_record": readPolicy("dirscan/result/detail jsfinder/detail", "asset/list task/list",
		"按组织、任务和记录核对编号和更新时间，不返回原文"),
	"get_project_activity": readPolicy("dashboard/summary dashboard/changes", "asset/list task/list",
		"工作台仅统计本组织的台账与任务变动，排除全局汇总"),
	"list_report_versions": readPolicy("report/history", "task/list asset/list", "仅列出持有人在授权任务下的报告版本元数据"),
	"get_report_summary": readPolicy("report/detail report/export", "report/history task/list asset/list",
		"按持有人、任务和版本输出受限 JSON 摘要，不提供原始工作簿"),
	"get_period_summary": readPolicy("report/periodic/export", "task/list asset/list",
		"按组织和日期重新生成台账与任务数字摘要，禁止导出全局报告原件"),
	"get_platform_health": readPolicy("dashboard/resources", "", "平台级，仅提供 API 主机资源使用率，不含节点标识"),
	"get_policy_status": readPolicy("registration/config/get blacklist/config/get jsfinder/config/get /api/v1/httpservice/config asset/target/registrationAdvice", "asset/list",
		"平台级，仅核对已保存的策略状态和未归档顶层资产的登记覆盖，不返回规则、负责人或归属原文"),
	"get_notification_status": readPolicy("notify/config/list notify/highrisk/config/get notify/providers", "",
		"平台级，仅返回通道数、启用数、支持类型总数和过滤开关"),
	"get_integration_status": readPolicy("ai/config/get onlineapi/config/list subfinder/provider/info subfinder/provider/list", "",
		"平台级，仅提供已保存配置、启用和内置类型的数量，不连接外部服务"),
	"get_template_totals": readPolicy("task/profile/list task/template/categories task/template/list", "",
		"平台级，仅提供预设、模板和分类计数，不返回参数"),
	"get_dictionary_totals": readPolicy("dirscan/dict/list subdomain/dict/list weakpass/dict/list weakpass/dict/stats", "",
		"平台级，仅统计库数量和启用数，不读取条目"),
	"get_rule_totals": readPolicy("poc/custom/categories poc/custom/list poc/nuclei/categories poc/nuclei/templates poc/tagmapping/list", "",
		"平台级，仅提供规则库记录数和分类总数，不传送规则、名称或模板正文"),
	"get_classification_totals": readPolicy("fingerprint/active/list fingerprint/categories fingerprint/httpservice/list fingerprint/list httpservice/mapping/list", "",
		"平台级，仅提供分类库和映射数量，不提供规则或匹配特征"),
	"list_catalog_revisions": readPolicy("fingerprint/active/export httpservice/export task/template/export weakpass/dict/export",
		"poc/nuclei/templates task/template/list fingerprint/active/list httpservice/mapping/list weakpass/dict/list",
		"平台级，只能导出分页 JSON 修订清单，限内部记录 ID、状态和时间，不提供名称、条目或配置原件"),
	"get_catalog_revision": readPolicy("task/template/detail poc/detail poc/nuclei/detail", "poc/nuclei/templates task/template/list",
		"平台级，按修订清单中的内部记录 ID 核对预设或标准库的管理状态与时间，不提供技术标识和正文"),
	model.MCPBatchProgress: readPolicy("fingerprint/batchProgress", "",
		"按本人批次任务 ID 查询当前状态、总数、已完成数、命中数和验证目标"),
	model.MCPBatchResult: readPolicy("fingerprint/batchResult", "",
		"按本人批次任务 ID 读取完整验证结果，含命中指纹的名称、来源和命中条件"),
	model.MCPValidationResult: readPolicy("poc/queryResult", "",
		"按本人任务 ID 或批次 ID 读取完整验证结果，含命中的规则、级别、匹配地址、详情和输出"),
	model.MCPSearch: readPolicy("onlineapi/search", "",
		"使用平台已配置的 FOFA、Hunter 或 Quake 检索外部资产，返回主机、端口、协议、标题和归属地"),
	model.MCPChunkPreview: readPolicy("task/chunk/preview", "",
		"按扫描目标和分片参数计算目标数、分片数、预估耗时和内存占用，不创建任务"),
}

// Return a fresh table for offline route review; callers cannot change policy.
func MCPReadPolicies() map[string]MCPReadPolicy {
	out := make(map[string]MCPReadPolicy, len(additionalMCPReads))
	for name, policy := range additionalMCPReads {
		policy.Routes = append([]string(nil), policy.Routes...)
		policy.Also = append([]string(nil), policy.Also...)
		out[name] = policy
	}
	return out
}

func permitsAdditionalMCP(role *model.Role, name string) bool {
	policy, ok := additionalMCPReads[name]
	if !ok || len(policy.Routes) == 0 || (role.Name != model.RoleSuperadmin && model.HasPlatformSummary([]string{name})) {
		return false
	}
	for _, routes := range [][]string{policy.Routes, policy.Also} {
		for _, key := range routes {
			rule, found := consoleRules[key]
			if !found || rule.patAction != ActionRead || !rule.permits(role) {
				return false
			}
		}
	}
	return true
}
