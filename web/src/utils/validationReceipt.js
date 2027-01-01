const pending = new Set(['RUNNING', 'STARTED', 'PENDING', 'PAUSED'])
const failed = new Set(['FAILURE', 'STOPPED', 'CANCELED', 'REVOKED'])

// 只读取已有回执。空结果、服务失败和未知字段不能替代明确的未匹配结论。
export function validationReceipt(reply, expected) {
  const unknown = { status: 'UNKNOWN', reason: 'poc.validationUnknown', rows: [] }
  if (reply?.code !== 0 || reply.data !== undefined) return unknown
  const { status, totalCount, completedCount, results } = reply
  if (pending.has(status)) return null
  if (status === 'TIMEOUT') return { status, reason: 'poc.validateTimeout', rows: [] }
  if (failed.has(status)) return { status, reason: 'poc.validateFailed', rows: [] }
  if (!['SUCCESS', 'PARTIAL'].includes(status)) return unknown
  const rows = Array.isArray(results) ? results.filter(row => typeof row?.matched === 'boolean' && !row.error) : []
  if (status === 'PARTIAL') return { status, reason: 'task.partial', rows }
  if (!rows.length) return unknown
  if (reply.error || rows.length !== results.length || totalCount !== rows.length || completedCount !== rows.length ||
      (expected !== undefined && rows.length !== expected)) {
    return { status: 'PARTIAL', reason: 'task.partial', rows }
  }
  return { status, rows }
}
