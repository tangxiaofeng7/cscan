import { afterEach, expect, test, vi } from 'vitest'
import { testConnection } from '@/utils/aiClient'

const fixture = { baseUrl: 'https://example.invalid', model: 'local', apiKey: 'fixture' }

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

for (const protocol of ['openai', 'anthropic']) {
  const config = { ...fixture, protocol }
  const valid = { choices: [{ message: { content: 'ok' } }], content: [{ type: 'text', text: 'ok' }] }
  test(protocol + ' 连接测试拒绝错误对象、空回答和非文本值', async () => {
    const fetch = vi.fn()
    vi.stubGlobal('fetch', fetch)
    for (const reply of [
      {}, { ...valid, error: { message: 'private' } },
      { choices: [{ message: { content: ' ' } }], content: [{ text: '' }] },
      { choices: [{ message: { content: {} } }], content: [{ text: {} }] }
    ]) {
      fetch.mockResolvedValueOnce({ ok: true, json: async () => reply })
      await expect(testConnection(config)).rejects.toMatchObject({ code: 'INVALID_RESPONSE' })
    }
    fetch.mockResolvedValueOnce({ ok: true, json: async () => valid })
    await expect(testConnection(config)).resolves.toBe('ok')
  })
}

test('连接测试超时后取消未完成的请求', async () => {
  vi.useFakeTimers()
  vi.stubGlobal('fetch', vi.fn((url, { signal }) => new Promise((resolve, reject) => {
    if (!signal) throw new Error('missing deadline')
    signal.addEventListener('abort', () => reject(signal.reason))
  })))
  await Promise.all([
    expect(testConnection({ ...fixture, protocol: 'openai' })).rejects.toMatchObject({ code: 'TIMEOUT' }),
    vi.advanceTimersByTimeAsync(30_000)
  ])
  expect(vi.getTimerCount()).toBe(0)
})
