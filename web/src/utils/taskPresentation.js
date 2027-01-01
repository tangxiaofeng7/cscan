import { localizeTaskPhase, taskStatusText } from './taskStatus'
import { phaseIssues, receipts } from './taskEvidence'

export const phaseLabels = {
  domainscan: 'workflowSubdomainScan',
  portscan: 'workflowPortScan',
  portidentify: 'workflowPortIdentify',
  fingerprint: 'workflowFingerprint',
  brutescan: 'workflowWeakpassScan',
  dirscan: 'workflowDirScan',
  jsfinder: 'workflowJSFinder',
  pocscan: 'workflowVulScan'
}

const zh = {
  dispatch: '派发时间', unconfirmed: '未确认', configMissing: '未载入配置，无法核实模块开关。',
  failedPhases: '失败阶段', noReason: '未收到明确的失败原因。', execution: '任务执行',
  success: '已完成', failed: '失败', partial: '部分完成', skipped: '不适用', canceled: '已取消',
  uncovered: '未覆盖', running: '执行中', pending: '等待中', unknown: '无可核实回执'
}
const en = {
  dispatch: 'Dispatch time', unconfirmed: 'Unconfirmed', configMissing: 'Configuration unavailable. Module settings cannot be verified.',
  failedPhases: 'Failed stages', noReason: 'No specific reason was recorded.', execution: 'Task execution',
  success: 'Completed', failed: 'Failed', partial: 'Partial', skipped: 'Not applicable', canceled: 'Canceled',
  uncovered: 'Not covered', running: 'In progress', pending: 'Waiting', unknown: 'No verified result'
}
export const taskPresentation = locale => locale?.startsWith('zh') ? zh : en

export function progressValue(row) {
  const { status, subTaskCount: count, subTaskDone: done, progress } = row
  if (['FAILURE', 'PARTIAL', 'STOPPED', 'REVOKED'].includes(status)) {
    if (Number.isSafeInteger(count) && count > 0 && Number.isSafeInteger(done) && done >= 0 && done <= count) {
      if (done < count) return Math.floor(done * 100 / count)
      if (status === 'PARTIAL') return 100
    }
    // Closed tasks can report 100 even when none of their subtasks finished.
    // Keep the raw done/total beside the result instead of inferring success.
    if (status !== 'PARTIAL' && progress >= 100) return null
  }
  return Number.isFinite(progress) && progress >= 0 ? Math.min(progress, 100) : null
}

export function displayPhase(task, t) {
  if (task.status !== 'STARTED') return taskStatusText(task.status, t)
  return localizeTaskPhase(task.currentPhase, t) || taskStatusText(task.status, t)
}

const aliases = {
  subdomain: 'domainscan', domain: 'domainscan', port: 'portscan', port_identify: 'portidentify',
  brute: 'brutescan', weakpass: 'brutescan', poc: 'pocscan', js: 'jsfinder'
}
export function recordPhaseKey(phase) {
  if (typeof phase !== 'string') return ''
  const local = localizeTaskPhase(phase)
  const key = phase.toLowerCase()
  if (Object.hasOwn(phaseLabels, key)) return key
  if (Object.hasOwn(aliases, key)) return aliases[key]
  return Object.keys(phaseLabels).find(name => phaseLabels[name] === local) || ''
}

