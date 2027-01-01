// Dashboard widgets plus every configuration page. Shapes follow api/internal/types/types.go
// and the strict read validators in the views (24-hex revisions, masked secrets, exact keys).
import { ok, fail, paginate, text, includes, oid, fmtTime, minutesAgo, randomBetween } from '../util.js'
import { dashboardSummary, changes, resources, db, logsFor } from '../state.js'
import {
  DICT_ITEMS, PROVIDERS, NOTIFY_CHANNELS, FINGERPRINTS, CUSTOM_POCS, NUCLEI_TEMPLATES, AI_MODELS, VULN_CATALOG
} from '../seed.js'
import { ALL_PATHS } from './auth.js'

// Revisions the console treats as "issued" must be 24 hex chars.
const REV1 = '6a5e2c0d4f0a1b2c3d4e5f80'
const REV2 = '6a5e2c0d4f0a1b2c3d4e5f81'
const MASKED = '****'

const dictRows = (kind) => DICT_ITEMS[kind].map((content, i) => ({
  id: oid(), name: `${kind === 'dirscan' ? 'Web 常见路径' : kind === 'subdomain' ? '通用子域前缀' : '通用弱口令'}字典 ${String.fromCharCode(65 + (i % 3))}`,
  description: kind === 'dirscan' ? '后台、配置、备份等敏感路径' : kind === 'subdomain' ? '常见业务子域名前缀' : 'user:pass 组合',
  content, [kind === 'dirscan' ? 'pathCount' : 'wordCount']: 1,
  service: kind === 'weakpass' ? ['ssh', 'mysql', 'ftp'][i % 3] : undefined,
  enabled: i % 5 !== 4, isBuiltin: i % 2 === 0, createTime: fmtTime(minutesAgo(60 * 24 * 120)), updateTime: fmtTime(minutesAgo(60 * 24 * 3))
}))

const fingerprintRows = () => FINGERPRINTS.map(([id, name, category, count, enabled, builtin], i) => ({
  id, name, category, website: `https://${name.toLowerCase().replace(/\s+/g, '')}.example.com`, icon: '', description: `${name} 指纹规则`,
  headers: { server: name.toLowerCase() }, cookies: {}, html: [`<title>${name}</title>`], scripts: [], scriptSrc: [], js: {}, meta: {}, css: [], url: [], dom: '', rule: `service="${name}"`,
  source: builtin ? 'wappalyzer' : 'custom', implies: [], excludes: [], cpe: `cpe:2.3:a:${id}:${id}::-:-`, isBuiltin: builtin, enabled, assetCount: count, matchCount: count,
  createTime: fmtTime(minutesAgo(60 * 24 * 200)), updateTime: fmtTime(minutesAgo(60 * 24 * (3 + i)))
}))

const customPocRows = () => CUSTOM_POCS.map(([id, name, , severity, enabled], i) => ({
  id, name, templateId: id, severity, tags: ['custom', 'demo'], author: 'security-team', description: `${name}（演示模板）`, protocol: 'http',
  cvssScore: severity === 'critical' ? 9.8 : 7.5, cveIds: [], enabled, matchCount: i + 1,
  content: `id: ${id}\ninfo:\n  name: ${name}\n  severity: ${severity}\nrequests:\n  - method: GET\n    path:\n      - "{{BaseURL}}/"\n    matchers:\n      - type: word\n        words:\n          - "demo"`,
  createTime: fmtTime(minutesAgo(60 * 24 * (30 + i * 5)))
}))

const nucleiRows = () => NUCLEI_TEMPLATES.map((t) => ({
  ...t, description: VULN_CATALOG.find((v) => v[0] && v[0].toLowerCase().replace(/-/g, '_') === t.id)?.[1] || t.name,
  category: t.severity === 'critical' ? 'cves' : t.severity === 'info' ? 'exposures' : 'misconfiguration', protocol: 'http',
  cvssScore: t.severity === 'critical' ? 9.8 : t.severity === 'high' ? 8.1 : t.severity === 'medium' ? 5.3 : t.severity === 'low' ? 2.7 : 0,
  cvssMetrics: 'CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H', cveIds: t.name.startsWith('CVE') ? [t.name] : [], cweIds: ['CWE-79'],
  references: ['https://nvd.nist.gov/'], remediation: '升级至已修复版本', filePath: t.path
}))

