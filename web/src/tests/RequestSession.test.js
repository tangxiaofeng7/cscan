import { beforeEach, expect, test, vi } from 'vitest'
import { CanceledError } from 'axios'
import { feedback } from '@/utils/feedback'
import router from '@/router'
import request from '@/api/request'
import { clearMCPJobs, personalJobReferences } from '@/utils/mcpJobReferences'
import { getOnboardingStatus, login } from '@/api/auth'
import { getLogDates, getLogFiles, getLogHistory } from '@/api/container'
import { getDashboardChanges } from '@/api/dashboard'
import { getCertList, getCertDetail } from '@/api/cert'
import { updateCronTask } from '@/api/crontask'
import { getAssetInventory } from '@/api/asset'
import { archiveTasks, restoreTasks } from '@/api/task'

const user = vi.hoisted(() => ({ isCurrentLogin: vi.fn(), logout: vi.fn() }))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('@/router', () => ({ default: { push: vi.fn() } }))
vi.mock('@/i18n', () => ({ i18n: { global: { t: text => text } } }))
vi.mock('@/utils/feedback', () => ({ feedback: vi.fn() }))

beforeEach(() => {
  vi.resetAllMocks()
  router.push.mockResolvedValue(undefined)
  Object.assign(user, { token: 'local-fixture', loginSessionId: 'old', userId: 'a', loginRevision: 0 })
  user.isCurrentLogin.mockReturnValue(true)
  // 同步模拟 Pinia 的 forgetSession，后到的 401 已属于上一批登录。
  user.logout.mockImplementation(() => {
    user.loginRevision++
    user.token = user.userId = user.loginSessionId = ''
    user.isCurrentLogin.mockReturnValue(false)
  })
})

// 使用 Axios 的内存适配器验证实际的拦截器链。无服务端或浏览器依赖。
function started(url = '/report/history') {
  let reply
  const adapter = vi.fn(config => new Promise((resolve, reject) => {
    reply = (data, status = 200) => {
      const response = { data, config, status }
      if (status >= 400) reject({ config, response })
      else resolve(response)
    }
  }))
  const pending = request.post(url, {}, { adapter })
  expect(adapter).toHaveBeenCalledOnce()
  return { config: adapter.mock.calls[0][0], pending, reply }
}

test.each([
  ['dates', getLogDates, undefined],
  ['files', signal => getLogFiles('2026-10-01', signal), { date: '2026-10-01' }],
  ['history', signal => getLogHistory({ date: '2026-10-01', container: 'console' }, signal),
    { date: '2026-10-01', container: 'console' }]
])('日志读取 %s 支持取消，不向通用提示暴露内部诊断', async (name, read, params) => {
  const previous = request.defaults.adapter
  const controller = new AbortController()
  const adapter = vi.fn(config => new Promise((_, reject) => {
    config.signal.addEventListener('abort', () => reject(new CanceledError(null, config)), { once: true })
  }))
  request.defaults.adapter = adapter
  try {
    const pending = read(controller.signal)
    const [config] = adapter.mock.calls[0]
    expect(config).toMatchObject({ method: 'get', url: '/container/logs/' + name, silentError: true })
    expect(config.signal).toBe(controller.signal)
    expect(config.params).toEqual(params)
    controller.abort()
    await expect(pending).rejects.toMatchObject({ code: 'ERR_CANCELED' })
    adapter.mockImplementationOnce(async config => {
      throw { config, response: { status: 500, data: 'private diagnostics' } }
    })
    await expect(read(new AbortController().signal)).rejects.toMatchObject({ response: { status: 500 } })
    expect(feedback).not.toHaveBeenCalled()
    expect(user.logout).not.toHaveBeenCalled()
  } finally {
    request.defaults.adapter = previous
  }
})

