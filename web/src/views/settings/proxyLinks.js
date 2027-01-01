// validLinks 报告检测结果中的链路字段是否合法：旧记录可以没有链路；有则两条都必须完整，且与汇总结果一致。
// 无法识别的内容不能被当成可用。
const count = value => Number.isSafeInteger(value) && value >= 0
const text = value => value === undefined || typeof value === 'string'

function validLink(link) {
  return !!link && typeof link.ok === 'boolean' && (link.ok ? count(link.latencyMs) : typeof link.error === 'string' && !!link.error) &&
    [link.exitIp, link.region, link.error].every(text)
}

export function validLinks(status) {
  if (status.domestic === undefined && status.overseas === undefined) return true
  return validLink(status.domestic) && validLink(status.overseas) && status.ok === (status.domestic.ok || status.overseas.ok)
}

// checkLinks 把结果拆成国内、海外两条链路供展示；没有链路字段的旧记录按一条无名链路显示。
export function checkLinks(status) {
  if (status.domestic === undefined) {
    return [{ key: '', ok: status.ok, latencyMs: status.latencyMs, exitIp: status.exitIp, region: status.region }]
  }
  return [{ key: 'domestic', ...status.domestic }, { key: 'overseas', ...status.overseas }]
}
