import { expect, test, vi } from 'vitest'
import { load } from 'js-yaml'
import request from '@/api/request'
import { customFingerprintYaml } from '@/utils/customFingerprintExport'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

const row = { id: 'a', isBuiltin: false, name: '中文 "样例" \\', rule: "一行 '甲'\n# 二行", description: 'private' }
test('分页沿用已确认的筛选，文件只能包含名称和原始文本', async () => {
  const query = { enabled: false, keyword: '中文', category: '', isBuiltin: false, page: 4, pageSize: 20 }
  const list = Array.from({ length: 101 }, (_, i) => ({ ...row, id: String(i) }))
  request.post.mockResolvedValueOnce({ code: 0, total: 101, list: list.slice(0, 100) })
    .mockResolvedValueOnce({ code: 0, data: { code: 0, total: 101, list: list.slice(100) } })
  const result = customFingerprintYaml(query, 101)
  query.keyword = '未应用'
  expect(load(await result)).toEqual(list.map(({ name, rule }) => ({ name, rule })))
  expect(request.post).toHaveBeenLastCalledWith('/fingerprint/list', {
    ...query, keyword: '中文', page: 2, pageSize: 100
  })
})

test.each([
  ['缺少标识', [{ ...row, id: '' }]], ['重复标识', [row, row]],
  ['内置', [{ ...row, isBuiltin: true }]], ['未知来源', [{ ...row, isBuiltin: 'false' }]],
  ['空名称', [{ ...row, name: ' ' }]], ['非文本名称', [{ ...row, name: null }]],
  ['空内容', [{ ...row, rule: ' ' }]], ['非文本内容', [{ ...row, rule: 0 }]],
  ['非文本标识', [{ ...row, id: 1 }]], ['空结果', []], ['总数变化', [row], 2]
])('%s时拒绝生成文件', async (_, list, total = list.length) => {
  request.post.mockResolvedValueOnce({ code: 0, total: list.length, list })
  await expect(customFingerprintYaml({}, total)).rejects.toThrow()
})
