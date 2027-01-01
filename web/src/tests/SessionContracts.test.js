import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { feedback } from '@/utils/feedback'
import router from '@/router'
import { i18n } from '@/i18n'
import { useUserStore } from '@/stores/user'
import request from '@/api/request'
import { register } from '@/api/auth'

vi.mock('@/utils/feedback', () => ({ feedback: vi.fn() }))
vi.mock('@/router', () => ({ default: { push: vi.fn().mockResolvedValue(undefined) } }))

function signIn(user, token) {
  localStorage.setItem('token', token)
  user.token = token
  user.userId = token
}

const adapter = vi.fn()
beforeEach(() => {
  setActivePinia(createPinia())
  request.defaults.adapter = adapter
})

afterEach(() => {
  localStorage.clear()
  adapter.mockReset()
  vi.clearAllMocks()
})

test('未登录时允许注册，私有请求不会离开浏览器', async () => {
  adapter.mockImplementation(async config => ({ config, data: { code: 0 } }))
  await expect(register({})).resolves.toEqual({ code: 0 })
  await expect(request.post('/profile')).rejects.toThrow()
  expect(adapter).toHaveBeenCalledOnce()
  const [{ url, headers }] = adapter.mock.calls[0]
  expect(url).toBe('/register')
  expect(headers.Authorization).toBeUndefined()
  expect(feedback).not.toHaveBeenCalled()
})

test.each([
  ['ERR_NETWORK', 'Network Error'],
  ['ECONNABORTED', 'timeout of 30000ms exceeded']
])('连接错误 %s 保留原始异常并显示本地化提示', async (code, message) => {
  const error = Object.assign(new Error(message), { code })
  adapter.mockRejectedValue(error)
  await expect(request.post('/login')).rejects.toBe(error)
  expect(feedback).toHaveBeenCalledWith(expect.objectContaining({
    message: i18n.global.t(code === 'ECONNABORTED' ? 'error.requestTimeout' : 'error.networkError'), type: 'error', key: 'request'
  }))
})

test.each(['token', 'userId', 'username', 'role'])('登录成功回执缺少 %s 时不写会话', async key => {
  const data = { code: 0, token: 'fixture', userId: 'a', username: 'A', role: 'user', [key]: '  ' }
  adapter.mockImplementation(async config => ({ config, data }))
  const user = useUserStore()
  await expect(user.login({})).rejects.toThrow()
  expect(user.isLoggedIn).toBe(false)
  expect(localStorage.getItem('token')).toBeNull()
  expect(adapter).toHaveBeenCalledOnce()
})

test.each(['http', 'business'])('登录失败 %s 401 留在当前表单，不误报会话过期', async kind => {
  const data = { code: 401, msg: 'denied' }
  adapter.mockImplementation(async config => {
    if (kind === 'http') throw { config, response: { status: 401, data } }
    return { config, data }
  })
  await expect(request.post('/login')).resolves.toEqual(data)
  expect(router.push).not.toHaveBeenCalled()
  expect(feedback).not.toHaveBeenCalled()
})

test('并发请求同时失效时只清理一次并跳转登录', async () => {
  const user = useUserStore()
  signIn(user, 'current')
  adapter.mockImplementation(async config => ({ config, data: { code: 401 } }))
  const results = await Promise.allSettled([request.post('/a'), request.post('/b')])
  expect(results.map(r => r.status)).toEqual(['rejected', 'rejected'])
  expect(user.isLoggedIn).toBe(false)
  expect(router.push).toHaveBeenCalledExactlyOnceWith('/login')
  expect(feedback).toHaveBeenCalledOnce()
})

test.each(['http', 'business'])('旧请求的 %s 401 不注销后来登录的用户', async kind => {
  const user = useUserStore()
  signIn(user, 'old')
  const pending = Promise.withResolvers()
  adapter.mockImplementation(async config => {
    const data = await pending.promise
    if (kind === 'http') throw { config, response: { status: 401, data } }
    return { config, data }
  })
  const original = request.post('/profile')
  await flushPromises()
  user.logout()
  signIn(user, 'new')
  pending.resolve({ code: 401 })
  await expect(original).rejects.toBeDefined()
  expect(user.token).toBe('new')
  expect(feedback).not.toHaveBeenCalled()
  expect(router.push).not.toHaveBeenCalled()
})

test('首次进入登录页时服务不可用或匿名请求被拒绝，不误报会话过期', async () => {
  const data = { code: 503, msg: 'service unavailable' }
  adapter.mockImplementationOnce(async config => { throw { config, response: { status: 503, data } } })
  await expect(request.post('/login')).rejects.toEqual(data)
  expect(feedback).toHaveBeenCalledWith(expect.objectContaining({ message: i18n.global.t('error.serviceUnavailable') }))
  feedback.mockClear()
  adapter.mockImplementationOnce(async config => ({ config, data: { code: 401 } }))
  await expect(request.post('/system/status')).resolves.toEqual({ code: 401 })
  expect(feedback).not.toHaveBeenCalled()
  expect(router.push).not.toHaveBeenCalled()
})

test('注销后的迟到响应无法恢复旧用户头像或管理员权限', async () => {
  const user = useUserStore()
  signIn(user, 'old')
  const pending = Promise.withResolvers()
  adapter.mockImplementation(async config => ({ config, data: await pending.promise }))
  const reads = [user.refreshProfile(), user.syncMenus()]
  await flushPromises()
  expect(adapter).toHaveBeenCalledTimes(2)
  user.logout()
  signIn(user, 'new')
  pending.resolve({ code: 0, avatar: 'old', isAdmin: true, menuPaths: ['/user'] })
  await Promise.all(reads)
  expect(user.avatar).toBe('')
  expect(user.menuPaths).toEqual([])
  expect(user.isAdmin).toBe(false)
  expect(localStorage.getItem('isAdmin')).toBeNull()
})
