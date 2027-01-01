import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { nextTick } from 'vue'
import { createPinia, disposePinia, setActivePinia } from 'pinia'
import { login, getUserProfile, syncRoleMenus } from '@/api/auth'
import { useUserStore } from '@/stores/user'
import { useOnlineSearchStore } from '@/stores/onlineSearch'
import { clearPrivateCache, sessionCache } from '@/utils/sessionPrivacy'

vi.mock('@/api/auth', () => ({
  login: vi.fn(), getUserProfile: vi.fn(), getUserList: vi.fn(), syncRoleMenus: vi.fn()
}))

const records = [
  ['form', 'cscan_online_search_form'],
  ['onlineImport', 'cscan_online_import_task'],
  ['poc', 'cscan_poc_global_batch_task'],
  ['fingerprint', 'cscan_fingerprint_batch_task'],
  ['dirScan', 'cscan_dirscan_batch_task'],
  ['jsFinder', 'cscan_jsfinder_batch_task']
]

let pinia
function setAccount(id, session) {
  localStorage.setItem('userId', id)
  localStorage.setItem('token', 'fixture-token')
  localStorage.setItem('cscan:login-session', session)
}
function reloadStores() {
  if (pinia) disposePinia(pinia)
  pinia = createPinia()
  setActivePinia(pinia)
}
beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  setAccount('A', 'first')
  reloadStores()
})
afterEach(() => {
  vi.unstubAllGlobals()
  disposePinia(pinia)
  pinia = null
  localStorage.clear()
  sessionStorage.clear()
})

test('升级和刷新移除无归属及已失效记录，保留本次登录与无关偏好', async () => {
  localStorage.setItem('locale', 'zh-CN')
  sessionStorage.setItem('elsewhere', 'other')
  for (const [name, key] of records) {
    localStorage.setItem(key, 'unowned')
    sessionCache(name).set('A-only')
  }
  setAccount('B', 'second')
  sessionCache('onlineImport').set('B-only')
  vi.resetModules()
  const fresh = await import('@/utils/sessionPrivacy')
  for (const [, key] of records) expect(localStorage.getItem(key)).toBeNull()
  expect(localStorage.getItem('locale')).toBe('zh-CN')
  expect(sessionStorage.getItem('elsewhere')).toBe('other')
  expect(sessionStorage.length).toBe(2)
  expect(fresh.sessionCache('onlineImport').get()).toBe('B-only')
})

test.each(records)('%s 仅随当前登录刷新，跨标签换号后旧页面读写和清理立即失效', name => {
  const first = sessionCache(name)
  first.set('A-only')
  expect(sessionCache(name).get()).toBe('A-only')
  expect(sessionStorage.key(0)).not.toContain('fixture-token')
  setAccount('B', 'first')
  const second = sessionCache(name)
  expect(second.get()).toBeNull()
  second.set('B-only')
  expect(first.get()).toBeNull()
  first.set('late')
  first.remove()
  expect(second.get()).toBe('B-only')
  setAccount('B', 'second')
  expect(sessionCache(name).get()).toBeNull()
  expect(second.isCurrent()).toBe(false)
})

test('退出立即清除内存和标签页缓存，换号后只保留新表单，不保存结果', async () => {
  const user = useUserStore()
  const state = useOnlineSearchStore()
  const old = sessionCache('onlineImport')
  old.set('A-only')
  state.saveState({ ...state.searchForm, query: 'first value' }, [{ id: 'private-row' }], 1)
  await nextTick()
  expect(sessionCache('form').get()).toContain('first value')
  expect(sessionCache('form').get()).not.toContain('private-row')
  state.searchForm.query = 'queued change'
  user.logout()
  expect(state.searchForm.query).toBe('')
  expect(state.tableData).toEqual([])
  expect(state.total).toBe(0)
  expect(sessionStorage.length).toBe(0)
  await nextTick()
  expect(sessionStorage.length).toBe(0)

  login.mockResolvedValueOnce({ code: 0, userId: 'B', username: 'other', role: 'member', token: 'fixture-b' })
  getUserProfile.mockResolvedValueOnce({ code: 0, id: 'B', role: 'member', status: 'enable' })
  await user.login({})
  state.searchForm.query = 'second value'
  await nextTick()
  expect(old.isCurrent()).toBe(false)
  old.set('late')
  expect(sessionCache('onlineImport').get()).toBeNull()
  reloadStores()
  expect(useOnlineSearchStore().searchForm.query).toBe('second value')
  expect(useOnlineSearchStore().tableData).toEqual([])
})

