import { describe, test, expect, vi, beforeEach } from 'vitest'

vi.mock('@/api/ai', () => ({
  getAIConfig: vi.fn()
}))

import { getAIConfig } from '@/api/ai'
import { chat, loadAIConfig, fetchModels, extractYamlBlock, DEFAULT_AI_CONFIG } from '@/utils/aiClient'

function mockFetch(payload, { ok = true, status = 200 } = {}) {
  const fetchMock = vi.fn().mockResolvedValue({
    ok,
    status,
    json: async () => payload,
    text: async () => (typeof payload === 'string' ? payload : JSON.stringify(payload))
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

const baseConfig = { baseUrl: 'http://ai.local', apiKey: 'k-123', model: 'm-1' }
const privateRequest = { redirect: 'error', credentials: 'omit', referrerPolicy: 'no-referrer' }

describe('chat request construction', () => {
  beforeEach(() => vi.unstubAllGlobals())

  test('anthropic uses /v1/messages with x-api-key header', async () => {
    const fetchMock = mockFetch({ content: [{ text: 'hello' }] })
    const text = await chat({ config: { ...baseConfig, protocol: 'anthropic' }, prompt: 'p' })
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('http://ai.local/v1/messages')
    expect(init).toMatchObject({ ...privateRequest, method: 'POST' })
    expect(init.headers['x-api-key']).toBe('k-123')
    expect(init.headers['anthropic-version']).toBe('2023-06-01')
    expect(JSON.parse(init.body).messages).toEqual([{ role: 'user', content: 'p' }])
    expect(text).toBe('hello')
  })

  test('openai uses /v1/chat/completions with Bearer header', async () => {
    const fetchMock = mockFetch({ choices: [{ message: { content: 'hi' } }] })
    const text = await chat({ config: { ...baseConfig, protocol: 'openai' }, prompt: 'p' })
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('http://ai.local/v1/chat/completions')
    expect(init).toMatchObject({ ...privateRequest, method: 'POST' })
    expect(init.headers.Authorization).toBe('Bearer k-123')
    expect(text).toBe('hi')
  })

  test('openai baseUrl ending with /v1 avoids double /v1/v1/', async () => {
    const fetchMock = mockFetch({ choices: [{ message: { content: 'ok' } }] })
    await chat({ config: { baseUrl: 'https://host.example.com/v1', apiKey: 'k', protocol: 'openai' }, prompt: 'p' })
    expect(fetchMock.mock.calls[0][0]).toBe('https://host.example.com/v1/chat/completions')
  })

  test('trailing slash in baseUrl is normalized', async () => {
    const fetchMock = mockFetch({ content: [{ text: 'x' }] })
    await chat({ config: { ...baseConfig, baseUrl: 'http://ai.local/', protocol: 'anthropic' }, prompt: 'p' })
    expect(fetchMock.mock.calls[0][0]).toBe('http://ai.local/v1/messages')
  })
})

describe('chat error handling', () => {
  beforeEach(() => vi.unstubAllGlobals())

  test('throws NO_BASE_URL when baseUrl is empty', async () => {
    await expect(chat({ config: { protocol: 'anthropic' }, prompt: 'p' }))
      .rejects.toMatchObject({ code: 'NO_BASE_URL' })
  })

  test('throws NETWORK when fetch fails', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('private fixture')))
    await expect(chat({ config: { ...baseConfig, protocol: 'anthropic' }, prompt: 'p' }))
      .rejects.toMatchObject({ code: 'NETWORK', message: expect.not.stringContaining('private fixture') })
  })

  test('throws HTTP with status code on non-2xx', async () => {
    const text = vi.fn(async () => 'private fixture')
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 401, text }))
    await expect(chat({ config: { ...baseConfig, protocol: 'anthropic' }, prompt: 'p' }))
      .rejects.toMatchObject({ code: 'HTTP', status: 401, message: expect.stringContaining('401') })
    expect(text).not.toHaveBeenCalled()
  })

  test('invalid provider JSON never includes response text in the error', async () => {
    const json = vi.fn().mockRejectedValue(new SyntaxError('private fixture'))
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, json }))
    await expect(chat({ config: { ...baseConfig, protocol: 'openai' }, prompt: 'p' }))
      .rejects.toMatchObject({ code: 'INVALID_RESPONSE', message: expect.not.stringContaining('private fixture') })
  })

  test('AbortError is re-thrown as-is', async () => {
    const abortErr = new Error('aborted')
    abortErr.name = 'AbortError'
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(abortErr))
    await expect(chat({ config: { ...baseConfig, protocol: 'anthropic' }, prompt: 'p' }))
      .rejects.toMatchObject({ name: 'AbortError' })
  })
})

