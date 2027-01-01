export const jobTools = [
  'get_fingerprint_batch_progress', 'get_fingerprint_batch_result', 'get_validation_result'
]

export const reconTools = ['search_external_assets', 'preview_task_chunks']

// Holder-level tools: owner checks only, no project ID applies.
export const personalTools = [...jobTools, ...reconTools]
export const personalGroups = ['jobs', 'recon']

export const platformTools = [
  'get_platform_health', 'get_policy_status', 'get_notification_status', 'get_integration_status',
  'get_template_totals', 'get_dictionary_totals', 'get_rule_totals', 'get_classification_totals',
  'list_catalog_revisions', 'get_catalog_revision'
]

export function hasSurfaceTools(tools) {
  return tools?.some(name => name.startsWith('list_surface_')) ?? false
}

export function hasJobTools(tools) {
  return tools?.some(name => jobTools.includes(name)) ?? false
}

export function hasPlatformTools(tools) {
  return tools.some(name => platformTools.includes(name))
}

export function hasReconTools(tools) {
  return tools?.some(name => reconTools.includes(name)) ?? false
}

export function filterGroups(groups, search, label) {
  const query = search.trim().toLowerCase()
  if (!query) return groups
  const match = name => name.includes(query) || label(name).toLowerCase().includes(query) ||
    (personalTools.includes(name) && label(name + 'Hint').toLowerCase().includes(query))
  return groups.map(group => match(group.id) ? group : { ...group, tools: group.tools.filter(match) })
    .filter(group => group.tools.length)
}

