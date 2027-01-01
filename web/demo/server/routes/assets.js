// Asset inventory, attack-surface targets, exposures, vulnerabilities, certificates and reports.
import { ok, fail, paginate, text, includes, oid, fmtTime, minutesAgo } from '../util.js'
import { db, targetOf, dashboardSummary, vulnStat, findTask, TERMINAL } from '../state.js'
import { ASSET_TOTALS, LABELS, TOP_PORTS, TOP_SERVICES, TOP_APPS } from '../seed.js'

// Inline SVG placeholder so screenshots need no network. Allowed by img-src data:.
export function placeholder(host, label = '', status = 200) {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="480" height="300" viewBox="0 0 480 300"><rect width="480" height="300" fill="#121418"/><rect width="480" height="28" fill="#1c2028"/><circle cx="14" cy="14" r="5" fill="#ef536b"/><circle cx="30" cy="14" r="5" fill="#d99016"/><circle cx="46" cy="14" r="5" fill="#0cab8b"/><rect x="64" y="6" width="360" height="16" rx="8" fill="#0b0c0f"/><text x="76" y="18" font-family="ui-monospace,Menlo,monospace" font-size="10" fill="#8b93a7">${host}</text><rect x="24" y="52" width="200" height="16" rx="4" fill="#2a3140"/><text x="24" y="96" font-family="Inter,system-ui,sans-serif" font-size="20" font-weight="600" fill="#e6e9ef">${label || host}</text><rect x="24" y="116" width="432" height="10" rx="3" fill="#1c2028"/><rect x="24" y="134" width="380" height="10" rx="3" fill="#1c2028"/><rect x="24" y="170" width="130" height="86" rx="8" fill="#171a20" stroke="#2a3140"/><rect x="174" y="170" width="130" height="86" rx="8" fill="#171a20" stroke="#2a3140"/><rect x="324" y="170" width="132" height="86" rx="8" fill="#171a20" stroke="#2a3140"/><rect x="24" y="274" width="70" height="12" rx="6" fill="${status >= 400 ? '#ef536b' : '#0cab8b'}" opacity="0.85"/><text x="24" y="297" font-family="ui-monospace,Menlo,monospace" font-size="9" fill="#4b5468">CSCAN demo screenshot · HTTP ${status}</text></svg>`
  return 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(svg)
}

const iconBase64 = () => 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='
const rel = (ms) => {
  const m = Math.max(0, Math.round((Date.now() - ms) / 60000))
  return m < 1 ? '刚刚' : m < 60 ? `${m} 分钟前` : m < 1440 ? `${Math.round(m / 60)} 小时前` : `${Math.round(m / 1440)} 天前`
}

function inventoryItems() {
  return db.assets.filter((a) => a.assetType === 'site' || a.assetType === 'port').map((a, i) => {
    const t = db.targets.find((x) => x.id === a.targetId)
    const host = a.assetType === 'port' ? a.value.split(':')[0] : a.value.replace(/^https?:\/\//, '').split(':')[0]
    const port = a.assetType === 'port' ? Number(a.value.split(':')[1]) : Number(a.value.split(':')[2]) || 443
    const status = a.statusCode ?? 200
    return {
      id: a.id, host: a.assetType === 'site' ? a.value.replace(/^https?:\/\//, '').split(/[:/]/)[0] : a.value, ip: host,
      ips: [host], port, service: a.service || (port === 443 || port === 8443 ? 'https' : 'http'), title: a.title || t?.memo || '',
      technologies: a.assetType === 'site' ? ['Nginx', 'jQuery'] : [], labels: t?.labels || [], status: String(status),
      domain: t?.targetType === 'domain' ? t.targetValue : '', lastUpdated: rel(a.lastSeen), firstSeen: a.firstSeen, lastUpdatedFull: a.lastSeen,
      updatedAtMs: new Date(a.lastSeen.replace(' ', 'T')).getTime() || Date.now(), screenshot: a.assetType === 'site' ? placeholder(host, t?.memo, status) : '',
      iconHash: 'a1b2c3' + (i % 10), iconHashBytes: iconBase64(), httpHeader: `HTTP/1.1 ${status} OK\nServer: nginx/1.24.0\nContent-Type: text/html; charset=utf-8\nStrict-Transport-Security: max-age=31536000`,
      httpBody: `<!doctype html><html lang="zh-CN"><head><title>${t?.memo || host}</title></head><body><div id="app"></div></body></html>`,
      cname: '', asn: 'AS45102 Alibaba (US) Technology Co., Ltd.', tls: port === 443 || port === 8443 ? { issuer: 'R11', notBefore: fmtTime(minutesAgo(60 * 24 * 40)), notAfter: fmtTime(minutesAgo(-60 * 24 * 50)), dnsnames: [host], subject: host } : undefined
    }
  })
}

function targetView(t) {
  return {
    id: t.id, targetType: t.targetType, targetValue: t.targetValue, labels: t.labels, memo: t.memo, colorTag: t.colorTag,
    scanStatus: t.scanStatus, source: t.source, internalNetworkId: t.internalNetworkId, registrationRevision: t.registrationRevision,
    archived: t.archived, registration: t.registration, totalAssetServices: t.totalAssetServices,
    lastScanTime: t.lastScanTime, firstSeen: t.firstSeen, taskCount: t.taskCount, relatedTaskStatus: t.scanStatus === 'in_progress' ? 'STARTED' : '',
    exposureSubdomains: t.exposure.subdomains, exposureIps: t.exposure.ips, exposurePorts: t.exposure.ports, exposureSites: t.exposure.sites,
    exposureIcons: t.exposure.icons, exposureApps: t.exposure.apps, exposureDirs: t.exposure.dirs, exposureJs: t.exposure.js, exposureScreenshots: t.exposure.screenshots,
    riskSensitiveInfo: t.risk.sensitiveInfo, riskSensitiveDir: t.risk.sensitiveDir, riskVulnHigh: t.risk.vulnHigh, riskVulnTotal: t.risk.vulnTotal
  }
}

function filteredTargets(data = {}) {
  let list = db.targets
  if (data.archived === true || data.archived === 'true') list = list.filter((t) => t.archived)
  else if (!data.includeArchived) list = list.filter((t) => !t.archived)
  if (data.targetType && data.targetType !== 'all') list = list.filter((t) => t.targetType === data.targetType)
  if (data.scanStatus && data.scanStatus !== 'all') list = list.filter((t) => t.scanStatus === data.scanStatus)
  if (Array.isArray(data.labels) && data.labels.length) list = list.filter((t) => data.labels.every((l) => t.labels.includes(l)))
  if (Array.isArray(data.colorTags) && data.colorTags.length) list = list.filter((t) => data.colorTags.includes(t.colorTag))
  const q = text(data.keyword || data.search || data.targetValue)
  if (q) list = list.filter((t) => includes(t.targetValue, q) || includes(t.memo, q) || t.labels.some((l) => includes(l, q)))
  return list
}

const metricsFor = (s) => [
  { key: 'domains', labelKey: 'assetMetric.domains', value: ASSET_TOTALS.domainCount, tone: 'neutral', applicable: true, drilldown: { view: 'global', tab: 'service', metric: 'exposure.domains' } },
  { key: 'ips', labelKey: 'assetMetric.ips', value: ASSET_TOTALS.ipCount, tone: 'neutral', applicable: true, drilldown: { view: 'global', tab: 'service', metric: 'exposure.ips' } },
  { key: 'ports', labelKey: 'assetMetric.ports', value: ASSET_TOTALS.portCount, tone: 'neutral', applicable: true, drilldown: { view: 'global', tab: 'service', metric: 'exposure.ports' } },
  { key: 'sites', labelKey: 'assetMetric.sites', value: ASSET_TOTALS.siteCount, tone: 'neutral', applicable: true, drilldown: { view: 'global', tab: 'service', metric: 'exposure.sites' } },
  { key: 'vulns', labelKey: 'assetMetric.vulns', value: s.vulnOpen, tone: 'danger', applicable: true, drilldown: { view: 'global', tab: 'vuln' } },
  { key: 'sensitive', labelKey: 'assetMetric.sensitive', value: ASSET_TOTALS.sensitiveInfo, tone: 'warning', applicable: true, drilldown: { view: 'global', tab: 'sensitive' } }
]

function reportFor(task) {
  const target = targetOf(task.target) || db.targets[0]
  const assets = inventoryItems().filter((i) => i.host.endsWith(target.targetValue) || i.ip === target.targetValue).slice(0, 40)
  const vuls = db.vulns.filter((v) => v.host === target.targetValue || target.targetType === 'ip').slice(0, 60)
  const dirs = db.assets.filter((a) => a.targetId === target.id && a.assetType === 'dir')
  const top = (rows) => rows.map(([name, count]) => ({ name, count }))
  return {
    taskId: task.taskId, taskName: task.name, target: task.target, status: task.status, createTime: task.createTime,
    assetCount: task._assets, vulCount: task._vulns, dirScanCount: dirs.length * 6,
    assets: assets.map((a) => ({ authority: `${a.host}:${a.port}`, host: a.host, port: a.port, service: a.service, title: a.title, app: a.technologies, httpStatus: a.status, server: 'nginx/1.24.0', iconHash: a.iconHash, screenshot: a.screenshot, createTime: a.firstSeen, manual: false })),
    vuls: vuls.map((v) => ({ authority: v.authority, url: v.url, pocFile: v.pocFile, severity: v.severity, result: v.result, status: v.status, createTime: v.createTime })),
    dirScans: dirs.map((d) => ({ authority: target.targetValue, url: d.value, path: new URL(d.value).pathname, statusCode: d.statusCode || 200, contentLength: 1024 * (d.statusCode === 200 ? 36 : 1), contentType: d.statusCode === 200 ? 'text/html' : 'text/plain', title: d.statusCode === 200 ? (target.memo || '') : '', createTime: d.firstSeen })),
    dirScanStat: { total: dirs.length, status_2xx: dirs.filter((d) => d.statusCode === 200).length, status_3xx: 0, status_4xx: dirs.filter((d) => d.statusCode >= 400).length, status_5xx: 0 },
    topPorts: top(TOP_PORTS.slice(0, 6)), topServices: top(TOP_SERVICES.slice(0, 5)), topApps: top(TOP_APPS.slice(0, 5)),
    vulStats: Object.fromEntries(['critical', 'high', 'medium', 'low', 'info'].map((s) => [s, vuls.filter((v) => v.severity === s).length])),
    evidenceAt: task.endTime, evidenceState: 'complete', vulnerabilityConclusion: task._vulns ? 'FINDINGS' : 'NO_FINDINGS', revision: 'r1',
    versionId: 'v1', generatedAt: new Date().toISOString(), source: 'current'
  }
}

function reportHtml(task) {
  const r = reportFor(task)
  const row = (v) => `<tr><td>${v.severity}</td><td>${v.url}</td><td>${v.pocFile}</td><td>${v.result}</td><td>${v.status}</td></tr>`
  return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>CSCAN 报告 - ${r.taskName}</title><style>body{font:14px/1.6 system-ui,sans-serif;margin:40px;color:#1f2430}h1{font-size:22px}table{border-collapse:collapse;width:100%;margin:16px 0}td,th{border:1px solid #dde;padding:6px 10px;text-align:left}th{background:#f4f6fa}.meta{color:#667}</style></head><body><h1>CSCAN 扫描报告（演示数据）</h1><p class="meta">任务：${r.taskName} · 目标：${r.target} · 生成时间：${r.generatedAt}</p><p>资产 ${r.assetCount} 项，风险 ${r.vulCount} 项，目录 ${r.dirScanCount} 项。</p><h2>漏洞</h2><table><tr><th>等级</th><th>地址</th><th>模板</th><th>结果</th><th>状态</th></tr>${r.vuls.map(row).join('')}</table></body></html>`
}

