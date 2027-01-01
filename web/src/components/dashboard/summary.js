// 单字段分区与 JSON 字段同名。趋势按天返回 null，保留其余日期。
const sections = new Map([
  ['coverage', ['evaluatedAssets']],
  ['assetOverview', ['assetTotal', 'assetNew']],
  ['vuln', ['vulnTotal', 'vulnOpen', 'vulnFixed', 'vulnIgnored', 'vulnAccepted', 'vulnDeferred', 'vulnFalsePositive', 'vulnOpenCritical',
    'vulnOpenHigh', 'vulnOpenMedium', 'vulnOpenLow', 'vulnOpenInfo', 'vulnOpenUnknown']],
  ['tasks', ['taskTotal', 'taskRunning', 'taskPending', 'taskCompleted', 'taskSuccess', 'taskLegacyCompleted',
    'taskUnverified', 'taskPartial', 'taskFailed', 'taskPaused', 'taskStopped', 'taskRevoked', 'evaluated', 'evaluatedAssets']],
  ['workers', ['workerOnline', 'workerOffline']],
  ['trend', []]
])

export function normalizeSummary(result) {
  const data = { ...result }
  for (const section of result.unavailable ?? []) {
    for (const field of sections.get(section) ?? [section]) {
      if (Object.hasOwn(data, field)) data[field] = null
    }
  }
  return data
}

// 防止 JS 将 null 隐式加成 0，导致合计看起来有效。
export function sumCounts(...values) {
  return values.every(Number.isFinite) ? values.reduce((total, n) => total + n, 0) : null
}

const taskCount = value => Number.isSafeInteger(value) && value >= 0 ? value : null

function hasBreakdown(success, legacy, total) {
  return taskCount(success) != null && taskCount(legacy) != null && (total === undefined || success + legacy === total)
}

// 旧版只提供合计，不能把历史完成或状态缺失的任务当成成功。
export function taskCompletionRows(d) {
  if (!hasBreakdown(d.taskSuccess, d.taskLegacyCompleted, d.taskCompleted)) {
    return [{ key: 'taskCombined', value: taskCount(d.taskCompleted) }]
  }
  return [
    { key: 'taskSuccess', value: d.taskSuccess, status: 'SUCCESS', color: '#0cab8b' },
    { key: 'taskLegacyCompleted', value: d.taskLegacyCompleted, status: 'COMPLETED' }
  ]
}

export function taskStatusRows(d) {
  return [
    { key: 'running', value: taskCount(d.taskRunning), color: '#3979ff' },
    { key: 'waiting', value: taskCount(d.taskPending), color: '#d99016' },
    ...taskCompletionRows(d),
    { key: 'partiallyCompleted', value: taskCount(d.taskPartial), color: '#d97706' },
    { key: 'failed', value: taskCount(d.taskFailed), color: '#ef536b' },
    ...['Paused', 'Stopped', 'Revoked'].map(name => {
      const key = 'task' + name
      const value = taskCount(d[key])
      return { key, value, labelKey: 'task.' + name.toLowerCase(), status: value == null ? undefined : name.toUpperCase() }
    }),
    { key: 'taskUnverified', value: taskCount(d.taskUnverified), status: 'UNVERIFIED' }
  ]
}

export function taskTrendRows(d) {
  if (!Array.isArray(d?.trendDays)) return []
  const split = Array.isArray(d.trendSuccess) && Array.isArray(d.trendLegacyCompleted)
  return d.trendDays.map((name, i) => {
    const row = { name, failed: taskCount(d.trendFailed?.[i]) }
    if (Array.isArray(d.trendPartial)) row.partiallyCompleted = taskCount(d.trendPartial[i])
    if (split) {
      const success = d.trendSuccess[i]
      const legacy = d.trendLegacyCompleted[i]
      const valid = hasBreakdown(success, legacy, d.trendCompleted?.[i])
      row.taskSuccess = valid ? success : null
      row.taskLegacyCompleted = valid ? legacy : null
    } else {
      row.completed = taskCount(d.trendCompleted?.[i])
    }
    return row
  })
}

export function securityScore(d) {
  if (!Number.isSafeInteger(d?.assetTotal) || d.assetTotal <= 0 || d.evaluatedAssets !== d.assetTotal || d.evaluated !== true) return null
  const counts = [d.vulnOpenCritical, d.vulnOpenHigh, d.vulnOpenMedium, d.vulnOpenLow, d.vulnOpenInfo, d.vulnOpenUnknown]
  const statuses = [d.vulnOpen, d.vulnFixed, d.vulnIgnored, d.vulnAccepted, d.vulnDeferred, d.vulnFalsePositive]
  if (![...counts, ...statuses, d.vulnTotal].every(n => Number.isSafeInteger(n) && n >= 0) ||
    sumCounts(...counts) !== d.vulnOpen || sumCounts(...statuses) !== d.vulnTotal) return null
  const risk = d.vulnOpenCritical * 10 + d.vulnOpenHigh * 5 + d.vulnOpenMedium * 2 + d.vulnOpenLow * .5 + d.vulnOpenInfo * .1
  const base = Math.round(100 / (1 + 3 * risk / d.assetTotal))
  const bonus = d.vulnTotal ? Math.round(d.vulnFixed / d.vulnTotal * 5) : 0
  const hasExceptions = d.vulnAccepted || d.vulnDeferred || d.vulnIgnored
  const cap = d.vulnOpenCritical ? 69 : (d.vulnOpenHigh || d.vulnOpenUnknown || hasExceptions) ? 89 : d.vulnOpen ? 99 : 100
  return Math.min(cap, Math.max(0, base + bonus))
}
