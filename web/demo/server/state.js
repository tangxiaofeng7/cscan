// In-memory demo database. Seeded once per page load; running tasks progress with
// the clock so lists, details and logs stay in sync. Nothing is persisted.
import { oid, uuid, fmtTime, fmtDate, minutesAgo, jitter } from './util.js'
import {
  PHASES, PROFILES, VULN_CATALOG, VULN_TOTALS, ASSET_TOTALS, TOP_PORTS, TOP_SERVICES, TOP_APPS,
  ASSET_CATEGORIES, TARGET_SEEDS, TASK_SEEDS, CRON_SEEDS, TEMPLATE_SEEDS, workers as WORKER_SEEDS, ORG
} from './seed.js'

// Phase keys the backend writes into scanSummary.phases, aligned with PHASES.
const PHASE_KEYS = ['subdomain', 'port', 'identify', 'fingerprint', 'weakpass', 'dirscan', 'jsfinder', 'pocscan']
const TERMINAL = new Set(['SUCCESS', 'PARTIAL', 'FAILURE', 'STOPPED', 'REVOKED', 'COMPLETED'])
const DAY = 86400000

export const db = { targets: [], tasks: [], crons: [], templates: [], vulns: [], assets: [], workers: [], vulnOverrides: {}, startedAt: Date.now() }

function targetOf(value) {
  return db.targets.find((t) => t.targetValue === value)
}

function coverage(n) {
  return { input: n, attempted: n, succeeded: n, timedOut: 0, failed: 0, skipped: 0, uncovered: 0, unconfirmed: 0 }
}

// Build a receipt set that the console accepts as a clean SUCCESS (see taskEvidence.js).
function scanSummary(target, assets, vulnerabilities, outcome = 'SUCCESS') {
  const counts = [Math.max(1, Math.round(target.exposure.subdomains * 0.6)), target.exposure.ips, target.exposure.ports,
    target.exposure.apps, Math.max(1, target.exposure.ports % 7), target.exposure.dirs, target.exposure.js, target.exposure.sites]
  const phases = {}
  PHASES.forEach((name, i) => {
    const isPoc = i === PHASES.length - 1
    phases[name] = {
      phase: PHASE_KEYS[i],
      status: outcome === 'PARTIAL' && i === 3 ? 'FAILED' : 'COMPLETE',
      coverage: outcome === 'PARTIAL' && i === 3 ? { ...coverage(counts[i]), failed: counts[i], succeeded: 0 } : coverage(counts[i]),
      usableResults: !(outcome === 'PARTIAL' && i === 3),
      assets: i === 3 ? assets : undefined,
      vulnerabilities: isPoc ? vulnerabilities : undefined,
      vulnerabilityConclusion: isPoc ? (vulnerabilities > 0 ? 'FINDINGS' : 'NO_FINDINGS') : undefined
    }
  })
  return {
    outcome,
    complete: outcome === 'SUCCESS',
    vulnerabilityConclusion: vulnerabilities > 0 ? 'FINDINGS' : 'NO_FINDINGS',
    phases,
    assets,
    vulnerabilities,
    warningCodes: []
  }
}

function buildTargets() {
  db.targets = TARGET_SEEDS.map(([type, value, memo, labels, colorTag, scanStatus, ex], i) => {
    const [sub, ip, port, site, app, dir, js, riskHigh, riskTotal] = ex
    return {
      id: oid(),
      targetType: type,
      targetValue: value,
      memo,
      labels,
      colorTag,
      scanStatus,
      source: 'manual',
      registrationRevision: 1,
      archived: false,
      internalNetworkId: type === 'ip' ? '6a5e2c0d4f0a1b2c3d4e5f70' : '',
      totalAssetServices: port,
      firstSeen: minutesAgo(60 * 24 * (30 - i % 25) + i * 37),
      lastScanTime: scanStatus === 'pending' ? 0 : minutesAgo(6 + i * 53),
      taskCount: 2 + (i % 6),
      registration: { targetValue: value, targetType: type, memo, labels, colorTag, revision: 1 },
      snapshot: {},
      exposure: { subdomains: sub, ips: ip, ports: port, sites: site, icons: Math.round(site * 0.8), apps: app, dirs: dir, js, screenshots: Math.round(site * 1.9) },
      risk: { sensitiveInfo: Math.round(site * 0.18), sensitiveDir: Math.round(site * 0.04), vulnHigh: riskHigh, vulnTotal: riskTotal }
    }
  })
}