export default {
  '/asset/stat': ({ data }) => {
    const t = data?.targetId ? db.targets.find((x) => x.id === data.targetId) || db.targets[0] : db.targets[0]
    return ok({ data: { target: { id: t.id, targetValue: t.targetValue, labels: t.labels, memo: t.memo, colorTag: t.colorTag, scanStatus: t.scanStatus, lastScanTime: t.lastScanTime, archived: false, registrationRevision: 1, relatedTaskStatus: '', registration: t.registration }, metrics: metricsFor(dashboardSummary()) } })
  },
  '/asset/target/list': ({ data }) => {
    const list = filteredTargets(data).map(targetView)
    const page = paginate(list, data)
    return ok({ ...page, serverTime: Date.now(), selectionVerified: true })
  },
  '/asset/target/detail': ({ data }) => {
    const t = db.targets.find((x) => x.id === (data?.id || data?.targetId))
    if (!t) return fail(404, '目标不存在')
    return ok({ data: { meta: targetView(t), exposure: t.exposure, risk: { ...t.risk, vulnItems: db.vulns.filter((v) => v.host === t.targetValue).slice(0, 12).map((v) => ({ id: v.id, vulName: v.vulName, severity: v.severity, host: v.host, port: v.port, url: v.url, source: v.source, tags: v.tags, createTime: minutesAgo(60) })) } } })
  },
  '/asset/target/update': ({ data }) => {
    const t = db.targets.find((x) => x.id === data?.id)
    if (!t) return fail(404, '目标不存在')
    for (const key of ['memo', 'labels', 'colorTag']) if (data[key] !== undefined) t[key] = data[key]
    return ok({ registrationRevision: ++t.registrationRevision })
  },
  '/asset/updateLabels': ({ data }) => {
    const ids = Array.isArray(data?.ids) ? data.ids : [data?.id]
    ids.forEach((id) => { const t = db.targets.find((x) => x.id === id); if (t) t.labels = data.labels || [] })
    return ok({ count: ids.length })
  },
  '/asset/target/rediscover': ({ data }) => {
    const t = db.targets.find((x) => x.id === data?.id)
    if (t) { t.scanStatus = 'in_progress'; t.lastScanTime = Date.now() }
    return ok({ id: t?.id })
  },
  '/asset/target/delete/review': ({ data }) => ok({ id: data?.id, deletable: true, review: { assets: 0, tasks: 0 } }),
  '/asset/delete': () => ok(),
  '/asset/import': ({ data }) => {
    const values = String(data?.targets || data?.content || '').split(/[\n,]/).map((s) => s.trim()).filter(Boolean)
    values.slice(0, 20).forEach((value) => {
      const isIp = /^\d{1,3}(\.\d{1,3}){3}$/.test(value)
      if (db.targets.some((t) => t.targetValue === value)) return
      db.targets.unshift({ id: oid(), targetType: isIp ? 'ip' : 'domain', targetValue: value, memo: '', labels: data?.labels || [], colorTag: data?.colorTag || '', scanStatus: 'pending', source: 'import', internalNetworkId: '', registrationRevision: 1, archived: false, totalAssetServices: 0, firstSeen: Date.now(), lastScanTime: 0, taskCount: 0, registration: { targetValue: value, revision: 1 }, snapshot: {}, exposure: { subdomains: 0, ips: 0, ports: 0, sites: 0, icons: 0, apps: 0, dirs: 0, js: 0, screenshots: 0 }, risk: { sensitiveInfo: 0, sensitiveDir: 0, vulnHigh: 0, vulnTotal: 0 } })
    })
    return ok({ imported: values.length, failed: 0 })
  },
  '/asset/inventory': ({ data }) => {
    let list = inventoryItems()
    if (data?.assetType && data.assetType !== 'all') list = list.filter((i) => data.assetType === 'port' ? i.port : true)
    if (Array.isArray(data?.technologies) && data.technologies.length) list = list.filter((i) => data.technologies.some((t) => i.technologies.includes(t)))
    if (Array.isArray(data?.labels) && data.labels.length) list = list.filter((i) => data.labels.every((l) => i.labels.includes(l)))
    if (Array.isArray(data?.statusCodes) && data.statusCodes.length) list = list.filter((i) => data.statusCodes.map(String).includes(i.status))
    if (Array.isArray(data?.ports) && data.ports.length) list = list.filter((i) => data.ports.map(Number).includes(i.port))
    const q = text(data?.keyword || data?.search || data?.host)
    if (q) list = list.filter((i) => includes(i.host, q) || includes(i.title, q) || includes(i.ip, q))
    if (data?.targetId) { const t = db.targets.find((x) => x.id === data.targetId); if (t) list = list.filter((i) => i.host.endsWith(t.targetValue) || i.ip === t.targetValue) }
    return ok(paginate(list, data))
  },
  '/asset/filterOptions': () => ok({ technologies: ['Nginx', 'Apache HTTP Server', 'jQuery', 'WordPress', 'OpenSSL', 'PHP', 'Spring Boot'], ports: [80, 443, 22, 8080, 8443, 3306, 6379], statusCodes: ['200', '301', '302', '401', '403', '404', '500'], labels: LABELS }),
  '/asset/exposures': ({ data }) => ok({
    dirScanResults: db.assets.filter((a) => a.assetType === 'dir').slice(0, 200).map((a) => ({ id: a.id, authority: a.value, url: a.value, path: new URL(a.value).pathname, statusCode: a.statusCode || 200, contentLength: 1024 * 12, title: '', createTime: a.firstSeen })),
    vulnResults: db.vulns.filter((v) => v.status === 'open').slice(0, 200).map((v) => ({ id: v.id, authority: v.authority, url: v.url, severity: v.severity, pocFile: v.pocFile, vulName: v.vulName, result: v.result, status: v.status, createTime: v.createTime }))
  }),
  '/asset/screenshots': ({ data }) => {
    const list = inventoryItems().filter((i) => i.screenshot).map((i) => ({ id: i.id, name: i.host, port: i.port, ip: i.ip, ips: i.ips, status: i.status, statusText: 'OK', title: i.title, screenshot: i.screenshot, createTime: i.firstSeen, updateTime: i.lastUpdatedFull, lastUpdated: i.lastUpdated, technologies: (i.technologies || []).map((n) => ({ name: n, version: '', categories: [] })), httpHeader: i.httpHeader, httpBody: '', service: i.service, authority: `${i.host}:${i.port}` }))
    return ok(paginate(list, data))
  },
  '/asset/media': ({ data }) => ok({ data: (Array.isArray(data?.ids) ? data.ids : []).map((id) => { const i = inventoryItems().find((x) => x.id === id); return { id, screenshot: i?.screenshot, iconBase64: i?.iconHashBytes } }) }),
  '/asset/target/groups': ({ data }) => {
    const t = data?.targetId ? db.targets.find((x) => x.id === data.targetId) : db.targets[0]
    return ok(paginate(TOP_PORTS.slice(0, 6).map(([p]) => ({ key: p, count: Math.round((t?.exposure.ports || 40) / 6), location: '', extras: [TOP_SERVICES.find(([s]) => TOP_PORTS.findIndex(([pp]) => pp === p) === TOP_SERVICES.findIndex(([ss]) => ss === s))?.[0] || 'http'], labels: t?.labels || [] })), data))
  },
  '/asset/target/assets': ({ data }) => {
    const t = db.targets.find((x) => x.id === (data?.id || data?.targetId)) || db.targets[0]
    const list = inventoryItems().filter((i) => i.host.endsWith(t.targetValue) || i.ip === t.targetValue).map((i) => ({ id: i.id, host: i.host, port: i.port, service: i.service, statusCode: i.status, title: i.title, screenshot: i.screenshot, tech: i.technologies, labels: i.labels, isHttp: true, ips: i.ips, server: 'nginx/1.24.0', cname: '', domain: t.targetType === 'domain' ? t.targetValue : '', iconHash: i.iconHash, iconBase64: i.iconHashBytes, createTime: Date.now() - 3600000, updateTime: Date.now() }))
    return ok({ data: paginate(list, data) })
  },
  '/asset/target/certs': ({ data }) => ok(paginate(inventoryItems().filter((i) => i.tls).map((i) => ({ id: i.id, subject: i.tls.subject, issuer: i.tls.issuer, notBefore: i.tls.notBefore, notAfter: i.tls.notAfter, dnsnames: i.tls.dnsnames, daysLeft: 50, status: 'valid' })), data)),
  '/asset/domain/list': ({ data }) => ok(paginate(db.assets.filter((a) => a.assetType === 'domain').map((a) => ({ id: a.id, domain: a.value, source: a.source, host: a.value, ip: '', title: '', technologies: [], labels: a.labels, status: '200', firstSeen: a.firstSeen, lastUpdated: a.lastSeen })), data)),
  '/asset/detail': ({ data }) => ok({ data: inventoryItems().find((i) => i.id === data?.id) || null }),
  '/assets/history': () => ok(paginate([], {})),
  '/asset/history': () => ok(paginate([], {})),

  // Vulnerabilities
  '/vul/list': ({ data }) => {
    let list = db.vulns
    if (data?.status && data.status !== 'all') list = list.filter((v) => v.status === data.status)
    if (data?.severity && data.severity !== 'all') { const s = Array.isArray(data.severity) ? data.severity : [data.severity]; list = list.filter((v) => s.includes(v.severity)) }
    const q = text(data?.keyword || data?.search)
    if (q) list = list.filter((v) => includes(v.vulName, q) || includes(v.url, q) || includes(v.host, q) || includes(v.pocFile, q))
    if (data?.targetId) { const t = db.targets.find((x) => x.id === data.targetId); if (t) list = list.filter((v) => v.host === t.targetValue) }
    const sort = { critical: 0, high: 1, medium: 2, low: 3, info: 4 }
    list = [...list].sort((a, b) => sort[a.severity] - sort[b.severity])
    return ok(paginate(list.map(({ host, port, component, ...v }) => v), data))
  },
  '/vul/detail': ({ data }) => {
    const { host, port, component, ...v } = db.vulns.find((x) => x.id === data?.id) || {}
    return v ? ok({ data: { ...v, description: `${v.vulName}。演示环境不提供真实利用细节。`, solution: '升级受影响组件至已修复版本，或按官方公告采取临时缓解措施。', references: v.pocFile?.includes('cve') ? [`https://nvd.nist.gov/vuln/detail/${v.pocFile.split('.')[0].toUpperCase()}`] : [] } }) : fail(404, '漏洞不存在')
  },
  '/vul/stat': () => ok(vulnStat()),
  '/vul/updateStatus': ({ data }) => {
    const ids = Array.isArray(data?.ids) ? data.ids : [data?.id]
    ids.forEach((id) => { const v = db.vulns.find((x) => x.id === id); if (!v) return; v.status = data.status; v.updateTime = fmtTime(Date.now()); if (data.status === 'fixed') v.fixedAt = fmtTime(Date.now()); db.vulnOverrides[id] = { status: v.status, updateTime: v.updateTime, fixedAt: v.fixedAt } })
    return ok({ count: ids.length })
  },
  '/vul/reverify': () => ok({ count: 1 }),

  // Certificates
  '/cert/list': ({ data }) => ok(paginate(inventoryItems().filter((i) => i.tls).map((i) => ({ id: i.id, subject: i.tls.subject, issuer: i.tls.issuer, notBefore: i.tls.notBefore, notAfter: i.tls.notAfter, dnsnames: i.tls.dnsnames, host: i.host, daysLeft: 50, status: 'valid' })), data)),
  '/cert/detail': ({ data }) => { const i = inventoryItems().find((x) => x.id === data?.id); return i ? ok({ data: { id: i.id, ...i.tls, host: i.host, port: i.port, protocol: 'TLSv1.3', cipher: 'TLS_AES_256_GCM_SHA384', serialNumber: '04:' + 'a1b2c3d4'.repeat(3), status: 'valid' } }) : fail(404, '证书不存在') },

  // Reports
  '/report/history': ({ data }) => {
    let list = db.tasks.filter((t) => ['SUCCESS', 'PARTIAL', 'COMPLETED'].includes(t.status)).map((t) => ({
      taskId: t.taskId, taskName: t.name, target: t.target, status: t.status, statusSource: 'recorded', source: 'current',
      createTime: t.endTime || t.createTime, generatedAt: t.endTime || t.createTime, assetCount: t._assets, vulCount: t._vulns,
      dirScanCount: db.assets.filter((a) => a.targetId === (targetOf(t.target) || {}).id && a.assetType === 'dir').length * 6, archived: !!t.archived
    }))
    if (data?.archived !== true) list = list.filter((r) => !r.archived)
    if (data?.status && data.status !== 'all') list = list.filter((r) => r.status === data.status)
    const q = text(data?.keyword || data?.search)
    if (q) list = list.filter((r) => includes(r.taskName, q) || includes(r.target, q))
    return ok({ data: { scope: 'tasks', ...paginate(list, data) } })
  },
  '/report/detail': ({ data }) => {
    const task = findTask(data?.taskId || data?.id || data?.taskIds?.[0])
    return task && TERMINAL.has(task.status) ? ok({ data: reportFor(task) }) : fail(404, '报告不存在')
  },
  '/report/export': ({ data, blob }) => {
    const task = findTask(data?.taskId || data?.id)
    return task ? blob(reportHtml(task), 'text/html;charset=utf-8') : fail(404, '报告不存在')
  },
  '/report/cert-alerts': ({ data }) => ok(paginate(inventoryItems().filter((i) => i.tls).map((i) => ({ id: i.id, host: i.host, subject: i.tls.subject, notAfter: i.tls.notAfter, daysLeft: 50, status: 'valid' })), data)),
  '/report/periodic/generate': () => ok({ versionId: 'demo-periodic-' + Date.now(), generatedAt: new Date().toISOString() }),
  '/report/periodic/export': ({ blob }) => blob('<!doctype html><html lang="zh-CN"><meta charset="utf-8"><title>CSCAN 周期报告（演示）</title><body><h1>CSCAN 周期报告</h1><p>演示环境生成的示例周期报告。</p></body></html>', 'text/html;charset=utf-8')
}
