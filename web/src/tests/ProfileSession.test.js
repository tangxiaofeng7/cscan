import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import { getUserProfile, updateUserProfile } from '@/api/auth'
import Profile from '@/views/Profile.vue'
import { useUserStore } from '@/stores/user'
import { usePageRefresh } from '@/composables/usePageRefresh'

// Keep the real API module, Pinia store, and page. Replace only the transport
// so a response can arrive even after the caller has lost its login.
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))

const profilePath = '/user/profile/get'
const updatePath = '/user/profile/update'
const permissions = '/role/menus/sync'
const managementPath = '/settings-notify'
const management = {
  code: 0, isAdmin: true, allPaths: ['/dashboard', managementPath], menuPaths: [managementPath]
}
const tokenListPath = '/user/token/list'
const scopePath = '/user/token/scopes'
const initial = {
  code: 0, id: 'fixture', role: 'reviewer', status: 'enable', username: '甲',
  email: 'one@example.invalid', phone: '', avatar: 'one.png'
}
const newer = { ...initial, username: '乙', email: 'two@example.invalid', avatar: 'two.png' }
const calls = path => request.post.mock.calls.filter(([url]) => url === path)
let pinia, user, page, reads, menuReads, tokenReads, scopeReads, write

function open(stubs = {}) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  page = shallowMount(Profile, { global: { plugins: [pinia, i18n, ElementPlus], stubs } })
  return page.vm
}
function switchTab() {
  localStorage.setItem('cscan:login-session', 'next-session')
  localStorage.setItem('username', '其他标签')
  localStorage.setItem('avatar', 'other.png')
}
function expectOtherTabIntact() {
  expect(localStorage.getItem('username')).toBe('其他标签')
  expect(localStorage.getItem('avatar')).toBe('other.png')
  expect(localStorage.getItem('cscan:login-session')).toBe('next-session')
}
beforeEach(() => {
  localStorage.clear()
  Object.assign(localStorage, { token: 'fixture', userId: initial.id, role: initial.role, username: '登录名' })
  pinia = createPinia()
  setActivePinia(pinia)
  user = useUserStore()
  reads = []
  menuReads = []
  tokenReads = []
  scopeReads = []
  write = { code: 0 }
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
  vi.spyOn(feedback, 'error').mockImplementation(() => {})
  request.post.mockReset().mockImplementation(async path => {
    if (path === profilePath) return reads.shift() ?? initial
    if (path === updatePath) return write
    if (path === permissions) {
      const next = menuReads.shift()
      if (next instanceof Error) throw next
      return next ?? { code: 0, menuPaths: ['/profile'], allPaths: ['/report'] }
    }
    if (path === tokenListPath) return tokenReads.shift() ?? { code: 0, list: [] }
    if (path === scopePath) return scopeReads.shift() ?? { code: 0, list: [] }
    throw new Error('Unexpected fixture path ' + path)
  })
})
afterEach(() => {
  vi.unstubAllEnvs()
  page?.unmount()
  page = null
  vi.restoreAllMocks()
  localStorage.clear()
  sessionStorage.clear()
})

test.each([
  ['superadmin', false, true, false],
  ['superadmin', true, false, false],
  ['custom', true, true, false],
  ['admin', true, true, true],
  ['superadmin', true, true, true]
])('[D-165] 菜单缓存损坏时，MCP 中心要求本次管理员回执和内置角色 %#', async (role, isAdmin, granted, allowed) => {
  const path = '/settings-mcp'
  Object.assign(localStorage, { role, isAdmin: '1', menuPaths: '{', managedPaths: '{}' })
  setActivePinia(createPinia())
  const session = useUserStore()
  expect(session.isAdmin).toBe(false)
  expect(session.canAccess(path)).toBe(false)
  request.post.mockResolvedValueOnce({ code: 0, isAdmin, menuPaths: granted ? [path] : [], allPaths: [path] })
  await session.checkAdminEntry(true)
  expect(session.canAccess(path)).toBe(allowed)
})

function cachedSession() {
  Object.assign(localStorage, {
    isAdmin: '1', menuPaths: JSON.stringify(management.menuPaths), managedPaths: JSON.stringify(management.allPaths)
  })
  setActivePinia(createPinia())
  return useUserStore()
}

test.each([
  ['网络错误', new Error('offline'), management, true],
  ['业务失败', { code: 500 }, management, true],
  ['内层拒绝', { ...management, data: { code: 403 } }, management, true],
  ['缺少管理员菜单', { ...management, menuPaths: undefined }, management, true],
  ['受管路径不符', { ...management, allPaths: ['/dashboard'] }, management, true],
  ['连续失败', { code: 500 }, { code: 500 }, false]
])('入口菜单%s时不使用旧授权，布局仅补查一次', async (_, first, second, allowed) => {
  const session = cachedSession()
  menuReads.push(first, second)
  await session.checkAdminEntry(true)
  expect(session.canAccess(managementPath, true)).toBe(false)
  expect(calls(permissions)).toHaveLength(1)
  await session.checkAdminEntry(false)
  await session.refreshProfile({ syncPermissions: true })
  expect(calls(profilePath)).toHaveLength(1)
  expect(calls(permissions)).toHaveLength(2)
  expect(session.canAccess(managementPath, true)).toBe(allowed)
  expect(localStorage.getItem('isAdmin')).toBe(allowed ? '1' : '0')
})

test.each([true, false])('临时中断后首次直达重新核验，允许访问 %s', async allowed => {
  const session = cachedSession()
  menuReads.push({ code: 503 }, { code: 500 }, { ...management, isAdmin: allowed, menuPaths: allowed ? [managementPath] : [] })
  await session.checkAdminEntry(true)
  await session.refreshProfile({ syncPermissions: true })
  expect(session.menuUnavailable).toBe(true)
  expect(session.canAccess(managementPath, true)).toBe(false)
  await session.checkAdminEntry(true)
  expect(calls(permissions)).toHaveLength(3)
  expect(session.menuUnavailable).toBe(false)
  expect(session.canAccess(managementPath, true)).toBe(allowed)
})

test('拒绝访问不当作断网，账号变化清除恢复地址', async () => {
  const session = cachedSession()
  menuReads.push({ code: 403 }, new Error('offline'))
  await session.checkAdminEntry(true)
  expect(session.menuUnavailable).toBe(false)
  await session.syncMenus()
  expect(session.menuUnavailable).toBe(true)
  session.recoveryPath = managementPath
  session.forgetSession()
  expect(session.recoveryPath).toBe('')
  expect(session.menuUnavailable).toBe(false)
})

test('稳定的首次授权只复用一次，之后主动刷新仍可撤权', async () => {
  const session = cachedSession()
  const original = session.menuPaths
  menuReads.push(management, { ...management, menuPaths: [], isAdmin: false })
  await session.checkAdminEntry(false)
  await session.checkAdminEntry(true)
  await session.refreshProfile({ syncPermissions: true })
  expect(calls(permissions)).toHaveLength(1)
  expect(session.menuPaths).toBe(original)
  expect(session.canAccess(managementPath, true)).toBe(true)
  await session.refreshProfile({ syncPermissions: true })
  expect(calls(permissions)).toHaveLength(2)
  expect(session.canAccess(managementPath, true)).toBe(false)
})

test('入口与布局并发遇到失败时只发起一次恢复读取', async () => {
  const session = cachedSession()
  const pending = Promise.withResolvers()
  menuReads.push(pending.promise, management)
  const enter = session.checkAdminEntry(true)
  const layout = session.refreshProfile({ syncPermissions: true })
  await flushPromises()
  expect(calls(permissions)).toHaveLength(1)
  pending.resolve({ code: 500 })
  await Promise.all([enter, layout])
  expect(calls(permissions)).toHaveLength(2)
  expect(session.canAccess(managementPath, true)).toBe(true)
})

