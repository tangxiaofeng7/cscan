import { getAIConfig } from '@/api/ai'

// Platform-wide AI call entry: all modules needing AI capability import from here.
// Config is maintained on the /ai-config page.

export const DEFAULT_AI_CONFIG = {
  protocol: 'openai',
  baseUrl: '',
  apiKey: '',
  model: ''
}

export const AI_PROTOCOLS = [
  { value: 'openai', label: 'OpenAI', hint: 'Compatible: /v1/chat/completions, /v1/models' },
  { value: 'anthropic', label: 'Anthropic', hint: 'Anthropic: /v1/messages' }
]

function aiError(code, message) {
  const err = new Error(message)
  err.code = code
  return err
}

export function protocolHint(protocol) {
  const item = AI_PROTOCOLS.find(p => p.value === protocol)
  return item ? item.hint : ''
}

// Load AI config from backend, fallback to defaults on missing fields
export async function loadAIConfig() {
  try {
    const res = await getAIConfig()
    if (res?.code === 0 && res.data) {
      return {
        protocol: res.data.protocol || DEFAULT_AI_CONFIG.protocol,
        baseUrl: res.data.baseUrl || '',
        apiKey: res.data.apiKey || '',
        model: res.data.model || '',
        updateTime: res.data.updateTime || ''
      }
    }
  } catch { /* Axios errors can include the console token and response body. */ }
  return { ...DEFAULT_AI_CONFIG, updateTime: '' }
}

function serviceURL(baseUrl) {
  let url
  try {
    url = new URL(baseUrl)
  } catch {
    throw aiError('INVALID_URL', 'Invalid AI service address')
  }
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || /[|?#]/.test(baseUrl)) {
    throw aiError('INVALID_URL', 'Invalid AI service address')
  }
  return url
}

// Never forward the configured key or request body to a redirect destination.
const providerOptions = { credentials: 'omit', redirect: 'error', referrerPolicy: 'no-referrer' }

// Build request based on protocol
// OpenAI: baseUrl may already include /v1 (e.g. https://host/v1), avoid double /v1/v1/
// Anthropic: baseUrl typically ends with /anthropic, append /v1/messages
function buildRequest(config, prompt, maxTokens) {
  const base = serviceURL(config.baseUrl).href.replace(/\/+$/, '')
  const messages = [{ role: 'user', content: prompt }]

  if (config.protocol === 'openai') {
    const suffix = /\/v1$/i.test(base) ? '/chat/completions' : '/v1/chat/completions'
    return {
      url: `${base}${suffix}`,
      headers: { 'Content-Type': 'application/json', 'Authorization': `Bearer ${config.apiKey}` },
      body: { model: config.model, max_tokens: maxTokens, messages }
    }
  }

  // Anthropic
  return {
    url: `${base}/v1/messages`,
    headers: {
      'Content-Type': 'application/json',
      'x-api-key': config.apiKey,
      'anthropic-version': '2023-06-01'
    },
    body: { model: config.model, max_tokens: maxTokens, messages }
  }
}

function extractText(protocol, data) {
  if (data?.error != null) throw aiError('INVALID_RESPONSE', 'Provider rejected the request')
  if (protocol === 'openai') {
    const content = data?.choices?.[0]?.message?.content
    return typeof content === 'string' ? content : ''
  }
  // Anthropic
  if (!Array.isArray(data?.content)) return ''
  return data.content.filter(part => typeof part?.text === 'string' && (!part.type || part.type === 'text'))
    .map(part => part.text).join('')
}

// Chat completion, returns plain text from model
export async function chat({ config, prompt, maxTokens = 4096, signal }) {
  if (!config?.baseUrl) {
    throw aiError('NO_BASE_URL', 'AI service address not configured')
  }

  const { url, headers, body } = buildRequest(config, prompt, maxTokens)

  let response
  try {
    response = await fetch(url, { ...providerOptions, method: 'POST', headers, body: JSON.stringify(body), signal })
  } catch (e) {
    if (e?.name === 'AbortError') throw e
    throw aiError('NETWORK', 'Cannot reach AI service')
  }

  if (!response.ok) {
    throw Object.assign(aiError('HTTP', `AI request failed (${response.status})`), { status: response.status })
  }

  let data
  try {
    data = await response.json()
  } catch (e) {
    if (e?.name === 'AbortError') throw e
    throw aiError('INVALID_RESPONSE', 'Invalid AI response')
  }
  return extractText(config.protocol, data)
}

// Lightweight connectivity probe
export async function testConnection(config) {
  const controller = new AbortController()
  const timeout = setTimeout(() => controller.abort(), 20_000)
  try {
    const text = await chat({ config, prompt: 'Hi', maxTokens: 10, signal: controller.signal })
    if (!text.trim()) throw aiError('INVALID_RESPONSE', 'Missing response text')
    return text
  } catch (error) {
    if (controller.signal.aborted) throw aiError('TIMEOUT', 'Connection test timed out')
    throw error
  } finally {
    clearTimeout(timeout)
  }
}

function modelRequest({ baseUrl, protocol, apiKey }) {
  const url = serviceURL(baseUrl)
  const path = url.pathname.replace(/\/+$/, '')
  let anthropic = protocol === 'anthropic'
  // 智谱的 Anthropic 兼容地址只用于对话，模型列表使用同站点的 v4 接口和 Bearer 认证。
  if (url.origin === 'https://open.bigmodel.cn' && ['/api/anthropic', '/api/anthropic/v1', '/api/paas/v4'].includes(path)) {
    url.pathname = '/api/paas/v4/models'
    anthropic = false
  } else {
    // 兼容旧网关单独的 /anthropic 对话入口，其他网关保留服务前缀。
    const base = path === '/anthropic' ? '' : path
    url.pathname = base + (/\/v1$/i.test(base) ? '/models' : '/v1/models')
  }

  const headers = {}
  const key = apiKey?.trim()
  if (anthropic) {
    headers['anthropic-version'] = '2023-06-01'
    if (key) headers['x-api-key'] = key
  } else if (key) {
    headers.Authorization = `Bearer ${key}`
  }
  return { url: url.href, headers }
}

export async function fetchModels(config) {
  if (!config?.baseUrl) {
    throw aiError('NO_BASE_URL', 'AI service address not configured')
  }
  const { url, headers } = modelRequest(config)

  let response
  try {
    response = await fetch(url, { ...providerOptions, method: 'GET', headers })
  } catch {
    throw aiError('NETWORK', 'Cannot reach model list')
  }

  if (!response.ok) {
    throw Object.assign(aiError('HTTP', 'Model list request failed'), { status: response.status })
  }

  const data = await response.json().catch(() => null)
  if (!Array.isArray(data?.data)) {
    throw aiError('INVALID_RESPONSE', 'Invalid model list')
  }
  const models = data.data.map(m => m?.id).filter(id => typeof id === 'string' && id.trim())
  if (models.length === 0) {
    throw aiError('EMPTY', 'No models returned from service')
  }

  return models.sort()
}

// Extract YAML code block from model output
export function extractYamlBlock(text) {
  const content = text || ''
  const matched = content.match(/```ya?ml\n([\s\S]*?)```/)
  if (matched) {
    return matched[1].trim()
  }
  if (content.includes('id:') && content.includes('info:')) {
    return content.replace(/```ya?ml\n?/g, '').replace(/```\n?/g, '').trim()
  }
  return content.trim()
}