export const zhCatalog = {
  surface: '攻击面管理', surfaceHint: '服务、目录、JS、敏感信息与漏洞均返回原值，请仅授权给可信接入方',
  surfaceNotice: '攻击面工具会返回已授权组织的业务原值，可能包含提取原文和请求响应。请核对接入方和授权范围。',
  surfaceGuide: '以上工具需单独授权，以凭据的 tools/list 为准。用 projectId 查询组织的服务，可用 taskId 限定任务。目录、JS、敏感信息和漏洞都需传入 projectId 和 taskId。可将同一任务下的服务 id 作为 assetId 进一步筛选。用 pageIndex 和 pageSize 分页，结果包含 list 和 total。地址、路径、提取原文和处置记录按原值返回。传 recordId 读取单条详情，可能包含请求、响应和漏洞证据。',
  list_surface_services: '服务清单', list_surface_servicesHint: '按组织查询主机、IP、端口、标题、技术栈和风险等级，可按任务或状态码筛选',
  list_surface_directories: '目录记录', list_surface_directoriesHint: '查看 URL、路径、标题、跳转地址和内容类型，可按 statusCode 筛选',
  list_surface_js: 'JS 记录', list_surface_jsHint: '查看 URL、匹配结果、原始标签和提取值，可按 severity 筛选',
  list_surface_sensitive_info: '敏感信息', list_surface_sensitive_infoHint: '读取标记为 high-risk、risk、sensitive 或 info-leak 的 JS 记录及提取原文',
  list_surface_vulnerabilities: '漏洞记录', list_surface_vulnerabilitiesHint: '查看名称、位置、结果、处置依据和复验结论，可按 severity 和 status 筛选',
  ledger: '台账管理', ledgerHint: '登记完整性、分组规模、记录编号与媒体覆盖',
  changes: '变更记录', changesHint: '资产版本、登记字段变化与任务变更时间线',
  operations: '任务与计划', operationsHint: '任务状态、日志数量和执行计划时间',
  certificates: '证书有效期', certificatesHint: '有效期、自签状态与七日内到期提醒',
  remediation: '整改与留存', remediationHint: '整改进度、留存数量与记录时间',
  reporting: '报表摘要', reportingHint: '组织趋势、指定日期统计与本人保存的任务报告',
  platform: '平台概况', platformHint: '全平台运行指标、配置数量和修订记录，仅限超级管理员授权',
  jobs: '本人作业', jobsHint: '按作业编号查询指纹批次进度、完整命中结果和验证结果',
  recon: '本人检索与规划', reconHint: '使用平台配置的检索账号查询外部资产，按扫描目标预估分片',
  ownerScope: '仅限本人', jobsNotice: '仅限凭据签发人在控制台提交的作业。启用后记录新作业归属，最长保留 24 小时。',
  reconNotice: '检索使用平台已配置的第三方账号及其额度。分片预览仅做本地计算，不创建任务。两项均以签发人身份执行。',
  reconReview: '外部使用方可以签发人身份检索外部资产和预估任务分片。检索会消耗平台已配置的第三方账号额度。',
  jobsGuide: '使用控制台返回的 UUID。可在当前标签页的 API Token → MCP 专用凭据中复制最近的本人作业编号。指纹批次传 taskId，验证结果在 taskId 和 batchId 中二选一。无需 projectId，响应的 scope 为 owner。归属最长保留 24 小时。指纹批次需由原 API 进程提供，进程重启后不可查。',
  reconGuide: '外部检索传 platform（fofa、hunter、quake）和该平台的 query 语法，可选 page 和 pageSize（默认第 1 页、50 条，最多 100 条）。分片预估传 target，可选 config 对象和分片参数，只返回估算值。两项均以签发人身份执行，响应的 scope 为 owner。',
  jobReferences: '本人作业编号', copyJobId: '复制编号', fingerprintJob: '指纹批次', validationJob: '单项验证', validationBatch: '批次验证',
  jobReferenceHint: '每类仅显示当前标签页最近一次确认归属的编号。刷新、退出或切换账号后清空。实际可查时间以原记录和权限为准，最长 24 小时。',
  jobsReview: '外部使用方可按编号查询签发人本人的作业，返回与控制台一致的进度、验证目标、命中指纹和验证结果。所选组织不决定作业归属。',
  get_fingerprint_batch_progress: '指纹批次进度', get_fingerprint_batch_progressHint: '传入 taskId，返回状态、总数、已完成数、命中数和验证目标',
  get_fingerprint_batch_result: '指纹批次结果', get_fingerprint_batch_resultHint: '传入 taskId，返回状态、计数、验证目标和全部命中指纹的名称、来源与命中条件',
  get_validation_result: '验证结果', get_validation_resultHint: '传入 taskId 或 batchId，返回状态、计数和全部验证结果的规则、级别、匹配地址、详情与输出',
  search_external_assets: '外部资产检索', search_external_assetsHint: '传入 platform（fofa、hunter、quake）和 query，可选 page、pageSize，返回总数和资产列表',
  preview_task_chunks: '任务分片预估', preview_task_chunksHint: '传入 target，可选 config 和分片参数，返回目标数、分片数、预估耗时和内存，不创建任务',
  platformBadge: '平台级授权', platformScope: '全平台', scope: '数据范围',
  platformNotice: '平台级工具的范围覆盖全平台，不受所选组织限制。签发凭据时须额外确认。',
  platformConfirm: '我确认允许此凭据访问所选的平台级信息',
  organizationScope: '所选组织',
  toolSearch: '搜索业务名称或工具名', noMatches: '没有匹配的工具', clearSearch: '清除搜索',
  selectAll: '全选工具', clearAll: '清空', selectMatches: '全选匹配项', clearMatches: '清空匹配项', selectedInGroup: '已选 {selected} / {total}',
  guideScope: '组织和平台范围',
  guideScopeHint: '新增的组织查询使用 projectId，任务查询还需 taskId，均使用记录 ID。新增工具分页从第 1 页开始，每页最多 100 条。平台工具需要额外确认，响应中的 scope 为 platform。',
  get_inventory_quality: '业务应用登记与标签覆盖', get_asset_distribution: '资产分组规模分布',
  list_inventory_records: '台账编号与登记状态', list_inventory_groups: '台账分组和记录数量',
  get_inventory_group: '分组登记情况与成员编号', get_media_summary: '图标、截图和分类覆盖',
  list_asset_history: '资产历史版本与变更数量', compare_asset_versions: '两个版本的登记字段变化',
  list_change_events: '任务变更类别与时间线', get_task_statistics: '任务状态与归档统计',
  get_task_progress: '已保存的进度和批次数', get_task_log_totals: '各级别日志数量',
  list_schedules: '计划列表与状态', get_schedule: '计划状态与运行时间',
  list_certificate_validity: '证书有效期列表', get_certificate_validity: '证书有效期与自签状态',
  get_certificate_alerts: '已过期和七日内到期数量', get_remediation_summary: '整改状态统计',
  list_remediation_records: '整改编号与进度', get_remediation_record: '单项整改状态与确认时间',
  get_record_coverage: '各类留存记录数量', list_review_records: '目录与脚本记录编号', get_review_record: '记录编号与更新时间',
  get_project_activity: '组织近七日变动', list_report_versions: '本人保存的报告版本',
  get_report_summary: '指定版本的数字摘要', get_period_summary: '指定日期范围的组织统计',
  get_platform_health: '服务端资源使用率', get_policy_status: '策略状态与资产登记覆盖',
  get_notification_status: '通知渠道与过滤状态', get_integration_status: '集成配置与启用数量',
  get_template_totals: '预设、模板与分类数量', get_dictionary_totals: '字典数量与启用情况',
  get_rule_totals: '规则库数量与启用情况', get_classification_totals: '分类库与服务映射数量',
  list_catalog_revisions: '目录修订清单（仅编号、状态和时间）', get_catalog_revision: '单条修订状态与时间'
}