test.each([
  ['/dashboard/changes', getDashboardChanges, undefined],
  ['/dashboard/changes', getDashboardChanges, { days: 7 }],
  ['/cert/list', getCertList, { page: 1, pageSize: 10 }],
  ['/cert/detail', getCertDetail, { id: 'archived-record' }]
])('只读查询 %s 只在请求体传参，换号后丢弃旧数据 %#', async (path, read, body) => {
  const previous = request.defaults.adapter
  const late = Promise.withResolvers()
  const adapter = vi.fn(() => late.promise)
  request.defaults.adapter = adapter
  try {
    const pending = read(body)
    const [config] = adapter.mock.calls[0]
    expect(config).toMatchObject({ method: 'post', url: path })
    expect(config.params).toBeUndefined()
    expect(JSON.parse(config.data)).toEqual(body ?? {})
    user.loginRevision++
    late.resolve({ config, status: 200, data: { code: 0, data: 'private records' } })
    await expect(pending).rejects.toMatchObject({ code: 401 })
    expect(feedback).not.toHaveBeenCalled()
    expect(user.logout).not.toHaveBeenCalled()
  } finally {
    request.defaults.adapter = previous
  }
})

test('仅当前会话的已绑定回执可用于复制，拒绝换号后迟到的成功响应', async () => {
  const tools = ['get_validation_result']
  const path = '/poc/batchValidate'
  const data = { code: 0, batchId: 'd20d8b5d-59a1-4c8e-a2ce-86730e3be652', mcpBound: true }
  try {
    const early = started(path)
    const late = started(path)
    early.reply(data)
    await expect(early.pending).resolves.toEqual(data)
    expect(personalJobReferences(user, tools)).toMatchObject([{ field: 'batchId', id: data.batchId }])
    const original = { ...user }
    user.loginRevision++
    late.reply({ ...data, batchId: '67f3bea2-53d3-4827-b141-225150e94e82' })
    await expect(late.pending).rejects.toMatchObject({ code: 401 })
    expect(personalJobReferences(user, tools)).toEqual([])
    expect(personalJobReferences(original, tools)).toMatchObject([{ id: data.batchId }])
  } finally { clearMCPJobs() }
})

test.each([false, true])('台账取消信号中止请求且不弹错误，登录变更优先 %s', async switched => {
  const previous = request.defaults.adapter
  const controller = new AbortController()
  const adapter = vi.fn(config => new Promise((_, reject) => {
    config.signal.addEventListener('abort', () => reject(new CanceledError(null, config)), { once: true })
  }))
  request.defaults.adapter = adapter
  try {
    const params = { page: 1, pageSize: 100, targetId: 'domain:fixture.invalid', webOnly: true }
    const pending = getAssetInventory(params, { signal: controller.signal })
    const [config] = adapter.mock.calls[0]
    expect(config.signal).toBe(controller.signal)
    expect(JSON.parse(config.data)).toEqual(params)
    expect(config.headers.Authorization).toBe('Bearer local-fixture')
    if (switched) user.loginRevision++
    controller.abort()
    await expect(pending).rejects.toMatchObject({ code: switched ? 401 : 'ERR_CANCELED' })
    expect(feedback).not.toHaveBeenCalled()
    expect(user.logout).not.toHaveBeenCalled()
  } finally {
    request.defaults.adapter = previous
  }
})

test('引导的 404 交给当前页面提示，避免重复弹出通用错误', async () => {
  const { pending, reply } = started('/task/quickCreate')
  reply({ code: 404 }, 404)
  await expect(pending).rejects.toMatchObject({ response: { status: 404 } })
  expect(feedback).not.toHaveBeenCalled()
})

test.each([null, '', 'raw diagnostic', {}, { code: 0, token: 'untrusted' }])(
  '登录 HTTP 401 的无效或矛盾正文统一交给表单提示凭据错误 %#', async body => {
    const { pending, reply } = started('/login')
    reply(body, 401)
    await expect(pending).resolves.toEqual({ code: 401 })
    expect(feedback).not.toHaveBeenCalled()
    expect(user.logout).not.toHaveBeenCalled()
  })

test.each([10002, 10003, 10004, 429])('登录 HTTP 401 保留明确的拒绝码 %d', async code => {
  const { pending, reply } = started('/login')
  reply({ code }, 401)
  await expect(pending).resolves.toEqual({ code })
  expect(feedback).not.toHaveBeenCalled()
  expect(user.logout).not.toHaveBeenCalled()
})