// Secrets must be masked exactly like the console expects: "****" or "xxxx****xxxx".
const providerRows = () => PROVIDERS.map(([provider, , configured], i) => ({
  id: String(i + 1), revision: REV1, provider, keys: configured ? [MASKED] : [], status: configured ? 'enable' : 'disable',
  description: `${provider} 空间搜索引擎数据源`, configured, quota: configured ? randomBetween(200, 900) | 0 : 0,
  createTime: fmtTime(minutesAgo(60 * 24 * 60)), updateTime: fmtTime(minutesAgo(60 * 24 * i))
}))

const notifyRows = () => NOTIFY_CHANNELS.map((c) => ({
  id: c.id, revision: REV1, configuredSecrets: c.type === 'email' ? [] : ['webhook'], name: c.name, provider: c.type,
  config: JSON.stringify({ type: c.type, enabled: c.enabled }), status: c.enabled ? 'enable' : 'disable',
  messageTemplate: '【CSCAN】{{.TaskName}} 完成，发现 {{.VulCount}} 个风险', webUrl: '',
  createTime: fmtTime(minutesAgo(60 * 24 * 40)), updateTime: fmtTime(minutesAgo(60 * 24 * 2)),
  lastTestAt: c.lastTestAt ? fmtTime(minutesAgo(c.lastTestAt)) : '', lastTestStatus: c.status
}))

// High-risk notification filter: see validFilter() in HighRiskFilter.vue.
const highRiskFilter = {
  enabled: true, newAssetNotify: true, newRiskNotify: true, fixedNotify: false,
  highRiskFingerprints: ['GitLab', 'Jenkins', 'Confluence'], highRiskPorts: [3306, 6379, 9200, 27017], highRiskPocSeverities: ['critical', 'high']
}

// Only fofa / hunter / quake are known platforms in ApiConfig.vue; secrets stay masked.
const apiConfigs = [
  { id: oid(), platform: 'fofa', key: MASKED, secret: MASKED, version: 'v4', status: 'enable', revision: REV1 },
  { id: oid(), platform: 'quake', key: MASKED, secret: '', version: '', status: 'enable', revision: REV1 },
  { id: oid(), platform: 'hunter', key: '', secret: '', version: '', status: 'disable', revision: 'initial' }
]

const SCAN_PHASES = ['domainscan', 'portscan', 'portidentify', 'fingerprint', 'brutescan', 'dirscan', 'jsfinder', 'poc']
const proxyNodes = [
  ['办公网出口', 'http', '192.0.2.2', 3128, ''],
  ['扫描专线 1', 'socks5', '192.0.2.3', 1080, 'scanner'],
  ['扫描专线 2', 'http', '192.0.2.4', 8080, 'scanner'],
  ['备份链路', 'https', '192.0.2.5', 8443, '']
].map(([name, protocol, host, port, username], i) => ({ id: oid(), name, protocol, host, port, username, enabled: i < 3, remark: i === 3 ? '备用，默认停用' : '', hasPassword: !!username }))
const proxyConfig = { revision: 3, scanRoute: { enabled: false, nodeIds: [], phases: SCAN_PHASES }, nodes: proxyNodes }