test('同一个账号与令牌重复登录也会隔离，另一标签换号时保留新的身份', async () => {
  const user = useUserStore()
  const state = useOnlineSearchStore()
  const old = sessionCache('poc')
  old.set('A-only')
  state.searchForm.query = 'previous'
  login.mockResolvedValueOnce({ code: 0, userId: 'A', username: 'same', role: 'member', token: 'fixture-token' })
  getUserProfile.mockResolvedValueOnce({ code: 0, id: 'A', role: 'member', status: 'enable' })
  await user.login({})
  expect(old.isCurrent()).toBe(false)
  expect(state.searchForm.query).toBe('')
  expect(sessionStorage.length).toBe(0)
  state.searchForm.query = 'latest'
  await nextTick()
  setAccount('B', 'new-tab')
  user.forgetSession()
  await nextTick()
  expect(state.searchForm.query).toBe('')
  expect(sessionStorage.length).toBe(0)
  expect(localStorage.getItem('userId')).toBe('B')
  expect(localStorage.getItem('cscan:login-session')).toBe('new-tab')
})

test('缺少登录标识、不可用存储和无效 JSON 均不会回退到公共缓存', () => {
  const cache = sessionCache('form')
  cache.set('{')
  expect(useOnlineSearchStore().searchForm.query).toBe('')
  expect(cache.get()).toBeNull()
  localStorage.removeItem('cscan:login-session')
  sessionCache('form').set('no-owner')
  expect(sessionStorage.length).toBe(0)
  setAccount('A', 'first')
  const fail = () => { throw new Error('disabled') }
  vi.stubGlobal('sessionStorage', { getItem: fail, setItem: fail, removeItem: fail })
  cache.set('unavailable')
  expect(cache.get()).toBeNull()
  cache.remove()
  clearPrivateCache()
  expect(cache.isCurrent()).toBe(false)
  expect(localStorage.getItem('cscan_online_search_form')).toBeNull()
})

// The previous tab may still hold an admin menu until its storage event runs.
test.each(['切换账号', '同账号重新登录', '另一标签退出'])('管理页入口在%s时立即停止使用旧菜单', async kind => {
  const path = '/organization'
  const snapshot = { code: 0, isAdmin: true, menuPaths: [path], allPaths: [path] }
  const user = useUserStore()
  syncRoleMenus.mockResolvedValueOnce(snapshot)
  await user.checkAdminEntry(true)
  expect(user.canAccess(path, true)).toBe(true)
  if (kind === '另一标签退出') localStorage.clear()
  else {
    setAccount(kind === '切换账号' ? 'B' : 'A', 'new-tab')
    localStorage.setItem('isAdmin', '0')
    localStorage.setItem('menuPaths', '[]')
  }
  const other = { ...localStorage }
  const requests = syncRoleMenus.mock.calls.length
  expect(user.isCurrentLogin()).toBe(false)
  expect(user.canAccess(path, true)).toBe(false)
  await user.checkAdminEntry(true)
  expect(user.token).toBe('')
  expect(user.menuPaths).toEqual([])
  expect(user.isAdmin).toBe(false)
  expect(syncRoleMenus.mock.calls).toHaveLength(requests)
  expect({ ...localStorage }).toEqual(other)
})

test('入口等候核验时另一标签重新登录，不带旧身份完成跳转', async () => {
  const path = '/organization'
  const gate = Promise.withResolvers()
  const user = useUserStore()
  syncRoleMenus.mockReturnValueOnce(gate.promise)
  const entering = user.checkAdminEntry(true)
  setAccount('B', 'new-tab')
  const other = { ...localStorage }
  gate.resolve({ code: 0, isAdmin: true, menuPaths: [path], allPaths: [path] })
  await entering
  expect(user.token).toBe('')
  expect(user.canAccess(path, true)).toBe(false)
  expect({ ...localStorage }).toEqual(other)
})