function buildTasks() {
  db.tasks = TASK_SEEDS.map(([name, targetValue, status, createdMin, durationMin, tags, profileName, [done, total], assets, vulns], i) => {
    const target = targetOf(targetValue)
    const id = oid()
    const createTime = minutesAgo(createdMin)
    const isCron = CRON_SEEDS.some((c) => c[1] === targetValue && c[2])
    const startTime = ['PENDING', 'CREATED'].includes(status) ? 0 : createTime + 8000
    const endTime = TERMINAL.has(status) ? createTime + durationMin * 60000 : 0
    // Running seeds begin part-way through an 8-12 minute run so the dashboard is alive on first paint.
    const runningStarted = Date.now() - (3 + i % 3) * 60000
    const durationMs = status === 'STARTED' ? (8 + i % 5) * 60000 : durationMin * 60000
    const phaseCount = PHASES.length
    const profilePhases = profileName === '仅漏洞验证' ? ['漏洞扫描'] : profileName === '端口暴露核查' ? ['端口扫描', '端口识别', '弱口令扫描'] : profileName === '快速发现' ? ['子域名扫描', '端口扫描', '端口识别', '指纹识别'] : PHASES
    return {
      id,
      taskId: uuid(),
      name,
      target: targetValue,
      orgId: ORG.id,
      config: JSON.stringify({ target: targetValue, targetType: target.targetType, phases: profilePhases, profileName }),
      profileId: String(PROFILES.indexOf(profileName) + 1),
      profileName,
      tags,
      status,
      statusSource: 'recorded',
      currentPhase: TERMINAL.has(status) ? '完成' : status === 'STARTED' ? PHASES[1] : '',
      progress: status === 'SUCCESS' || status === 'PARTIAL' ? 100 : status === 'FAILURE' ? 18 + i * 3 : status === 'STOPPED' ? 20 : Math.round((done / total) * 100),
      result: JSON.stringify({ assets, vulnerabilities: vulns, phases: profilePhases }),
      isCron,
      cronRule: isCron ? CRON_SEEDS.find((c) => c[1] === targetValue)[2] : '',
      createTime: fmtTime(createTime),
      startTime: status === 'STARTED' ? fmtTime(runningStarted) : startTime ? fmtTime(startTime) : '',
      endTime: endTime ? fmtTime(endTime) : '',
      subTaskCount: total,
      subTaskDone: done,
      scanSummary: ['SUCCESS', 'PARTIAL'].includes(status) ? scanSummary(target, assets, vulns, status) : undefined,
      archived: false,
      archivable: TERMINAL.has(status),
      draftRevision: ['CREATED', 'PENDING'].includes(status) ? 0 : undefined,
      // Live simulation bookkeeping (never sent to the client).
      _created: createTime,
      _started: status === 'STARTED' ? runningStarted : startTime,
      _ended: endTime || null,
      _durationMs: durationMs,
      _phases: profilePhases,
      _assets: assets,
      _vulns: vulns,
      _worker: WORKER_SEEDS[i % 7].name
    }
  })
}

function buildCrons() {
  db.crons = CRON_SEEDS.map(([name, targetValue, rule, enabled, lastRunMin, lastStatus, nextRun], i) => ({
    id: oid(),
    name,
    target: targetValue,
    targetType: targetOf(targetValue).targetType,
    cronRule: rule,
    enabled,
    status: enabled ? 'enabled' : 'disabled',
    lastRunTime: fmtTime(minutesAgo(lastRunMin)),
    lastStatus,
    lastTaskId: db.tasks.find((t) => t.target === targetValue && t.isCron)?.id || '',
    nextRunTime: enabled ? nextRun : '',
    profileName: PROFILES[i % 3],
    tags: ['定时'],
    createTime: fmtTime(minutesAgo(60 * 24 * (40 + i * 6))),
    runCount: 12 + i * 7,
    successRate: [98, 97, 95, 92, 99, 98, 84][i]
  }))
}