test.each([null, 'raw diagnostic', { code: 0, status: 'enable', msg: 'raw diagnostic' }])(
  '注册 HTTP 403 交给注册表单处理，不采用正文或叠加提示 %#', async body => {
    const { pending, reply } = started('/register?locale=en-US')
    reply(body, 403)
    await expect(pending).resolves.toEqual({ code: 403 })
    expect(feedback).not.toHaveBeenCalled()
    expect(user.logout).not.toHaveBeenCalled()
  })

test('登录 HTTP 403 不接受成功正文，也不清除当前会话', async () => {
  const { pending, reply } = started('/login')
  reply({ code: 0, token: 'untrusted' }, 403)
  await expect(pending).rejects.toMatchObject({ response: { status: 403 } })
  expect(feedback).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ message: 'error.forbidden' }))
  expect(user.logout).not.toHaveBeenCalled()
})

test('登录限频使用本地化提示且不清除当前会话', async () => {
  const { pending, reply } = started('/login')
  reply({ code: 429, msg: 'internal diagnostic' }, 429)
  await expect(pending).rejects.toMatchObject({ response: { status: 429 } })
  expect(feedback).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ message: 'error.loginThrottled' }))
  expect(user.logout).not.toHaveBeenCalled()
})

test('登录请求被拒绝时访客不收到会话过期提示', async () => {
  Object.assign(user, { token: '', userId: '', loginSessionId: '' })
  user.isCurrentLogin.mockReturnValue(false)
  const previous = request.defaults.adapter
  try {
    for (const status of [200, 401, 502]) {
      request.defaults.adapter = async config => {
        const response = { config, status, data: { code: 401 } }
        if (status >= 400) throw { config, response }
        return response
      }
      const pending = login({ username: 'fixture' })
      if (status === 502) {
        await expect(pending).rejects.toMatchObject({ response: { status } })
        expect(feedback).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ message: 'error.serviceUnavailable' }))
      } else {
        await expect(pending).resolves.toEqual({ code: 401 })
        expect(feedback).not.toHaveBeenCalled()
      }
      expect(user.logout).not.toHaveBeenCalled()
      expect(router.push).not.toHaveBeenCalled()
    }
  } finally {
    request.defaults.adapter = previous
  }
})

test.each([
  [429, 'error.throttled'], [500, 'error.serviceUnavailable'], [408, 'error.requestTimeout'],
  [400, 'error.requestRejected'], [403, 'error.forbidden']
])('HTTP %s 只显示一条可翻译提示，不显示技术细节', async (status, message) => {
  const { pending, reply } = started('/user/list')
  reply({ msg: 'internal diagnostics' }, status)
  await expect(pending).rejects.toBeDefined()
  expect(feedback).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ message }))
})

test.each([['ECONNABORTED', 'error.requestTimeout'], ['ERR_NETWORK', 'error.networkError']])(
  '连接错误 %s 保留原错误供页面判断，提示使用当前语言', async (code, message) => {
    const adapter = config => Promise.reject(Object.assign(new Error('raw diagnostics'), { config, code }))
    await expect(request.post('/user/list', {}, { adapter })).rejects.toMatchObject({ code })
    expect(feedback).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ message }))
  })

test('普通请求失败仍显示错误提示', async () => {
  const { pending, reply } = started('/asset/inventory')
  reply({ code: 500 }, 500)
  await expect(pending).rejects.toMatchObject({ response: { status: 500 } })
  expect(feedback).toHaveBeenCalledWith(expect.objectContaining({ type: 'error' }))
})

