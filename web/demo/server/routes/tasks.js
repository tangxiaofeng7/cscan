// Tasks, scheduled plans, scan templates, scan config and worker nodes.
import { ok, fail, paginate, text, includes, oid, fmtTime } from '../util.js'
import { db, taskView, findTask, createTask, logsFor, activeTasks, TERMINAL } from '../state.js'
import { TAGS, PROFILES, PHASES } from '../seed.js'

function filteredTasks(data = {}) {
  let list = activeTasks()
  const archived = data.archived === true || data.archived === 'true' || data.archive === true
  list = list.filter((t) => !!t.archived === archived)
  if (data.status && data.status !== 'all') {
    const statuses = Array.isArray(data.status) ? data.status : [data.status]
    list = list.filter((t) => statuses.includes(t.status))
  }
  if (Array.isArray(data.tags) && data.tags.length) list = list.filter((t) => data.tags.every((tag) => (t.tags || []).includes(tag)))
  const q = text(data.keyword || data.search || data.name)
  if (q) list = list.filter((t) => includes(t.name, q) || includes(t.target, q) || includes(t.taskId, q))
  if (data.startTime) list = list.filter((t) => t._created >= Date.parse(data.startTime))
  if (data.endTime) list = list.filter((t) => t._created <= Date.parse(data.endTime))
  return list.sort((a, b) => b._created - a._created)
}

function startRun(task) {
  task.status = 'STARTED'
  task.statusSource = 'recorded'
  task.progress = 0
  task.subTaskDone = 0
  task.archived = false
  task.archivable = false
  task.scanSummary = undefined
  task.result = ''
  task.endTime = ''
  task._started = Date.now() + 8000
  task._ended = null
  task._durationMs = 90000 + Math.random() * 60000
  task.startTime = fmtTime(task._started)
  task.currentPhase = task._phases[0]
  return task
}

function byId(data) {
  return findTask(data?.id || data?.taskId || data?.taskIds?.[0])
}

const cronView = (c) => ({ ...c, nextRun: c.nextRunTime, enabledBool: c.enabled, orgId: '6a5e2c0d4f0a1b2c3d4e5f60' })