describe('fetchModels', () => {
  beforeEach(() => vi.unstubAllGlobals())

  test('fetches and sorts model list from OpenAI-compatible endpoint', async () => {
    mockFetch({ data: [{ id: 'gpt-4o' }, { id: 'gpt-3.5-turbo' }, { id: 'claude-3' }] })
    const models = await fetchModels({ ...baseConfig, protocol: 'openai' })
    expect(models).toEqual(['claude-3', 'gpt-3.5-turbo', 'gpt-4o'])
  })

  test('keeps the legacy OpenAI models URL for a bare /anthropic path', async () => {
    const fetchMock = mockFetch({ data: [{ id: 'm1' }] })
    await fetchModels({ baseUrl: 'https://host.example.com/anthropic', apiKey: 'k', protocol: 'openai' })
    expect(fetchMock.mock.calls[0][0]).toBe('https://host.example.com/v1/models')
  })

  test.each([
    ['anthropic', '/api/anthropic'],
    ['anthropic', '/api/anthropic/'],
    ['openai', '/api/paas/v4/']
  ])('uses BigModel discovery and Bearer auth for %s at %s', async (protocol, path) => {
    const fetchMock = mockFetch({ data: [{ id: 'm1' }] })
    await fetchModels({ ...baseConfig, protocol, baseUrl: `https://open.bigmodel.cn${path}` })
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('https://open.bigmodel.cn/api/paas/v4/models')
    expect(init).toMatchObject({ ...privateRequest, method: 'GET' })
    expect(init.headers).toEqual({ Authorization: 'Bearer k-123' })
  })

  test.each(['ai.example.org', 'open.bigmodel.cn.example.org'])('keeps the Anthropic gateway prefix on %s', async host => {
    const fetchMock = mockFetch({ data: [{ id: 'm1' }] })
    const baseUrl = `https://${host}/api/anthropic`
    await fetchModels({ ...baseConfig, protocol: 'anthropic', baseUrl })
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe(`${baseUrl}/v1/models`)
    expect(init.headers['x-api-key']).toBe('k-123')
    expect(init.headers.Authorization).toBeUndefined()
  })

  test.each(['/gateway', '/gateway/v1/'])('preserves %s with a single v1 and no keyless auth headers', async path => {
    const fetchMock = mockFetch({ data: [{ id: 'm1' }] })
    await fetchModels({ protocol: 'openai', baseUrl: `https://ai.example.org${path}`, apiKey: '' })
    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('https://ai.example.org/gateway/v1/models')
    const headers = new Headers(init.headers)
    expect(headers.has('Authorization')).toBe(false)
    expect(headers.has('Content-Type')).toBe(false)
  })

  test('uses Bearer auth for openai protocol', async () => {
    const fetchMock = mockFetch({ data: [{ id: 'm1' }] })
    await fetchModels({ ...baseConfig, protocol: 'openai' })
    const [, init] = fetchMock.mock.calls[0]
    expect(init.headers.Authorization).toBe('Bearer k-123')
  })

  test('uses x-api-key for anthropic protocol', async () => {
    const fetchMock = mockFetch({ data: [{ id: 'm1' }] })
    await fetchModels({ ...baseConfig, protocol: 'anthropic' })
    const [, init] = fetchMock.mock.calls[0]
    expect(init.headers['x-api-key']).toBe('k-123')
  })

  test('throws EMPTY when service returns no models', async () => {
    mockFetch({ data: [] })
    await expect(fetchModels(baseConfig)).rejects.toMatchObject({ code: 'EMPTY' })
  })

  test('throws NO_BASE_URL when baseUrl is missing', async () => {
    await expect(fetchModels({ protocol: 'openai' })).rejects.toMatchObject({ code: 'NO_BASE_URL' })
  })

  test.each([
    'invalid url', 'ftp://ai.local', 'https://user:pass@ai.local', 'https://ai.local?key=test', 'https://ai.local#test'
  ])('rejects %s before sending a key or prompt', async baseUrl => {
    const fetchMock = mockFetch({})
    const config = { ...baseConfig, protocol: 'openai', baseUrl }
    await expect(fetchModels(config)).rejects.toMatchObject({ code: 'INVALID_URL' })
    await expect(chat({ config, prompt: 'p' })).rejects.toMatchObject({ code: 'INVALID_URL' })
    expect(fetchMock).not.toHaveBeenCalled()
  })

  test('reports the HTTP status without exposing the provider response', async () => {
    mockFetch('private fixture', { ok: false, status: 401 })
    await expect(fetchModels({ ...baseConfig, protocol: 'openai' })).rejects.toMatchObject({
      code: 'HTTP', status: 401, message: expect.not.stringContaining('private fixture')
    })
  })

  test('throws NETWORK on fetch failure', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('fail')))
    await expect(fetchModels(baseConfig)).rejects.toMatchObject({ code: 'NETWORK' })
  })
})

describe('loadAIConfig', () => {
  test('returns config from backend with field fallback', async () => {
    getAIConfig.mockResolvedValue({
      code: 0,
      data: { protocol: 'openai', baseUrl: 'http://x', apiKey: 'k', model: 'gpt-4o', updateTime: '2026-07-27 10:00:00' }
    })
    const config = await loadAIConfig()
    expect(config).toEqual({
      protocol: 'openai',
      baseUrl: 'http://x',
      apiKey: 'k',
      model: 'gpt-4o',
      updateTime: '2026-07-27 10:00:00'
    })
  })

  test('falls back to defaults on error', async () => {
    getAIConfig.mockRejectedValue(Object.assign(new Error('boom'), { config: { headers: { Authorization: 'private fixture' } } }))
    const log = vi.spyOn(console, 'error').mockImplementation(() => {})
    const config = await loadAIConfig()
    expect(log).not.toHaveBeenCalled()
    log.mockRestore()
    expect(config).toEqual({ ...DEFAULT_AI_CONFIG, updateTime: '' })
  })
})

describe('extractYamlBlock', () => {
  test('extracts content from ```yaml block', () => {
    expect(extractYamlBlock('desc\n```yaml\nid: demo\ninfo:\n```\nend')).toBe('id: demo\ninfo:')
  })

  test('strips residual markdown when content looks like YAML', () => {
    expect(extractYamlBlock('id: demo\ninfo:\n  name: x\n```')).toBe('id: demo\ninfo:\n  name: x')
  })

  test('returns empty string for null/empty input', () => {
    expect(extractYamlBlock('')).toBe('')
    expect(extractYamlBlock(null)).toBe('')
  })
})
