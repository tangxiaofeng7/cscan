package mcpbridge

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerPlatform[I, O any](server *mcp.Server, s *service, name, desc string, fn func(platformRead, context.Context, I) (O, error)) {
	register(server, name, "Platform-wide. "+desc, func(ctx context.Context, in I) (platformResult[O], []string, error) {
		data, err := fn(platformRead{db: s.db}, ctx, in)
		return platformResult[O]{Scope: "platform", Data: data}, nil, err
	})
}

func registerSummary[O any](server *mcp.Server, s *service, name, desc string, fn func(platformRead, context.Context) (O, error)) {
	registerPlatform(server, s, name, desc, func(p platformRead, ctx context.Context, _ struct{}) (O, error) {
		return fn(p, ctx)
	})
}

func registerInsights(server *mcp.Server, s *service) {
	registerOrg(server, s, "list_surface_services", "List saved service addresses, titles, technologies, registration and risk in one project, optionally by task with a scoped TLS summary. Use id as assetId in other surface tools. Pass recordId for headers, body and banner.", orgRead.surfaceServices)
	registerTask(server, s, "list_surface_directories", "List saved directory URLs, paths, titles, redirects, HTTP metadata and scan times. Pass recordId for saved request and response.", taskRead.surfaceDirectories)
	registerTask(server, s, "list_surface_js", "List saved JS findings, URLs, tags, original results and extracted values by task. Pass recordId for saved request and response details.", taskRead.surfaceJS)
	registerTask(server, s, "list_surface_sensitive_info", "List JS findings tagged high-risk, risk, sensitive or info-leak in the Sensitive Information tab. Includes original results and extracted values. Pass recordId for saved request and response details.", taskRead.surfaceSensitive)
	registerTask(server, s, "list_surface_vulnerabilities", "List saved vulnerabilities with locations, findings, effective dispositions, notes and verification results. Pass recordId for saved evidence.", taskRead.surfaceVulnerabilities)

	registerOrg(server, s, "get_inventory_quality", "Count registration, label, address and source coverage for one organization.", orgRead.inventoryQuality)
	registerOrg(server, s, "get_asset_distribution", "Group size histogram, without raw values. Total is the number of groups. Pagination applies to size buckets.", orgRead.distribution)
	registerOrg(server, s, "list_inventory_records", "Page through inventory IDs, registration and source flags. No addresses.", orgRead.ledger)
	registerOrg(server, s, "list_inventory_groups", "List organization-local inventory groups by representative row ID, up to 5000 source records.", orgRead.listGroups)
	registerOrg(server, s, "get_inventory_group", "Review group counts and member IDs for a representative row from list_inventory_groups.", orgRead.group)
	registerOrg(server, s, "get_media_summary", "Count inventory records with icons, screenshots or classification. Images are excluded.", orgRead.media)

	registerOrg(server, s, "list_asset_history", "List historical version IDs, dates and change counts for an inventory record.", orgRead.history)
	registerOrg(server, s, "compare_asset_versions", "Compare two historical versions of one inventory row. Returns changed flags only.", orgRead.compareVersions)
	registerTask(server, s, "list_change_events", "Page through saved change types and timestamps. Counts reflect the selected filter.", taskRead.changeEvents)

	registerOrg(server, s, "get_task_statistics", "Count task states in a project, including archived tasks.", orgRead.taskStatistics)
	registerTask(server, s, "get_task_progress", "Read saved task progress and subtask totals, without live queue data.", taskRead.progress)
	registerTask(server, s, "get_task_log_totals", "Count retained task logs by level. Excludes log content.", taskRead.logTotals)
	registerOrg(server, s, "list_schedules", "List schedule IDs, status and timestamps for a project.", orgRead.schedules)
	registerOrg(server, s, "get_schedule", "Check one schedule from list_schedules without configuration data.", orgRead.schedule)

	registerTask(server, s, "list_certificate_validity", "List saved certificate validity windows and self-signed flags for one task or linked inventory row.", taskRead.certificates)
	registerTask(server, s, "get_certificate_validity", "Check one saved validity window from list_certificate_validity.", taskRead.certificate)
	registerTask(server, s, "get_certificate_alerts", "Count expired and next-seven-day expirations using the latest certificate per service within the task.", taskRead.alerts)

	registerTask(server, s, "get_remediation_summary", "Count open, fixed, ignored, false-positive, accepted and deferred records. Decisions due for review count as open.", taskRead.remediation)
	registerTask(server, s, "list_remediation_records", "Page through remediation IDs, effective states and dates.", taskRead.remedies)
	registerTask(server, s, "get_remediation_record", "Read the effective state and dates for one ID from list_remediation_records.", taskRead.remedy)
	registerTask(server, s, "get_record_coverage", "Count retained remediation, directory and script records in one task or linked inventory row.", taskRead.coverage)
	registerTask(server, s, "list_review_records", "List saved directory or script IDs and timestamps. Legacy status is always unknown.", taskRead.reviews)
	registerTask(server, s, "get_review_record", "Read the ID and timestamp of one record from list_review_records. Legacy status is always unknown.", taskRead.review)

	registerOrg(server, s, "get_project_activity", "Inventory and task totals with creation and last-update counts over seven UTC days including today.", orgRead.activity)
	registerTask(server, s, "list_report_versions", "List this credential holder's task report versions and totals. Excludes report text.", taskRead.versions)
	registerTask(server, s, "get_report_summary", "Get the holder's numeric JSON summary for an exact task report version.", taskRead.report)
	registerOrg(server, s, "get_period_summary", "Organization totals with creation and last-update counts within an inclusive UTC date range.", orgRead.period)

	registerSummary(server, s, "get_platform_health", "API host CPU, memory and disk use percentages when measurable.", platformRead.health)
	registerSummary(server, s, "get_policy_status", "Check saved account and exclusion policies and top-level inventory registration coverage.", platformRead.policies)
	registerSummary(server, s, "get_notification_status", "Check channel counts and saved filter state.", platformRead.notifications)
	registerSummary(server, s, "get_integration_status", "Count saved integrations. No external services are contacted.", platformRead.integrations)
	registerSummary(server, s, "get_template_totals", "Count presets, profiles and categories. Excludes parameters.", platformRead.templates)
	registerSummary(server, s, "get_dictionary_totals", "Count dictionaries and enabled states. Excludes entries.", platformRead.dictionaries)
	registerSummary(server, s, "get_rule_totals", "Count rule records, classifications and enabled states, without contents.", platformRead.rules)
	registerSummary(server, s, "get_classification_totals", "Count classification records, categories and service mappings.", platformRead.classifications)
	registerPlatform(server, s, "list_catalog_revisions", "Export a paged administrative JSON manifest of internal row IDs, flags and timestamps only.", platformRead.revisions)
	registerPlatform(server, s, "get_catalog_revision", "Check one preset or standard record's administrative flags and dates. Excludes text and configuration.", platformRead.revision)
}
