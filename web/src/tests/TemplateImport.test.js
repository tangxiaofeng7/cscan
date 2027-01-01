import { expect, test, vi } from 'vitest'
import { importTemplateBatches, importCustomBatches, scanTemplateReceipt } from '@/utils/templateImport'

const files = count => Array.from({ length: count }, (_, index) => ({ path: String(index) }))

test.each([
  [{ code: 0, imported: 2, skipped: 0, errors: [] }, 'importResult'],
  [{ code: 0, imported: 0, skipped: 2, errors: [] }, 'templateSkipped'],
  [{ code: 206, imported: 1, skipped: 0, errors: ['第 2 项为内置、重名或已变更的模板'] }, 'templatePartial'],
  [{ code: 400, imported: 0, skipped: 1, errors: ['第 1 项名称或配置无效'] }, 'templateRejected'],
  [{ code: 500, imported: 0, skipped: 1, errors: ['第 1 项读取或写入失败'] }, 'templateRejected'],
  [{ code: 0, imported: 1, skipped: 0, errors: ['private-fixture'] }, 'templatePartial']
])('配置模板逐项核对 %j', (reply, key) => {
  const result = scanTemplateReceipt(reply, 2)
  expect(result).toMatchObject({ key, imported: reply.imported, skipped: reply.skipped, failed: reply.errors.length })
  expect(JSON.stringify(result)).not.toContain('private-fixture')
})

test.each([
  null, {}, { code: 0, imported: '2', skipped: 0, errors: [] },
  { code: 206, imported: 2, skipped: 0, errors: [] },
  { code: 0, imported: 2, skipped: 0, errors: ['extra'] },
  { code: 500, imported: 1, skipped: 1, errors: [] },
  { code: 400, imported: 0, skipped: 1, errors: ['第 3 项名称或配置无效'] },
  { code: 400, imported: 0, skipped: 0, errors: ['第 1 项名称或配置无效', '第 1 项读取或写入失败'] },
  { code: 503, imported: 0, skipped: 1, errors: ['failure'] }
])('配置模板缺失或矛盾回执不能报成功 %j', reply => {
  expect(scanTemplateReceipt(reply, 2).key).toBe('templateUnconfirmed')
})

test.each([
  [{ code: 0, successCount: 2, errorCount: 0 }, 'completed'],
  [{ code: 0, successCount: 0, errorCount: 2 }, 'failed'],
  [{ code: 400, successCount: 0, errorCount: 2, invalidCount: 2, writeErrorCount: 0 }, 'failed'],
  [{ code: 500, successCount: 0, errorCount: 2, invalidCount: 0, writeErrorCount: 2 }, 'failed'],
  [{ code: 206, successCount: 1, errorCount: 1, invalidCount: 1, writeErrorCount: 0 }, 'partial']
])('按实际回执合计 %j', async (reply, status) => {
  const send = vi.fn().mockResolvedValue(reply)
  const result = await importTemplateBatches(files(2), send)
  expect(send).toHaveBeenCalledWith({ templates: files(2), force: false })
  expect(result).toMatchObject({
    status, successCount: reply.successCount, errorCount: reply.errorCount, unknownCount: 0,
    invalidCount: reply.invalidCount ?? 0, writeErrorCount: reply.writeErrorCount ?? 0
  })
})

test.each([
  null, {}, { code: 0 }, { code: 0, successCount: 1, errorCount: 0 },
  { code: 0, successCount: 2, errorCount: 0, data: { code: 500 } },
  { code: 0, successCount: '2', errorCount: 0 }, { code: 0, successCount: 3, errorCount: -1 },
  { code: 500, successCount: 2, errorCount: 0 }, { code: 206, successCount: 2, errorCount: 0 },
  { code: 206, successCount: 1, errorCount: 1, invalidCount: 1, writeErrorCount: 1 }
])('回执不完整或矛盾时不能报成功 %j', async reply => {
  expect(await importTemplateBatches(files(2), async () => reply)).toMatchObject({
    status: 'failed', successCount: 0, unknownCount: 2
  })
})

