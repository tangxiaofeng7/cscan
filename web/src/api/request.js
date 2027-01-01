import axios from 'axios'
import { feedback } from '@/utils/feedback'
import { useUserStore } from '@/stores/user'
import { rememberMCPJob } from '@/utils/mcpJobReferences'
import router from '@/router'
import { i18n } from '@/i18n'

// 在拦截器中（非组件上下文）通过全局 i18n 实例进行翻译
const t = (key) => i18n.global.t(key)

const apiRoot = '/api/v1'
const invalidPath = () => Object.assign(new Error('Invalid console API path'), { code: 'ERR_CONSOLE_PATH' })
const publicPosts = new Set(['/login', '/register', '/system/status', '/branding/config/get', '/theme/config/get'])

// 这些管理接口的内层 code 表示控制台业务结果。渠道测试可能返回第三方
// 认证失败，不能据此清除控制台会话。
function usesSessionEnvelope(path) {
  return path.startsWith('/user/') || path.startsWith('/role/') || path.startsWith('/mcp/') ||
    path.startsWith('/organization/') || path.startsWith('/registration/config/') ||
    path === '/theme/config/save' || path === '/ai/config/get' || path === '/ai/config/save' ||
    path === '/notify/providers' || ['/notify/config/list', '/notify/config/save', '/notify/config/delete'].includes(path)
}

// The console client only accepts paths under its own API root. Reject a changed
// destination before attaching credentials or passing a private body to Axios.
function apiPath(config) {
  const url = config.url
  if (config.baseURL !== apiRoot || typeof url !== 'string' || !url.startsWith('/') ||
      url.startsWith('//') || /[\\\t\r\n]/.test(url)) {
    throw invalidPath()
  }
  const path = new URL(apiRoot + url, window.location.origin).pathname
  if (!path.startsWith(apiRoot + '/')) throw invalidPath()
  return path.slice(apiRoot.length)
}

const request = axios.create({
  baseURL: apiRoot,
  timeout: 30000
})

// 身份标记仅在客户端关联请求与回执，不进入 HTTP 头或业务参数。
const owners = new WeakMap()
function outdated(config) {
  const owner = owners.get(config)
  if (!owner) return false
  const user = useUserStore()
  return owner.session !== user.loginSessionId || owner.revision !== user.loginRevision || owner.id !== user.userId ||
    (owner.authenticated && !user.isCurrentLogin())
}

function sessionError() {
  return Object.assign(new Error('Login session changed'), { code: 401 })
}

// 请求拦截器
request.interceptors.request.use(
  config => {
    const userStore = useUserStore()

    const path = apiPath(config)
    const isPublicEndpoint = config.method === 'post' ? publicPosts.has(path)
      : config.method === 'get' && path === '/health'

    if (!userStore.token && !isPublicEndpoint) {
      // 静默拒绝，不输出控制台警告（避免未登录时大量噪音）
      throw new Error('No authentication token')
    }

    if (userStore.token && !userStore.isCurrentLogin()) throw sessionError()
    owners.set(config, {
      session: userStore.loginSessionId, revision: userStore.loginRevision,
      id: userStore.userId, authenticated: !!userStore.token, path, isPublicEndpoint
    })
    if (isPublicEndpoint) {
      delete config.auth
      config.headers.delete('Authorization')
    } else if (userStore.token) {
      config.headers['Authorization'] = `Bearer ${userStore.token}`
    }
    return config
  },
  error => { throw error },
  // 在调用时绑定当前身份，避免切换账号后才给此前的请求附加凭证。
  { synchronous: true }
)

// 响应拦截器
// 同一批登录中的并发 401 只处理一次。上一批退出跳转不能挡住新登录过期。
let expiring

const isLoginRequest = config => config?.method === 'post' && owners.get(config)?.path === '/login'

function expireSession(error, owner) {
  if (!expiring || !owner || expiring.session !== owner.session ||
      expiring.revision !== owner.revision || expiring.id !== owner.id) {
    expiring = owner
    useUserStore().logout()
    router.push('/login').catch(() => {}).finally(() => {
      if (expiring === owner) expiring = undefined
    })
    feedback({ message: t('error.sessionExpired'), type: 'error', key: 'session' })
  }
  return Promise.reject(Object.assign(error, { sessionExpiredHandled: true }))
}

