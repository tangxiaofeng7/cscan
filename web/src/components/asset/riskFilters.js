import { sessionCache } from '@/utils/sessionPrivacy'

export const decisionStatuses = ['false_positive', 'deferred', 'accepted']
export const statuses = ['open', 'fixed', 'marked_fixed', 'ignored', ...decisionStatuses]
export const reverifyLabels = {
  idle: 'reverifyIdle',
  reverifying: 'reverifyReverifying',
  still_vuln: 'reverifyConclusionStillVuln',
  fixed: 'reverifyConclusionFixed',
  unreachable: 'reverifyConclusionUnreachable',
  reachable_untested: 'reverifyConclusionUntested',
  inconclusive: 'reverifyInconclusive'
}

export function reverifyOptions(filter) {
  return filter === 'pending'
    ? ['unreachable', 'reachable_untested', 'inconclusive']
    : Object.keys(reverifyLabels)
}

const severities = ['critical', 'high', 'medium']
const shortcuts = ['new', 'pending', ...severities]
export const riskFilters = [...statuses, ...shortcuts, 'openHigh']

export function readRiskFilter(query) {
  if (query.status === 'open' && query.criticalOrHigh === '1') return 'openHigh'
  if (statuses.includes(query.status)) return query.status
  return shortcuts.includes(query.riskFilter) ? query.riskFilter : ''
}

// 只还原面板中允许的值。快捷条件优先，搜索框中的任意文本不进入链接。
export function riskPanel(filter, { authority, severity, status, reverifyStatus }) {
  const panel = {}
  if (typeof authority === 'string' && /^[a-zA-Z0-9.:[\]_-]{1,260}$/.test(authority)) panel.authority = authority
  if (filter !== 'openHigh' && !severities.includes(filter) &&
      [...severities, 'low', 'info', 'unknown'].includes(severity)) panel.severity = severity
  if (filter !== 'openHigh' && !statuses.includes(filter) && statuses.includes(status)) panel.status = status
  if (reverifyOptions(filter).includes(reverifyStatus)) panel.reverifyStatus = reverifyStatus
  return panel
}

// 仅在本次登录的标签页保存少量历史条件，复制链接不会带出主机名或地址。
export function riskTargetStore() {
  const cache = sessionCache('risk-targets')
  let temporary
  function entries() {
    if (!cache.isCurrent()) return []
    if (temporary) return temporary
    try {
      const values = JSON.parse(cache.get())
      return Array.isArray(values) ? values.filter(item => typeof item?.ref === 'string' &&
        /^[a-f0-9]{32}$/.test(item.ref) && typeof item.authority === 'string') : []
    } catch { return [] }
  }
  return {
    read(ref) { return entries().find(item => item.ref === ref)?.authority },
    remember(authority) {
      const values = entries()
      const saved = values.find(item => item.authority === authority)
      if (saved) return saved.ref
      const ref = Array.from(crypto.getRandomValues(new Uint8Array(16)), byte => byte.toString(16).padStart(2, '0')).join('')
      const next = [{ ref, authority }, ...values.slice(0, 19)]
      const serialized = JSON.stringify(next)
      cache.set(serialized)
      // 存储被禁用时，当前页面仍维持已应用的范围，离开后不再回填。
      temporary = cache.get() === serialized ? undefined : next
      return ref
    }
  }
}

export function writeRiskFilter(query, filter, panel, targets) {
  for (const key of ['status', 'criticalOrHigh', 'riskFilter', 'riskTarget', 'riskRef', 'riskSeverity', 'riskStatus', 'riskReverifyStatus']) delete query[key]
  if (filter === 'openHigh') Object.assign(query, { status: 'open', criticalOrHigh: '1' })
  else if (statuses.includes(filter)) query.status = filter
  else if (shortcuts.includes(filter)) query.riskFilter = filter
  const { authority, severity, status, reverifyStatus } = riskPanel(filter, panel)
  if (authority) query.riskRef = targets.remember(authority)
  if (severity) query.riskSeverity = severity
  if (status) query.riskStatus = status
  if (reverifyStatus) query.riskReverifyStatus = reverifyStatus
}