function buildTemplates() {
  db.templates = TEMPLATE_SEEDS.map(([name, description, tags, phases, useCount], i) => ({
    id: oid(),
    name,
    description,
    tags,
    phases,
    config: JSON.stringify({ phases, concurrency: 8, timeout: 300 }),
    useCount,
    isBuiltin: i < 2,
    createTime: fmtTime(minutesAgo(60 * 24 * (90 - i * 9))),
    updateTime: fmtTime(minutesAgo(60 * 24 * (12 + i * 3)))
  }))
}

// Exact severity/status distribution so every dashboard invariant holds.
const STATUS_SLOTS = {
  open: [4, 48, 138, 210, 28], fixed: [9, 60, 164, 342, 137], ignored: [0, 4, 18, 44, 14],
  accepted: [0, 2, 6, 8, 2], deferred: [0, 2, 4, 3, 1], false_positive: [0, 2, 10, 18, 8]
}
const SEVERITIES = ['critical', 'high', 'medium', 'low', 'info']

function buildVulns() {
  const bySeverity = SEVERITIES.reduce((acc, s) => ((acc[s] = VULN_CATALOG.filter((v) => v[2] === s)), acc), {})
  const hosts = db.targets.filter((t) => t.targetType === 'domain').map((t) => t.targetValue)
  let n = 0
  for (const [status, severities] of Object.entries(STATUS_SLOTS)) {
    severities.forEach((count, si) => {
      const severity = SEVERITIES[si]
      for (let k = 0; k < count; k++) {
        const [cve, name, , component, tags] = bySeverity[severity][n % bySeverity[severity].length]
        const host = hosts[n % hosts.length]
        const created = minutesAgo(60 * 24 * 58 - n * 61)
        const resolved = status !== 'open' ? created + 86400000 * (2 + (n % 9)) : 0
        db.vulns.push({
          id: oid(),
          authority: `${host}:443`,
          url: `https://${host}${cve ? '/' : n % 3 === 0 ? '/.git/config' : n % 3 === 1 ? '/actuator/env' : '/'}`,
          pocFile: cve ? `${cve.toLowerCase().replace(/-/g, '-')}.yaml` : `misc/${component}-${n % 5}.yaml`,
          source: 'nuclei',
          severity,
          result: cve ? `匹配 ${cve}（${name}），组件版本受影响` : `${name}：${tags.join('/')}`,
          vulName: name,
          tags: [...tags, ...(cve ? ['cve'] : ['exposure'])],
          matcherName: cve ? 'version-check' : 'word-match',
          extractedResults: [component],
          createTime: fmtTime(created),
          updateTime: fmtTime(resolved || created),
          firstSeenTime: fmtTime(created),
          lastSeenTime: fmtTime(minutesAgo(6 + n % 400)),
          scanCount: 3 + (n % 9),
          status,
          fixedAt: status === 'fixed' ? fmtTime(resolved) : '',
          lastVerifiedAt: status === 'open' ? fmtTime(minutesAgo(6 + n % 400)) : fmtTime(resolved),
          host,
          port: n % 4 === 0 ? 8443 : 443,
          component
        })
        n++
      }
    })
  }
}