// MCP catalog mirrors api/internal/mcpbridge tool names; group ids follow the console's catalog.js.
const MCP_TOOLS = {
  surface: ['list_surface_services', 'list_surface_directories', 'list_surface_js', 'list_surface_sensitive_info', 'list_surface_vulnerabilities', 'list_assets', 'get_asset_detail'],
  ledger: ['list_inventory_records', 'list_inventory_groups', 'get_inventory_group', 'get_inventory_quality', 'get_inventory_summary', 'get_media_summary', 'list_projects', 'get_project', 'get_project_activity', 'list_projects_data', 'list_asset_history'],
  changes: ['list_change_events', 'get_record_coverage', 'list_review_records', 'get_review_record', 'get_asset_distribution'],
  operations: ['list_tasks', 'get_task', 'get_task_progress', 'get_task_statistics', 'get_task_log_totals', 'list_schedules', 'get_schedule'],
  certificates: ['list_certificate_validity', 'get_certificate_validity', 'get_certificate_alerts'],
  remediation: ['list_remediation_records', 'get_remediation_record', 'get_remediation_summary'],
  reporting: ['get_report_summary', 'get_period_summary', 'list_report_versions'],
  jobs: ['get_fingerprint_batch_progress', 'get_fingerprint_batch_result', 'get_validation_result'],
  recon: ['search_external_assets', 'preview_task_chunks'],
  platform: ['get_platform_health', 'get_policy_status', 'get_notification_status', 'get_integration_status', 'get_template_totals', 'get_dictionary_totals', 'get_rule_totals', 'get_classification_totals', 'list_catalog_revisions', 'get_catalog_revision']
}
const mcpPolicy = () => {
  const toolGroups = Object.entries(MCP_TOOLS).map(([id, tools]) => ({
    id, tools, ...(id === 'platform' ? { platform: true } : {}), ...(['jobs', 'recon'].includes(id) ? { personal: true } : {})
  }))
  const tools = toolGroups.flatMap((g) => g.tools)
  const allowedTools = tools.filter((t) => !t.startsWith('list_surface_') && t !== 'get_asset_detail')
  return {
    config: { enabled: true, revision: 1, allowedTools },
    tools, toolGroups, grantableTools: allowedTools,
    canConfigure: true, provider: true, detailTransport: true, orgLimit: 5,
    publicEndpoint: 'https://cscan-site.txf7.cn/api/mcp'
  }
}