test.each([true, false])('并发进入与布局核对共用首次菜单请求，明确授权 %s 不补查', async allowed => {
  const session = cachedSession()
  const pending = Promise.withResolvers()
  menuReads.push(pending.promise)
  const enter = session.checkAdminEntry(true)
  const again = session.checkAdminEntry(true)
  const layout = session.refreshProfile({ syncPermissions: true })
  await flushPromises()
  expect(calls(permissions)).toHaveLength(1)
  expect(session.canAccess(managementPath, true)).toBe(false)
  pending.resolve({ ...management, isAdmin: allowed })
  await Promise.all([enter, again, layout])
  expect(calls(permissions)).toHaveLength(1)
  expect(calls(profilePath)).toHaveLength(1)
  expect(session.canAccess(managementPath, true)).toBe(allowed)
})

test.each([
  { ...management, data: { code: 403 } }, { ...management, code: 403 },
  { ...management, allPaths: [null] }, { ...management, menuPaths: [managementPath, 1] },
  { ...management, allPaths: undefined }, { ...management, isAdmin: 'true' }
])('已授权后收到拒绝或损坏的菜单回执，清除旧授权 %#', async invalid => {
  menuReads.push(management, invalid)
  await user.checkAdminEntry(true)
  expect(user.canAccess(managementPath, true)).toBe(true)
  await user.syncMenus()
  expect(user.isAdmin).toBe(false)
  expect(user.canAccess(managementPath, true)).toBe(false)
  expect(user.menuPaths).toEqual([])
  expect(localStorage.getItem('isAdmin')).toBe('0')
})

test.each(['同账号重登', '角色变化', '账号变化'])('%s后不复用旧菜单请求，旧回执也不能清除新请求', async kind => {
  const old = Promise.withResolvers()
  const latest = Promise.withResolvers()
  menuReads.push(old.promise, latest.promise)
  const first = user.checkAdminEntry(true)
  if (kind === '同账号重登') user.loginRevision++
  else if (kind === '账号变化') user.userId = 'other'
  else user.role = 'other'
  const next = user.checkAdminEntry(true)
  old.resolve(management)
  await first
  expect(user.isAdmin).toBe(false)
  const joined = user.checkAdminEntry(true)
  expect(calls(permissions)).toHaveLength(2)
  latest.resolve({ ...management, menuPaths: ['/dashboard'], isAdmin: false })
  await Promise.all([next, joined])
  expect(user.menuPaths).toEqual(['/dashboard'])
  expect(user.canAccess(managementPath, true)).toBe(false)
})

test('其他标签接管后旧管理员回执不回写新会话的菜单与角色标记', async () => {
  const pending = Promise.withResolvers()
  menuReads.push(pending.promise)
  const first = user.checkAdminEntry(true)
  switchTab()
  Object.assign(localStorage, { menuPaths: '["/dashboard"]', isAdmin: '0' })
  pending.resolve(management)
  await first
  expect(user.isAdmin).toBe(false)
  expect(localStorage.getItem('isAdmin')).toBe('0')
  expect(localStorage.getItem('menuPaths')).toBe('["/dashboard"]')
  expectOtherTabIntact()
})

test('主动重读新结果优先于较早的入口授权', async () => {
  const old = Promise.withResolvers()
  menuReads.push(old.promise, { ...management, menuPaths: [], isAdmin: false })
  const first = user.checkAdminEntry(true)
  await user.syncMenus()
  old.resolve(management)
  await first
  expect(calls(permissions)).toHaveLength(2)
  expect(user.canAccess(managementPath, true)).toBe(false)
  expect(user.menuPaths).toEqual([])
})

test.each([true, false])('焦点刷新替换入口核验后旧回执先到，路由等最新授权 %s 再判定', async allowed => {
  const initialCheck = Promise.withResolvers()
  const focusCheck = Promise.withResolvers()
  menuReads.push(initialCheck.promise, focusCheck.promise)
  const decisions = []
  async function enter() {
    await user.checkAdminEntry(true)
    decisions.push(user.canAccess(managementPath, true))
  }
  const first = enter()
  const joined = enter()
  const focus = user.syncMenus()
  initialCheck.resolve({ ...management, isAdmin: !allowed })
  await flushPromises()
  expect(decisions).toEqual([])
  expect(user.canAccess(managementPath, true)).toBe(false)
  focusCheck.resolve({ ...management, isAdmin: allowed })
  await Promise.all([first, joined, focus])
  expect(decisions).toEqual([allowed, allowed])
  await user.refreshProfile({ syncPermissions: true })
  expect(calls(permissions)).toHaveLength(2)
  expect(calls(profilePath)).toHaveLength(1)
})

test('迟到的拒绝不清除最新主动核验，布局复用新结果', async () => {
  const old = Promise.withResolvers()
  menuReads.push(old.promise, management)
  const decisions = []
  const first = user.checkAdminEntry(true).then(() => decisions.push(user.canAccess(managementPath, true)))
  await user.syncMenus()
  await flushPromises()
  expect(decisions).toEqual([true])
  old.resolve({ code: 403 })
  await first
  await flushPromises()
  await user.refreshProfile({ syncPermissions: true })
  expect(calls(permissions)).toHaveLength(2)
  expect(user.canAccess(managementPath, true)).toBe(true)
})

function startLoginWithProfile(read) {
  user.logout()
  request.post.mockResolvedValueOnce({
    code: 0, token: 'new-fixture', userId: initial.id, username: initial.username, role: initial.role
  }).mockImplementationOnce(read)
  return user.login({})
}

test.each([{ code: 401 }, { response: { status: 401 } }])(
  '登录后首次资料过期已由拦截器处理，不再触发登录页的跨标签提醒 %#', async details => {
    const pending = startLoginWithProfile(async () => {
      user.logout()
      feedback.error(zh.error.sessionExpired)
      throw Object.assign(new Error('Unauthorized'), details, { sessionExpiredHandled: true })
    })
    await expect(pending).rejects.toMatchObject({ code: 'SESSION_EXPIRED' })
    expect(calls(profilePath)).toHaveLength(1)
    expect(user.isLoggedIn).toBe(false)
    expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.error.sessionExpired)
  }
)

test('登录后直接进入个人中心只读一次资料，布局仍同步菜单', async () => {
  await startLoginWithProfile(async () => initial)
  const vm = open()
  await user.refreshProfile({ syncPermissions: true })
  await flushPromises()
  expect(calls(permissions)).toHaveLength(1)
  expect(vm.profileForm.username).toBe(initial.username)
  expect(calls(profilePath)).toHaveLength(1)
  reads.push(newer)
  await vm.loadProfile()
  expect(calls(profilePath)).toHaveLength(2)
  expect(vm.profileForm.username).toBe(newer.username)
})

test.each(['先打开其他页面', '资料过期', '重登', '菜单变化', '管理员权限变化', '资料变化'])(
  '%s后打开个人中心，重新读取当前资料', async kind => {
    await startLoginWithProfile(async () => initial)
    if (kind === '先打开其他页面') await user.refreshProfile({ syncPermissions: true })
    if (kind === '资料过期') vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 10000)
    if (kind === '重登') user.loginRevision++
    if (kind === '菜单变化') await user.syncMenus()
    if (kind === '管理员权限变化') user.setAdminFlag(true)
    if (kind === '资料变化') user.setUsername('其他名称')
    reads.push(newer)
    const vm = open()
    await flushPromises()
    expect(calls(profilePath)).toHaveLength(2)
    expect(vm.profileForm.username).toBe(newer.username)
  }
)

