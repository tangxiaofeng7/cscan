import { recordedTaskStatus, taskStatusFilters } from '@/utils/taskStatus'
import { validReportId } from './preview'

export function reportListQuery(raw) {
  const query = {}
  if (typeof raw.page === 'string' && /^[1-9]\d{0,6}$/.test(raw.page)) query.page = raw.page
  if (taskStatusFilters.includes(raw.status)) query.status = raw.status
  if (typeof raw.reportFilters === 'string' && /^[a-f0-9]{24}$/.test(raw.reportFilters)) query.reportFilters = raw.reportFilters
  return query
}

// Only saved rows can point at an immutable version. Live rows always resolve
// by main task ID, even when the same task has been run several times.
export function taskReportRow(row, saved) {
  const invalid = { invalid: true }
  if (!row || row.invalid || !validReportId(row.taskId) || row.period || (row.kind && row.kind !== 'task')) return invalid
  if (saved ? !validReportId(row.versionId) || !row.generatedAt : row.versionId) return invalid
  if (!['execution', 'current', 'preview'].includes(row.source) || (saved && row.source === 'preview')) return invalid
  const { taskId, versionId, taskName, target, createTime, generatedAt, assetCount, vulCount, dirScanCount, source } = row
  if ([taskName, target, createTime, generatedAt].some(value => value != null && typeof value !== 'string')) return invalid
  if ([assetCount, vulCount, dirScanCount].some(n => n != null && (!Number.isSafeInteger(n) || n < 0))) return invalid
  const status = recordedTaskStatus(row)
  return {
    taskId, versionId, taskName: taskName || taskId, target: saved ? '' : target,
    time: saved ? generatedAt : createTime, archived: !saved && row.archived === true,
    assetCount, vulCount, dirScanCount, source, status,
    exportable: ['SUCCESS', 'PARTIAL'].includes(status) && source !== 'preview'
  }
}
