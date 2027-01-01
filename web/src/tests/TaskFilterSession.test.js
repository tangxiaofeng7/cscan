import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { getUserProfile, login, syncRoleMenus } from '@/api/auth'
import { useUserStore } from '@/stores/user'
import {
  readTaskFilters, saveTaskFilters, taskFilterScope, taskListQuery, unavailableTaskFilters
} from '@/utils/taskListQuery'

vi.mock('@/api/auth', () => ({ login: vi.fn(), getUserList: vi.fn(), getUserProfile: vi.fn(), syncRoleMenus: vi.fn() }))

const userInfo = {
  code: 0, userId: 'first', username: 'first', token: 'private-session-token', role: 'reviewer',
  menuPaths: ['/task'], allPaths: ['/task', '/report'], isAdmin: false
}
const filters = { name: '内部复核', orgId: 'finance', tags: ['季度'] }
const staleMenus = { code: 0, menuPaths: ['/report'], allPaths: ['/report'], isAdmin: true }
const newStore = () => {
  setActivePinia(createPinia())
  return useUserStore()
}
function deferMenus() {
  let resolve
  syncRoleMenus.mockReturnValueOnce(new Promise(done => { resolve = done }))
  return resolve
}
beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  vi.resetAllMocks()
  login.mockResolvedValue(userInfo)
  getUserProfile.mockResolvedValue({ code: 0 })
})
afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
  sessionStorage.clear()
})

test('登录资料只复用一次，布局同步当前角色，后续刷新重新读取', async () => {
  const user = newStore()
  getUserProfile.mockResolvedValue({ ...userInfo, status: 'enable' })
  syncRoleMenus.mockResolvedValue({ ...userInfo, menuPaths: [] })
  await user.login({})
  await user.refreshProfile({ syncPermissions: true })
  expect(getUserProfile).toHaveBeenCalledOnce()
  expect(syncRoleMenus).toHaveBeenCalledOnce()
  expect(user.menuPaths).toEqual([])
  await user.refreshProfile({ syncPermissions: true })
  expect(getUserProfile).toHaveBeenCalledTimes(2)
  user.logout()
  await user.login({})
  expect(getUserProfile).toHaveBeenCalledTimes(3)
})

test('旧登录首次补会话标识，刷新保留，退出和同账号重登均使旧筛选失效', async () => {
  localStorage.setItem('token', userInfo.token)
  localStorage.setItem('userId', userInfo.userId)
  localStorage.setItem('role', userInfo.role)
  const original = newStore()
  const firstId = original.loginSessionId
  const ref = saveTaskFilters(original, filters)
  expect(firstId).toMatch(/^[a-f0-9]{32}$/)
  expect(taskFilterScope(original)).not.toContain(userInfo.token)
  expect(JSON.stringify(sessionStorage)).not.toContain(userInfo.token)
  const refreshed = newStore()
  expect(refreshed.loginSessionId).toBe(firstId)
  expect(readTaskFilters(refreshed, ref)).toEqual(filters)
  refreshed.logout()
  expect(refreshed.loginSessionId).toBe('')
  expect(original.isCurrentLogin()).toBe(false)
  await refreshed.login({})
  expect(refreshed.loginSessionId).not.toBe(firstId)
  expect(readTaskFilters(refreshed, ref)).toBeNull()
})

test('同账号在另一标签重新登录，即使凭证和菜单相同，也不能读回旧标签的条件', async () => {
  const oldTab = newStore()
  await oldTab.login({})
  const ref = saveTaskFilters(oldTab, filters)
  const key = 'cscan:task-filters:v1'
  const privateCopy = sessionStorage.getItem(key)
  const otherTab = newStore()
  await otherTab.login({})
  expect(otherTab.loginSessionId).not.toBe(oldTab.loginSessionId)
  // 两个标签共享 localStorage，但原标签仍有独立的 sessionStorage。
  sessionStorage.setItem(key, privateCopy)
  expect(readTaskFilters(oldTab, ref)).toBeNull()
  expect(saveTaskFilters(oldTab, filters)).toBe('')
  const reloaded = newStore()
  expect(reloaded.loginSessionId).toBe(otherTab.loginSessionId)
  expect(readTaskFilters(reloaded, ref)).toBeNull()
  oldTab.logout()
  oldTab.logout()
  const stillCurrent = newStore()
  expect(stillCurrent.loginSessionId).toBe(otherTab.loginSessionId)
  expect(stillCurrent.token).toBe(userInfo.token)
  expect(stillCurrent.userId).toBe(userInfo.userId)
  expect(stillCurrent.menuPaths).toEqual(userInfo.menuPaths)
})