test('断开时保留上一批成功数，分开列出未知与未提交的数量', async () => {
  const send = vi.fn().mockResolvedValueOnce({ code: 0, successCount: 200, errorCount: 0 })
    .mockRejectedValueOnce(new Error('offline'))
  const progress = vi.fn()
  const result = await importTemplateBatches(files(403), send, progress)
  expect(send).toHaveBeenCalledTimes(2)
  expect(progress).toHaveBeenCalledWith(200)
  expect(result).toMatchObject({ status: 'partial', successCount: 200, unknownCount: 200, unsentCount: 3 })
})

test('旧回执未给出的失败原因独立计数', async () => {
  const result = await importTemplateBatches(files(3), async () => ({
    code: 0, successCount: 0, errorCount: 3, invalidCount: 1
  }))
  expect(result).toMatchObject({ status: 'failed', invalidCount: 1, unclassifiedCount: 2, unknownCount: 0 })
})

test('空列表不提交且不显示成功', async () => {
  const send = vi.fn()
  expect(await importTemplateBatches([], send)).toMatchObject({ status: 'failed', successCount: 0 })
  expect(send).not.toHaveBeenCalled()
})

const entries = count => files(count).map((doc, i) => ({ index: i + 2, doc }))

test.each([
  { data: { code: 500 } },
  { errors: ['private-fixture'] }
])('自定义文档的成功计数和失败信息矛盾时不能提交下一批 %j', async extra => {
  const send = vi.fn().mockResolvedValue({ code: 0, imported: 200, failed: 0, ...extra })
  const result = await importCustomBatches(entries(201), [], send)
  expect(send).toHaveBeenCalledOnce()
  expect(result).toMatchObject({ status: 'failed', successCount: 0, unknownCount: 200, unsentCount: 1, issues: [] })
})

test('合并本地拒绝与批次回执时保留原文件序号，不提交剩余条目', async () => {
  const send = vi.fn().mockResolvedValueOnce({ code: 0, imported: 200, failed: 0 })
    .mockResolvedValueOnce({ code: 206, imported: 198, failed: 2, errors: ['第2条：写入失败', '第7条：名称不能为空'] })
  const result = await importCustomBatches(entries(401), [{ index: 1, key: 'invalidDocument' }], send)
  expect(send).toHaveBeenCalledTimes(2)
  expect(send.mock.calls[0][0]).toEqual({ pocs: files(200) })
  expect(result).toMatchObject({ status: 'partial', successCount: 398, errorCount: 3, unsentCount: 1, unclassifiedCount: 0 })
  expect(result.issues).toEqual([
    { index: 1, key: 'invalidDocument' }, { index: 203, key: 'documentWriteFailed' }, { index: 208, key: 'documentNameMissing' }
  ])
})

test.each([
  ['第1条：写入失败', '第1条：写入失败'],
  ['第1条：写入失败 private-fixture', '第42条：写入失败'],
  ['private-fixture']
])('回执错误项不可信时不回显正文 %j', async (...errors) => {
  const result = await importCustomBatches(entries(2), [], async () => ({ code: 0, imported: 0, failed: 2, errors }))
  expect(result).toMatchObject({ status: 'failed', successCount: 0, errorCount: 2, unclassifiedCount: 2, issues: [] })
})

test('空文档、重复文件和异常回执不能报全部成功', async () => {
  const rejected = [{ index: 1, key: 'duplicateDocument' }]
  const send = vi.fn().mockResolvedValue({ code: 0, imported: 1, failed: 0 })
  expect(await importCustomBatches([], rejected, send)).toMatchObject({ status: 'failed', errorCount: 1 })
  expect(send).not.toHaveBeenCalled()
  expect(await importCustomBatches(entries(1), rejected, send)).toMatchObject({ status: 'partial', errorCount: 1 })
  expect(await importCustomBatches(entries(2), [], send)).toMatchObject({ status: 'failed', unknownCount: 2 })
})
