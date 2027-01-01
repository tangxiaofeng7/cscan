import { expect, test, vi } from 'vitest'
import { exportVersion } from './exportVersion'
import { downloadFile } from './download'

vi.mock('@/api/report', () => ({ exportReport: async () => new Blob(['xlsx']) }))
vi.mock('./download', () => ({ downloadFile: vi.fn(), validateWorkbook: async () => true }))
vi.mock('./errors', () => ({ checkDownloadResponse: async () => {}, downloadError: error => error }))

test.each(['report', 'current'])('长标题保留完整版本号、扩展名及字符边界 %s', async source => {
  const names = []
  for (const digit of ['1', '2']) {
    const versionId = 'a'.repeat(23) + digit
    const taskName = '示例🍀'.repeat(80)
    await exportVersion({ taskName, source, versionId }, () => true)
    const name = downloadFile.mock.calls.at(-1)[1]
    expect(name.endsWith('_' + versionId + '.xlsx')).toBe(true)
    expect(new TextEncoder().encode(name).length).toBeLessThanOrEqual(220)
    expect(name.isWellFormed()).toBe(true)
    names.push(name)
  }
  expect(names[0]).not.toBe(names[1])
})