test.each(['crypto', 'storage'])('会话标识不可用时仅停用筛选保存，仍能加载账号与菜单（%s）', async failure => {
  if (failure === 'crypto') {
    vi.stubGlobal('crypto', { getRandomValues() { throw new Error('No random ID') } })
  } else {
    const storage = localStorage
    vi.stubGlobal('localStorage', {
      getItem: key => storage.getItem(key),
      setItem(key, value) {
        if (key === 'cscan:login-session') throw new Error('No space')
        storage.setItem(key, value)
      },
      removeItem: key => storage.removeItem(key)
    })
  }
  getUserProfile.mockResolvedValueOnce({ code: 0, username: 'refreshed' })
  syncRoleMenus.mockResolvedValueOnce({ code: 0, menuPaths: ['/profile'], allPaths: ['/task'] })
  const user = newStore()
  await user.login({})
  expect(user.username).toBe('refreshed')
  await user.syncMenus()
  expect(user.menuPaths).toEqual(['/profile'])
  expect(user.loginSessionId).toBe('')
  const previous = user.loginRevision
  await user.login({})
  expect(user.loginRevision).toBeGreaterThan(previous)
  expect(saveTaskFilters(user, filters)).toBe('')
  user.logout()
  expect(localStorage.getItem('token')).toBeNull()
})

test.each(['token', 'cscan:login-session'])('其他标签清除 %s 后，当前标签不再属于原登录，清空内存时不删除另一账号', async key => {
  const user = newStore()
  await user.login({})
  expect(user.isCurrentLogin()).toBe(true)
  localStorage.removeItem(key)
  expect(user.isCurrentLogin()).toBe(false)
  localStorage.setItem('userId', 'another')
  localStorage.setItem('token', 'another-session')
  user.forgetSession()
  expect(user.token).toBe('')
  expect(user.username).toBe('')
  expect(user.isCurrentLogin()).toBe(false)
  expect(localStorage.getItem('userId')).toBe('another')
  expect(localStorage.getItem('token')).toBe('another-session')
})

test('旧菜单响应不覆盖后登录账号的角色范围及筛选', async () => {
  const user = newStore()
  await user.login({})
  const finish = deferMenus()
  const pending = user.syncMenus()
  user.logout()
  login.mockResolvedValueOnce({ ...userInfo, token: 'second-token', userId: 'second', username: 'second' })
  await user.login({})
  const ref = saveTaskFilters(user, filters)
  finish(staleMenus)
  await pending
  expect(user.menuPaths).toEqual(userInfo.menuPaths)
  expect(user.managedPaths).toEqual(userInfo.allPaths)
  expect(user.isAdmin).toBe(false)
  expect(readTaskFilters(user, ref)).toEqual(filters)
  expect(newStore().isAdmin).toBe(false)
})

test('同账号菜单刷新仅接纳最新响应，角色改变时拒绝原角色响应', async () => {
  const user = newStore()
  await user.login({})
  const finishFirst = deferMenus()
  const first = user.syncMenus()
  const latest = { ...userInfo, menuPaths: ['/task', '/report'] }
  syncRoleMenus.mockResolvedValueOnce(latest)
  await user.syncMenus()
  finishFirst(staleMenus)
  await first
  expect(user.menuPaths).toEqual(latest.menuPaths)
  const finish = deferMenus()
  const pending = user.syncMenus()
  user.role = 'new-role'
  finish(staleMenus)
  await pending
  expect(user.menuPaths).toEqual(latest.menuPaths)
  expect(user.isAdmin).toBe(false)
})

test('临时标识可随路由返回，即使本地存在同名条目也绝不还原', async () => {
  const user = newStore()
  await user.login({})
  const ref = unavailableTaskFilters
  expect(taskListQuery({ filters: ref })).toEqual({ filters: ref })
  sessionStorage.setItem('cscan:task-filters:v1', JSON.stringify([{ ...filters, scope: taskFilterScope(user), ref }]))
  expect(readTaskFilters(user, ref)).toBeNull()
  expect(saveTaskFilters(user, filters)).not.toBe(ref)
})

const secondAccount = {
  ...userInfo, userId: 'second', username: 'second', token: 'second-session', role: 'observer',
  menuPaths: ['/report']
}

