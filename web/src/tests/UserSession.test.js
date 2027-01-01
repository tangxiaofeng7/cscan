import { beforeEach, describe, expect, test, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useUserStore } from '@/stores/user'
import { getUserProfile, login, syncRoleMenus } from '@/api/auth'
import request from '@/api/request'
import router from '@/router'

vi.mock('@/api/auth', () => ({
  login: vi.fn(), getUserProfile: vi.fn(), syncRoleMenus: vi.fn()
}))
vi.mock('@/router', () => ({ default: { push: vi.fn(async () => {}) } }))
vi.mock('@/i18n', () => ({ i18n: { global: { t: key => key } } }))
vi.mock('element-plus', () => ({ ElMessage: vi.fn() }))

const response = {
  code: 0, token: 'session', userId: '1', username: 'member', role: 'user',
  allPaths: ['/dashboard', '/user'], menuPaths: []
}

describe('会话隔离', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.clearAllMocks()
    login.mockResolvedValue(response)
    getUserProfile.mockResolvedValue({ code: 0, role: 'user' })
  })

  test('损坏的缓存不会阻止登录，空授权仅允许未纳管页面', async () => {
    localStorage.setItem('menuPaths', '{')
    localStorage.setItem('managedPaths', 'null')
    const user = useUserStore()
    user.setMenuPaths(['/user'])
    await user.login({})
    expect(user.canAccess('/dashboard')).toBe(false)
    expect(user.canAccess('/user')).toBe(false)
    expect(user.canAccess('/profile')).toBe(true)
    expect(localStorage.getItem('menuPaths')).toBe('[]')
  })

  test.each(['/task/create', '/cron-task/create'])('%s 必须同时受管控且由当前登录明确获权', async path => {
    const user = useUserStore()
    await user.login({})
    expect(user.canAccess(path)).toBe(false)
    user.setMenuPaths([path])
    expect(user.canAccess(path)).toBe(false)
    const allPaths = ['/task', '/cron-task', '/task/create', '/cron-task/create']
    syncRoleMenus.mockResolvedValueOnce({ code: 0, allPaths, menuPaths: ['/task', '/cron-task'] })
    await user.syncMenus()
    expect(user.canAccess(path)).toBe(false)
    syncRoleMenus.mockResolvedValueOnce({ code: 0, allPaths, menuPaths: [path] })
    await user.syncMenus()
    expect(allPaths.filter(item => user.canAccess(item))).toEqual([path])
    localStorage.setItem('token', 'new-session')
    expect(user.canAccess(path)).toBe(false)
  })

  test('注销后的菜单同步结果不会写回其他账号', async () => {
    const user = useUserStore()
    await user.login({})
    const late = Promise.withResolvers()
    syncRoleMenus.mockReturnValueOnce(late.promise)
    const pending = user.syncMenus()
    user.logout()
    login.mockResolvedValueOnce({ ...response, token: 'another', userId: '2' })
    await user.login({})
    late.resolve({ code: 0, menuPaths: ['/user'], isAdmin: true })
    await pending
    expect(user.isAdmin).toBe(false)
    expect(user.canAccess('/user')).toBe(false)
  })

  test('刷新时只信任本次同步后的权限，网络中断时不能使用本地旧菜单', async () => {
    localStorage.setItem('token', 'session')
    localStorage.setItem('role', 'admin')
    localStorage.setItem('menuPaths', '["/user"]')
    localStorage.setItem('managedPaths', '["/user"]')
    const user = useUserStore()
    syncRoleMenus.mockRejectedValueOnce(new Error('offline'))
    expect(await user.syncMenus()).toBe(false)
    expect(user.menuPaths).toEqual([])
    expect(user.canAccess('/user')).toBe(false)
    expect(user.canAccess('/profile')).toBe(true)
    syncRoleMenus.mockResolvedValueOnce({ ...response, menuPaths: ['/dashboard'] })
    await user.syncMenus()
    expect(user.isAdmin).toBe(false)
    expect(user.canAccess('/user')).toBe(false)
    expect(user.canAccess('/dashboard')).toBe(true)
    expect(user.managedPaths).toEqual(response.allPaths)
  })

  test('公开请求不附带令牌，非本地 API 地址在进入请求适配器前被拒绝', async () => {
    const user = useUserStore()
    await user.login({})
    const calls = []
    const adapter = async config => {
      calls.push(config.headers.Authorization)
      return { config, data: { code: 0 }, status: 200 }
    }
    await request.post('/theme/config/get', {}, { adapter })
    await request.post('/user/profile/get', {}, { adapter })
    expect(calls).toEqual([undefined, 'Bearer session'])
    for (const path of ['https://example.invalid/test', '//example.invalid/test', '/\\example.invalid/test']) {
      await expect(request.get(path, { adapter })).rejects.toThrow()
    }
    await expect(request.get('/test', { baseURL: 'https://example.invalid', adapter })).rejects.toThrow()
    expect(calls).toHaveLength(2)
    expect(user.token).toBe('session')
  })

  test.each(['business', 'http'])('旧请求的 %s 401 不退出新会话，同一会话只跳转一次', async type => {
    const user = useUserStore()
    await user.login({})
    const sent = Promise.withResolvers()
    const late = Promise.withResolvers()
    const adapter = async config => {
      sent.resolve()
      await late.promise
      const response = { data: { code: 401 }, status: type === 'http' ? 401 : 200, config }
      if (type === 'http') throw Object.assign(new Error('expired'), { response, config })
      return response
    }
    const get = () => request.post('/user/profile/get', {}, { adapter })
    const stale = get()
    await sent.promise
    user.logout()
    login.mockResolvedValueOnce({ ...response, token: 'new' })
    await user.login({})
    late.resolve()
    await expect(stale).rejects.toThrow()
    expect(user.token).toBe('new')
    expect(router.push).not.toHaveBeenCalled()
    await Promise.allSettled([get(), get()])
    expect(user.token).toBe('')
    expect(router.push).toHaveBeenCalledExactlyOnceWith('/login')
  })
})