// 同阶段的分片必须能区分。回执缺失或计数矛盾时保留原提示，不推算未覆盖数。
function stageCoverage(rows) {
  const seen = new Set()
  const total = { input: 0, succeeded: 0, uncovered: 0 }
  for (const { subTaskId, coverage: c } of rows) {
    if (rows.length > 1) {
      const id = typeof subTaskId === 'string' && subTaskId.trim()
      if (!id || seen.has(id)) return null
      seen.add(id)
    }
    if (!Number.isSafeInteger(c?.input) || c.input <= 0 || !Number.isSafeInteger(c.succeeded) || c.succeeded < 0) return null
    if (c.attempted !== undefined && (!Number.isSafeInteger(c.attempted) ||
      c.attempted < c.succeeded || c.attempted > c.input)) return null
    let accounted = c.succeeded
    for (const field of ['uncovered', 'failed', 'timedOut', 'unconfirmed', 'skipped']) {
      if (c[field] === undefined) continue
      if (!Number.isSafeInteger(c[field]) || c[field] < 0) return null
      accounted += c[field]
    }
    if (accounted > c.input || !Number.isSafeInteger(total.input + c.input)) return null
    total.input += c.input
    total.succeeded += c.succeeded
    total.uncovered += c.uncovered ?? 0
  }
  return total.uncovered > 0 ? total : null
}

export function coverageDetails(summary, t) {
  const groups = new Map()
  for (const row of receipts(summary)) {
    const key = recordPhaseKey(row?.phase)
    if (!key || row.status === 'SKIPPED_NOT_APPLICABLE') continue
    if (!groups.has(key)) groups.set(key, [])
    groups.get(key).push(row)
  }
  const lines = []
  for (const key of Object.keys(phaseLabels)) {
    if (!groups.has(key)) continue
    const counts = stageCoverage(groups.get(key))
    if (!counts) continue
    lines.push(t(key === 'pocscan' ? 'task.coverageAssets' : 'task.coverageItems', {
      stage: t('task.' + phaseLabels[key]), ...counts
    }))
  }
  return lines
}

const states = { COMPLETE: 'success', FAILED: 'failed', PARTIAL: 'partial', UNCOVERED: 'uncovered',
  SKIPPED_NOT_APPLICABLE: 'skipped', CANCELED: 'canceled' }

export function phaseRows(config, status, currentPhase, summary) {
  const records = receipts(summary)
  const active = recordPhaseKey(currentPhase)
  const rows = Object.keys(phaseLabels).filter(key => config?.[key]?.enable === true).map(key => {
    const matches = records.filter(r => recordPhaseKey(r?.phase) === key)
    let state = 'unknown'
    if (status === 'PENDING' || status === 'CREATED') state = 'pending'
    else if (status === 'STARTED' && active === key) state = 'running'
    else if (matches.length) {
      const values = matches.map(row => {
        if (row.status === 'COMPLETE' && phaseIssues(row).length) return 'partial'
        return Object.hasOwn(states, row.status) ? states[row.status] : 'unknown'
      })
      if (values.includes('failed')) state = 'failed'
      else if (values.every(value => value === values[0])) state = values[0]
      else state = values.includes('unknown') ? 'unknown' : 'partial'
    } else if (status === 'STARTED') state = 'pending'
    return { key, status: state }
  })
  if (status !== 'SUCCESS' && rows.every(row => row.status === 'success')) {
    // The overall result disagrees with the supplied subset of stage receipts.
    return rows.map(row => ({ ...row, status: 'unknown' }))
  }
  return rows
}

export function failureMessage(task, copy, t, issues) {
  if (task.status !== 'FAILURE') return ''
  const reported = receipts(task.scanSummary).filter(row => row?.status === 'FAILED').map(row => row.phase)
  const raw = typeof task.result === 'string' ? task.result.trim() : ''
  const coverage = raw.match(/\bCoverage:failure:([\w,-]+)/i)
  const names = new Set()
  for (const phase of [...reported, ...(coverage?.[1].split(',') || [])]) {
    const key = recordPhaseKey(phase)
    if (key) names.add(t('task.' + phaseLabels[key]))
    else if (phase === 'execution') names.add(copy.execution)
  }
  if (names.size) return [copy.failedPhases, [...names].join(' / '), issues].filter(Boolean).join(' · ')
  if (issues) return issues
  if (!raw || coverage || /^Assets:\d+\s+Vuls:/i.test(raw)) return copy.noReason
  return raw.length > 240 ? raw.slice(0, 240) + '…' : raw
}