test('整份更新带原始版本，冲突不重试、不回退到创建接口', async () => {
  const previous = request.defaults.adapter
  const conflict = { code: 409, msg: '记录已变更' }
  const adapter = vi.fn(async config => ({ config, status: 200, data: conflict }))
  request.defaults.adapter = adapter
  try {
    const input = { id: 'fixture-a', name: '匿名旧记录', editRevision: 'd'.repeat(64) }
    await expect(updateCronTask(input)).resolves.toEqual(conflict)
    expect(adapter).toHaveBeenCalledOnce()
    const [{ url, method, data }] = adapter.mock.calls[0]
    expect([method, url]).toEqual(['post', '/task/cron/update'])
    expect(JSON.parse(data)).toEqual(input)
  } finally {
    request.defaults.adapter = previous
  }
})

test.each([
  ['原成功回执', 200, 0], ['原会话业务错误', 200, 401],
  ['原会话 HTTP 错误', 401, 401], ['原会话服务异常', 503, 503]
])('%s 不回显原内容或影响新身份', async (_, status, code) => {
  const { config, pending, reply } = started()
  expect(config.headers.Authorization).toBe('Bearer local-fixture')
  expect(JSON.stringify(config.headers)).not.toContain('old')
  Object.assign(user, { token: 'new-fixture', loginSessionId: 'new', userId: 'b' })
  reply({ code, msg: '其他身份的记录' }, status)
  await expect(pending).rejects.toMatchObject({ code: 401 })
  expect(user.logout).not.toHaveBeenCalled()
  expect(router.push).not.toHaveBeenCalled()
  expect(feedback).not.toHaveBeenCalled()
})

test.each(['重新登录', '其他标签切换'])('相同身份及令牌，%s时不接受旧响应', async kind => {
  const { pending, reply } = started()
  if (kind === '重新登录') user.loginRevision++
  else user.isCurrentLogin.mockReturnValue(false)
  reply({ code: 0, data: 'old' })
  await expect(pending).rejects.toMatchObject({ code: 401 })
  expect(user.logout).not.toHaveBeenCalled()
})

test('会话已切换或未登录时不发送私有请求，公开登录保留原业务响应', async () => {
  const adapter = vi.fn()
  user.isCurrentLogin.mockReturnValue(false)
  await expect(request.post('/report/history', {}, { adapter })).rejects.toMatchObject({ code: 401 })
  user.token = ''
  await expect(request.post('/report/history', {}, { adapter })).rejects.toThrow('No authentication token')
  expect(adapter).not.toHaveBeenCalled()
  const { config, pending, reply } = started('/login')
  expect(config.headers.Authorization).toBeUndefined()
  reply({ code: 401, msg: 'fixture' }, 401)
  await expect(pending).resolves.toEqual({ code: 401, msg: 'fixture' })
  expect(user.logout).not.toHaveBeenCalled()
})

test('当前会话的并发过期回执仍然只处理一次', async () => {
  const first = started()
  const second = started()
  first.reply({ code: 401 })
  second.reply({ code: 401 }, 401)
  const results = await Promise.allSettled([first.pending, second.pending])
  expect(results.map(r => r.status)).toEqual(['rejected', 'rejected'])
  expect(user.logout).toHaveBeenCalledOnce()
  expect(router.push).toHaveBeenCalledOnce()
  expect(router.push).toHaveBeenCalledWith('/login')
  expect(feedback).toHaveBeenCalledOnce()
})

test.each(['/login', '/register', '/theme/config/get', '/branding/config/get', '/system/status', '/health'])(
  '公开接口 %s 即使已有会话也不发送认证头', async url => {
    const adapter = vi.fn(async config => ({ config, status: 200, data: { code: 0 } }))
    await request({ method: url === '/health' ? 'get' : 'post', url, adapter, auth: { username: 'fixture' }, headers: { authorization: 'ignored' } })
    expect(adapter.mock.calls[0][0].auth).toBeUndefined()
    expect(adapter.mock.calls[0][0].headers.has('Authorization')).toBe(false)
  })

test.each(['/user/login', '/profile?next=/login', '/register/history', '/branding/config/getMore'])(
  '未登录时不将含有公开路径的普通接口 %s 视为公开', async url => {
    user.token = ''
    const adapter = vi.fn(async config => ({ config, data: { code: 0 } }))
    await expect(request.post(url, {}, { adapter })).rejects.toThrow('No authentication token')
    expect(adapter).not.toHaveBeenCalled()
  })