test.each(['id', 'role', 'email', 'phone', 'avatar', 'status'])('登录资料缺少 %s 时不作为个人中心编辑基线', async field => {
  await startLoginWithProfile(async () => ({ ...initial, [field]: undefined }))
  reads.push(newer)
  const vm = open()
  await flushPromises()
  expect(calls(profilePath)).toHaveLength(2)
  expect(vm.profileForm.username).toBe(newer.username)
})

test('直接进入个人中心的资料只交接一次，重进时重新读取', async () => {
  await startLoginWithProfile(async () => initial)
  open()
  await flushPromises()
  expect(calls(profilePath)).toHaveLength(1)
  page.unmount()
  reads.push(newer)
  const vm = open()
  await flushPromises()
  expect(calls(profilePath)).toHaveLength(2)
  expect(vm.profileForm.username).toBe(newer.username)
})

test('登录后首次资料读取期间其他标签接管，仍报告登录切换并保留新会话', async () => {
  const pending = startLoginWithProfile(async () => {
    switchTab()
    throw Object.assign(new Error('Login session changed'), { code: 401 })
  })
  await expect(pending).rejects.toMatchObject({ code: 401 })
  expect(calls(profilePath)).toHaveLength(1)
  expect(feedback.error).not.toHaveBeenCalled()
  expectOtherTabIntact()
})

test('后台资料刷新仍吸收已由拦截器处理的会话过期', async () => {
  request.post.mockRejectedValueOnce({ code: 401, sessionExpiredHandled: true })
  await expect(user.refreshProfile()).resolves.toBeUndefined()
  expect(feedback.error).not.toHaveBeenCalled()
})

test('登录返回内层拒绝不创建登录或采用管理员菜单', async () => {
  user.logout()
  request.post.mockResolvedValueOnce({
    ...management, token: 'new-fixture', userId: initial.id, username: initial.username, role: initial.role,
    data: { code: 403 }
  })
  await expect(user.login({})).rejects.toBeDefined()
  expect(user.isLoggedIn).toBe(false)
  expect(user.isAdmin).toBe(false)
  expect(calls(profilePath)).toHaveLength(0)
})

test('不支持的授权模式不会触发组织读取或回退到全部权限', async () => {
  const vm = open()
  await flushPromises()
  vm.activeTab = 'token'
  await flushPromises()
  vm.showCreateTokenDialog()
  vm.tokenForm.scopeMode = 'mcp'
  vm.tokenForm.name = 'legacy'
  vm.tokenFormRef = { validate: async () => true }
  await vm.handleCreateToken()
  expect(calls('/organization/list')).toHaveLength(0)
  expect(calls('/user/token/create')).toHaveLength(0)
  expect(feedback.error).toHaveBeenCalledWith(zh.user.tokenScopeEmpty)
})

async function openAdminTokens() {
  user.role = 'admin'
  user.setAdminFlag(true)
  user.setManagedPaths(['/settings-mcp'])
  user.setMenuPaths(['/settings-mcp'])
  reads.push({ ...initial, role: 'admin' })
  scopeReads.push({ code: 0, groups: [{ value: 'user', actions: ['read'] }, { value: 'mcp', actions: ['read'] }] })
  const vm = open()
  await flushPromises()
  vm.activeTab = 'token'
  await flushPromises()
  vm.showCreateTokenDialog()
  return vm
}

test('有 MCP 权限的管理员也只请求个人令牌，兼容旧服务返回的混合列表', async () => {
  tokenReads.push({ code: 0, list: [
    { id: 'personal', scopes: ['user:read'], mcpOrgIds: [] },
    { id: 'client', scopes: ['mcp:read'], mcpOrgIds: ['unavailable'] },
    { id: 'mixed', scopes: ['*', 'mcp:read'] }
  ] })
  const vm = await openAdminTokens()
  expect(calls(tokenListPath)[0][1]).toEqual({ kind: 'api' })
  expect(vm.tokens.map(row => row.id)).toEqual(['personal'])
  expect(vm.scopeGroups.map(group => group.value)).toEqual(['user'])
  expect(vm.tokenForm).not.toHaveProperty('mcpOrgIds')
  expect(calls('/organization/list')).toHaveLength(0)
})

test('本地验收版可读取个人令牌和权限，不能签发或更改状态', async () => {
  vi.stubEnv('VITE_LOCAL_CONSOLE', '1')
  tokenReads.push({ code: 0, list: [{ id: 'one', status: 'enable' }] })
  const vm = await openAdminTokens()
  expect(vm.tokensReady).toBe(true)
  expect(vm.scopesReady).toBe(true)
  expect(vm.tokenDialogVisible).toBe(false)
  expect(vm.canCreateToken).toBe(false)
  await vm.handleToggleStatus(vm.tokens[0], false)
  expect(calls('/user/token/setStatus')).toHaveLength(0)
})

test.each(['布局先读', '页面先读'])('首屏%s仅一次在途读取，菜单同步一次，结束后可重新读取', async order => {
  const pending = Promise.withResolvers()
  reads.push(pending.promise)
  if (order === '页面先读') open()
  const layout = user.refreshProfile({ syncPermissions: true })
  if (!page) open()
  const avatar = user.refreshAvatar()
  pending.resolve(initial)
  await Promise.all([layout, avatar, flushPromises()])
  expect(calls(profilePath)).toEqual([[profilePath, undefined, { timeout: 6000, silentError: true }]])
  expect(calls(permissions)).toHaveLength(1)
  expect(user.menuPaths).toEqual(['/profile'])
  expect(page.vm.profileForm.username).toBe('甲')
  reads.push(newer)
  await page.vm.loadProfile()
  expect(calls(profilePath)).toHaveLength(2)
  expect(user.username).toBe('乙')
  expect(page.vm.profileForm.username).toBe('乙')
})

test.each(['业务错误', '网络错误'])('首屏共享的%s不会缓存，点击重试重新读取', async kind => {
  const pending = Promise.withResolvers()
  reads.push(pending.promise)
  const vm = open()
  const layout = user.refreshProfile({ syncPermissions: true })
  if (kind === '网络错误') pending.reject(new Error('offline'))
  else pending.resolve({ ...initial, data: { code: 500 } })
  await Promise.all([layout, flushPromises()])
  expect(vm.profileFailed).toBe(true)
  expect(vm.editable).toBe(false)
  expect(user.username).toBe('登录名')
  expect(calls(permissions)).toHaveLength(0)
  expect(calls(profilePath)).toHaveLength(1)
  await vm.loadProfile()
  expect(vm.editable).toBe(true)
  expect(calls(profilePath)).toHaveLength(2)
})

test('保存后必须新读，保存前的后台读取即使最后返回也不能覆盖回读', async () => {
  const vm = open()
  await flushPromises()
  const delayed = Promise.withResolvers()
  reads.push(delayed.promise, newer)
  const previous = user.refreshProfile()
  vm.profileFormRef = { validate: async () => true }
  vm.profileForm.email = newer.email
  await vm.handleSaveProfile()
  expect(calls(updatePath)).toEqual([[updatePath, { email: newer.email }, { silentError: true }]])
  expect(calls(profilePath)).toHaveLength(3)
  expect(vm.profileForm.email).toBe(newer.email)
  delayed.resolve(initial)
  await previous
  expect(user.profile.email).toBe(newer.email)
  expect(user.username).toBe(newer.username)
  expect(localStorage.getItem('avatar')).toBe(newer.avatar)
})