export default {
  // Dashboard
  '/dashboard/summary': () => ok(dashboardSummary()),
  '/dashboard/changes': () => ok(changes()),
  '/dashboard/resources': () => ok({ data: resources() }),
  '/asset/ports/stats': () => ok({ total: 9642, topPorts: [{ port: 443, count: 1874 }, { port: 80, count: 1792 }, { port: 22, count: 812 }], protocols: { tcp: 9102, udp: 540 } }),
  '/asset/fingerprints/list': ({ data }) => ok(paginate(fingerprintRows().filter((f) => f.enabled).map((f) => ({ name: f.name, category: f.category, count: f.assetCount })), data)),

  // Theme / branding (no server theme keeps the visitor's own light/dark choice)
  '/theme/config/get': () => ok(),
  '/theme/config/save': () => ok(),
  '/branding/config/get': () => ok({ revision: REV1, config: { logoData: '', title: 'CSCAN', updateTime: fmtTime(minutesAgo(60 * 24 * 90)) } }),
  '/branding/config/save': ({ data }) => ok({ revision: REV2, config: { logoData: data?.logoData ?? '', title: data?.title || 'CSCAN', updateTime: fmtTime(Date.now()) } }),

  // Dictionaries
  '/dirscan/dict/list': ({ data }) => ok(paginate(dictRows('dirscan'), data)),
  '/subdomain/dict/list': ({ data }) => ok(paginate(dictRows('subdomain'), data)),
  '/weakpass/dict/list': ({ data }) => ok(paginate(dictRows('weakpass'), data)),
  '/dirscan/dict/enabled': () => ok({ list: dictRows('dirscan').filter((d) => d.enabled).map((d) => d.content) }),
  '/subdomain/dict/enabled': () => ok({ list: dictRows('subdomain').filter((d) => d.enabled).map((d) => d.content) }),
  '/weakpass/dict/enabled': () => ok({ list: dictRows('weakpass').filter((d) => d.enabled).map((d) => d.content) }),
  '/dirscan/dict/save': () => ok({ id: oid() }),
  '/subdomain/dict/save': () => ok({ id: oid() }),
  '/weakpass/dict/save': () => ok({ id: oid() }),
  '/dirscan/dict/delete': () => ok(),
  '/subdomain/dict/delete': () => ok(),
  '/weakpass/dict/delete': () => ok(),
  '/dirscan/dict/clear': () => ok(),
  '/subdomain/dict/clear': () => ok(),
  '/weakpass/dict/clear': () => ok(),
  '/dirscan/result/detail': ({ data }) => ok({ data: { url: data?.url || 'https://portal.example.com/admin', statusCode: 200, contentLength: 5120, title: '管理后台', contentType: 'text/html', createTime: fmtTime(minutesAgo(120)) } }),

  // Fingerprints
  '/fingerprint/list': ({ data }) => { const q = text(data?.keyword); return ok(paginate(q ? fingerprintRows().filter((f) => includes(f.name, q)) : fingerprintRows(), data)) },
  '/fingerprint/categories': () => ok({ list: [...new Set(FINGERPRINTS.map((f) => f[2]))] }),
  '/fingerprint/save': () => ok({ id: oid() }),
  '/fingerprint/delete': () => ok(),
  '/fingerprint/updateEnabled': () => ok(),
  '/fingerprint/validate': () => ok({ valid: true, errors: [] }),
  '/fingerprint/batchValidate': () => ok({ valid: 0, invalid: 0 }),
  '/fingerprint/sync': () => ok({ added: 0, updated: 0 }),
  '/fingerprint/import': () => ok({ imported: 0 }),
  '/fingerprint/matchAssets': () => ok({ count: 0 }),
  '/fingerprint/batchProgress': () => ok({ total: 0, done: 0, percent: 100 }),
  '/fingerprint/batchResult': () => ok({ list: [] }),
  '/httpservice/config': () => ok({ mappings: [{ port: 80, service: 'http' }, { port: 443, service: 'https' }, { port: 8080, service: 'http' }], revision: REV1 }),

  // POCs
  '/poc/custom/list': ({ data }) => ok(paginate(customPocRows(), data)),
  '/poc/custom/categories': () => ok({ list: ['custom', 'demo'] }),
  '/poc/nuclei/templates': ({ data }) => { const q = text(data?.keyword || data?.search); return ok(paginate(q ? nucleiRows().filter((t) => includes(t.name, q) || includes(t.description, q)) : nucleiRows(), data)) },
  '/poc/nuclei/categories': () => ok({ list: ['cves', 'misconfiguration', 'exposures', 'default-login'] }),
  '/poc/nuclei/detail': ({ data }) => ok({ data: nucleiRows().find((t) => t.id === data?.id || t.name === data?.id) || nucleiRows()[0] }),
  '/poc/nuclei/sync': () => ok({ added: 0, updated: 0, total: 13412 }),
  '/poc/custom/save': () => ok({ id: oid() }),
  '/poc/custom/delete': () => ok(),
  '/poc/custom/validate': () => ok({ valid: true }),
  '/poc/custom/validateSyntax': () => ok({ valid: true, errors: [] }),
  '/poc/custom/batchImport': () => ok({ imported: 0 }),
  '/poc/custom/clearAll': () => ok(),
  '/poc/custom/scanAssets': () => ok({ taskId: '' }),
  '/poc/queryResult': () => ok({ done: true, result: null }),
  '/poc/tagmapping/list': () => ok({ list: [] }),
  '/poc/tagmapping/save': () => ok(),
  '/poc/tagmapping/delete': () => ok(),

  // Space engine (provider keys masked; API configs for fofa/quake/hunter only)
  '/subfinder/provider/list': () => ok({ list: providerRows() }),
  '/subfinder/provider/info': () => ok({ list: providerRows().map((p) => ({ provider: p.provider, configured: p.configured, quota: p.quota })) }),
  '/subfinder/provider/save': ({ data }) => ok({ ...(providerRows().find((p) => p.provider === data?.provider) || {}), revision: REV2, status: data?.status || 'enable' }),
  '/onlineapi/config/list': () => ok({ list: apiConfigs }),
  '/onlineapi/config/save': ({ data }) => ok({ id: oid(), platform: data?.platform, key: MASKED, secret: data?.secret ? MASKED : '', version: data?.version || 'v4', status: 'enable', revision: REV2 }),
  '/onlineapi/search': ({ data }) => ok({ total: 128, list: Array.from({ length: Math.min(20, Number(data?.size) || 10) }, (_, i) => ({ host: `host-${i}.example.com`, ip: `198.51.100.${40 + i}`, port: [443, 80, 8080][i % 3], title: `在线搜索结果 ${i + 1}`, country: 'CN', asn: 'AS45102', source: data?.engine || 'fofa' })) }),
  '/onlineapi/import': () => ok({ taskId: oid(), status: 'PENDING' }),
  '/onlineapi/importAll': () => ok({ taskId: oid(), status: 'PENDING' }),
  '/onlineapi/import/progress': () => ok({ total: 128, done: 128, percent: 100 }),
  '/onlineapi/import/result': () => ok({ imported: 128, failed: 0 }),

  // Notifications, high-risk filter, blacklist
  '/notify/config/list': () => ok({ list: notifyRows() }),
  '/notify/providers': () => ok({ list: [{ provider: 'dingtalk', label: '钉钉' }, { provider: 'wecom', label: '企业微信' }, { provider: 'feishu', label: '飞书' }, { provider: 'email', label: '邮件' }] }),
  '/notify/config/save': () => ok({ id: oid() }),
  '/notify/config/delete': () => ok(),
  '/notify/config/test': () => ok({ success: true, message: '测试消息已发送（演示）' }),
  '/notify/highrisk/config/get': () => ok({ revision: REV1, config: highRiskFilter }),
  '/notify/highrisk/config/save': () => ok({ revision: REV2, config: highRiskFilter }),
  '/blacklist/config/get': () => ok({ data: { rules: '*.gov.cn\n*.edu.cn\n10.0.0.0/8\n172.16.0.0/12', status: 'enable', revision: REV1 } }),
  '/blacklist/config/save': ({ data }) => ok({ data: { rules: data?.rules || '', status: data?.enabled === false ? 'disable' : 'enable', revision: REV2 } }),

  // AI, JS finder, proxy pool
  '/ai/config/get': () => ok({ data: { id: '6a5e2c0d4f0a1b2c3d4e5f90', revision: 'initial', protocol: 'openai', baseUrl: 'https://api.example.com/v1', apiKey: '', hasApiKey: false, model: AI_MODELS[1], status: 'enable', createTime: fmtTime(minutesAgo(60 * 24 * 30)), updateTime: fmtTime(minutesAgo(60 * 24 * 2)) } }),
  '/ai/config/save': () => ok({ id: '6a5e2c0d4f0a1b2c3d4e5f90', revision: REV2, protocol: 'openai', baseUrl: 'https://api.example.com/v1', apiKey: '', hasApiKey: false, model: AI_MODELS[1], status: 'enable', updateTime: fmtTime(Date.now()) }),
  '/ai/config/models': () => ok({ models: AI_MODELS }),
  '/ai/config/test': () => fail(400, '演示环境不连接 AI 服务'),
  '/ai/generatePoc': () => fail(400, '演示环境不连接 AI 服务'),
  '/jsfinder/config/get': () => ok({ data: { highRiskRoutes: ['/admin', '/console', '/actuator', '/debug'], authRequiredKeywords: ['unauthorized', 'login'], sensitiveKeywords: ['password', 'secret', 'token', 'access_key'], domainBlacklist: ['*.gov.cn'], updateTime: fmtTime(minutesAgo(60 * 24 * 10)) } }),
  '/jsfinder/config/save': () => ok(),
  '/jsfinder/config/reset': () => ok(),
  '/jsfinder/detail': () => ok({ data: { url: 'https://portal.example.com/static/js/app.bundle.js', size: 482100, secrets: [{ type: 'access_key', match: 'AKIA****', line: 1204 }], routes: ['/api/v1/user', '/api/v1/task'] } }),
  '/proxy/config/get': () => ok({ data: { ...proxyConfig, nodes: proxyConfig.nodes.map((n) => ({ ...n })) } }),
  '/proxy/config/save': () => ok({ data: { ...proxyConfig, revision: proxyConfig.revision + 1, nodes: proxyConfig.nodes.map((n) => ({ ...n })) } }),
  '/proxy/config/history': ({ data }) => ok(paginate(Array.from({ length: 12 }, (_, i) => ({ id: oid(), time: fmtTime(minutesAgo(60 * 24 * (i + 1))), action: i % 3 === 0 ? '更新代理地址' : i % 3 === 1 ? '刷新代理池' : '巡检代理池', operator: 'admin', result: '成功' })), data)),
  '/proxy/import': () => ok({ imported: 0, revision: proxyConfig.revision }),
  '/proxy/pool/request-logs': ({ data }) => ok(paginate(Array.from({ length: 40 }, (_, i) => ({ id: oid(), time: fmtTime(minutesAgo(i * 7)), proxy: `192.0.2.${100 + i % 50}:8080`, target: 'portal.example.com', status: i % 9 === 0 ? 'failed' : 'success', latency: randomBetween(120, 1800) | 0 })), data)),
  '/proxy/status/get': ({ data }) => ok({ status: (data?.ids || proxyConfig.nodes.map((n) => n.id)).map((id) => ({ id, available: true, latency: randomBetween(60, 400) | 0, checkedAt: fmtTime(Date.now()) })) }),
  '/proxy/status/check': () => ok({ healthy: 3, total: 4 }),

  // MCP center (schema validated by views/settings/mcp/provider.js)
  '/mcp/config/get': () => ok(mcpPolicy()),
  '/mcp/config/save': ({ data }) => ok({ ...mcpPolicy(), config: { enabled: !!data?.enabled, revision: 2, allowedTools: data?.allowedTools || [] } }),
  '/mcp/audit/list': ({ data }) => ok({ ...paginate(Array.from({ length: 23 }, (_, i) => ({ id: oid(), time: fmtTime(minutesAgo(i * 37 + 5)), client: ['cursor', 'claude-desktop', 'cline'][i % 3], tool: ['list_tasks', 'get_report_summary', 'list_surface_services'][i % 3], target: db.targets[i % db.targets.length].targetValue, result: i % 11 === 0 ? 'denied' : 'ok', duration: randomBetween(40, 900) | 0 })), data), scope: 'records' }),

  // Worker extras and container logs (dates/files/history are read with strict validators)
  '/worker/install/command': () => ok({ command: 'curl -fsSL https://cscan.example.com/install.sh | CSCAN_SERVER=https://cscan.example.com CSCAN_KEY=demo-key bash -s worker-09', token: 'demo-key' }),
  '/worker/install/refresh': () => ok({ token: 'demo-key-2' }),
  '/worker/concurrency': () => ok(),
  '/worker/restart': () => ok(),
  '/worker/logs/history': ({ data }) => ok({ lines: logsFor({ id: data?.id || data?.taskId || db.tasks[0].id }).map((l) => `${l.timestamp} [${l.level.toUpperCase()}] ${l.workerName} ${l.message}`), total: 0 }),
  '/worker/logs/export': ({ blob }) => blob(logsFor({ id: db.tasks[0].id }).map((l) => `${l.timestamp} [${l.level}] ${l.workerName} ${l.message}`).join('\n'), 'text/plain'),
  '/container/logs/dates': () => ok({ dates: Array.from({ length: 7 }, (_, i) => fmtTime(minutesAgo(60 * 24 * i)).slice(0, 10)) }),
  '/container/logs/files': ({ params }) => { const date = params?.date; return ok({ files: ['api.log', 'worker.log', 'scheduler.log'].map((name) => ({ name, date, size: 1024 * (120 + name.length) })) }) },
  '/container/logs/history': ({ params }) => {
    const tail = Math.min(2000, Math.max(1, Number(params?.tail) || 200))
    const lines = Array.from({ length: tail }, (_, i) => { const level = i % 13 === 0 ? 'ERROR' : i % 7 === 0 ? 'WARN' : 'INFO'; const msg = level === 'ERROR' ? '节点 worker-08 心跳超时，已标记离线' : level === 'WARN' ? '任务队列积压，当前长度 ' + (i % 9 + 12) : '调度器心跳正常，在线节点 7，队列长度 ' + (i % 9); return `${fmtTime(minutesAgo((tail - i) * 3))} [${level}] ${msg}` })
    return ok({ lines, total: tail })
  }
}