test.each([
  { url: 'https://example.invalid/public' }, { url: '//example.invalid/public' },
  { url: '/user/profile/get', baseURL: 'https://example.invalid' }, { url: '/../outside' }
])('拒绝把控制台凭证发往 API 目录以外 $url', async options => {
  const adapter = vi.fn(async config => ({ config, status: 200, data: { code: 0 } }))
  await expect(request({ ...options, method: 'post', adapter })).rejects.toThrow('Invalid console API path')
  expect(adapter).not.toHaveBeenCalled()
  expect(feedback).not.toHaveBeenCalled()
})

test('公开请求使用原路径和查询参数，私有请求仍带当前身份', async () => {
  const { config, pending, reply } = started('/theme/config/get?locale=en-US')
  expect(config.headers.has('Authorization')).toBe(false)
  reply({ code: 0 })
  await pending
  const own = started('/user/profile/get')
  expect(own.config.headers.Authorization).toBe('Bearer local-fixture')
  own.reply({ code: 0 })
  await own.pending
})

test.each([{ code: 401 }, { code: 0, data: { code: 401 } }])('个人中心的业务过期回执只由全局处理 %#', async data => {
  const { pending, reply } = started('/user/token/list')
  reply(data)
  await expect(pending).rejects.toMatchObject({ code: 401 })
  expect(user.logout).toHaveBeenCalledOnce()
  expect(feedback).toHaveBeenCalledOnce()
})

test.each([
  ['/task/archive', archiveTasks], ['/task/restore', restoreTasks]
])('%s 的 HTTP 错误只由原页面提示，401 仍由全局处理一次', async (url, send) => {
  const previous = request.defaults.adapter
  try {
    for (const status of [403, 503, 401]) {
      const adapter = vi.fn(async config => Promise.reject({ config, response: { status, config, data: { msg: 'private' } } }))
      request.defaults.adapter = adapter
      await expect(send(['saved'])).rejects.toMatchObject({ response: { status } })
      expect(adapter).toHaveBeenCalledOnce()
      expect(adapter.mock.calls[0][0]).toMatchObject({ url, method: 'post', silentError: true })
      expect(feedback).toHaveBeenCalledTimes(status === 401 ? 1 : 0)
      expect(user.logout).toHaveBeenCalledTimes(status === 401 ? 1 : 0)
    }
    expect(feedback).toHaveBeenCalledWith(expect.objectContaining({ message: 'error.sessionExpired' }))
  } finally {
    request.defaults.adapter = previous
  }
})

test('账号状态查询由布局显示错误，401 仍触发全局过期处理', async () => {
  const previous = request.defaults.adapter
  try {
    let status = 503
    request.defaults.adapter = async config => Promise.reject({ config, response: { status, config } })
    await expect(getOnboardingStatus()).rejects.toMatchObject({ response: { status } })
    expect(feedback).not.toHaveBeenCalled()
    status = 401
    await expect(getOnboardingStatus()).rejects.toMatchObject({ response: { status } })
    expect(feedback).toHaveBeenCalledOnce()
    expect(user.logout).toHaveBeenCalledOnce()
  } finally {
    request.defaults.adapter = previous
  }
})

test('会话切换后旧账号的内层 401 不清除新会话，普通响应的同名字段不触发退出', async () => {
  const first = started('/user/token/list')
  user.loginRevision++
  first.reply({ code: 0, data: { code: 401 } })
  await expect(first.pending).rejects.toMatchObject({ code: 401 })
  const current = started('/report/history')
  current.reply({ code: 0, data: { code: 401 } })
  await expect(current.pending).resolves.toEqual({ code: 0, data: { code: 401 } })
  expect(user.logout).not.toHaveBeenCalled()
  expect(feedback).not.toHaveBeenCalled()
})