async function saveBeforeFailedRead() {
  const vm = open({ ElCard: { template: '<div><slot /></div>' } })
  await flushPromises()
  vm.profileFormRef = { validate: async () => true }
  vm.profileForm.email = ' ' + newer.email + ' '
  vm.pwdForm.oldPassword = 'old-fixture'
  vm.currentRevealToken = 'private-fixture'
  const pending = Promise.withResolvers()
  reads.push(pending.promise)
  const saving = vm.handleSaveProfile()
  await flushPromises()
  expect(calls(updatePath)).toEqual([[updatePath, { email: newer.email }, { silentError: true }]])
  expect(vm.editable).toBe(false)
  pending.reject(new Error('offline'))
  await saving
  expect(vm.profileFailed).toBe(true)
  expect(vm.editable).toBe(false)
  expect(vm.profileForm.email).toBe(newer.email)
  expect(vm.pwdForm.oldPassword).toBe('')
  expect(vm.currentRevealToken).toBe('')
  expect(user.profile.email).toBe(initial.email)
  expect(JSON.stringify(localStorage)).not.toContain(newer.email)
  expect(JSON.stringify(sessionStorage)).not.toContain(newer.email)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
  return vm
}

test.each(['页面重试', '顶栏刷新'])('已提交资料回读中断后%s只重新核验，确认前保持只读', async kind => {
  const vm = await saveBeforeFailedRead()
  const failed = () => page.getComponent({ name: 'ReadFailure' })
  const retry = kind === '页面重试' ? async () => {
    failed().vm.$emit('retry')
    await flushPromises()
  } : usePageRefresh.mock.lastCall[0]
  expect(failed().props('message')).toBe(zh.readState.unconfirmed)
  reads.push({ code: 0, data: { code: 500 } }, newer)
  await vm.handleSaveProfile()
  await retry()
  expect(vm.editable).toBe(false)
  expect(vm.profileForm.email).toBe(newer.email)
  expect(feedback.success).not.toHaveBeenCalled()
  await retry()
  expect(vm.editable).toBe(true)
  expect(vm.profileForm).toMatchObject({ email: newer.email, username: newer.username })
  expect(user.profile.email).toBe(newer.email)
  expect(feedback.success).toHaveBeenCalledExactlyOnceWith(zh.feedback.profile, 'profile')
  await vm.handleSaveProfile()
  expect(calls(updatePath)).toHaveLength(1)
  expect(calls(profilePath)).toHaveLength(4)
})

test('已提交资料核验结果不一致时以服务器为准，旧值不能变成下次提交的草稿', async () => {
  const vm = await saveBeforeFailedRead()
  const concurrent = { ...newer, email: 'other@example.invalid' }
  reads.push(concurrent)
  await vm.loadProfile()
  expect(vm.profileForm.email).toBe(concurrent.email)
  expect(user.profile.email).toBe(concurrent.email)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.common.saveFailed, 'profile')
  vm.profileForm.phone = '1234567'
  reads.push({ ...concurrent, phone: vm.profileForm.phone })
  await vm.handleSaveProfile()
  expect(calls(updatePath).map(([, data]) => data)).toEqual([{ email: newer.email }, { phone: '1234567' }])
})

test.each(['重登', '其他标签接管', '身份变化', '无权访问', '账号不存在', '会话过期', '页面销毁'])(
  '已提交资料核验中%s，清空未确认内容且不向新身份报成功', async kind => {
    const vm = await saveBeforeFailedRead()
    const check = Promise.withResolvers()
    reads.push(check.promise)
    const retry = vm.loadProfile()
    if (kind === '重登') user.loginRevision++
    if (kind === '其他标签接管') switchTab()
    if (kind === '页面销毁') {
      page.unmount()
      page = null
    }
    const response = {
      '身份变化': { ...newer, id: 'different' }, '无权访问': { code: 403 },
      '账号不存在': { code: 404 }, '会话过期': { code: 401 }
    }
    check.resolve(response[kind] ?? newer)
    await retry
    expect(vm.profileForm.email).toBe('')
    expect(vm.editable).toBe(false)
    expect(calls(updatePath)).toHaveLength(1)
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.error).not.toHaveBeenCalled()
    if (kind === '其他标签接管') expectOtherTabIntact()
  })

test('已提交资料只按最后一次有效回读核验，过期失败不能重新锁定表单', async () => {
  const vm = await saveBeforeFailedRead()
  const delayed = Promise.withResolvers()
  reads.push(delayed.promise, newer)
  const stale = vm.loadProfile()
  await vm.loadProfile()
  delayed.resolve({ code: 403 })
  await stale
  expect(vm.editable).toBe(true)
  expect(vm.profileForm.email).toBe(newer.email)
  expect(feedback.success).toHaveBeenCalledOnce()
  expect(calls(updatePath)).toHaveLength(1)
})

test('标签切换后旧资料不能回填或覆盖本地新身份', async () => {
  const pending = Promise.withResolvers()
  reads.push(pending.promise)
  const vm = open()
  switchTab()
  pending.resolve(initial)
  await flushPromises()
  expectOtherTabIntact()
  expect(vm.profileForm.username).toBe('')
  expect(vm.editable).toBe(false)
  await vm.loadProfile()
  await user.refreshProfile()
  expect(calls(profilePath)).toHaveLength(1)
})

test.each(['其他标签登录', '同页重登', '刷新表单', '页面销毁'])('保存校验期间%s不得提交旧资料', async kind => {
  const vm = open()
  await flushPromises()
  const check = Promise.withResolvers()
  vm.profileFormRef = { validate: () => check.promise }
  vm.profileForm.email = newer.email
  const saving = vm.handleSaveProfile()
  if (kind === '其他标签登录') switchTab()
  if (kind === '同页重登') user.loginRevision++
  if (kind === '刷新表单') {
    reads.push(newer)
    await vm.loadProfile()
    vm.profileForm.email = 'replacement@example.invalid'
  }
  if (kind === '页面销毁') {
    page.unmount()
    page = null
  }
  check.resolve(true)
  await saving
  expect(calls(updatePath)).toHaveLength(0)
  if (kind === '其他标签登录') expectOtherTabIntact()
})

test('等待保存回执期间切换登录，不代新身份再次读取或显示成功', async () => {
  const vm = open()
  await flushPromises()
  const pending = Promise.withResolvers()
  write = pending.promise
  vm.profileFormRef = { validate: async () => true }
  vm.profileForm.email = newer.email
  const saving = vm.handleSaveProfile()
  await flushPromises()
  expect(calls(updatePath)).toHaveLength(1)
  switchTab()
  pending.resolve({ code: 0 })
  await saving
  expect(calls(profilePath)).toHaveLength(1)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
  expectOtherTabIntact()
})

test('同账号重登不合并旧请求，旧回执不能注销新登录或清除新请求', async () => {
  const old = Promise.withResolvers()
  const next = Promise.withResolvers()
  reads.push(old.promise, next.promise)
  const before = user.refreshProfile({ syncPermissions: true })
  user.loginRevision++
  const after = user.refreshAvatar()
  expect(calls(profilePath)).toHaveLength(2)
  old.resolve({ code: 404 })
  await before
  expect(user.isCurrentLogin()).toBe(true)
  const layout = user.refreshProfile({ syncPermissions: true })
  next.resolve(newer)
  await Promise.all([after, layout])
  expect(calls(profilePath)).toHaveLength(2)
  expect(calls(permissions)).toHaveLength(1)
  expect(user.username).toBe(newer.username)
})