function buildAssets() {
  const kinds = [
    ['domain', 'domainCount'], ['ip', 'ipCount'], ['site', 'siteCount'], ['port', 'portCount'], ['app', null], ['icon', null], ['dir', 'dirScans'], ['js', null], ['screenshot', null]
  ]
  db.assets = []
  db.targets.forEach((t, ti) => {
    const host = t.targetValue
    const site = t.targetType === 'domain' ? host : t.targetValue
    const push = (assetType, value, extra = {}) => db.assets.push({
      id: oid(), assetType, value, targetId: t.id, targetValue: host, labels: t.labels, colorTag: t.colorTag,
      firstSeen: fmtTime(minutesAgo(60 * 24 * (20 + (ti % 20)) + db.assets.length)), lastSeen: fmtTime(t.lastScanTime || minutesAgo(60)), ...extra
    })
    if (t.targetType === 'domain') {
      push('domain', host, { source: 'target', status: 'active' })
      for (let i = 1; i <= Math.min(5, t.exposure.subdomains); i++) push('domain', `${['www', 'api', 'static', 'img', 'cdn'][i - 1]}.${host}`, { source: 'subfinder' })
      for (let i = 1; i <= Math.min(3, t.exposure.sites); i++) push('site', `https://${i === 1 ? host : 'www.' + host}${i > 1 ? ':' + [8080, 8443][i % 2] : ''}`, { statusCode: 200, title: t.memo })
      for (let i = 1; i <= Math.min(4, t.exposure.apps); i++) push('app', ['Nginx', 'jQuery', 'WordPress', 'OpenSSL'][(ti + i) % 4], { category: ['Web Servers', 'JavaScript Libraries', 'CMS', 'Miscellaneous'][(ti + i) % 4] })
      for (let i = 1; i <= Math.min(3, t.exposure.dirs); i++) push('dir', `https://${host}${['/admin', '/login', '/api/v1', '/static', '/upload'][i - 1]}`, { statusCode: [200, 200, 401, 200, 403][i - 1] })
      for (let i = 1; i <= 2; i++) push('js', `https://${host}/static/js/app.${i}.bundle.js`, { size: 48210 * i })
      push('icon', `https://${host}/favicon.ico`, { hash: 'a1b2c3' + ti })
      push('screenshot', `https://${host}/`, { width: 1440, height: 900 })
    }
    push('ip', t.targetType === 'ip' ? t.targetValue : `192.0.2.${20 + ti}`, { country: 'CN', asn: 'AS45102' })
    for (let i = 1; i <= Math.min(4, t.exposure.ports); i++) push('port', `${t.targetType === 'ip' ? t.targetValue : '192.0.2.' + (20 + ti)}:${[443, 80, 22, 8443][i - 1]}`, { protocol: 'tcp', service: ['https', 'http', 'ssh', 'https'][i - 1] })
  })
}

export function init() {
  buildTargets()
  buildTasks()
  buildCrons()
  buildTemplates()
  buildVulns()
  buildAssets()
  db.workers = WORKER_SEEDS.map((w) => ({ ...w }))
  restore()
}

// -------------------------------------------------------------------------
// Session persistence: visitors keep what they changed while the tab lives; a new tab
// starts from the pristine seed. Only small collections are stored, never the 1k+ vulns.
// -------------------------------------------------------------------------
const STORAGE_KEY = 'cscan-demo:db:v1'

export function persist() {
  try {
    sessionStorage.setItem(STORAGE_KEY, JSON.stringify({
      storageVersion: STORAGE_KEY, tasks: db.tasks, crons: db.crons, targets: db.targets, templates: db.templates, vulnOverrides: db.vulnOverrides
    }))
  } catch { /* storage full or disabled: the demo simply resets on refresh */ }
}

function restore() {
  try {
    const saved = JSON.parse(sessionStorage.getItem(STORAGE_KEY) || 'null')
    if (!saved || saved.storageVersion !== STORAGE_KEY) return
    if (Array.isArray(saved.tasks) && saved.tasks.length) db.tasks = saved.tasks
    if (Array.isArray(saved.crons)) db.crons = saved.crons
    if (Array.isArray(saved.targets) && saved.targets.length) db.targets = saved.targets
    if (Array.isArray(saved.templates)) db.templates = saved.templates
    if (saved.vulnOverrides && typeof saved.vulnOverrides === 'object') {
      db.vulnOverrides = saved.vulnOverrides
      for (const v of db.vulns) if (v.id in db.vulnOverrides) Object.assign(v, db.vulnOverrides[v.id])
    }
  } catch { /* ignore corrupted snapshots */ }
}

// -------------------------------------------------------------------------
// Live task progression
// -------------------------------------------------------------------------
function liveProgress(task) {
  if (task.status !== 'STARTED') return null
  const duration = task._durationMs || 480000
  // Seeded running tasks start part-way so the dashboard is alive from the first paint.
  const started = task._started || Date.now()
  const ratio = Math.min(1, Math.max(0, (Date.now() - started) / duration))
  return { ratio, progress: Math.min(100, Math.floor(ratio * 100)), phase: task._phases[Math.min(task._phases.length - 1, Math.floor(ratio * task._phases.length))] }
}