export default {
  '/task/list': ({ data }) => {
    const page = paginate(filteredTasks(data).map(taskView), data)
    return ok({ ...page, availableTags: TAGS })
  },
  '/task/stat': () => {
    const list = activeTasks()
    const count = (s) => list.filter((t) => t.status === s).length
    return ok({ total: list.length, completed: count('SUCCESS'), running: count('STARTED'), failed: count('FAILURE'), pending: count('PENDING'), partial: count('PARTIAL'), paused: count('PAUSED'), stopped: count('STOPPED'), revoked: count('REVOKED'), unverified: 0 })
  },
  '/task/detail': ({ data }) => {
    const task = byId(data)
    return task ? ok({ data: taskView(task) }) : fail(404, '任务不存在')
  },
  '/task/logs': ({ data }) => {
    const task = byId(data)
    if (!task) return fail(404, '任务不存在')
    const all = logsFor(task)
    const cursor = Number(data?.cursor || data?.afterSeq || data?.seq || 0)
    const limit = Math.min(2000, Math.max(1, Number(data?.limit) || 500))
    const list = all.filter((l) => l.seq > cursor).slice(0, limit)
    const last = list.at(-1)
    return ok({ total: all.length, list, nextCursor: list.length === limit && last ? last.seq : undefined, nextTime: last?.timestamp, nextId: last ? String(last.seq) : '' })
  },
  '/task/create': ({ data }) => {
    const task = createTask({
      name: data?.name, target: data?.target, config: data?.config, profileName: data?.profileName || data?.profile, tags: data?.tags
    })
    return ok({ id: task.id, taskId: task.taskId, name: task.name, status: task.status })
  },
  '/task/quickCreate': ({ data }) => {
    const task = createTask({ name: data?.name, target: data?.target, config: { ...(data?.config || {}), phases: data?.mode === 'full' ? PHASES : ['子域名扫描', '端口扫描', '端口识别', '指纹识别', '漏洞扫描'] }, profileName: data?.mode === 'full' ? '完整巡检' : '快速发现', tags: data?.tags || ['快速扫描'] })
    return ok({ id: task.id, taskId: task.taskId, name: task.name, status: task.status })
  },
  '/task/update': ({ data }) => {
    const task = byId(data)
    if (!task) return fail(404, '任务不存在')
    for (const key of ['name', 'tags', 'profileName']) if (data[key] !== undefined) task[key] = data[key]
    if (data.config) { task.config = JSON.stringify(data.config); task._phases = data.config.phases?.length ? data.config.phases : task._phases }
    return ok({ id: task.id, draftRevision: task.draftRevision ?? 0 })
  },
  '/task/start': ({ data }) => (byId(data) ? ok({ id: byId(data).id, status: startRun(byId(data)).status }) : fail(404, '任务不存在')),
  '/task/retry': ({ data }) => (byId(data) ? ok({ id: byId(data).id, status: startRun(byId(data)).status }) : fail(404, '任务不存在')),
  '/task/resume': ({ data }) => (byId(data) ? ok({ id: byId(data).id, status: startRun(byId(data)).status }) : fail(404, '任务不存在')),
  '/task/pause': ({ data }) => {
    const task = byId(data)
    if (!task) return fail(404, '任务不存在')
    task.status = 'PAUSED'
    return ok({ id: task.id, status: task.status })
  },
  '/task/stop': ({ data }) => {
    const task = byId(data)
    if (!task) return fail(404, '任务不存在')
    task.status = 'STOPPED'
    task._ended = Date.now()
    task.endTime = fmtTime(task._ended)
    task.archivable = true
    return ok({ id: task.id, status: task.status })
  },
  '/task/archive': ({ data }) => {
    const ids = Array.isArray(data?.ids) ? data.ids : [data?.id]
    ids.forEach((id) => { const t = findTask(id); if (t && TERMINAL.has(t.status)) t.archived = true })
    return ok({ count: ids.length })
  },
  '/task/restore': ({ data }) => {
    const ids = Array.isArray(data?.ids) ? data.ids : [data?.id]
    ids.forEach((id) => { const t = findTask(id); if (t) t.archived = false })
    return ok({ count: ids.length })
  },
  '/task/delete': ({ data }) => {
    const ids = Array.isArray(data?.ids) ? data.ids : [data?.id]
    db.tasks = db.tasks.filter((t) => !ids.includes(t.id))
    return ok({ count: ids.length })
  },
  '/task/batchDelete': ({ data }) => {
    const ids = Array.isArray(data?.ids) ? data.ids : []
    db.tasks = db.tasks.filter((t) => !ids.includes(t.id))
    return ok({ count: ids.length })
  },

  // Scheduled plans
  '/task/cron/list': ({ data }) => {
    let list = db.crons
    const q = text(data?.keyword || data?.search || data?.name)
    if (q) list = list.filter((c) => includes(c.name, q) || includes(c.target, q))
    if (data?.enabled !== undefined && data.enabled !== '') list = list.filter((c) => c.enabled === !!data.enabled)
    return ok(paginate(list.map(cronView), data))
  },
  '/task/cron/detail': ({ data }) => {
    const c = db.crons.find((x) => x.id === (data?.id || data?.taskId))
    return c ? ok({ data: { ...cronView(c), config: JSON.stringify({ phases: PHASES.slice(0, 5), concurrency: 8 }), taskIds: db.tasks.filter((t) => t.isCron && t.target === c.target).map((t) => t.id) } }) : fail(404, '计划不存在')
  },
  '/task/cron/save': ({ data }) => {
    const c = { id: oid(), name: data?.name || '新建计划', target: data?.target, targetType: 'domain', cronRule: data?.cronRule || data?.cron || '0 2 * * 1', enabled: data?.enabled !== false, status: data?.enabled !== false ? 'enabled' : 'disabled', lastRunTime: '', lastStatus: '', lastTaskId: '', nextRunTime: '', profileName: data?.profileName || PROFILES[0], tags: data?.tags || ['定时'], createTime: fmtTime(Date.now()), runCount: 0, successRate: 0 }
    db.crons.unshift(c)
    return ok({ id: c.id })
  },
  '/task/cron/update': ({ data }) => {
    const c = db.crons.find((x) => x.id === data?.id)
    if (!c) return fail(404, '计划不存在')
    for (const key of ['name', 'target', 'cronRule', 'profileName', 'tags']) if (data[key] !== undefined) c[key] = data[key]
    return ok({ id: c.id })
  },
  '/task/cron/rename': ({ data }) => {
    const c = db.crons.find((x) => x.id === data?.id)
    if (c) c.name = data.name
    return ok({ id: c?.id })
  },
  '/task/cron/toggle': ({ data }) => {
    const c = db.crons.find((x) => x.id === data?.id)
    if (!c) return fail(404, '计划不存在')
    c.enabled = data.enabled === undefined ? !c.enabled : !!data.enabled
    c.status = c.enabled ? 'enabled' : 'disabled'
    return ok({ id: c.id, enabled: c.enabled })
  },
  '/task/cron/runNow': ({ data }) => {
    const c = db.crons.find((x) => x.id === data?.id)
    if (!c) return fail(404, '计划不存在')
    const task = createTask({ name: `${c.name}（手动触发）`, target: c.target, config: { phases: PHASES.slice(0, 5) }, profileName: c.profileName, tags: ['定时'] })
    task.isCron = true
    task.cronRule = c.cronRule
    c.lastRunTime = fmtTime(Date.now())
    c.lastStatus = 'STARTED'
    c.runCount++
    return ok({ id: c.id, taskId: task.id })
  },
  '/task/cron/delete': ({ data }) => { db.crons = db.crons.filter((c) => c.id !== data?.id); return ok() },
  '/task/cron/batchDelete': ({ data }) => { db.crons = db.crons.filter((c) => !(data?.ids || []).includes(c.id)); return ok({ count: (data?.ids || []).length }) },
  '/task/cron/validate': () => ok({ valid: true, nextRun: '下一次执行：周一 02:00' }),
  '/task/cron/space/update': () => ok(),

  // Scan templates
  '/task/template/list': ({ data }) => ok(paginate(db.templates, data)),
  '/task/template/detail': ({ data }) => {
    const t = db.templates.find((x) => x.id === data?.id)
    return t ? ok({ data: { ...t, config: JSON.parse(t.config) } }) : fail(404, '模板不存在')
  },
  '/task/template/save': ({ data }) => {
    const t = { id: oid(), name: data?.name || '新建模板', description: data?.description || '', tags: data?.tags || [], phases: data?.phases || data?.config?.phases || PHASES.slice(0, 4), config: JSON.stringify(data?.config || {}), useCount: 0, isBuiltin: false, createTime: fmtTime(Date.now()), updateTime: fmtTime(Date.now()) }
    db.templates.unshift(t)
    return ok({ id: t.id })
  },
  '/task/template/delete': ({ data }) => { db.templates = db.templates.filter((t) => t.id !== data?.id); return ok() },
  '/task/template/use': ({ data }) => { const t = db.templates.find((x) => x.id === data?.id); if (t) t.useCount++; return ok() },
  '/task/template/import': ({ data }) => ok({ count: Array.isArray(data?.templates) ? data.templates.length : 1 }),
  '/task/template/export': ({ data, blob }) => blob(JSON.stringify({ version: 1, templates: db.templates.filter((t) => !data?.ids || data.ids.includes(t.id)) }, null, 2), 'application/json'),

  // Per-user scan defaults and workers
  '/user/scanConfig/get': () => ok({ config: { concurrency: 8, timeout: 300, retry: 1, rateLimit: 150, proxy: 'none', notify: true, defaultTags: ['例行'] } }),
  '/user/scanConfig/save': () => ok(),
  '/worker/list': () => ok({
    list: db.workers.map((w) => ({
      name: w.name, ip: w.ip, cpuLoad: Math.round(w.cpuLoad * 10) / 10, memUsed: Math.round(w.memUsed * 10) / 10, diskUsed: w.diskUsed,
      cores: w.cores, taskCount: w.taskCount, runningCount: w.runningCount, concurrency: w.concurrency, status: w.status,
      healthStatus: w.healthStatus, updateTime: fmtTime(w.updateTime), tools: w.tools, version: '1.6.3', os: 'Ubuntu 22.04.3 LTS',
      lastHeartbeat: fmtTime(w.updateTime), uptimeSeconds: w.uptimeSeconds
    }))
  })
}