test.each(['当前页面', '已离开', '已离开后重新登录', '已离开后其他标签接管', '已离开后角色变化', '已离开后保存失败'])(
  '本人改密回执只退出发起时的登录，%s', async phase => {
    const vm = open()
    await flushPromises()
    vm.pwdFormRef = { validate: async () => true }
    Object.assign(vm.pwdForm, { oldPassword: 'old', newPassword: 'Fixture123', confirmPassword: 'Fixture123' })
    const gate = Promise.withResolvers()
    request.post.mockReturnValueOnce(gate.promise)
    const saving = vm.handleChangePassword()
    await flushPromises()
    expect(calls('/user/password/change')).toHaveLength(1)
    if (phase !== '当前页面') {
      page.unmount()
      page = null
    }
    if (phase === '已离开后重新登录') user.loginRevision++
    if (phase === '已离开后其他标签接管') switchTab()
    if (phase === '已离开后角色变化') user.role = 'other'
    gate.resolve(phase === '已离开后保存失败' ? { code: 0, data: { code: 403 } } : { code: 0 })
    await saving
    const shouldLogout = phase === '当前页面' || phase === '已离开'
    expect(user.isLoggedIn).toBe(!shouldLogout)
    expect(localStorage.getItem('token')).toBe(shouldLogout ? null : 'fixture')
    expect(feedback.success).toHaveBeenCalledTimes(phase === '当前页面' ? 1 : 0)
    expect(feedback.error).not.toHaveBeenCalled()
    if (phase === '已离开后其他标签接管') expectOtherTabIntact()
  }
)

test('个人信息和改密页签不预读令牌，隐藏时刷新后再次打开才更新', async () => {
  const vm = open()
  await flushPromises()
  const refresh = usePageRefresh.mock.lastCall[0]
  expect(request.post.mock.calls.map(([path]) => path)).toEqual([profilePath])
  vm.activeTab = 'password'
  await refresh()
  expect(calls(profilePath)).toHaveLength(2)
  expect(calls(tokenListPath)).toHaveLength(0)
  expect(calls(scopePath)).toHaveLength(0)
  vm.activeTab = 'token'
  await flushPromises()
  expect(calls(tokenListPath)).toHaveLength(1)
  expect(calls(scopePath)).toHaveLength(1)
  vm.activeTab = 'info'
  await refresh()
  expect(calls(tokenListPath)).toHaveLength(1)
  expect(calls(scopePath)).toHaveLength(1)
  vm.activeTab = 'token'
  await flushPromises()
  expect(calls(tokenListPath)).toHaveLength(2)
  expect(calls(scopePath)).toHaveLength(2)
})

test('切换页签及选择自定义范围共用在途读取，失败后重试，完成后刷新重新读取', async () => {
  const pending = Promise.withResolvers()
  const groups = [{ value: 'group', label: '示例', actions: ['read'] }]
  scopeReads.push(pending.promise, { code: 0, groups }, { code: 0, groups: [] })
  const vm = open()
  await flushPromises()
  vm.activeTab = 'token'
  await flushPromises()
  vm.activeTab = 'info'
  await flushPromises()
  vm.activeTab = 'token'
  vm.showCreateTokenDialog()
  vm.tokenForm.scopeMode = 'custom'
  await flushPromises()
  expect(calls(scopePath)).toHaveLength(1)
  pending.reject(new Error('offline'))
  await flushPromises()
  expect(vm.scopeGroups).toEqual([])
  vm.tokenForm.scopeMode = 'all'
  await flushPromises()
  vm.tokenForm.scopeMode = 'custom'
  await flushPromises()
  expect(calls(scopePath)).toHaveLength(2)
  expect(vm.scopeGroups).toEqual(groups)
  vm.tokenDialogVisible = false
  await usePageRefresh.mock.lastCall[0]()
  expect(calls(scopePath)).toHaveLength(3)
  expect(vm.scopeGroups).toEqual([])
})

test('等资料身份确认后读取，隐藏期间刷新使旧范围结果失效且不干扰新请求', async () => {
  const profile = Promise.withResolvers()
  const previous = Promise.withResolvers()
  const latest = Promise.withResolvers()
  reads.push(profile.promise)
  scopeReads.push(previous.promise, latest.promise)
  const vm = open()
  vm.activeTab = 'token'
  await flushPromises()
  expect(calls(tokenListPath)).toHaveLength(0)
  expect(calls(scopePath)).toHaveLength(0)
  profile.resolve(initial)
  await flushPromises()
  expect(calls(tokenListPath)).toHaveLength(1)
  expect(calls(scopePath)).toHaveLength(1)
  vm.activeTab = 'info'
  await usePageRefresh.mock.lastCall[0]()
  vm.activeTab = 'token'
  await flushPromises()
  expect(calls(scopePath)).toHaveLength(2)
  previous.resolve({ code: 0, groups: [{ value: 'old' }] })
  await flushPromises()
  expect(vm.scopeGroups).toEqual([])
  vm.showCreateTokenDialog()
  vm.tokenForm.scopeMode = 'custom'
  await flushPromises()
  expect(calls(scopePath)).toHaveLength(2)
  latest.resolve({ code: 0, groups: [{ value: 'fresh' }] })
  await flushPromises()
  expect(vm.scopeGroups).toEqual([{ value: 'fresh' }])
})

test.each(['同账号重登', '其他标签登录', '角色切换', '权限撤销', '资料身份不符', '账号停用', '页面销毁'])(
  '%s后清除已读权限，迟到的范围和列表不得回填', async kind => {
    const oldList = { code: 0, list: [{ id: 'private' }] }
    const oldScopes = { code: 0, groups: [{ value: 'group' }], list: ['group:read'], actions: ['read'] }
    const list = Promise.withResolvers()
    const scopes = Promise.withResolvers()
    tokenReads.push(oldList, list.promise)
    scopeReads.push(oldScopes, scopes.promise)
    const vm = open()
    await flushPromises()
    vm.activeTab = 'token'
    await flushPromises()
    expect(vm.tokens).toEqual(oldList.list)
    expect(vm.scopeGroups).toEqual(oldScopes.groups)
    vm.showCreateTokenDialog()
    vm.tokenForm.scopes = ['group:read']
    if (kind === '权限撤销') reads.push({ code: 403 })
    if (kind === '资料身份不符') reads.push({ ...initial, id: 'other' })
    if (kind === '账号停用') reads.push({ ...initial, status: 'disable' })
    // 资料拒绝或身份不符时，迟到请求必须来自此前仍有权读取的阶段。
    const stale = ['权限撤销', '资料身份不符', '账号停用'].includes(kind)
      ? Promise.all([vm.loadTokens(), vm.loadScopes()]) : undefined
    const refresh = usePageRefresh.mock.lastCall[0]()
    await flushPromises()
    expect(calls(tokenListPath)).toHaveLength(2)
    expect(calls(scopePath)).toHaveLength(2)
    if (kind === '同账号重登') user.loginRevision++
    if (kind === '其他标签登录') switchTab()
    if (kind === '角色切换') user.role = 'other'
    if (kind === '页面销毁') { page.unmount(); page = null }
    scopes.resolve(oldScopes)
    await flushPromises()
    expect(vm.scopeGroups).toEqual([])
    expect(vm.scopesReady).toBe(false)
    expect(vm.selectedScopes('read')).toEqual([])
    expect(vm.tokenForm.scopes).toEqual([])
    expect(vm.tokenDialogVisible).toBe(false)
    list.resolve(oldList)
    await Promise.all([refresh, stale])
    expect(vm.tokens).toEqual([])
    if (kind === '其他标签登录') expectOtherTabIntact()
  }
)

test.each([
  ['拒绝资料', { code: 403 }],
  ['嵌套拒绝', { ...initial, data: { code: 403 } }],
  ['身份不符', { ...initial, id: 'other' }],
  ['角色不符', { ...initial, role: 'other' }],
  ['账号停用', { ...initial, status: 'disable' }],
  ['审核中', { ...initial, status: 'pending' }],
  ['临时故障', { code: 503 }]
])('令牌页刷新遇到%s，等待和失败期间都不能按上次授权读取', async (_, response) => {
  const vm = open()
  vm.activeTab = 'token'
  await flushPromises()
  expect(vm.canCreateToken).toBe(true)
  const profile = Promise.withResolvers()
  reads.push(profile.promise)
  const refresh = usePageRefresh.mock.lastCall[0]()
  await flushPromises()
  expect(vm.canCreateToken).toBe(false)
  expect.soft(calls(tokenListPath)).toHaveLength(1)
  expect.soft(calls(scopePath)).toHaveLength(1)
  profile.resolve(response)
  await refresh
  await flushPromises()
  expect(vm.canCreateToken).toBe(false)
  expect(calls(tokenListPath)).toHaveLength(1)
  expect(calls(scopePath)).toHaveLength(1)
})