export function completeTask(task) {
  task.status = 'SUCCESS'
  task.progress = 100
  task.currentPhase = '完成'
  task.subTaskDone = task.subTaskCount
  task._ended = Date.now()
  task.endTime = fmtTime(task._ended)
  task.archivable = true
  task.scanSummary = scanSummary(targetOf(task.target) || db.targets[0], task._assets, task._vulns)
  task.result = JSON.stringify({ assets: task._assets, vulnerabilities: task._vulns, phases: task._phases })
}

function advance(task) {
  if (task.status !== 'STARTED') return task
  const live = liveProgress(task)
  if (!live) return task
  if (live.ratio >= 1) completeTask(task)
  else { task.progress = live.progress; task.currentPhase = live.phase; task.subTaskDone = Math.floor(live.ratio * task.subTaskCount) }
  return task
}

function jitterWorkers() {
  db.workers.forEach((w, i) => {
    if (w.status !== 'online') return
    w.cpuLoad = Math.max(3, Math.min(96, jitter(w.cpuLoad, 0.25)))
    w.memUsed = Math.max(10, Math.min(95, jitter(w.memUsed, 0.08)))
    w.updateTime = Date.now() - i * 900
  })
}

/** Snapshot of a task as the API returns it (live fields recomputed, private fields removed). */
export function taskView(task) {
  advance(task)
  const { _created, _started, _ended, _durationMs, _phases, _assets, _vulns, _worker, ...view } = task
  return view
}

export function findTask(id) {
  return db.tasks.find((t) => t.id === id || t.taskId === id)
}

export function createTask({ name, target, config, profileName, tags }) {
  const targetRecord = targetOf(target) || db.targets[0]
  const id = oid()
  const now = Date.now()
  const phases = config?.phases?.length ? config.phases : PHASES.slice(0, 4)
  const task = {
    id, taskId: uuid(), name: name || `${target} 快速扫描`, target, orgId: ORG.id,
    config: JSON.stringify({ ...(config || {}), target, phases }), profileId: String(PROFILES.indexOf(profileName) + 1),
    profileName: profileName || '快速发现', tags: tags || [], status: 'STARTED', statusSource: 'recorded',
    currentPhase: phases[0], progress: 0, result: '', isCron: false, cronRule: '',
    createTime: fmtTime(now), startTime: fmtTime(now + 8000), endTime: '', subTaskCount: phases.length * 2, subTaskDone: 0,
    scanSummary: undefined, archived: false, archivable: false,
    _created: now, _started: now + 8000, _ended: null, _durationMs: 90000 + Math.random() * 60000, _phases: phases,
    _assets: targetRecord.exposure.ports, _vulns: targetRecord.risk.vulnTotal ? Math.max(1, Math.round(targetRecord.risk.vulnTotal * 0.3)) : 0,
    _worker: db.workers.filter((w) => w.status === 'online')[Math.floor(Math.random() * 7)]?.name || 'worker-01'
  }
  db.tasks.unshift(task)
  return task
}

// -------------------------------------------------------------------------
// Logs
// -------------------------------------------------------------------------
const LOG_TEMPLATES = [
  ['info', (t, n) => `[子域名扫描] subfinder 发现 ${n} 个子域名`],
  ['info', (t, n) => `[端口扫描] naabu 扫描 ${Math.max(1, Math.round(n / 3))} 个主机，发现 ${n} 个开放端口`],
  ['info', (t, n) => `[端口识别] httpx 识别 ${n} 个 HTTP 服务`],
  ['info', (t, n) => `[指纹识别] 识别 ${Math.max(1, Math.round(n / 2))} 个应用/组件`],
  ['info', () => '[弱口令扫描] 完成，未发现弱口令'],
  ['info', (t, n) => `[目录扫描] katana 发现 ${n * 3} 个可访问路径`],
  ['info', (t, n) => `[JS扫描] 提取 ${n * 2} 个 JS 文件，命中 3 个敏感关键字`],
  ['info', (t, n) => `[漏洞扫描] nuclei 加载 13412 个模板，发现 ${n} 个潜在漏洞`]
]

