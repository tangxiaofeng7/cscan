import { consistentFindings, isCompletionSnapshot } from './labels'

function validContentCheck(data) {
  return data.contentCheck === undefined || (!!data.versionId && ['recorded', 'matched', 'legacy'].includes(data.contentCheck))
}

export const validReportId = value => typeof value === 'string' && !!value &&
  value === value.trim() && !/^0+$/.test(value)

// 路由可来自历史书签。重复参数不能被默认为另一个任务或当成生成请求。
export function validReportLink(query) {
  const task = Object.hasOwn(query, 'taskId')
  const version = Object.hasOwn(query, 'versionId')
  if (task && (!validReportId(query.taskId) || (query.kind != null && query.kind !== 'task'))) return false
  if (version && (!validReportId(query.versionId) || (!task && query.kind !== 'task'))) return false
  return true
}

function sameId(left, right) {
  return left === right || (/^[a-fA-F0-9]{24}$/.test(left) && left.toLowerCase() === right)
}

// 按接口给出的自然日核对周期。兼容旧时间串，避免浏览器本地时区改变所属日期。
const reportDate = /^(\d{4}-\d{2}-\d{2})(?:[ T]((?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d)(?:\.(\d{1,9}))?(Z|[+-](?:[01]\d|2[0-3]):[0-5]\d)?)?$/
const dayMs = 86400000

function readDay(value) {
  const parts = typeof value === 'string' && reportDate.exec(value)
  if (!parts) return null
  const [, day, clock, fraction = '', zone = '+08:00'] = parts
  const midnight = Date.parse(day + 'T00:00:00Z')
  if (day < '0002-01-01' || !Number.isFinite(midnight) || new Date(midnight).toISOString().slice(0, 10) !== day) return null
  const time = clock && Date.parse(day + 'T' + clock + zone)
  return { day, midnight, time, fraction: fraction.padEnd(9, '0') }
}

function validWindow(period, start, end) {
  if (!start || !end || start.day > end.day) return false
  if (start.time != null && end.time != null && (start.time > end.time ||
      (start.time === end.time && start.fraction > end.fraction))) return false
  if (period === 'daily') return start.day === end.day
  if (period === 'weekly') return end.midnight - start.midnight === 6 * dayMs
  // 月报包括生成当月截至某日的历史版本。
  return period === 'monthly' && start.day === end.day.slice(0, 7) + '-01'
}

export function validPeriodicRange(data, params = {}) {
  const { period } = data
  const start = readDay(data.start)
  const end = readDay(data.end)
  if (!validWindow(period, start, end) || (params.period !== undefined && params.period !== period)) return false
  if (params.end !== undefined && params.end !== '') {
    const selected = readDay(params.end)
    const length = period === 'monthly' ? 7 : 10
    if (!selected || selected.day.slice(0, length) !== end.day.slice(0, length)) return false
  }
  // 旧版本可不含对比期，若提供则须为紧邻的上期。月中生成时日期可截到上月末。
  if ((data.prevStart === undefined && data.prevEnd === undefined) || (data.prevStart === '' && data.prevEnd === '')) return true
  const previous = readDay(data.prevEnd)
  if (!validWindow(period, readDay(data.prevStart), previous)) return false
  if (period !== 'monthly') return previous.midnight + dayMs === start.midnight
  const monthEnd = new Date(start.midnight - dayMs)
  const fullMonth = new Date(end.midnight + dayMs).getUTCDate() === 1
  if (!fullMonth) monthEnd.setUTCDate(Math.min(monthEnd.getUTCDate(), new Date(end.midnight).getUTCDate()))
  return previous.midnight === monthEnd.getTime()
}

export function periodicItemTime(value) {
  const parsed = readDay(value)
  if (!Number.isFinite(parsed?.time)) return ''
  return new Date(parsed.time + 8 * 3600000).toISOString().slice(0, 19).replace('T', ' ')
}

function consistentPeriod(data) {
  if (![undefined, 'snapshot', 'rechecked'].includes(data.readConsistency)) return false
  const count = n => Number.isSafeInteger(n) && n >= 0
  if (!count(data.newAssets) || !count(data.fixed)) return false
  if (data.prevStart && !data.unavailable?.includes('trend') &&
      !['newAssetsDelta', 'newVulnsDelta', 'fixedDelta'].every(key => Number.isSafeInteger(data.trend?.[key]))) return false
  const groups = data.newVulnsBySeverity
  const items = data.topItems ?? []
  if (!Array.isArray(items) || items.length > 10) return false
  if (!count(data.newVulns) || !groups || typeof groups !== 'object' || Array.isArray(groups)) return false
  const levels = ['critical', 'high', 'medium', 'low', 'info', 'unknown']
  let remaining = data.newVulns
  for (const level of levels) {
    const value = Object.hasOwn(groups, level) ? groups[level] : 0
    if (!count(value) || value > remaining) return false
    remaining -= value
  }
  if (remaining || Object.keys(groups).some(k => !levels.includes(k))) return false
  const available = { critical: groups.critical ?? 0, high: groups.high ?? 0 }
  for (const item of items) {
    if (item?.refType !== 'vul' || !Object.hasOwn(available, item.severity) || --available[item.severity] < 0) return false
    const day = periodicItemTime(item.createTime).slice(0, 10)
    if (!day || day < data.start.slice(0, 10) || day > data.end.slice(0, 10)) return false
  }
  return true
}

export function matchesPreview(data, params, periodic) {
  if (!data || typeof data !== 'object' || Array.isArray(data)) return false
  if ((data.versionId && !validReportId(data.versionId)) || !validContentCheck(data)) return false
  if (params.versionId && !sameId(params.versionId, data.versionId)) return false
  if (data.unavailable != null && (!Array.isArray(data.unavailable) ||
      !data.unavailable.every(key => typeof key === 'string'))) return false
  if (data.kind && data.kind !== (periodic ? 'periodic' : 'task')) return false
  if (periodic) return !data.taskId && validPeriodicRange(data, params) && consistentPeriod(data)
  if (data.period || !validReportId(data.taskId) || (params.taskId && !sameId(params.taskId, data.taskId))) return false
  if (params.current) return data.source === 'current' && data.evidenceState === 'ledger' && !data.versionId
  if (data.versionId && !data.unavailable?.length && (data.source === 'execution' || isReference(data)) &&
      !consistentFindings(data)) return false
  return data.evidenceState !== 'ledger'
}

// current + 无 evidenceState 为早期台账参考版，不可按结束快照解读。
export function isReference(data) {
  return data?.source === 'current' && validReportId(data.versionId) &&
    (data.evidenceState == null || ['', 'unverified'].includes(data.evidenceState))
}

export function canExportVersion(data, periodic) {
  if (!validReportId(data?.versionId) || data.unavailable?.length || !validContentCheck(data)) return false
  if (periodic) return data.source === 'current' && validPeriodicRange(data) && consistentPeriod(data)
  if (!['SUCCESS', 'PARTIAL'].includes(data.status)) return false
  return isReference(data) ? consistentFindings(data) : isCompletionSnapshot(data)
}