request.interceptors.response.use(
  response => {
    if (outdated(response.config)) return Promise.reject(sessionError())
    const res = response.data
    const owner = owners.get(response.config)
    // 公开请求未发送登录凭证，拒绝结果不能证明当前会话已过期。
    if (owner?.isPublicEndpoint) return res
    const accountExpired = owner && usesSessionEnvelope(owner.path) &&
      res?.code === 0 && res.data?.code === 401
    if (res?.code === 401 || accountExpired) {
      return expireSession(Object.assign(new Error('Unauthorized'), { code: 401 }), owner)
    }
    if (res?.mcpBound === true && response.config.method === 'post') rememberMCPJob(owner, res)
    return res
  },
  error => {
    const config = error.config || error.response?.config
    if (outdated(config)) return Promise.reject(sessionError())
    if (axios.isCancel(error)) return Promise.reject(error)
    // 在本地拦截的请求没有发出，避免误报网络错误。
    if (error.code === 'ERR_CONSOLE_PATH' || error.message === 'No authentication token') {
      return Promise.reject(error)
    }
    if (error.response?.status === 401) {
      if (isLoginRequest(config)) {
        const data = error.response.data
        // HTTP 拒绝优先于登录正文，空正文和错误的成功码也交给表单提示。
        return Number.isSafeInteger(data?.code) && data.code !== 0 ? data : { code: 401 }
      }
      if (!owners.get(config)?.isPublicEndpoint) return expireSession(error, owners.get(config))
    }
    if (error.response?.status === 403 && config?.method === 'post' && owners.get(config)?.path === '/register') {
      // 两个注册入口共用业务拒绝流程，清理口令并只提示一次。
      return { code: 403 }
    }
    if (config?.silentError === true) {
      // 页面自行展示具体错误。会话失效仍由上方统一处理。
      return Promise.reject(error)
    } else if (error.response?.status === 429 && isLoginRequest(config)) {
      feedback({ message: t('error.loginThrottled'), type: 'warning', key: 'request' })
    } else if (error.response?.status === 404 && error.config?.url === '/task/quickCreate') {
      // The guide explains that no task was created. Avoid a second generic HTTP toast.
      return Promise.reject(error)
    } else if (import.meta.env.VITE_LOCAL_CONSOLE === '1' && error.response?.status === 404) {
      feedback.info(i18n.global.locale.value === 'en-US'
        ? 'This action is unavailable in the local preview.'
        : '本地验收环境未开放此操作。')
    } else if (error.response?.status >= 500) {
      feedback({ message: t('error.serviceUnavailable'), type: 'error', key: 'request' })
      const data = error.response.data
      if (error.response.status === 503 && data && typeof data === 'object' && data.code !== 0) {
        return Promise.reject(data)
      }
    } else if (error.response?.status === 403) {
      feedback({ message: t('error.forbidden'), type: 'error', key: 'request' })
    } else {
      // 技术异常仅交给调用方处理，避免把 Axios 或代理的原始报错显示给用户。
      const status = error.response?.status
      const key = status === 429 ? 'error.throttled'
        : status === 408 || ['ECONNABORTED', 'ETIMEDOUT'].includes(error.code) ? 'error.requestTimeout'
          : status ? 'error.requestRejected' : 'error.networkError'
      feedback({ message: t(key), type: 'error', key: 'request' })
    }
    return Promise.reject(error)
  }
)

export default request

// 长超时请求封装：用于批量操作 / 导出 / 任务创建等耗时接口
// 用法：longRequest.post('/task/create', params)
export const longRequest = {
  get: (url, config = {}) => request.get(url, { ...config, timeout: 300000 }),
  post: (url, data, config = {}) => request.post(url, data, { ...config, timeout: 300000 }),
  put: (url, data, config = {}) => request.put(url, data, { ...config, timeout: 300000 }),
  delete: (url, config = {}) => request.delete(url, { ...config, timeout: 300000 })
}