export function logsFor(task) {
  const t = findTask(task.id || task.taskId)
  if (!t) return []
  const start = t._started || t._created
  const end = t._ended || Date.now()
  const live = liveProgress(t)
  const reachedPhases = t.status === 'STARTED' && live ? Math.max(1, Math.floor(live.ratio * t._phases.length) + 1) : t.status === 'STARTED' ? 1 : TERMINAL.has(t.status) || t.status === 'PAUSED' ? Math.max(1, Math.round((t.progress / 100) * t._phases.length)) : 0
  const lines = [{ timestamp: fmtTime(t._created), level: 'info', workerName: 'dispatcher', taskId: t.taskId, message: `任务已创建，目标 ${t.target}（${t.targetType || 'domain'}）` }]
  if (!['PENDING', 'CREATED'].includes(t.status)) {
    lines.push({ timestamp: fmtTime(start), level: 'info', workerName: t._worker, taskId: t.taskId, message: `${t._worker} 领取任务，开始执行` })
    const ports = targetOf(t.target)?.exposure.ports || 24
    t._phases.forEach((phase, i) => {
      if (i >= reachedPhases) return
      const at = start + ((end - start) || 60000) * ((i + 1) / (t._phases.length + 1))
      const tpl = LOG_TEMPLATES[PHASES.indexOf(phase)] || LOG_TEMPLATES[0]
      lines.push({ timestamp: fmtTime(at), level: 'info', workerName: t._worker, taskId: t.taskId, message: tpl[1](t, ports) })
      if (phase === '漏洞扫描' && t._vulns > 0) lines.push({ timestamp: fmtTime(at + 1500), level: 'warn', workerName: t._worker, taskId: t.taskId, message: `[漏洞扫描] 其中 ${Math.ceil(t._vulns / 6)} 个高危及以上风险，请尽快处理` })
    })
    if (t.status === 'FAILURE') lines.push({ timestamp: fmtTime(end), level: 'error', workerName: t._worker, taskId: t.taskId, message: '目标不可达，连接超时，任务失败' })
    else if (t.status === 'STOPPED') lines.push({ timestamp: fmtTime(end), level: 'warn', workerName: t._worker, taskId: t.taskId, message: '收到停止指令，任务已终止' })
    else if (t.status === 'PAUSED') lines.push({ timestamp: fmtTime(end), level: 'warn', workerName: t._worker, taskId: t.taskId, message: '任务已暂停，等待恢复' })
    else if (TERMINAL.has(t.status)) lines.push({ timestamp: fmtTime(end), level: 'info', workerName: t._worker, taskId: t.taskId, message: `阶段回执已写入，任务结束：${t.status}` })
  }
  return lines.sort((a, b) => a.timestamp.localeCompare(b.timestamp)).map((l, i) => ({ ...l, seq: i + 1 }))
}

// -------------------------------------------------------------------------
// Aggregates
// -------------------------------------------------------------------------
export function activeTasks() {
  return db.tasks.filter((t) => !t.archived).map(advance)
}