test.each([['info', 'token'], ['token', 'info'], ['token', 'token']])(
  '资料刷新中从 %s 切到 %s，确认身份后只按最终页签读取一次', async (before, after) => {
    const vm = open()
    vm.activeTab = before
    await flushPromises()
    request.post.mockClear()
    const profile = Promise.withResolvers()
    reads.push(profile.promise)
    const refresh = usePageRefresh.mock.lastCall[0]()
    vm.activeTab = 'info'
    await flushPromises()
    vm.activeTab = 'token'
    await flushPromises()
    vm.activeTab = after
    await flushPromises()
    expect.soft(request.post.mock.calls.map(([path]) => path)).toEqual([profilePath])
    profile.resolve(newer)
    await refresh
    await flushPromises()
    const expected = after === 'token' ? 1 : 0
    expect(calls(tokenListPath)).toHaveLength(expected)
    expect(calls(scopePath)).toHaveLength(expected)
    expect(vm.profileForm.username).toBe(newer.username)
    if (after === 'info') {
      vm.activeTab = 'token'
      await flushPromises()
      expect(calls(tokenListPath)).toHaveLength(1)
      expect(calls(scopePath)).toHaveLength(1)
    }
    expect(vm.canCreateToken).toBe(true)
  }
)

test('令牌页连续刷新不复用上轮在途读取，最后一次确认后等两项都完成', async () => {
  const previousList = Promise.withResolvers()
  const previousScopes = Promise.withResolvers()
  const list = Promise.withResolvers()
  const scopes = Promise.withResolvers()
  tokenReads.push(previousList.promise, list.promise)
  scopeReads.push(previousScopes.promise, scopes.promise)
  const vm = open()
  vm.activeTab = 'token'
  await flushPromises()
  expect(calls(tokenListPath)).toHaveLength(1)
  expect(calls(scopePath)).toHaveLength(1)
  const first = Promise.withResolvers()
  const second = Promise.withResolvers()
  reads.push(first.promise, second.promise)
  const refresh = usePageRefresh.mock.lastCall[0]
  const stale = refresh()
  const done = vi.fn()
  const latest = refresh().then(done)
  first.resolve(initial)
  previousList.resolve({ code: 0, list: [{ id: 'stale' }] })
  previousScopes.resolve({ code: 0, groups: [{ value: 'stale' }] })
  await flushPromises()
  expect(calls(profilePath)).toHaveLength(3)
  expect(calls(tokenListPath)).toHaveLength(1)
  expect(calls(scopePath)).toHaveLength(1)
  expect(vm.tokens).toEqual([])
  expect(vm.scopeGroups).toEqual([])
  second.resolve(newer)
  await flushPromises()
  expect(calls(tokenListPath)).toHaveLength(2)
  expect(calls(scopePath)).toHaveLength(2)
  list.resolve({ code: 0, list: [{ id: 'current' }] })
  await flushPromises()
  expect(done).not.toHaveBeenCalled()
  expect(vm.canCreateToken).toBe(false)
  scopes.resolve({ code: 0, groups: [{ value: 'current' }] })
  await Promise.all([stale, latest])
  expect(done).toHaveBeenCalledOnce()
  expect(vm.tokens).toEqual([{ id: 'current' }])
  expect(vm.scopeGroups).toEqual([{ value: 'current' }])
  expect(vm.canCreateToken).toBe(true)
})

test('全局刷新保留所选页签，重新请求资料、令牌和可用范围', async () => {
  reads.push(initial, newer)
  const vm = open()
  await flushPromises()
  vm.activeTab = 'token'
  vm.profileForm.phone = '未保存'
  request.post.mockClear()
  await usePageRefresh.mock.lastCall[0]()
  expect(vm.activeTab).toBe('token')
  expect(vm.profileForm.username).toBe(newer.username)
  expect(vm.profileForm.phone).toBe('未保存')
  expect(user.profile.phone).toBe(newer.phone)
  expect(request.post.mock.calls.map(([path]) => path).sort()).toEqual([profilePath, '/user/token/list', '/user/token/scopes'])
})

test.each(['页面重试', '顶栏刷新'])('刷新出错后%s只合并未保存的个人资料，写入仍按最新基线', async retry => {
  const vm = open()
  await flushPromises()
  vm.activeTab = 'token'
  const phone = '13800138000'
  vm.profileForm.phone = phone
  const refresh = usePageRefresh.mock.lastCall[0]
  reads.push({ code: 500 }, newer, { ...newer, phone })
  await refresh()
  expect(vm.profileFailed).toBe(true)
  expect(vm.editable).toBe(false)
  expect(vm.profileForm.phone).toBe(phone)
  vm.profileFormRef = { validate: async () => true }
  await vm.handleSaveProfile()
  expect(calls(updatePath)).toHaveLength(0)
  if (retry === '页面重试') await vm.loadProfile()
  else await refresh()
  expect(vm.profileForm).toMatchObject({ username: newer.username, email: newer.email, phone })
  expect(user.profile.phone).toBe('')
  await vm.handleSaveProfile()
  expect(calls(updatePath)).toEqual([[updatePath, { phone }, { silentError: true }]])
})

test.each(['个人信息', '授权列表'])('资料重读失败时保留联系方式并清除私密草稿，%s切换不再读取可选项', async source => {
  const vm = open()
  await flushPromises()
  vm.profileForm.phone = '13800138000'
  Object.assign(vm.pwdForm, { oldPassword: 'fixture-old', newPassword: 'fixture-new', confirmPassword: 'fixture-new' })
  if (source === '授权列表') {
    vm.activeTab = 'token'
    await flushPromises()
    vm.tokenRevealVisible = true
    vm.currentRevealToken = 'fixture-only'
  }
  reads.push({ code: 500 })
  await usePageRefresh.mock.lastCall[0]()
  await flushPromises()
  expect(vm.profileFailed).toBe(true)
  expect(vm.profileForm.phone).toBe('13800138000')
  expect.soft(Object.values(vm.pwdForm).every(value => !value)).toBe(true)
  expect.soft(vm.tokenRevealVisible).toBe(false)
  expect.soft(!vm.currentRevealToken).toBe(true)
  const listReads = calls(tokenListPath).length
  const scopes = calls(scopePath).length
  vm.activeTab = 'info'
  await flushPromises()
  vm.activeTab = 'token'
  await flushPromises()
  expect.soft(calls(tokenListPath)).toHaveLength(listReads)
  expect.soft(calls(scopePath)).toHaveLength(scopes)
  const gate = Promise.withResolvers()
  reads.push(gate.promise)
  const retry = vm.loadProfile()
  await flushPromises()
  expect.soft(calls(tokenListPath)).toHaveLength(listReads)
  expect.soft(calls(scopePath)).toHaveLength(scopes)
  gate.resolve(newer)
  await retry
  await flushPromises()
  expect(vm.profileForm).toMatchObject({ username: newer.username, phone: '13800138000' })
  expect.soft(calls(tokenListPath)).toHaveLength(listReads + 1)
  expect.soft(calls(scopePath)).toHaveLength(scopes + 1)
})

