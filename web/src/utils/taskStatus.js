import { summaryIssues } from './taskEvidence'

// 任务终态集合，与后端 internal/scheduler/task_transitions.go 的 isTerminalState 保持一致
export const TERMINAL_TASK_STATUSES = ['SUCCESS', 'PARTIAL', 'FAILURE', 'STOPPED', 'REVOKED', 'COMPLETED']

export function isTerminalTaskStatus(status) {
  return TERMINAL_TASK_STATUSES.includes(status)
}

// 历史完成标识与部分完成都不能证明全部成功。
export function isSuccessLikeTaskStatus(status) {
  return status === 'SUCCESS'
}

const presentations = new Map([
  ['CREATED', ['created', 'info']],
  ['PENDING', ['pendingExec', 'warning']],
  ['STARTED', ['executing', 'primary']],
  ['PAUSED', ['paused', 'warning']],
  ['SUCCESS', ['completed', 'success']],
  ['PARTIAL', ['partial', 'warning']],
  ['COMPLETED', ['legacyEnded', 'info']],
  ['FAILURE', ['execFailed', 'danger']],
  ['STOPPED', ['stopped', 'info']],
  ['REVOKED', ['revoked', 'info']]
])

export const taskStatusFilters = [...presentations.keys(), 'UNVERIFIED']

// 兼容接口里的 status 可能是进度推断值，显示层只采信有明确来源的记录。
export function recordedTaskStatus(row) {
  return row?.statusSource === 'recorded' && presentations.has(row.status) ? row.status : ''
}

export function taskForDisplay(row) {
  const status = recordedTaskStatus(row)
  const conflict = status === 'SUCCESS' && summaryIssues(row.scanSummary).length > 0
  return { ...row, status: conflict ? 'PARTIAL' : status, statusConflict: conflict }
}

// Periodic reads replace objects even when the same record is still active.
// Do not accept a changed run, status, archive flag or draft revision.
export function sameTaskState(previous, current) {
  return !!previous?.id && previous.id === current?.id && previous.taskId === current.taskId &&
    previous.archived === false && current.archived === false && previous.draftRevision === current.draftRevision &&
    previous.statusConflict === current.statusConflict &&
    !!recordedTaskStatus(previous) && recordedTaskStatus(previous) === recordedTaskStatus(current)
}

export function taskStatusText(status, t) {
  return t('task.' + (presentations.get(status)?.[0] ?? 'statusUnverified'))
}

export function taskStatusType(status) {
  return presentations.get(status)?.[1] ?? 'warning'
}

export function canEditTask(row, user) {
  return !!row?.id && row.archived === false && recordedTaskStatus(row) === 'CREATED' &&
    user.canAccess('/task/edit/:id')
}

// 后端 phase 上报使用中文名（worker 报告 "完成"/"端口扫描" 等），统一映射为展示 key
const PHASE_KEY_MAP = {
  '子域名扫描': 'workflowSubdomainScan',
  '端口扫描': 'workflowPortScan',
  '端口识别': 'workflowPortIdentify',
  '指纹识别': 'workflowFingerprint',
  '弱口令扫描': 'workflowWeakpassScan',
  '目录扫描': 'workflowDirScan',
  'JS扫描': 'workflowJSFinder',
  '漏洞扫描': 'workflowVulScan',
  '完成': 'completed'
}

// phaseKey -> i18n key（供无法使用 vue-i18n 的场景外的统一展示）
export function localizeTaskPhase(phase, translate) {
  if (!phase) return phase
  const key = PHASE_KEY_MAP[phase]
  if (!key) return phase
  return translate ? translate(`task.${key}`) : key
}