export function dashboardSummary() {
  jitterWorkers()
  const tasks = activeTasks()
  const count = (s) => tasks.filter((t) => t.status === s).length
  const days = Array.from({ length: 7 }, (_, i) => fmtDate(Date.now() - (6 - i) * DAY))
  const perDay = (statuses) => days.map((d) => tasks.filter((t) => statuses.includes(t.status) && fmtDate(t._created) === d).length)
  const trendSuccess = perDay(['SUCCESS'])
  const trendLegacy = days.map(() => 0)
  const T = ASSET_TOTALS
  const V = VULN_TOTALS
  return {
    generatedAt: new Date().toISOString(),
    evaluated: true,
    evaluatedAssets: T.assetTotal,
    assetTotal: T.assetTotal, assetNew: T.assetNew, portCount: T.portCount, ipCount: T.ipCount, domainCount: T.domainCount,
    siteCount: T.siteCount, dirScans: T.dirScans, groups: T.groups,
    vulnTotal: V.total, vulnOpen: V.open, vulnFixed: V.fixed, vulnIgnored: V.ignored, vulnAccepted: V.accepted, vulnDeferred: V.deferred,
    vulnFalsePositive: V.falsePositive,
    vulnOpenCritical: V.openCritical, vulnOpenHigh: V.openHigh, vulnOpenMedium: V.openMedium, vulnOpenLow: V.openLow, vulnOpenInfo: V.openInfo, vulnOpenUnknown: V.openUnknown,
    taskTotal: tasks.length, taskRunning: count('STARTED'), taskPending: count('PENDING') + count('CREATED'), taskCompleted: count('SUCCESS') + count('COMPLETED'),
    taskSuccess: count('SUCCESS'), taskLegacyCompleted: count('COMPLETED'), taskPartial: count('PARTIAL'), taskFailed: count('FAILURE'),
    taskPaused: count('PAUSED'), taskStopped: count('STOPPED'), taskRevoked: count('REVOKED'), taskUnverified: 0,
    trendDays: days, trendCompleted: trendSuccess, trendSuccess, trendLegacyCompleted: trendLegacy,
    trendPartial: perDay(['PARTIAL']), trendFailed: perDay(['FAILURE']),
    workerOnline: db.workers.filter((w) => w.status === 'online').length, workerOffline: db.workers.filter((w) => w.status !== 'online').length,
    topPorts: TOP_PORTS.map(([name, c]) => ({ name, count: jitter(c) })),
    topService: TOP_SERVICES.map(([name, c]) => ({ name, count: jitter(c) })),
    topApp: TOP_APPS.map(([name, c]) => ({ name, count: jitter(c) })),
    asset: { total: T.assetTotal, newInWindow: T.assetNew, growthRate: 1.5, byCategory: ASSET_CATEGORIES },
    risk: { open: V.open, newInWindow: V.week, fixedInWindow: 64, netChange: V.week - 64, bySeverity: { critical: 1, high: 9, medium: 27, low: 52, info: 7 } }
  }
}

export function taskStat() {
  const tasks = activeTasks()
  const count = (s) => tasks.filter((t) => t.status === s).length
  const days = Array.from({ length: 7 }, (_, i) => fmtDate(Date.now() - (6 - i) * DAY))
  const perDay = (statuses) => days.map((d) => tasks.filter((t) => statuses.includes(t.status) && fmtDate(t._created) === d).length)
  return {
    total: tasks.length, completed: count('SUCCESS'), running: count('STARTED'), failed: count('FAILURE'), pending: count('PENDING'),
    paused: count('PAUSED'), stopped: count('STOPPED'), revoked: count('REVOKED'), unverified: 0, partial: count('PARTIAL'),
    trendDays: days, trendCompleted: perDay(['SUCCESS']), trendPartial: perDay(['PARTIAL']), trendFailed: perDay(['FAILURE'])
  }
}

export function vulnStat() {
  const V = VULN_TOTALS
  return {
    ...V,
    open: V.open, fixed: V.fixed, ignored: V.ignored, accepted: V.accepted, deferred: V.deferred, falsePositive: V.falsePositive,
    markedFixed: 0, week: V.week, month: V.month
  }
}

export function changes(window = 7) {
  const s = dashboardSummary()
  return { asset: s.asset, risk: s.risk }
}

export function resources() {
  const node = (w) => ({
    name: w.name, online: w.status === 'online', sampledAt: w.updateTime,
    resources: {
      cpuPercent: w.cpuLoad, memoryPercent: w.memUsed, diskPercent: w.diskUsed,
      cpuCores: w.cores, memoryUsed: w.memoryUsed * 1073741824, memoryTotal: w.memoryTotal * 1073741824,
      diskTotal: w.diskTotal * 1073741824, diskFree: w.diskFree * 1073741824, uptimeSeconds: w.uptimeSeconds
    }
  })
  const host = { name: 'cscan-main', online: true, sampledAt: Date.now(), resources: { cpuPercent: 28 + Math.random() * 6, memoryPercent: 41 + Math.random() * 4, diskPercent: 34, cpuCores: 8, memoryUsed: 6.7 * 1073741824, memoryTotal: 16 * 1073741824, diskTotal: 200 * 1073741824, diskFree: 132 * 1073741824, uptimeSeconds: 21 * 86400 + 10 * 3600 } }
  return { host, workers: db.workers.map(node), workersUnavailable: false }
}

export { targetOf, TERMINAL, PHASE_KEYS }

// Runs after every module-level constant above exists (restore() needs STORAGE_KEY).
init()