test('不把同名私有接口的过期回执视为登录拒绝', async () => {
  const { pending, reply } = started('/user/login')
  reply({ code: 401 }, 401)
  await expect(pending).rejects.toMatchObject({ response: { status: 401 } })
  expect(user.logout).toHaveBeenCalledOnce()
  expect(feedback).toHaveBeenCalledOnce()
})

test.each(['/theme/config/get', '/branding/config/get', '/system/status', '/health', '/register'])(
  '公开接口 %s 返回 401 时不能使已有会话失效或给访客误报过期', async url => {
    for (const token of ['local-fixture', '']) {
      user.token = token
      const silentError = url !== '/register'
      for (const status of [200, 401]) {
        const data = { code: 401 }
        const adapter = config => {
          const response = { config, status, data }
          return status === 401 ? Promise.reject({ config, response }) : Promise.resolve(response)
        }
        const pending = request({ method: url === '/health' ? 'get' : 'post', url, silentError, adapter })
        if (status === 401) await expect(pending).rejects.toMatchObject({ response: { status: 401 } })
        else await expect(pending).resolves.toEqual(data)
        expect(user.logout).not.toHaveBeenCalled()
        expect(router.push).not.toHaveBeenCalled()
        if (!silentError && status === 401) {
          expect(feedback).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ message: 'error.requestRejected' }))
        } else expect(feedback).not.toHaveBeenCalled()
        feedback.mockClear()
      }
    }
  })

test.each([200, 401])('当前账号资料过期时标记全局已提示，HTTP %s', async status => {
  const { pending, reply } = started('/user/profile/get')
  reply({ code: 401 }, status)
  await expect(pending).rejects.toMatchObject({ sessionExpiredHandled: true })
  expect(user.logout).toHaveBeenCalledOnce()
  expect(feedback).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ message: 'error.sessionExpired' }))
})

test.each(['/role/update', '/organization/list', '/organization/save', '/registration/config/get', '/notify/config/list',
  '/ai/config/get', '/ai/config/save', '/theme/config/save', '/mcp/config/get', '/mcp/client/create', '/mcp/clients'])(
  '管理页 %s 的内层会话过期只由拦截器处理', async path => {
    const { pending, reply } = started(path)
    reply({ code: 0, data: { code: 401, msg: 'private diagnostic' } })
    await expect(pending).rejects.toMatchObject({ code: 401, sessionExpiredHandled: true })
    expect(user.logout).toHaveBeenCalledOnce()
    expect(feedback).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ message: 'error.sessionExpired' }))
  })

test('渠道测试返回的第三方认证失败不代表控制台会话失效', async () => {
  const { pending, reply } = started('/notify/config/test')
  const data = { code: 0, data: { code: 401 } }
  reply(data)
  await expect(pending).resolves.toEqual(data)
  expect(user.logout).not.toHaveBeenCalled()
  expect(feedback).not.toHaveBeenCalled()
})

test.each([200, 401])('上一轮退出跳转尚未结束，新会话的 HTTP %i 过期仍须独立处理', async status => {
  const routing = Promise.withResolvers()
  router.push.mockReturnValueOnce(routing.promise)
  try {
    const first = started('/user/profile/get')
    first.reply({ code: 401 })
    await expect(first.pending).rejects.toMatchObject({ sessionExpiredHandled: true })
    expect(user.logout).toHaveBeenCalledOnce()

    // 相同账号重新登录。旧跳转尚在等待，登录批次已不同。
    Object.assign(user, { token: 'local-fixture', loginSessionId: 'renewed', userId: 'a' })
    user.isCurrentLogin.mockReturnValue(true)
    const second = started('/role/list')
    const other = started('/user/list')
    second.reply({ code: 401 }, status)
    other.reply({ code: 401 }, 401)
    const result = await Promise.allSettled([second.pending, other.pending])
    expect(result.map(item => item.status)).toEqual(['rejected', 'rejected'])
    expect(user.logout).toHaveBeenCalledTimes(2)
    expect(user.token).toBe('')
    expect(router.push).toHaveBeenCalledTimes(2)
    expect(feedback).toHaveBeenCalledTimes(2)
  } finally {
    routing.resolve()
  }
})