test('个人资料仅规范化有改动的字段，支持显式清除联系方式', async () => {
  reads.push({ ...initial, phone: '1234567' }, { ...newer, email: '', phone: '' })
  const vm = open()
  await flushPromises()
  vm.profileFormRef = { validate: async () => true }
  Object.assign(vm.profileForm, { username: ' 乙　', email: '  ', phone: '' })
  await vm.handleSaveProfile()
  expect(calls(updatePath)).toEqual([[updatePath, { username: '乙', email: '', phone: '' }, { silentError: true }]])
  expect(feedback.success).toHaveBeenCalledOnce()
})

test('资料和密码校验按字符数、数字数和 UTF-8 字节数分别判断', async () => {
  const vm = open()
  await flushPromises()
  function validate(field, value) {
    const rules = vm.profileRules[field] ?? vm.pwdRules[field]
    const done = vi.fn()
    rules.find(item => item.validator).validator({}, value, done)
    expect(done).toHaveBeenCalledOnce()
    return done.mock.calls[0][0]
  }
  expect(validate('username', '　 ')).toBeInstanceOf(Error)
  expect(validate('username', ' 乙 ')).toBeUndefined()
  for (const value of ['', ' ', '+86 (010) 1234-5678', '1234567', '123456789012345', '1'.repeat(15) + '-'.repeat(17)]) {
    expect(validate('phone', value)).toBeUndefined()
  }
  for (const value of ['123456', '1234567890123456', '1+2345678', '1234567a', '1'.repeat(15) + '-'.repeat(18)]) {
    expect(validate('phone', value)).toBeInstanceOf(Error)
  }
  const boundary = '甲'.repeat(80) + '@a.example.com'
  expect(new TextEncoder().encode(boundary).length).toBe(254)
  for (const value of ['', ' ', ' person+tag@example.org ', boundary]) expect(validate('email', value)).toBeUndefined()
  for (const value of ['not-an-email', 'a@@b', 'a..b@example.org', 'a <a@b>', 'b' + boundary]) {
    expect(validate('email', value)).toBeInstanceOf(Error)
  }
  expect(validate('newPassword', 'Ab1' + '😀'.repeat(4))).toBeInstanceOf(Error)
  expect(validate('newPassword', 'Ab1' + '😀'.repeat(5))).toBeUndefined()
  expect(validate('newPassword', 'Ab1' + '界'.repeat(23))).toBeUndefined()
  expect(validate('newPassword', 'Ab1' + '界'.repeat(23) + 'a')).toBeInstanceOf(Error)
})

test.each(['身份切换', '权限变化', '不同用户'])('刷新失败后%s清空资料草稿', async kind => {
  const vm = open()
  await flushPromises()
  vm.profileForm.phone = '草稿'
  const refresh = usePageRefresh.mock.lastCall[0]
  reads.push({ code: 500 }, kind === '权限变化' ? { code: 403 } : { ...newer, id: 'two' })
  await refresh()
  if (kind === '身份切换') user.loginRevision++
  await refresh()
  expect(vm.editable).toBe(false)
  expect(vm.profileForm.phone).toBe('')
})

test.each(['旧成功', '旧失败'])('手动重读优先于首次加载，%s不能取消新结果', async kind => {
  const old = Promise.withResolvers()
  reads.push(old.promise, newer)
  const vm = open()
  await vm.loadProfile()
  expect(calls(profilePath)).toHaveLength(2)
  if (kind === '旧成功') old.resolve(initial)
  else old.reject(new Error('offline'))
  await flushPromises()
  expect(vm.editable).toBe(true)
  expect(vm.profileForm.username).toBe(newer.username)
  expect(user.profile.email).toBe(newer.email)
  expect(localStorage.getItem('avatar')).toBe(newer.avatar)
})

test('另一个标签接管后，直接更新显示字段也不会写坏新身份', async () => {
  await user.refreshProfile()
  switchTab()
  user.setUsername('迟到的显示名')
  user.setAvatar('late.png')
  user.setProfile({ email: 'late@example.invalid' })
  expect(user.username).toBe(initial.username)
  expect(user.profile.email).toBe(initial.email)
  expectOtherTabIntact()
})

test('校验等待期间重复点击和表单变化均不得提交未经校验的内容', async () => {
  const vm = open()
  await flushPromises()
  const pending = Promise.withResolvers()
  const validate = vi.fn(() => pending.promise)
  vm.profileFormRef = { validate }
  vm.profileForm.email = newer.email
  const saving = vm.handleSaveProfile()
  await vm.handleSaveProfile()
  vm.profileForm.email = 'unchecked@example.invalid'
  pending.resolve(true)
  await saving
  expect(validate).toHaveBeenCalledOnce()
  expect(calls(updatePath)).toHaveLength(0)
  expect(vm.profileSaving).toBe(false)
})

test('并发等待的网络错误均正常结束且不改变旧账号', async () => {
  const pending = Promise.withResolvers()
  reads.push(pending.promise)
  const layout = user.refreshProfile({ syncPermissions: true })
  const avatar = user.refreshAvatar()
  pending.reject(new Error('offline'))
  await Promise.all([layout, avatar])
  expect(calls(profilePath)).toHaveLength(1)
  expect(calls(permissions)).toHaveLength(0)
  expect(user.username).toBe('登录名')
  expect(user.isCurrentLogin()).toBe(true)
})

test('旧会话的在途资料及后续请求仍以 401 拒绝，不重新使用旧请求或发送修改', async () => {
  const pending = Promise.withResolvers()
  reads.push(pending.promise)
  const old = getUserProfile()
  switchTab()
  await expect(getUserProfile()).rejects.toMatchObject({ code: 401 })
  await expect(updateUserProfile({ email: newer.email })).rejects.toMatchObject({ code: 401 })
  pending.resolve(initial)
  await expect(old).rejects.toMatchObject({ code: 401 })
  expect(calls(profilePath)).toHaveLength(1)
  expect(calls(updatePath)).toHaveLength(0)
  expectOtherTabIntact()
})

test('缺失资料的成功回执不能清空上次有效的显示资料或打开编辑', async () => {
  await user.refreshProfile()
  reads.push({ code: 0 })
  const vm = open()
  await user.refreshProfile()
  await flushPromises()
  expect(vm.profileFailed).toBe(true)
  expect(vm.editable).toBe(false)
  expect(user.profile.email).toBe(initial.email)
  expect(user.avatar).toBe(initial.avatar)
  expect(user.username).toBe(initial.username)
})

test.each(['列表', '范围'])('其他标签接管后 %s 的迟到拒绝不能保留旧身份的数据或提示', async kind => {
  tokenReads.push({ code: 0, list: [{ id: 'sample' }] })
  scopeReads.push({ code: 0, groups: [{ value: 'sample', actions: ['read'] }] })
  const vm = open()
  vm.activeTab = 'token'
  await flushPromises()
  vm.showCreateTokenDialog()
  expect(vm.tokenDialogVisible).toBe(true)
  vm.tokenForm.name = 'draft'
  const gate = Promise.withResolvers()
  request.post.mockReturnValueOnce(gate.promise)
  const pending = kind === '列表' ? vm.loadTokens() : vm.loadScopes()
  switchTab()
  gate.reject({ response: { status: 403 } })
  await pending
  expect(vm.tokens).toEqual([])
  expect(vm.scopeGroups).toEqual([])
  expect(vm.tokenDialogVisible).toBe(false)
  expect(vm.tokenForm.name).toBe('')
  expect(vm.profileForm.username).toBe('')
  expect(feedback.error).not.toHaveBeenCalled()
  expectOtherTabIntact()
})