test('登录竞态：两个未登录的标签同时登录，迟到的响应不能覆盖已成功的账号', async () => {
  const firstTab = newStore()
  const secondTab = newStore()
  expect(firstTab.isLoggedIn || secondTab.isLoggedIn).toBe(false)
  let finish
  login.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    .mockResolvedValueOnce(secondAccount)
  const pending = firstTab.login({})
  await expect(secondTab.login({})).resolves.toMatchObject({ code: 0 })
  const session = secondTab.loginSessionId
  finish(userInfo)
  await expect(pending).rejects.toMatchObject({ code: 401 })
  expect(firstTab.isLoggedIn).toBe(false)
  expect(getUserProfile).toHaveBeenCalledOnce()
  expect(secondTab.isCurrentLogin()).toBe(true)
  expect(newStore()).toMatchObject({
    loginSessionId: session, token: secondAccount.token, userId: secondAccount.userId,
    username: secondAccount.username, role: secondAccount.role, menuPaths: secondAccount.menuPaths
  })
})

test.each(['主动退出', '其他标签接管'])('登录竞态：等待资料期间%s，旧调用不得返回登录成功', async kind => {
  const firstTab = newStore()
  let finish
  getUserProfile.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  const pending = firstTab.login({})
  await vi.waitFor(() => expect(getUserProfile).toHaveBeenCalledOnce())
  if (kind === '主动退出') firstTab.logout()
  else {
    login.mockResolvedValueOnce(secondAccount)
    await newStore().login({})
  }
  const session = localStorage.getItem('cscan:login-session')
  finish({ code: 0, username: '迟到的旧资料', role: userInfo.role })
  await expect(pending).rejects.toMatchObject({ code: 401 })
  expect(firstTab.isCurrentLogin()).toBe(false)
  const restored = newStore()
  if (kind === '主动退出') {
    expect(restored.isLoggedIn).toBe(false)
    expect(localStorage.getItem('username')).toBeNull()
  } else {
    expect(restored).toMatchObject({
      loginSessionId: session, token: secondAccount.token, userId: secondAccount.userId,
      username: secondAccount.username, role: secondAccount.role
    })
  }
})

test.each([{ role: 'changed' }, { id: 'another' }, { status: 'disable' }, { status: 'pending' }, { code: 401 }, { code: 404 }])(
  '资料中的身份或登录状态不再有效时放弃登录且不沿用旧权限 %#', async change => {
    const user = newStore()
    getUserProfile.mockResolvedValueOnce({ code: 0, id: userInfo.userId, role: userInfo.role, ...change })
    await expect(user.login({})).rejects.toMatchObject({ code: 401 })
    expect(user.isCurrentLogin()).toBe(false)
    expect(localStorage.getItem('token')).toBeNull()
    expect(syncRoleMenus).not.toHaveBeenCalled()
  })

test('同步相同权限时不更换响应式数组，也不清除已保存条件', async () => {
  const user = newStore()
  await user.login({})
  const { menuPaths, managedPaths } = user
  const ref = saveTaskFilters(user, filters)
  syncRoleMenus.mockResolvedValueOnce({ ...userInfo, menuPaths: [...menuPaths], allPaths: [...managedPaths] })
  await user.syncMenus()
  expect(user.menuPaths).toBe(menuPaths)
  expect(user.managedPaths).toBe(managedPaths)
  expect(readTaskFilters(user, ref)).toEqual(filters)
})

test('同角色刷新资料后同步菜单，撤销全部受管页面仍可进入个人中心', async () => {
  const user = newStore()
  await user.login({})
  getUserProfile.mockResolvedValueOnce({ code: 0, id: userInfo.userId, role: userInfo.role })
  syncRoleMenus.mockResolvedValueOnce({ code: 0, menuPaths: [], allPaths: userInfo.allPaths })
  await user.refreshProfile({ syncPermissions: true })
  expect(user.isCurrentLogin()).toBe(true)
  expect(user.canAccess('/task')).toBe(false)
  expect(user.canAccess('/profile')).toBe(true)
  expect(newStore().canAccess('/task')).toBe(false)
})

test.each(['未提供', '明确为空数组'])('角色重登时 menuPaths %s，旧授权不会传给新角色或在刷新后恢复', async kind => {
  const user = newStore()
  await user.login({})
  expect(user.canAccess('/task')).toBe(true)
  const response = { ...secondAccount, menuPaths: [] }
  if (kind === '未提供') delete response.menuPaths
  login.mockResolvedValueOnce(response)
  await user.login({})
  for (const current of [user, newStore()]) {
    expect(current.role).toBe(secondAccount.role)
    expect(current.managedPaths).toEqual(secondAccount.allPaths)
    expect(current.menuPaths).toEqual([])
    expect(current.canAccess('/task')).toBe(false)
    expect(current.canAccess('/report')).toBe(false)
    expect(current.canAccess('/profile')).toBe(true)
  }
})
