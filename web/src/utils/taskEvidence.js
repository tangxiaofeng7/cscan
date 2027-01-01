// 旧任务可能在回执不完整时仍记录 SUCCESS。仅改变展示，不写回原任务。
const informational = new Set(['', 'no_match', 'not_http', 'not_applicable', 'template_no_match'])
const reasons = {
  timeout: ['超时', 'Timed out'],
  parse_error: ['结果解析失败', 'Parsing failed'],
  execution_error: ['执行失败', 'Execution failed'],
  canceled: ['执行已取消', 'Execution canceled'],
  tool_unavailable: ['工具不可用', 'Tool unavailable'],
  template_unavailable: ['模板不可用', 'Template unavailable'],
  provider_error: ['第三方服务报错', 'Provider error'],
  exclusions_unavailable: ['无法确认排除配置', 'Exclusion settings unavailable'],
  phase_lease_conflict: ['阶段回执租约冲突，已保留原有记录', 'Stage receipt lease conflict. Previous records were retained.'],
  result_persistence_degraded: ['未能确认全部结果已保存', 'Some results could not be confirmed as saved'],
  unconfirmed: ['结果未确认', 'Unconfirmed results'],
  finding_count_mismatch: ['风险数量不一致', 'Finding counts disagree'],
  coverage_incomplete: ['检查范围不完整', 'Incomplete coverage'],
  summary_missing: ['缺少阶段回执', 'Missing stage receipts']
}

export function receipts(summary) {
  const phases = summary?.phases
  return phases && typeof phases === 'object' && !Array.isArray(phases) ? Object.values(phases) : []
}

function warnings(codes) {
  if (codes === undefined) return []
  if (!Array.isArray(codes)) return ['coverage_incomplete']
  return codes.filter(code => !informational.has(code)).map(code =>
    typeof code === 'string' && Object.hasOwn(reasons, code) ? code : 'coverage_incomplete')
}

const invalidCount = value => value !== undefined && (!Number.isSafeInteger(value) || value < 0)

function inconsistentFindings(row) {
  return invalidCount(row?.vulnerabilities) ||
    (row?.vulnerabilityConclusion === 'NO_FINDINGS' && (row.vulnerabilities ?? 0) !== 0) ||
    (row?.vulnerabilityConclusion === 'FINDINGS' && !(row.vulnerabilities > 0))
}

export function phaseIssues(p) {
  const issues = warnings(p?.reasonCodes)
  if (inconsistentFindings(p)) issues.push('finding_count_mismatch')
  const c = p?.coverage ?? {}
  if (c.timedOut > 0) issues.push('timeout')
  if (c.failed > 0 || p?.status === 'FAILED') issues.push('execution_error')
  if (c.unconfirmed > 0) issues.push('unconfirmed')
  if (p?.status === 'CANCELED') issues.push('canceled')
  const invalid = ['input', 'attempted', 'succeeded', 'skipped', 'timedOut', 'failed', 'unconfirmed', 'uncovered']
    .some(key => invalidCount(c[key]))
  if (invalid || invalidCount(p?.assets) || c.uncovered > 0 || p?.vulnerabilityConclusion === 'PARTIALLY_EVALUATED' ||
    (p?.status === 'COMPLETE' && (c.skipped > 0 || (c.input > 0 && c.input !== c.succeeded) ||
      (c.attempted > 0 && c.attempted !== c.succeeded) ||
      (['poc', 'pocscan'].includes(p.phase) && p.vulnerabilityConclusion === 'NOT_EVALUATED')))) {
    issues.push('coverage_incomplete')
  }
  if (!issues.length && !['COMPLETE', 'SKIPPED_NOT_APPLICABLE'].includes(p?.status)) issues.push('coverage_incomplete')
  return issues
}

export function summaryIssues(summary) {
  if (!summary) return []
  const issues = new Set(warnings(summary.warningCodes))
  for (const phase of receipts(summary)) {
    for (const issue of phaseIssues(phase)) issues.add(issue)
    if (phase?.vulnerabilities > (summary.vulnerabilities ?? 0)) issues.add('finding_count_mismatch')
  }
  if (inconsistentFindings(summary)) issues.add('finding_count_mismatch')
  if (invalidCount(summary.assets)) issues.add('coverage_incomplete')
  if (!issues.size && (summary.complete === false || (summary.outcome && summary.outcome !== 'SUCCESS') ||
    summary.vulnerabilityConclusion === 'PARTIALLY_EVALUATED')) issues.add('coverage_incomplete')
  return [...issues]
}

export function issueMessage(summary, locale, hasCoverageDetails = false) {
  const english = locale?.startsWith('en')
  const issues = summaryIssues(summary)
  if (hasCoverageDetails && issues.length === 1 && issues[0] === 'coverage_incomplete') return ''
  return issues.map(code => reasons[code][english ? 1 : 0]).join(english ? ', ' : '、')
}