export const enCatalog = {
  surface: 'Attack surface management', surfaceHint: 'Original service, directory, JS, sensitive information and vulnerability records. Grant access only to trusted clients.',
  surfaceNotice: 'Attack surface tools return original data from authorized organizations, which may include extracted values, requests and responses. Check the client and scope.',
  surfaceGuide: 'Check tools/list for the tools granted to your key. List services with projectId and optionally taskId. Directories, JS, sensitive information and vulnerabilities require both IDs. To filter by service, pass its id from the same task as assetId. Use pageIndex and pageSize for pagination. Results contain list and total, with original addresses, paths, extracted values and dispositions. Pass recordId for saved details including requests, responses and evidence.',
  list_surface_services: 'Services', list_surface_servicesHint: 'Review hosts, IPs, ports, titles, technologies and risk levels. Filter by task or status code.',
  list_surface_directories: 'Directory records', list_surface_directoriesHint: 'Review URLs, paths, titles, redirects and content types. Filter by statusCode.',
  list_surface_js: 'JS findings', list_surface_jsHint: 'Review URLs, findings, original tags and extracted values. Filter by severity.',
  list_surface_sensitive_info: 'Sensitive information', list_surface_sensitive_infoHint: 'JS records tagged high-risk, risk, sensitive or info-leak. Includes original extracted values.',
  list_surface_vulnerabilities: 'Vulnerability records', list_surface_vulnerabilitiesHint: 'Review names, locations, results, dispositions and verification outcomes. Filter by severity and status.',
  ledger: 'Inventory records', ledgerHint: 'Registration, group sizes, row IDs and media coverage',
  changes: 'Change history', changesHint: 'Revisions, changed registration fields and task events',
  operations: 'Task activity', operationsHint: 'Task states, log counts and schedule times',
  certificates: 'Certificates', certificatesHint: 'Validity, self-signing and seven-day expiration alerts',
  remediation: 'Remediation', remediationHint: 'Remediation progress, record counts and timestamps',
  reporting: 'Reports', reportingHint: 'Organization trends, date ranges and your saved task reports',
  platform: 'Platform overview', platformHint: 'Platform metrics, configuration counts and revisions. Superadministrator approval required.',
  jobs: 'Personal jobs', jobsHint: 'Look up batch progress, matched fingerprints and validation results by job ID',
  recon: 'Personal search and planning', reconHint: 'Search external assets with the platform account and estimate chunks for a target',
  ownerScope: 'Owner only', jobsNotice: 'Only jobs the issuer submitted in the console qualify. Enabling a tool records ownership of new jobs for up to 24 hours.',
  reconNotice: 'Search uses the third-party account and quota configured on the platform. Chunk preview is local computation and creates nothing. Both run as the issuer.',
  reconReview: 'External callers can search external assets and estimate task chunks as the issuer. Searches consume the third-party account quota configured on the platform.',
  jobsGuide: 'Use the UUID returned by the console. Recent personal job IDs can be copied from API Token → MCP credentials in this tab. Fingerprint batches take taskId. Validation results take either taskId or batchId. Omit projectId. The response scope is owner. Ownership lasts up to 24 hours. Fingerprint batches require the original API process and expire on restart.',
  reconGuide: 'External search takes platform (fofa, hunter, quake) and a query in that platform’s syntax, with optional page and pageSize (default page 1, 50 rows, at most 100). Chunk preview takes target, an optional config object and chunk parameters, and returns estimates only. Both run as the issuer and return a scope of owner.',
  jobReferences: 'My job IDs', copyJobId: 'Copy ID', fingerprintJob: 'Fingerprint batch', validationJob: 'Single validation', validationBatch: 'Validation batch',
  jobReferenceHint: 'Only the latest verified ID per kind in this tab is shown. Reloading, signing out or switching accounts clears this list. Access depends on the source record and current permissions, for up to 24 hours.',
  jobsReview: 'External callers can look up the issuer’s own jobs by ID and receive the same progress, target, matched fingerprints and validation results as the console. The selected organizations do not determine job ownership.',
  get_fingerprint_batch_progress: 'Fingerprint batch progress', get_fingerprint_batch_progressHint: 'Supply taskId for status, totals, completed and matched counts and the validated target.',
  get_fingerprint_batch_result: 'Fingerprint batch result', get_fingerprint_batch_resultHint: 'Supply taskId for status, counts, the validated target and every matched fingerprint with name, origin and matched conditions.',
  get_validation_result: 'Validation results', get_validation_resultHint: 'Supply taskId or batchId for status, counts and every verified rule with severity, matched URL, details and output.',
  search_external_assets: 'External asset search', search_external_assetsHint: 'Supply platform (fofa, hunter, quake) and query, with optional page and pageSize, for the total and asset list.',
  preview_task_chunks: 'Task chunk estimate', preview_task_chunksHint: 'Supply target, with optional config and chunk parameters, for target count, chunk count, estimated time and memory. Creates nothing.',
  platformBadge: 'Platform access', platformScope: 'Entire platform', scope: 'Data scope',
  platformNotice: 'Platform tools cover the entire platform regardless of the selected organizations. Issuing a credential requires separate confirmation.',
  platformConfirm: 'I authorize this credential to access the selected platform-wide information',
  organizationScope: 'Selected organizations',
  toolSearch: 'Search by capability or tool name', noMatches: 'No matching tools', clearSearch: 'Clear search',
  selectAll: 'Select all tools', clearAll: 'Clear', selectMatches: 'Select matches', clearMatches: 'Clear matches', selectedInGroup: '{selected} of {total} selected',
  guideScope: 'Organization and platform access',
  guideScopeHint: 'The added organization tools use projectId. Task queries also require taskId. Use record IDs. Pages for these tools start at 1 and return up to 100 rows. Platform tools require separate confirmation and return a scope of platform.',
  get_inventory_quality: 'Business app registration and label coverage', get_asset_distribution: 'Distribution of inventory group sizes',
  list_inventory_records: 'Inventory IDs and registration states', list_inventory_groups: 'Groups and record counts',
  get_inventory_group: 'Registered entries and member IDs', get_media_summary: 'Icon, screenshot and classification coverage',
  list_asset_history: 'Inventory revisions and change counts', compare_asset_versions: 'Registration fields that changed',
  list_change_events: 'Change types and timeline', get_task_statistics: 'Task states and archive totals',
  get_task_progress: 'Saved progress and batch counts', get_task_log_totals: 'Log counts by level',
  list_schedules: 'Schedules and states', get_schedule: 'Schedule status and run times',
  list_certificate_validity: 'Certificate validity windows', get_certificate_validity: 'Validity and self-signing status',
  get_certificate_alerts: 'Expired and expiring within seven days', get_remediation_summary: 'Remediation totals by state',
  list_remediation_records: 'Remediation IDs and progress', get_remediation_record: 'Remediation state and confirmation time',
  get_record_coverage: 'Retained records by type', list_review_records: 'Directory and script record IDs', get_review_record: 'Record ID and timestamp',
  get_project_activity: 'Seven-day organization activity', list_report_versions: 'Your saved report versions',
  get_report_summary: 'Numeric summary of one version', get_period_summary: 'Organization totals by date range',
  get_platform_health: 'Server resource utilization', get_policy_status: 'Policy status and inventory registration',
  get_notification_status: 'Notification channels and filter status', get_integration_status: 'Configured and enabled integrations',
  get_template_totals: 'Preset, template and category counts', get_dictionary_totals: 'Dictionary totals and enabled counts',
  get_rule_totals: 'Rule library totals and enabled counts', get_classification_totals: 'Classification and service mapping totals',
  list_catalog_revisions: 'Catalog manifest of IDs, flags and timestamps', get_catalog_revision: 'Revision flags and timestamps'
}
