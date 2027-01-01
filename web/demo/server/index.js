// In-browser stand-in for the CSCAN backend. The demo build swaps axios' HTTP adapter for
// `demoAdapter` and routes window.fetch for /api/v1 through the same table, so the real
// console runs unmodified with zero network traffic (CSP: connect-src 'none').
import auth, { userFromToken } from './routes/auth.js'
import { persist } from './state.js'
import tasks from './routes/tasks.js'
import assets from './routes/assets.js'
import config from './routes/config.js'

// Later spreads win; auth is last so its keys cannot be shadowed.
const routes = { ...config, ...assets, ...tasks, ...auth }
// Mirrors publicPosts in src/api/request.js.
const PUBLIC = new Set(['/login', '/register', '/system/status', '/branding/config/get', '/theme/config/get'])
const API_ROOT = '/api/v1'
// Reads never change state; everything else snapshots the session so a refresh keeps the visitor's work.
const READ_ONLY = /\/(?:list|get|detail|stat|summary|history|resources|changes|options|categories|export|dates|files|models|info|check|validate|validateSyntax)$/i
const unhandled = new Set()

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
const latency = () => 120 + Math.random() * 260

function parseBody(data) {
  if (data == null) return {}
  if (typeof data === 'string') { try { return JSON.parse(data) } catch { return {} } }
  if (typeof URLSearchParams !== 'undefined' && data instanceof URLSearchParams) return Object.fromEntries(data)
  if (typeof FormData !== 'undefined' && data instanceof FormData) return Object.fromEntries(data.entries())
  return typeof data === 'object' ? data : {}
}

/** Normalizes "/api/v1/x", "https://host/api/v1/x" or "/x" to "/x". */
export function apiPath(url) {
  const raw = String(url ?? '')
  const path = raw.replace(/^https?:\/\/[^/]+/, '').split(/[?#]/)[0]
  return path.startsWith(API_ROOT) ? path.slice(API_ROOT.length) || '/' : path.startsWith('/') ? path : '/' + path
}

export async function dispatch({ method, path, data, params, headers = {}, responseType }) {
  const m = String(method || 'get').toLowerCase()
  const isPublic = m === 'post' && PUBLIC.has(path)
  const header = (k) => headers[k] ?? headers[k.toLowerCase()] ?? headers[k.toUpperCase()]
  const token = /^Bearer\s+(.+)$/.exec(String(header('Authorization') || ''))?.[1] || ''
  const user = userFromToken(token)
  if (!isPublic && !user) return { status: 200, body: { code: 401, msg: '未登录或登录已过期' } }

  const handler = routes[path]
  await sleep(latency())
  if (!handler) {
    if (!unhandled.has(path)) { unhandled.add(path); console.debug('[cscan-demo] no handler for', m.toUpperCase(), path) }
    return { status: 200, body: { code: 0, msg: 'success' } }
  }
  const blob = responseType === 'blob' ? (content, type) => new Blob([content], { type }) : null
  const result = await handler({ method: m, path, data: parseBody(data), params: params || {}, user, blob, responseType })
  if (m !== 'get' && !READ_ONLY.test(path)) persist()
  if (result instanceof Blob) return { status: 200, body: result, headers: { 'content-type': result.type } }
  return { status: 200, body: result }
}

/** Axios adapter. Resolves like a transport would; interceptors in request.js still run. */
export async function demoAdapter(config) {
  if (config.signal?.aborted) throw Object.assign(new Error('canceled'), { code: 'ERR_CANCELED' })
  const path = apiPath(config.url)
  const { status, body, headers } = await dispatch({
    method: config.method, path, data: config.data, params: config.params, headers: config.headers, responseType: config.responseType
  })
  if (config.signal?.aborted) throw Object.assign(new Error('canceled'), { code: 'ERR_CANCELED' })
  if (config.responseType === 'json' || !config.responseType) {
    return { data: body, status, statusText: 'OK', headers: headers || {}, config, request: {} }
  }
  // blob / text / arraybuffer callers receive the raw body.
  const raw = body instanceof Blob ? body : new Blob([JSON.stringify(body)], { type: 'application/json' })
  if (config.responseType === 'blob' || config.responseType === 'arraybuffer') {
    return { data: config.responseType === 'blob' ? raw : await raw.arrayBuffer(), status, statusText: 'OK', headers: headers || {}, config, request: {} }
  }
  return { data: await raw.text(), status, statusText: 'OK', headers: headers || {}, config, request: {} }
}

// Login.vue reads /api/v1/system/status with window.fetch; keep it on the same table.
if (typeof window !== 'undefined' && typeof window.fetch === 'function' && !window.fetch.__cscanDemo) {
  const realFetch = window.fetch.bind(window)
  const demoFetch = async function (input, init) {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input?.url || ''
    if (!url.startsWith(API_ROOT) && !url.startsWith(location.origin + API_ROOT)) return realFetch(input, init)
    const signal = init?.signal || input?.signal
    if (signal?.aborted) throw Object.assign(new Error('The operation was aborted.'), { name: 'AbortError' })
    const method = String(init?.method || (input instanceof Request ? input.method : 'GET'))
    const body = init?.body !== undefined ? init.body : input instanceof Request ? await input.clone().text() : undefined
    const headers = new Headers(init?.headers || (input instanceof Request ? input.headers : undefined))
    const { status, body: payload, headers: out } = await dispatch({
      method, path: apiPath(url), data: typeof body === 'string' ? body : undefined, headers: Object.fromEntries(headers.entries())
    })
    return new Response(JSON.stringify(payload), { status, headers: { 'Content-Type': 'application/json', ...(out || {}) } })
  }
  demoFetch.__cscanDemo = true
  window.fetch = demoFetch
}

export { routes }