test('专属组织权限撤回时保留当前普通个人令牌操作', async () => {
  const vm = await openAdminTokens()
  vm.tokenFormRef = { validate: async () => true }
  vm.tokenForm.name = 'example'
  const delayed = Promise.withResolvers()
  request.post.mockReturnValueOnce(delayed.promise)
  const saving = vm.handleCreateToken()
  await flushPromises()
  expect(calls('/user/token/create')[0][1].scopes).toEqual(['user:read'])
  expect(calls('/user/token/create')[0][1]).not.toHaveProperty('mcpOrgIds')
  user.setMenuPaths([])
  delayed.resolve({ code: 0, token: 'fixture-only' })
  await saving
  expect(vm.tokenRevealVisible).toBe(true)
  expect(vm.currentRevealToken).toBe('fixture-only')
})

const recheckOwnAccount = () => user.refreshProfile({ syncPermissions: true, afterAccountUpdate: true })

test.each([
  ['业务拒绝', { code: 403 }], ['内层拒绝', { code: 0, data: { code: 403 } }],
  ['资料缺少角色', { ...initial, role: undefined }], ['资料缺少账号', { ...initial, id: undefined }],
  ['资料缺少状态', { ...initial, status: undefined }], ['无效显示名', { ...initial, username: ' ' }],
  ['网络失败', null]
])('本人管理资料更新后%s阻止旧菜单回读，不复用管理员授权', async (_, response) => {
  menuReads.push(management)
  await user.syncMenus()
  expect(user.canAccess(managementPath, true)).toBe(true)
  if (response) reads.push(response)
  else request.post.mockRejectedValueOnce(new Error('Unavailable'))
  const applied = await recheckOwnAccount()
  expect(user.canAccess(managementPath, true)).toBe(false)
  expect(user.menuPaths).toEqual([])
  expect(user.managedPaths).toContain(managementPath)
  expect(user.isCurrentLogin()).toBe(true)
  expect(calls(permissions)).toHaveLength(1)
  expect(applied).toBe(false)
})

test('本人写后核验必须重新读资料及菜单，保存前的入口结果不能代替新权限', async () => {
  menuReads.push(management, { ...management, menuPaths: [] })
  await user.checkAdminEntry(true)
  expect(user.canAccess(managementPath, true)).toBe(true)
  reads.push(newer)
  const applied = await recheckOwnAccount()
  expect(calls(permissions)).toHaveLength(2)
  expect(user.canAccess(managementPath, true)).toBe(false)
  expect(user.username).toBe(newer.username)
  expect(applied).toBe(true)
})

test('本人写后核验不能用登录时尚未移交的资料跳过身份检查', async () => {
  await startLoginWithProfile(async () => initial)
  reads.push(newer)
  menuReads.push(management)
  const applied = await recheckOwnAccount()
  expect(calls(profilePath)).toHaveLength(2)
  expect(calls(permissions)).toHaveLength(1)
  expect(user.username).toBe(newer.username)
  expect(user.takeLoginProfile()).toBeUndefined()
  expect(applied).toBe(true)
})

test('本人写后核验不合并较早的后台资料，旧拒绝迟到也不能撤回新菜单', async () => {
  const before = Promise.withResolvers()
  reads.push(before.promise, newer)
  menuReads.push(management)
  const stale = user.refreshProfile({ syncPermissions: true })
  const pending = recheckOwnAccount()
  expect(calls(profilePath)).toHaveLength(2)
  const layout = user.refreshProfile({ syncPermissions: true })
  expect(await pending).toBe(true)
  await layout
  before.resolve({ code: 401 })
  await stale
  expect(user.username).toBe(newer.username)
  expect(user.canAccess(managementPath, true)).toBe(true)
  expect(calls(permissions)).toHaveLength(1)
})

test('写前菜单在写后核验失败后到达，不能恢复旧授权', async () => {
  const gate = Promise.withResolvers()
  menuReads.push(management, gate.promise)
  await user.syncMenus()
  const stale = user.syncMenus()
  reads.push({ code: 403 })
  await recheckOwnAccount()
  gate.resolve(management)
  await stale
  expect(user.canAccess(managementPath, true)).toBe(false)
})

test.each([new Error('Unavailable'), { code: 403 }, { ...management, allPaths: null }])(
  '本人写后菜单核验失败 %#，不能按旧权限回读', async failure => {
    menuReads.push(management, failure)
    await user.syncMenus()
    reads.push(newer)
    const applied = await recheckOwnAccount()
    expect(user.canAccess(managementPath, true)).toBe(false)
    expect(applied).toBe(false)
  }
)

test.each(['其他标签', '同页重登'])('写后资料迟到时保留%s的新登录', async kind => {
  const gate = Promise.withResolvers()
  reads.push(gate.promise)
  const pending = recheckOwnAccount()
  if (kind === '其他标签') switchTab()
  else {
    await startLoginWithProfile(async () => newer)
    menuReads.push(management)
    await user.syncMenus()
  }
  gate.resolve({ code: 403 })
  await pending
  if (kind === '其他标签') expectOtherTabIntact()
  else {
    expect(user.canAccess(managementPath, true)).toBe(true)
    expect(user.username).toBe(newer.username)
  }
})

test.each([
  ['资料等待', false], ['资料等待', true], ['菜单等待', false], ['菜单等待', true]
])('写后%s时，进入管理页和焦点刷新共享完整核验，授权结果 %s', async (phase, allowed) => {
  menuReads.push(management)
  await user.syncMenus()
  const gate = Promise.withResolvers()
  const profileWaiting = phase === '资料等待'
  const denied = { code: 403 }
  const decision = allowed ? management : denied
  reads.push(profileWaiting ? gate.promise : newer)
  menuReads.push(profileWaiting ? management : gate.promise)
  const verification = recheckOwnAccount()
  await flushPromises()
  const results = []
  const enter = user.checkAdminEntry(true).then(() => results.push(user.canAccess(managementPath, true)))
  const focus = user.syncMenus()
  await flushPromises()
  const early = [...results]
  const readsBeforeDecision = calls(permissions).length
  gate.resolve(profileWaiting ? (allowed ? newer : denied) : decision)
  await Promise.all([verification, enter, focus])
  expect(early).toEqual([])
  expect(readsBeforeDecision).toBe(profileWaiting ? 1 : 2)
  expect(calls(permissions)).toHaveLength(profileWaiting && !allowed ? 1 : 2)
  expect(results).toEqual([allowed])
  expect(user.canAccess(managementPath, true)).toBe(allowed)
})

test('写前已经等待的入口必须等待写后核验，不能使用旧菜单', async () => {
  const oldMenu = Promise.withResolvers()
  const profile = Promise.withResolvers()
  menuReads.push(oldMenu.promise)
  const results = []
  const enter = user.checkAdminEntry(true).then(() => results.push(user.canAccess(managementPath, true)))
  reads.push(profile.promise)
  const verification = recheckOwnAccount()
  oldMenu.resolve(management)
  await flushPromises()
  const early = [...results]
  profile.resolve({ code: 403 })
  await Promise.all([verification, enter])
  expect(early).toEqual([])
  expect(results).toEqual([false])
})

test('连续两次写后验证仅采用最新一次，等待入口不因旧请求先结束而打开', async () => {
  menuReads.push(management)
  await user.syncMenus()
  const first = Promise.withResolvers()
  const last = Promise.withResolvers()
  reads.push(first.promise, last.promise)
  const previous = recheckOwnAccount()
  const decisions = []
  const entry = user.checkAdminEntry(true).then(() => decisions.push(user.canAccess(managementPath, true)))
  const next = recheckOwnAccount()
  first.resolve(initial)
  await previous
  await flushPromises()
  const early = [...decisions]
  last.resolve({ code: 403 })
  await Promise.all([next, entry])
  expect(early).toEqual([])
  expect(decisions).toEqual([false])
})
