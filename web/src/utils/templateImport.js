const count = value => Number.isSafeInteger(value) && value >= 0
// 三个导入接口都直接返回计数，不能只采信混合回执中的外层成功码。
const flatReceipt = reply => reply != null && reply.data === undefined

const templateReasons = new Map([
  ['名称或配置无效', 'templateInvalid'],
  ['为内置、重名或已变更的模板', 'templateConflict'],
  ['读取或写入失败', 'templateWriteFailed']
])

export function scanTemplateReceipt(reply, size) {
  const unknown = { key: 'templateUnconfirmed', issues: [] }
  if (!flatReceipt(reply) || !count(reply.imported) || !count(reply.skipped) || !Array.isArray(reply.errors)) return unknown
  const { code, imported, skipped, errors } = reply
  const failed = errors.length
  if (imported + skipped + failed !== size ||
      !(code === 0 || (code === 206 && imported > 0 && failed > 0) ||
        ([400, 500].includes(code) && imported === 0 && failed > 0))) return unknown

  const issues = new Map()
  for (const error of errors) {
    const match = typeof error === 'string' && /^第 ([1-9]\d*) 项(.+)$/.exec(error)
    if (!match || !templateReasons.has(match[2])) continue
    const index = Number(match[1])
    if (index > size || issues.has(index)) return unknown
    issues.set(index, { index, key: templateReasons.get(match[2]) })
  }
  const key = failed
    ? (imported ? 'templatePartial' : 'templateRejected')
    : (imported ? 'importResult' : 'templateSkipped')
  return { key, imported, skipped, failed, issues: [...issues.values()] }
}

function validReceipt(reply, size) {
  if (!flatReceipt(reply) || !count(reply.successCount) || !count(reply.errorCount)) return false
  const { successCount, errorCount, invalidCount = 0, writeErrorCount = 0 } = reply
  if (successCount + errorCount !== size || !count(invalidCount) || !count(writeErrorCount) ||
      invalidCount + writeErrorCount > errorCount) return false
  // 旧 API 的业务码可能为 0，但明确的失败计数仍需保留。
  if (reply.code === 0) return true
  if (reply.code === 206) return successCount > 0 && errorCount > 0
  return (reply.code === 400 || reply.code === 500) && successCount === 0
}

const documentReasons = new Map([
  ['内容必须是单个 YAML 对象', 'invalidDocument'],
  ['POC内容不能为空', 'pleaseEnterPocContent'],
  ['名称不能为空', 'documentNameMissing'],
  ['写入失败', 'documentWriteFailed'],
  ['无法核对已有记录', 'documentReadFailed']
])

function documentIssues(errors, failed, entries) {
  if (!Array.isArray(errors) || errors.length !== failed) return []
  const seen = new Set()
  const issues = []
  for (const error of errors) {
    const match = typeof error === 'string' && /^第([1-9]\d{0,2})条：(.+)$/.exec(error)
    if (!match || !documentReasons.has(match[2])) return []
    const entry = entries[Number(match[1]) - 1]
    if (!entry || seen.has(entry.index)) return []
    seen.add(entry.index)
    issues.push({ index: entry.index, key: documentReasons.get(match[2]) })
  }
  return issues
}

// Keep the original file numbers even when the local reader rejects an item.
export async function importCustomBatches(entries, rejected, send, progress) {
  const issues = [...rejected]
  const result = await importTemplateBatches(entries, async ({ templates }) => {
    const res = await send({ pocs: templates.map(item => item.doc) })
    if (!flatReceipt(res) || (res.failed === 0 && res.errors != null &&
        (!Array.isArray(res.errors) || res.errors.length))) return null
    const receipt = { code: res.code, successCount: res.imported, errorCount: res.failed }
    if (!validReceipt(receipt, templates.length)) return null
    const details = documentIssues(res.errors, res.failed, templates)
    const failures = details.filter(item => ['documentWriteFailed', 'documentReadFailed'].includes(item.key))
    issues.push(...details)
    return { ...receipt, invalidCount: details.length - failures.length, writeErrorCount: failures.length }
  }, progress)
  result.invalidCount += rejected.length
  result.errorCount += rejected.length
  if (rejected.length && result.status === 'completed') result.status = 'partial'
  return { ...result, issues: issues.sort((a, b) => a.index - b.index) }
}

export async function importTemplateBatches(files, send, progress) {
  const result = {
    status: 'failed', successCount: 0, errorCount: 0, invalidCount: 0,
    writeErrorCount: 0, unknownCount: 0, unsentCount: files.length
  }
  const batchSize = 200
  for (let i = 0; i < files.length; i += batchSize) {
    const templates = files.slice(i, i + batchSize)
    result.unsentCount -= templates.length
    let reply
    try {
      reply = await send({ templates, force: false })
    } catch {
      // 未收到可靠回执时无法确认该批是否已写入，停止提交后续批次。
      result.unknownCount = templates.length
      break
    }
    if (!validReceipt(reply, templates.length)) {
      result.unknownCount = templates.length
      break
    }
    result.successCount += reply.successCount
    result.errorCount += reply.errorCount
    result.invalidCount += reply.invalidCount ?? 0
    result.writeErrorCount += reply.writeErrorCount ?? 0
    progress?.(files.length - result.unsentCount)
    if (reply.writeErrorCount || reply.code === 500) break
  }
  if (result.successCount > 0) {
    result.status = result.successCount === files.length ? 'completed' : 'partial'
  }
  result.unclassifiedCount = result.errorCount - result.invalidCount - result.writeErrorCount
  return result
}
