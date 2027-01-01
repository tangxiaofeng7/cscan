const zh = {
  rowLimit: '明细行数超出 Excel 限制，未生成文件',
  cellLimit: '报告中有文本超出 Excel 单元格长度限制，未生成文件',
  workbookLimit: '报告超出 Excel 格式限制，未生成文件',
  rateLimit: '导出请求过于频繁，请稍后重试',
  sources: { httpx: 'httpx识别', wappalyzer: 'Wappalyzer识别', custom: '自定义指纹', builtin: '内置指纹' },
  customCount: n => `自定义指纹（${n}个）`, unknownSource: '未知来源',
  legacy: '历史任务已结束，缺少可核实的结果版本。仅供查看，无法导出正式报告。',
  incomplete: '留存明细与任务摘要未能核实一致。仅展示已保留的记录，无法导出正式报告。',
  unverified: '缺少任务结束时的留证。按现存记录整理，历史明细不全，无法据此判定当时的风险。',
  captured: '结束快照，按时间范围及资产、风险数量核对。后续补录与处置请查看当前台账。',
  originalConclusion: '原任务评估结论',
  snapshotLimit: '未逐条核对记录，无法排除等量替换。',
  zeroRecords: '快照中风险记录为零，无法据此证明当时没有风险。',
  ledger: '仅展示目前关联此任务的记录及生成时处置状态，包含人工关联。后续变化不会改写执行留证。',
  evidence: '执行留证', reference: '台账参考版', current: '当前台账', back: '返回任务报告',
  ended: '执行结束时间（上海）', conclusion: '风险评估结论', manual: '人工关联',
  noEvidence: '证据不足，无法确认评估结论', notEvaluated: '未评估或缺少适用证据',
  partial: '仅部分评估，无法得出整体结论', findings: '有风险发现', clear: '在已评估范围内未发现风险',
  disposition: '生成时处置状态',
  statuses: { open: '待处理', fixed: '已修复', ignored: '已忽略，原因待确认', false_positive: '误报', deferred: '暂缓', accepted: '已接受风险' },
  absent: '未记录'
}

const en = {
  rowLimit: 'The report exceeds the Excel row limit. No file was generated.',
  cellLimit: 'Text in the report exceeds the Excel cell length limit. No file was generated.',
  workbookLimit: 'The report exceeds Excel format limits. No file was generated.',
  rateLimit: 'Too many export requests. Please try again later.',
  sources: { httpx: 'Detected by httpx', wappalyzer: 'Detected by Wappalyzer', custom: 'Custom fingerprint', builtin: 'Built-in fingerprint' },
  customCount: n => `Custom fingerprint${n === 1 ? '' : 's'} (${n})`, unknownSource: 'Unknown source',
  legacy: 'This legacy task has ended. No verifiable report version is available. Preview only.',
  incomplete: 'The retained details could not be reconciled with the task summary. Preview only.',
  unverified: 'No completion snapshot is available. Retained inventory records cannot establish the historical risk assessment.',
  captured: 'Completion snapshot checked against the time window and asset and finding counts. See current inventory for later changes.',
  originalConclusion: 'Original task assessment',
  snapshotLimit: 'Individual records were not matched. Replacements that leave counts unchanged may go undetected.',
  zeroRecords: 'Zero findings in the snapshot cannot establish that no risks existed at the time.',
  ledger: 'Current task associations, including manual links, with dispositions at the time shown. Completion evidence stays unchanged.',
  evidence: 'Completion snapshot', reference: 'Inventory reference', current: 'Current inventory', back: 'Back to task report',
  ended: 'Ended (Shanghai)', conclusion: 'Risk assessment', manual: 'Manual link',
  noEvidence: 'Insufficient evidence for a conclusion', notEvaluated: 'Not assessed or insufficient applicable evidence',
  partial: 'Partial assessment. No overall conclusion.', findings: 'Findings recorded', clear: 'No findings within the assessed scope',
  disposition: 'Disposition at generation',
  statuses: { open: 'Open', fixed: 'Fixed', ignored: 'Ignored, reason unconfirmed', false_positive: 'False positive', deferred: 'Deferred', accepted: 'Risk accepted' },
  absent: 'Not recorded'
}

export const reportLabels = locale => locale?.startsWith('zh') ? zh : en

export const grades = ['critical', 'high', 'medium', 'low', 'info', 'unknown']

export function findingSeverity(row) {
  const value = typeof row?.severity === 'string' ? row.severity.trim().toLowerCase() : ''
  return grades.includes(value) ? value : 'unknown'
}

export function findingCounts(rows) {
  const counts = Object.fromEntries(grades.map(grade => [grade, 0]))
  for (const row of rows) counts[findingSeverity(row)]++
  return counts
}

// 结束快照只与本版本留存的行核对。旧版本可缺少分级统计，但已提供的统计须与明细相符。
export function consistentFindings(data) {
  const rows = data.vuls ?? []
  if (!Array.isArray(rows) || rows.length !== data.vulCount) return false
  if (rows.some(row => !row || typeof row !== 'object' || Array.isArray(row))) return false
  const stats = data.vulStats
  if (stats != null) {
    if (typeof stats !== 'object' || Array.isArray(stats) || Object.keys(stats).some(key => !grades.includes(key))) return false
    const counts = findingCounts(rows)
    if (grades.some(key => (Object.hasOwn(stats, key) ? stats[key] : 0) !== counts[key])) return false
  }
  if (data.source !== 'execution') return true
  if (!['SUCCESS', 'PARTIAL'].includes(data.status)) return false
  switch (data.vulnerabilityConclusion) {
    case 'FINDINGS': return rows.length > 0
    case 'NO_FINDINGS': return data.status === 'SUCCESS' && rows.length === 0
    case 'PARTIALLY_EVALUATED':
    case 'NOT_EVALUATED': return rows.length === 0
    default: return false
  }
}

export function isCompletionSnapshot(data) {
  return data?.source === 'execution' && data.evidenceState === 'captured' &&
    typeof data.evidenceAt === 'string' && !!data.evidenceAt.trim() &&
    !data.unavailable?.length && consistentFindings(data)
}

export function reportConclusion(data, labels) {
  if (!isCompletionSnapshot(data)) return labels.noEvidence
  switch (data.vulnerabilityConclusion) {
    case 'FINDINGS': return data.vulCount > 0 ? labels.findings : labels.noEvidence
    case 'NO_FINDINGS': return data.status === 'SUCCESS' && data.vulCount === 0 && !data.vuls?.length ? labels.clear : labels.noEvidence
    case 'PARTIALLY_EVALUATED': return labels.partial
    default: return labels.notEvaluated
  }
}
