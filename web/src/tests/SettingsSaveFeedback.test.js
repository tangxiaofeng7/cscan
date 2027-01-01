import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import { AxiosError } from 'axios'
import ElementPlus from 'element-plus'
import request from '@/api/request'
import Profile from '@/views/Profile.vue'
import UserManagement from '@/views/settings/UserManagement.vue'
import RoleManagement from '@/views/settings/RoleManagement.vue'
import RegistrationConfig from '@/views/settings/RegistrationConfig.vue'
import NotifyConfig from '@/views/settings/NotifyConfig.vue'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'

// Exercise the real request interceptor and the editor together, without network access.
const notify = vi.hoisted(() => vi.fn())
vi.mock('@/utils/feedback', async original => ({
  ...await original(), feedback: Object.assign(notify, { success: notify, error: notify, warning: notify })
}))
vi.mock('@/router', () => ({ default: { push: vi.fn(async () => {}) } }))
const navigate = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({ useRouter: () => ({ push: navigate }) }))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('@/i18n', () => ({ i18n: { global: { t: key => language.global.t(key) } } }))

const user = reactive({
  role: 'admin', token: 'fixture', userId: 'local', isCurrentLogin: () => user.current,
  canAccess: () => user.allow && user.role === 'admin', logout: vi.fn(), profile: {},
  setProfile: vi.fn(), setUsername: vi.fn(), setAvatar: vi.fn(), refreshProfile: vi.fn()
})
const profilePath = '/user/profile/get'
const tokensPath = '/user/token/list'
const scopesPath = '/user/token/scopes'
const rows = {
  [profilePath]: { id: 'local', username: 'sample', status: 'enable' },
  [tokensPath]: { list: [{ id: 'sample', name: 'sample', status: 'enable' }] },
  [scopesPath]: { groups: [{ value: 'sample', actions: ['read'] }] },
  '/user/list': { list: [{ id: 'other', username: 'sample', status: 'enable', role: 'user' }], total: 1 },
  '/role/list': { list: [{ id: 'r', name: 'user', displayName: 'Sample', revision: 'initial' }] },
  '/role/menus/options': { menuPaths: ['/dashboard'] },
  '/registration/config/get': { config: { enabled: true, requireApproval: true } },
  '/notify/providers': { list: [{ id: 'mock', name: 'Mock', configFields: [{ name: 'secret', type: 'password' }] }] },
  '/notify/config/list': { list: [{ id: 'channel', revision: 'fixture-revision', provider: 'mock', name: 'sample', status: 'disable' }] }
}
const originalAdapter = request.defaults.adapter
let page, language, failure, failReadback, failedRead
beforeEach(() => {
  vi.clearAllMocks()
  user.refreshProfile.mockReset()
  Object.assign(user, { role: 'admin', token: 'fixture', allow: true, current: true, loginRevision: 1, loginSessionId: 'fixture' })
  failure = 500
  failReadback = false
  failedRead = ''
  request.defaults.adapter = vi.fn(async config => {
    if (rows[config.url] && !failReadback && config.url !== failedRead) {
      return { config, status: 200, data: { code: 0, ...rows[config.url] } }
    }
    if (typeof failure === 'object') return { config, status: 200, data: failure }
    const response = typeof failure === 'number' ? { status: failure, config, data: { msg: 'raw diagnostic' } } : undefined
    throw new AxiosError('raw diagnostic', response ? 'ERR_BAD_RESPONSE' : failure, config, undefined, response)
  })
})
afterEach(() => {
  page?.unmount()
  page = null
  request.defaults.adapter = originalAdapter
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

async function open(component, locale = 'zh-CN') {
  language = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(component, { global: { plugins: [language, ElementPlus] } })
  await flushPromises()
  return page.vm
}
const calls = path => request.defaults.adapter.mock.calls.filter(([config]) => config.url === path)
const messages = () => notify.mock.calls.map(([message]) => message.message || message)

const dependencies = [
  ['/user/list', UserManagement, 'zh-CN'],
  ['/role/list', UserManagement, 'en-US'],
  ['/role/list', RoleManagement, 'zh-CN'],
  ['/role/menus/options', RoleManagement, 'en-US']
]

test.each(dependencies)('%s 读取异常仅显示一处页内错误，两项依赖恢复后才允许写入 %#', async (path, component, locale) => {
  failedRead = path
  await open(component, locale)
  for (const error of ['ERR_NETWORK', 'ETIMEDOUT', { code: 500 }, null]) {
    expect(messages()).toEqual([])
    expect(page.findAll('.read-failure')).toHaveLength(1)
    expect(page.get('.read-failure').text()).toContain(language.global.t('readState.failed'))
    expect(page.find('.el-table, .management-pagination').exists()).toBe(false)
    expect(page.get('.page-heading button').element.disabled).toBe(true)
    if (error === null) failedRead = ''
    else failure = error
    const count = calls(path).length
    await page.get('.read-failure button').trigger('click')
    await flushPromises()
    expect(calls(path)).toHaveLength(count + 1)
  }
  expect(page.find('.read-failure').exists()).toBe(false)
  expect(page.find('.el-table__row').exists()).toBe(true)
  expect(page.get('.page-heading button').element.disabled).toBe(false)
  expect(messages()).toEqual([])
})

test.each(dependencies)('%s 刷新遇到 HTTP 或业务 403 时隐藏旧表格和编辑框，不叠加提示或重试 %#', async (path, component, locale) => {
  const vm = await open(component, locale)
  const users = component === UserManagement
  if (users) vm.showUserDialog(vm.userList[0])
  else vm.showRoleDialog(vm.roleList[0])
  await flushPromises()
  expect(users ? vm.userDialogVisible : vm.roleDialogVisible).toBe(true)
  failedRead = path
  failure = path === '/role/list' ? { code: 0, data: { code: 403 } } : 403
  await vm.reload()
  await flushPromises()
  expect(messages()).toEqual([])
  expect(page.findAll('.el-alert')).toHaveLength(1)
  expect(page.get('.el-alert').text()).toContain(language.global.t('error.forbidden'))
  expect(page.find('.read-failure button, .el-table').exists()).toBe(false)
  expect(page.get('.page-heading button').element.disabled).toBe(true)
  expect(users ? vm.userDialogVisible : vm.roleDialogVisible).toBe(false)
  if (users) await vm.handleUserSubmit()
  else await vm.handleRoleSubmit()
  expect(calls(users ? '/user/update' : '/role/update')).toHaveLength(0)
  expect(calls(path)).toHaveLength(2)
})

test.each(dependencies)('%s 读取会话失效时仅由拦截器提示一次 %#', async (path, component, locale) => {
  failedRead = path
  failure = path === '/role/list' ? { code: 401 } : 401
  await open(component, locale)
  expect(user.logout).toHaveBeenCalledOnce()
  expect(messages()).toEqual([language.global.t('error.sessionExpired')])
  expect(page.find('.el-table').exists()).toBe(false)
  expect(page.get('.page-heading button').element.disabled).toBe(true)
})

test.each([UserManagement, RoleManagement])('过期拒绝不覆盖新结果，当前拒绝后迟到的依赖不回填 %#', async component => {
  const vm = await open(component)
  const users = component === UserManagement
  const options = () => users ? vm.roleOptions : vm.allMenuPaths
  const delayOptions = () => {
    const gate = Promise.withResolvers()
    request.defaults.adapter.mockImplementationOnce(async config => ({
      config, status: 200, data: { ...rows[config.url], code: await gate.promise }
    }))
    return gate
  }
  const old = delayOptions()
  const outdated = vm.reload()
  await vm.reload()
  old.resolve(403)
  await outdated
  await flushPromises()
  expect(page.find('.el-table__row').exists()).toBe(true)
  expect(options()).toHaveLength(1)

  const delayed = delayOptions()
  failedRead = users ? '/user/list' : '/role/list'
  failure = 403
  const current = vm.reload()
  await flushPromises()
  expect(page.get('.el-alert').text()).toContain(zh.error.forbidden)
  delayed.resolve(0)
  await current
  expect(options()).toEqual([])
  expect(page.find('.el-table').exists()).toBe(false)
  expect(messages()).toEqual([])
})

const accountEdits = [
  ['/user/update', UserManagement, 'handleUserSubmit'],
  ['/role/update', RoleManagement, 'handleRoleSubmit']
]
const accountWrites = [
  ...accountEdits,
  ['/user/delete', UserManagement, 'handleDeleteUser'],
  ['/user/approve', UserManagement, 'handleApproveUser'],
  ['/user/resetPassword', UserManagement, 'handleResetPassword'],
  ['/role/delete', RoleManagement, 'handleDeleteRole']
]

async function prepareWrite(path, component, method) {
  const vm = await open(component)
  const users = component === UserManagement
  if (path === '/user/approve') vm.userList = [{ ...vm.userList[0], status: 'pending' }]
  const row = users ? vm.userList[0] : vm.roleList[0]
  if (path === '/user/update') {
    vm.showUserDialog(row)
    vm.userForm.username = 'FixtureChanged'
  } else if (path === '/role/update') {
    vm.showRoleDialog(row)
    vm.roleForm.displayName = 'FixtureChanged'
  } else if (path === '/user/resetPassword') {
    vm.showResetPasswordDialog(row)
    Object.assign(vm.resetForm, { newPassword: 'Fixture123', confirmPassword: 'Fixture123' })
  } else {
    vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  }
  await flushPromises()
  return { vm, users, list: users ? '/user/list' : '/role/list', save: () => vm[method](row) }
}

const validatedEdits = [
  ['/user/update', UserManagement, 'handleUserSubmit', 'userForm', 'userFormRef'],
  ['/user/resetPassword', UserManagement, 'handleResetPassword', 'resetForm', 'resetFormRef'],
  ['/role/update', RoleManagement, 'handleRoleSubmit', 'roleForm', 'roleFormRef']
]

test.each([
  [0, 'role', 'admin'], [0, 'avatar', 'new.png'], [0, 'status', 'disable'],
  [1, 'newPassword', 'Revised123'], [1, 'confirmPassword', 'Revised123'],
  [2, 'isSuperadmin', true], [2, 'description', 'Updated'], [2, 'menuPaths', '/dashboard']
])('异步校验期间更改 %s %s 后不发送未经校验的值', async (index, field, value) => {
  const [path, component, method, model, form] = validatedEdits[index]
  const { vm, save } = await prepareWrite(path, component, method)
  const gate = Promise.withResolvers()
  vi.spyOn(vm[form], 'validate').mockReturnValueOnce(gate.promise)
  const pending = save()
  if (field === 'menuPaths') vm[model].menuPaths.push(value)
  else vm[model][field] = value
  gate.resolve(true)
  await pending
  expect(calls(path)).toHaveLength(0)
  expect(messages()).toEqual([])
  expect(vm[model][field]).toEqual(field === 'menuPaths' ? [value] : value)
  if (index === 1) Object.assign(vm.resetForm, { newPassword: value, confirmPassword: value })
  await save()
  expect(calls(path)).toHaveLength(1)
})

test.each(validatedEdits)('%s 校验中再次确认只启动一次校验，明确拒绝后可重试', async (path, component, method, _model, form) => {
  const { vm, save } = await prepareWrite(path, component, method)
  failure = { code: 400 }
  const gate = Promise.withResolvers()
  const validate = vi.spyOn(vm[form], 'validate').mockReturnValueOnce(gate.promise)
  const first = save()
  await save()
  gate.resolve(true)
  await first
  expect(validate).toHaveBeenCalledOnce()
  expect(calls(path)).toHaveLength(1)
  await save()
  expect(calls(path)).toHaveLength(2)
})

test('创建账号时修改密码再恢复原文，仍须重新校验', async () => {
  const vm = await open(UserManagement)
  vm.showUserDialog()
  Object.assign(vm.userForm, { username: 'sample', password: 'Fixture123' })
  await flushPromises()
  const gate = Promise.withResolvers()
  vi.spyOn(vm.userFormRef, 'validate').mockReturnValueOnce(gate.promise)
  const first = vm.handleUserSubmit()
  vm.userForm.password = ''
  vm.userForm.password = 'Fixture123'
  gate.resolve(true)
  await first
  expect(calls('/user/create')).toHaveLength(0)
  await vm.handleUserSubmit()
  expect(calls('/user/create')).toHaveLength(1)
})

test('新开重置框可独立校验，旧校验结束不能解锁新的校验', async () => {
  const [path, component, method] = validatedEdits[1]
  const { vm, save } = await prepareWrite(path, component, method)
  const old = Promise.withResolvers()
  const next = Promise.withResolvers()
  const validations = vi.fn()
  vi.spyOn(vm.resetFormRef, 'validate').mockImplementationOnce(() => {
    validations('first')
    return old.promise
  })
  const first = save()
  vm.resetPasswordVisible = false
  vm.showResetPasswordDialog(vm.userList[0])
  Object.assign(vm.resetForm, { newPassword: 'Revised123', confirmPassword: 'Revised123' })
  await flushPromises()
  vi.spyOn(vm.resetFormRef, 'validate').mockImplementation(() => {
    validations('reopened')
    return next.promise
  })
  const second = save()
  old.resolve(true)
  await first
  const third = save()
  next.resolve(true)
  await Promise.all([second, third])
  expect(validations.mock.calls).toEqual([['first'], ['reopened']])
  expect(calls(path)).toHaveLength(1)
  expect(JSON.parse(calls(path)[0][0].data).newPassword).toBe('Revised123')
})

test.each(['留在本页', '失去权限', '离开页面', '同账号新登录', '令牌变化', '复核失败', '无复核结果', '其他账号', '更新被拒'])(
  '本人账号修改先核验原会话，再决定是否回读列表，%s', async phase => {
    const vm = await open(UserManagement)
    if (phase !== '其他账号') vm.userList = [{ ...vm.userList[0], id: user.userId, role: user.role }]
    vm.showUserDialog(vm.userList[0])
    vm.userForm.username = 'Changed'
    await flushPromises()
    const gate = Promise.withResolvers()
    request.defaults.adapter.mockImplementationOnce(async config => ({ config, status: 200, data: await gate.promise }))
    user.refreshProfile.mockImplementationOnce(async () => {
      if (phase === '失去权限') user.allow = false
      if (phase !== '无复核结果') return phase !== '复核失败'
    })
    const pending = vm.handleUserSubmit()
    await flushPromises()
    expect(calls('/user/update')).toHaveLength(1)
    if (phase === '离开页面') {
      page.unmount()
      page = null
    } else if (phase === '同账号新登录') user.loginRevision++
    else if (phase === '令牌变化') user.token = 'different'
    gate.resolve(phase === '更新被拒' ? { code: 0, data: { code: 403 } } : { code: 0 })
    await pending
    await flushPromises()
    const check = ['留在本页', '失去权限', '离开页面', '复核失败', '无复核结果'].includes(phase)
    const reload = ['留在本页', '其他账号'].includes(phase)
    expect(user.refreshProfile).toHaveBeenCalledTimes(check ? 1 : 0)
    if (check) expect(user.refreshProfile).toHaveBeenCalledWith({ syncPermissions: true, afterAccountUpdate: true })
    expect(calls('/user/list')).toHaveLength(reload ? 2 : 1)
    if (phase === '留在本页') {
      expect(user.refreshProfile.mock.invocationCallOrder[0]).toBeLessThan(request.defaults.adapter.mock.invocationCallOrder.at(-1))
    }
    if (['失去权限', '复核失败', '无复核结果'].includes(phase)) expect(vm.userList).toEqual([])
    expect(messages()).toEqual(reload ? [zh.common.operationSuccess] : phase === '更新被拒' ? [zh.error.forbidden] : [])
  }
)

test.each(accountWrites.flatMap(([path, component, method]) =>
  ['读取撤权', '撤权后恢复', '页面卸载'].map(phase => [path, phase, component, method])
))('%s 等待期间%s，迟到成功不提示或触发回读', async (path, phase, component, method) => {
  const { vm, list, save } = await prepareWrite(path, component, method)
  const gate = Promise.withResolvers()
  request.defaults.adapter.mockImplementationOnce(async config => ({ config, status: 200, data: await gate.promise }))
  const pending = save()
  await flushPromises()
  expect(calls(path)).toHaveLength(1)
  if (phase === '页面卸载') {
    page.unmount()
    page = null
  } else {
    failedRead = list
    failure = 403
    await vm.reload()
    await flushPromises()
    expect(page.get('.el-alert').text()).toContain(zh.error.forbidden)
    if (phase === '撤权后恢复') {
      failedRead = ''
      await vm.reload()
      await flushPromises()
      expect(page.find('.el-table__row').exists()).toBe(true)
    }
  }
  const reads = calls(list).length
  expect(messages()).toEqual([])
  gate.resolve({ code: 0 })
  await pending
  await flushPromises()
  expect.soft(messages()).toEqual([])
  expect(calls(list)).toHaveLength(reads)
})

test.each(accountEdits.flatMap(([path, component, method]) =>
  ['切换会话', '失去权限', '读取失败', '重试后记录消失'].map(phase => [path, phase, component, method])
))('%s 校验期间%s，旧草稿不能继续提交', async (path, phase, component, method) => {
  const { vm, users, list, save } = await prepareWrite(path, component, method)
  const gate = Promise.withResolvers()
  vi.spyOn(users ? vm.userFormRef : vm.roleFormRef, 'validate').mockReturnValueOnce(gate.promise)
  const pending = save()
  if (phase === '切换会话') {
    user.current = false
    user.loginRevision++
    user.loginSessionId = 'new-session'
    user.current = true
  } else if (phase === '失去权限') {
    user.allow = false
  } else {
    failedRead = list
    failure = 500
    await vm.reload()
    await flushPromises()
    expect(page.find('.read-failure').exists()).toBe(true)
    if (phase === '重试后记录消失') {
      failure = { code: 0, total: 0, list: [] }
      await page.get('.read-failure button').trigger('click')
      await flushPromises()
      expect(page.find('.el-table__empty-block').exists()).toBe(true)
      // 误发的写请求也应失败，便于核对再次点击时能否继续提交。
      failure = 500
    }
  }
  gate.resolve(true)
  await pending
  await flushPromises()
  expect.soft(calls(path)).toHaveLength(0)
  if (phase === '切换会话' || phase === '失去权限') {
    expect(users ? vm.userDialogVisible : vm.roleDialogVisible).toBe(false)
  } else if (phase === '重试后记录消失') {
    if (users ? vm.userDialogVisible : vm.roleDialogVisible) {
      const confirm = page.find('.el-drawer.open .el-drawer__footer .el-button--primary')
      if (confirm.exists()) await confirm.trigger('click')
    }
    await flushPromises()
    expect(calls(path)).toHaveLength(0)
  }
})


test.each(accountEdits)('%s 刷新后同编号有变更，保留草稿但不能覆盖新记录', async (path, component, method) => {
  const { vm, users, list, save } = await prepareWrite(path, component, method)
  const changed = users ? { username: 'NewOwner' } : { revision: 'b'.repeat(24) }
  failure = { code: 0, list: [{ ...rows[list].list[0], ...changed }], total: 1 }
  failedRead = list
  await vm.reload()
  await flushPromises()
  expect(users ? vm.userForm.username : vm.roleForm.displayName).toBe('FixtureChanged')
  expect(users ? vm.staleUser : vm.isReadonlyRole).toBe(true)
  await save()
  expect(calls(path)).toHaveLength(0)
  if (users) vm.showUserDialog(vm.userList[0])
  else vm.showRoleDialog(vm.roleList[0])
  await flushPromises()
  expect(users ? vm.staleUser : vm.isReadonlyRole).toBe(false)
  await save()
  expect(calls(path)).toHaveLength(1)
})

test.each(accountEdits)('%s 账号或权限失效时主动清屏，新登录不能复用旧页', async (path, component, method) => {
  const { vm, users, list, save } = await prepareWrite(path, component, method)
  vm.searchKeyword = 'confidential'
  user.loginRevision++
  await flushPromises()
  expect(vm.searchKeyword).toBe('')
  expect(users ? vm.userList : vm.roleList).toEqual([])
  expect(users ? vm.userForm.username : vm.roleForm.displayName).toBe('')
  const count = calls(list).length
  await vm.reload()
  await save()
  expect(calls(path)).toHaveLength(0)
  expect(calls(list)).toHaveLength(count)
})

test.each(accountWrites)('%s 收到撤权前操作的迟到 HTTP 503，不打断新页面', async (path, component, method) => {
  const { vm, save } = await prepareWrite(path, component, method)
  const gate = Promise.withResolvers()
  request.defaults.adapter.mockImplementationOnce(async config => {
    await gate.promise
    throw new AxiosError('private error', 'ERR_BAD_RESPONSE', config, undefined, { status: 503, config })
  })
  const pending = save()
  await flushPromises()
  expect(calls(path)).toHaveLength(1)
  user.allow = false
  user.allow = true
  await vm.reload()
  gate.resolve()
  await pending
  expect(messages()).toEqual([])
  expect(page.find('.el-table__row').exists()).toBe(true)
})

test.each(['/user/delete', '/user/approve'])('%s 重入确认只发一次，取消后可再次操作', async path => {
  const vm = await open(UserManagement)
  const confirm = vi.spyOn(vm.access, 'confirm').mockResolvedValueOnce(false).mockResolvedValue(true)
  const row = vm.userList[0]
  const run = () => path.endsWith('delete') ? vm.handleDeleteUser(row) : vm.handleApproveUser(row)
  await run()
  expect(calls(path)).toHaveLength(0)
  await Promise.all([run(), run()])
  expect(confirm).toHaveBeenCalledTimes(2)
  expect(calls(path)).toHaveLength(1)
  expect(vm.pendingRows.size).toBe(0)
})

test('新建账号和重置口令关闭后立即清空密码，不等待再次打开', async () => {
  const vm = await open(UserManagement)
  vm.showUserDialog()
  vm.userForm.password = 'Fixture123'
  vm.userDialogVisible = false
  expect(vm.userForm.password).toBe('')
  vm.showResetPasswordDialog(vm.userList[0])
  Object.assign(vm.resetForm, { newPassword: 'Fixture123', oldPassword: 'old', confirmPassword: 'Fixture123' })
  vm.resetPasswordVisible = false
  expect(vm.resetForm).toMatchObject({ newPassword: '', oldPassword: '', confirmPassword: '' })
})

test.each(['当前会话', '已离开', '已重新登录'])('本人重置密码成功只退出原登录，%s', async phase => {
  const vm = await open(UserManagement)
  vm.userList = [{ ...vm.userList[0], id: user.userId }]
  vm.showResetPasswordDialog(vm.userList[0])
  Object.assign(vm.resetForm, { oldPassword: 'old', newPassword: 'Fixture123', confirmPassword: 'Fixture123' })
  await flushPromises()
  const gate = Promise.withResolvers()
  request.defaults.adapter.mockImplementationOnce(async config => ({ config, status: 200, data: await gate.promise }))
  const pending = vm.handleResetPassword()
  await flushPromises()
  expect(calls('/user/resetPassword')).toHaveLength(1)
  if (phase === '已离开') {
    page.unmount()
    page = null
  }
  if (phase === '已重新登录') user.loginRevision++
  gate.resolve({ code: 0 })
  await pending
  expect(user.logout).toHaveBeenCalledTimes(phase === '已重新登录' ? 0 : 1)
  expect(navigate).toHaveBeenCalledTimes(phase === '已重新登录' ? 0 : 1)
  expect(messages()).toEqual(phase === '当前会话' ? [zh.profile.passwordChanged] : [])
  if (phase === '当前会话') expect(notify).toHaveBeenCalledAfter(user.logout)
})

test('重置密码校验期间角色依赖读取失效，旧表单不可继续写入', async () => {
  const vm = await open(UserManagement)
  vm.showResetPasswordDialog(vm.userList[0])
  await flushPromises()
  Object.assign(vm.resetForm, { newPassword: 'Fixture123', confirmPassword: 'Fixture123' })
  const pending = Promise.withResolvers()
  vi.spyOn(vm.resetFormRef, 'validate').mockReturnValueOnce(pending.promise)
  const save = vm.handleResetPassword()
  failedRead = '/role/list'
  await vm.reload()
  pending.resolve(true)
  await save
  expect(calls('/user/resetPassword')).toHaveLength(0)
  expect(vm.resetting).toBe(false)
  expect(vm.resetPasswordVisible).toBe(false)
  expect(vm.resetForm.newPassword).toBe('')
})

test('同名角色删除确认始终显示所选角色键，仅提交原名称和版本', async () => {
  const vm = await open(RoleManagement)
  const displayName = 'Review <b>team</b>'
  vm.roleList = ['east', 'west'].map(name => ({ id: 'id-' + name, name, displayName, revision: 'initial' }))
  failure = { code: 0 }
  const pending = vm.handleDeleteRole(vm.roleList[1])
  for (const locale of ['zh-CN', 'en-US']) {
    vm.$i18n.locale = locale
    await flushPromises()
    const prompt = document.querySelector('.admin-prompt')
    expect.soft(prompt.textContent).toContain(displayName)
    expect.soft(prompt.textContent).toContain('west')
    expect.soft(prompt.textContent).not.toContain('east')
    expect(prompt.querySelector('b')).toBeNull()
  }
  expect(calls('/role/delete')).toEqual([])
  vm.access.prompt.value.finish(true)
  await pending
  const sent = calls('/role/delete')
  expect(sent).toHaveLength(1)
  expect(JSON.parse(sent[0][0].data)).toEqual({ name: 'west', revision: 'initial' })
  expect(vm.deleting.size).toBe(0)
})

test.each([
  ['id', 'another-id'], ['name', 'another'], ['displayName', 'Another role'],
  ['revision', 'b'.repeat(24)], ['isBuiltIn', true], ['isSuperadmin', true]
])('角色删除确认期间 %s 改变，保留原提示并释放原操作锁，拒绝删除', async (key, changed) => {
  const vm = await open(RoleManagement)
  const row = vm.roleList[0]
  const pending = vm.handleDeleteRole(row)
  const prompt = vm.access.prompt.value
  const message = prompt.content().message
  row[key] = changed
  expect.soft(prompt.content().message).toBe(message)
  prompt.finish(true)
  await pending
  expect.soft(calls('/role/delete')).toEqual([])
  expect.soft(vm.deleting.size).toBe(0)
  expect(messages()).toEqual(['角色已变更，请核对最新列表'])
})

test.each([{ name: 'user', id: 'other' }, { name: 'another', id: 'r' }])(
  '角色列表存在重复名称或编号时不接受歧义删除 %#', async duplicate => {
    const vm = await open(RoleManagement)
    vm.roleList.push({ ...vm.roleList[0], ...duplicate })
    const confirm = vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
    await vm.handleDeleteRole(vm.roleList[0])
    expect(confirm).not.toHaveBeenCalled()
    expect(calls('/role/delete')).toEqual([])
  })

test.each([{ name: 'user', id: 'other' }, { name: 'another', id: 'r' }])(
  '角色列表存在重复名称或编号时编辑保持只读 %#', async duplicate => {
    const vm = await open(RoleManagement)
    const row = vm.roleList[0]
    vm.roleList.push({ ...row, ...duplicate })
    vm.searchKeyword = row.name
    vm.showRoleDialog(row)
    await flushPromises()
    expect.soft(vm.versionProblem).toBe(true)
    await vm.handleRoleSubmit()
    expect(calls('/role/update')).toHaveLength(0)
  })

test.each(['id', 'name'])('角色校验期间出现重复 %s 时拒绝提交，其他唯一角色仍可编辑', async key => {
  const vm = await open(RoleManagement)
  const row = vm.roleList[0]
  vm.showRoleDialog(row)
  await flushPromises()
  const pending = Promise.withResolvers()
  vi.spyOn(vm.roleFormRef, 'validate').mockReturnValueOnce(pending.promise)
  const save = vm.handleRoleSubmit()
  vm.roleList.push({ ...row, id: 'other', name: 'other', [key]: row[key] })
  pending.resolve(true)
  await save
  expect.soft(vm.versionProblem).toBe(true)
  expect.soft(calls('/role/update')).toHaveLength(0)
  const next = { ...row, id: 'unique', name: 'unique' }
  vm.roleList.push(next)
  vm.showRoleDialog(next)
  await flushPromises()
  expect(vm.versionProblem).toBe(false)
  await vm.handleRoleSubmit()
  expect(calls('/role/update')).toHaveLength(1)
})

test.each([' ', ' r ', 123])('角色编号格式异常时不得编辑或转为新增 %#', async id => {
  const vm = await open(RoleManagement)
  vm.roleList[0].id = id
  vm.showRoleDialog(vm.roleList[0])
  await flushPromises()
  await vm.handleRoleSubmit()
  expect(calls('/role/update')).toHaveLength(0)
  expect(calls('/role/create')).toHaveLength(0)
})

test.each(['', 'other'])('角色编辑中的编号变更为 %s 时不能新增或切换到另一角色', async id => {
  const vm = await open(RoleManagement)
  vm.roleList.push({ ...vm.roleList[0], id: 'other', name: 'another' })
  vm.showRoleDialog(vm.roleList[0])
  await flushPromises()
  Object.assign(vm.roleForm, { id, name: 'another' })
  await vm.handleRoleSubmit()
  expect(calls('/role/update')).toHaveLength(0)
  expect(calls('/role/create')).toHaveLength(0)
})

test('删除角色忽略空行，列表刷新后仅接受当前对象并重新核对唯一性', async () => {
  const vm = await open(RoleManagement)
  const previous = vm.roleList[0]
  vm.roleList = [null, undefined, { ...previous }]
  await flushPromises()
  expect(vm.pagedRoleList).toHaveLength(1)
  expect(vm.canDeleteRole(null)).toBe(false)
  expect(vm.canDeleteRole(undefined)).toBe(false)
  expect(vm.canDeleteRole(previous)).toBe(false)
  const current = vm.roleList[2]
  expect(vm.canDeleteRole(current)).toBe(true)
  vm.roleList.push({ ...current, id: 'another' })
  expect(vm.canDeleteRole(current)).toBe(false)
  vm.roleList[3].name = 'distinct'
  expect(vm.canDeleteRole(current)).toBe(true)
  vm.roleList[3].id = current.id
  expect(vm.canDeleteRole(current)).toBe(false)
  expect(calls('/role/delete')).toEqual([])
})

test('删除角色取消不发送，失败不抛出请求对象，按钮可再次点击', async () => {
  const vm = await open(RoleManagement, 'en-US')
  const log = vi.spyOn(console, 'error').mockImplementation(() => {})
  vi.spyOn(vm.access, 'confirm').mockResolvedValueOnce(false).mockResolvedValue(true)
  await vm.handleDeleteRole(vm.roleList[0])
  expect(calls('/role/delete')).toHaveLength(0)
  expect(messages()).toEqual([])
  await expect(vm.handleDeleteRole(vm.roleList[0])).resolves.toBeUndefined()
  await flushPromises()
  expect(calls('/role/delete')).toHaveLength(1)
  expect(messages()).toEqual([en.error.serviceUnavailable])
  const button = page.get('.row-actions .el-button--danger')
  expect(button.element.disabled).toBe(false)
  await button.trigger('click')
  await flushPromises()
  expect(calls('/role/delete')).toHaveLength(2)
  expect(messages()).toEqual([en.error.serviceUnavailable, en.error.serviceUnavailable])
  expect(log).not.toHaveBeenCalled()
})

test.each([
  ['/user/resetPassword', UserManagement, 'user.passwordResetFailed'],
  ['/role/delete', RoleManagement, 'common.deleteFailed']
])('%s 的业务拒绝和 HTTP 错误只显示本地提示，保留原有编辑状态', async (path, component, key) => {
  const vm = await open(component, 'en-US')
  const reset = component === UserManagement
  if (reset) {
    vm.showResetPasswordDialog(vm.userList[0])
    Object.assign(vm.resetForm, { newPassword: 'Fixture123', confirmPassword: 'Fixture123' })
    await flushPromises()
  } else vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  const diagnostics = vi.spyOn(console, 'error').mockImplementation(() => {})
  const rejected = { code: 400, msg: 'private-response' }
  for (const [reply, expected] of [
    [rejected, key],
    [{ code: 0, msg: 'outer-response', data: rejected }, key],
    [{ code: 403, msg: 'private-response' }, 'error.forbidden'],
    [503, 'error.serviceUnavailable']
  ]) {
    notify.mockClear()
    failure = reply
    const count = calls(path).length
    if (reset) await vm.handleResetPassword()
    else await vm.handleDeleteRole(vm.roleList[0])
    expect(calls(path)).toHaveLength(count + 1)
    expect(messages()).toEqual([language.global.t(expected)])
    if (reset) {
      expect(vm.resetPasswordVisible).toBe(true)
      expect(vm.resetting).toBe(false)
    } else expect(vm.deleting.size).toBe(0)
  }
  expect(diagnostics).not.toHaveBeenCalled()
})

async function reviewAccountDraft(vm, users, creating) {
  if (!vm.writeBlocked) return
  if (creating) {
    await vm.recovery.checkAgain()
  } else if (users) {
    vm.userDialogVisible = false
    vm.showUserDialog(vm.userList[0])
  } else {
    vm.roleDialogVisible = false
    vm.showRoleDialog(vm.roleList[0])
  }
  await flushPromises()
  expect(vm.writeBlocked).toBe(false)
}

test.each([
  ['/user/create', UserManagement, 'zh-CN'],
  ['/user/update', UserManagement, 'en-US'],
  ['/role/create', RoleManagement, 'en-US'],
  ['/role/update', RoleManagement, 'zh-CN']
])('%s 编辑器忽略未识别的业务原文，嵌套失败保留输入', async (path, component, locale) => {
  const vm = await open(component, locale)
  const creating = path.endsWith('/create')
  const users = component === UserManagement
  if (users) {
    vm.showUserDialog(creating ? null : vm.userList[0])
    if (creating) Object.assign(vm.userForm, { username: 'available', password: 'Fixture123' })
  } else {
    vm.showRoleDialog(creating ? null : vm.roleList[0])
    if (creating) Object.assign(vm.roleForm, { name: 'sample', displayName: 'Sample' })
  }
  await flushPromises()
  const save = () => users ? vm.handleUserSubmit() : vm.handleRoleSubmit()
  const visible = () => users ? vm.userDialogVisible : vm.roleDialogVisible
  const t = language.global.t
  const duplicate = users ? '用户名已存在' : '角色名已存在'
  const duplicateText = users ? t('accountFeedback.usernameTaken')
    : locale === 'zh-CN' ? '该角色名称已被使用，请选择其他名称。' : 'This role name is already in use.'
  for (const [reply, expected] of [
    [{ code: 422, msg: 'private-response' }, t('common.saveFailed')],
    [{ code: 400, msg: duplicate + ': private-response' }, t('common.saveFailed')],
    [{ code: 400, msg: duplicate }, duplicateText],
    [{ code: 0, msg: 'private-response', data: { code: 500, msg: 'nested' } }, t('error.serviceUnavailable')],
    [{ code: 0, msg: 'private-response' }, t('common.operationSuccess')]
  ]) {
    await reviewAccountDraft(vm, users, creating)
    notify.mockClear()
    failure = reply
    const count = calls(path).length
    await save()
    await flushPromises()
    expect(calls(path)).toHaveLength(count + 1)
    if (!users && expected === t('common.operationSuccess')) {
      expect(messages()).toEqual([])
      expect(page.get('.inline-feedback').text()).toBe(t('feedback.permissions', { name: 'Sample' }))
    } else expect(messages()).toEqual([expected])
    expect(visible()).toBe(expected !== t('common.operationSuccess'))
  }
})

test.each([
  ['/user/approve', 'handleApproveUser', 'common.operationFailed', 'common.operationSuccess'],
  ['/user/delete', 'handleDeleteUser', 'common.deleteFailed', 'common.deleteSuccess']
])('%s 操作忽略未识别的业务原文，成功或结果不明时回读', async (path, method, fallback, success) => {
  const vm = await open(UserManagement, 'en-US')
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  for (const [reply, key] of [
    [{ code: 500, msg: 'private-response' }, 'error.serviceUnavailable'],
    [{ code: 422, msg: 'private-response' }, fallback],
    [{ code: 0, msg: 'private-response', data: { code: 403 } }, 'error.forbidden'],
    [{ code: 0, msg: 'private-response' }, success]
  ]) {
    notify.mockClear()
    failure = reply
    const count = calls(path).length
    const reads = calls('/user/list').length
    await vm[method](vm.userList[0])
    await flushPromises()
    expect(calls(path)).toHaveLength(count + 1)
    expect(messages()).toEqual([language.global.t(key)])
    expect(calls('/user/list')).toHaveLength(reads + (key === success || reply.code === 500 ? 1 : 0))
  }
})

test.each([404, 409])('角色删除业务状态 %i 保留本地冲突提示并重读角色列表', async code => {
  const vm = await open(RoleManagement)
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  failure = { code, msg: 'private-response' }
  await vm.handleDeleteRole(vm.roleList[0])
  expect(calls('/role/list')).toHaveLength(2)
  expect(messages()).toEqual(['角色已变更，请核对最新列表'])
})

test.each([
  ['/user/create', UserManagement, 'zh-CN'],
  ['/user/update', UserManagement, 'en-US'],
  ['/role/create', RoleManagement, 'en-US'],
  ['/role/update', RoleManagement, 'zh-CN'],
  ['/registration/config/save', RegistrationConfig, 'en-US']
])('%s 失败只显示一次本地化原因，保留编辑状态或按权限清屏', async (path, component, locale) => {
  const vm = await open(component, locale)
  const creating = path.endsWith('/create')
  let save
  if (component === UserManagement) {
    vm.showUserDialog(creating ? null : vm.userList[0])
    if (creating) Object.assign(vm.userForm, { username: 'available', password: 'Fixture123' })
    save = () => vm.handleUserSubmit()
  } else if (component === RoleManagement) {
    vm.showRoleDialog(creating ? null : vm.roleList[0])
    if (creating) Object.assign(vm.roleForm, { name: 'sample', displayName: 'Sample' })
    save = () => vm.handleRoleSubmit()
  } else save = () => vm.handleSave('enabled', false)
  await flushPromises()
  for (const [error, key] of [
    [500, 'serviceUnavailable'], [503, 'serviceUnavailable'], ['ETIMEDOUT', 'requestTimeout'],
    ['ECONNABORTED', 'requestTimeout'], ['ERR_NETWORK', 'networkError'], [429, 'throttled'],
    [{ code: 500, msg: 'raw diagnostic' }, 'serviceUnavailable'], [403, 'forbidden']
  ]) {
    if (component !== RegistrationConfig) await reviewAccountDraft(vm, component === UserManagement, creating)
    notify.mockClear()
    failure = error
    const count = calls(path).length
    await save()
    await flushPromises()
    expect(calls(path)).toHaveLength(count + 1)
    const reason = language.global.t('error.' + key)
    if (component === RegistrationConfig && error === 403) {
      expect(messages()).toEqual([])
      expect(page.get('.el-alert').text()).toContain(reason)
      expect(vm.config).toBeNull()
    } else {
      expect(messages()).toEqual([reason])
      if (component === RegistrationConfig) expect(vm.config.enabled).toBe(true)
      else expect(vm.userDialogVisible || vm.roleDialogVisible).toBe(true)
    }
  }
})

test.each([
  ['首次读取', 403, 'zh-CN'], ['首次读取', { code: 403 }, 'en-US'],
  ['重试', 403, 'en-US'], ['重试', { code: 0, data: { code: 403 } }, 'zh-CN']
])('注册设置%s被拒绝时只显示一条页内权限提示 %#', async (phase, denied, locale) => {
  const retry = phase === '重试'
  failReadback = true
  failure = retry ? { code: 500 } : denied
  const vm = await open(RegistrationConfig, locale)
  if (retry) {
    failure = denied
    await page.get('.read-failure button').trigger('click')
    await flushPromises()
  }
  expect(page.findAll('.el-alert')).toHaveLength(1)
  expect(page.get('.el-alert').text()).toContain(language.global.t('error.forbidden'))
  expect(page.find('[role=switch], .read-failure button').exists()).toBe(false)
  expect(vm.config).toBeNull()
  expect(messages()).toEqual([])
  await vm.handleSave('enabled', false)
  expect(calls('/registration/config/save')).toHaveLength(0)
  expect(calls('/registration/config/get')).toHaveLength(retry ? 2 : 1)
})

test.each([500, 'ETIMEDOUT'])('注册设置读取失败 %s 仅保留页内重试，成功后恢复开关', async error => {
  failReadback = true
  failure = error
  const vm = await open(RegistrationConfig)
  expect(vm.config).toBeNull()
  expect(page.find('[role=switch]').exists()).toBe(false)
  expect(calls('/registration/config/get')).toHaveLength(1)
  await vm.handleSave('enabled', false)
  expect(calls('/registration/config/save')).toHaveLength(0)
  failReadback = false
  await page.get('.read-failure button').trigger('click')
  await flushPromises()
  expect(calls('/registration/config/get')).toHaveLength(2)
  expect(page.findAll('[role=switch]')).toHaveLength(2)
  expect(page.find('.read-failure').exists()).toBe(false)
  expect(messages()).toEqual([])
})

test.each([401, { code: 401 }])('注册设置首次读取会话过期时只由拦截器登出并提示一次 %#', async error => {
  failReadback = true
  failure = error
  const vm = await open(RegistrationConfig, 'en-US')
  expect(user.logout).toHaveBeenCalledOnce()
  expect(messages()).toEqual([en.error.sessionExpired])
  expect(vm.config).toBeNull()
  expect(page.find('[role=switch]').exists()).toBe(false)
  expect(calls('/registration/config/get')).toHaveLength(1)
})

test('注册设置失败且自动回读失败，保留原始原因并提供页内重试', async () => {
  const vm = await open(RegistrationConfig)
  failReadback = true
  await vm.handleSave('enabled', false)
  await flushPromises()
  expect(calls('/registration/config/get')).toHaveLength(2)
  expect(messages()).toEqual([zh.error.serviceUnavailable])
  expect(page.find('.read-failure button').exists()).toBe(true)
})

test.each([403, 500])('注册设置的保存回执需要回读，核对遇到 %i 只提示一次', async status => {
  const config = { enabled: true, requireApproval: true }
  const reply = (revision, enabled) => async requestConfig => ({
    config: requestConfig, status: 200, data: { code: 0, revision, config: { ...config, enabled } }
  })
  request.defaults.adapter.mockImplementationOnce(reply('1'.repeat(24), true))
    .mockImplementationOnce(reply('2'.repeat(24), false))
  const vm = await open(RegistrationConfig)
  failure = status
  failReadback = true
  await vm.handleSave('enabled', false)
  await flushPromises()
  expect(calls('/registration/config/get')).toHaveLength(2)
  expect(vm.config).toBeNull()
  if (status === 403) {
    expect(page.get('.el-alert').text()).toContain(zh.error.forbidden)
    expect(messages()).toEqual([])
  } else expect(messages()).toEqual([zh.error.serviceUnavailable])
})

test.each([401, { code: 401 }])('会话过期只由拦截器提示 %#', async error => {
  const vm = await open(UserManagement)
  vm.showUserDialog(vm.userList[0])
  await flushPromises()
  failure = error
  await vm.handleUserSubmit()
  expect(user.logout).toHaveBeenCalledOnce()
  expect(messages()).toEqual([zh.error.sessionExpired])
})

test.each([UserManagement, NotifyConfig])('管理操作失败时不向控制台输出请求对象 %#', async component => {
  const vm = await open(component)
  const log = vi.spyOn(console, 'error').mockImplementation(() => {})
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  if (component === UserManagement) {
    await vm.handleApproveUser(vm.userList[0])
    await vm.handleDeleteUser(vm.userList[0])
    vm.showResetPasswordDialog(vm.userList[0])
    Object.assign(vm.resetForm, { newPassword: 'Fixture123', confirmPassword: 'Fixture123' })
    await flushPromises()
    await vm.handleResetPassword()
    expect(calls('/user/resetPassword')).toHaveLength(1)
    expect(messages()).toEqual(Array(3).fill(zh.error.serviceUnavailable))
  } else {
    await vm.handleDeleteNotify(vm.notifyConfigList[0])
    expect(messages()).toEqual([zh.error.serviceUnavailable])
  }
  expect(log).not.toHaveBeenCalled()
})

const providerList = '/notify/providers'
const channelList = '/notify/config/list'
const channelReads = [providerList, channelList]

// Only delay one read in the next refresh. The other (and any future reads) uses the normal adapter.
function delayChannelRead(path) {
  const gate = Promise.withResolvers()
  const respond = request.defaults.adapter.getMockImplementation()
  let waiting = true
  request.defaults.adapter.mockImplementation(async config => {
    if (config.url !== path || !waiting) return respond(config)
    waiting = false
    const code = await gate.promise
    return { config, status: 200, data: { ...rows[path], code } }
  })
  return gate
}

test.each(channelReads.flatMap(path => [
  [path, 403, 'zh-CN'],
  [path, { code: 403 }, 'en-US'],
  [path, { code: 0, data: { code: 403 } }, 'zh-CN']
]))('通知读取 %s 撤权时清空编辑及另一项迟到的数据，重新授权后才能恢复 %#', async (path, denied, locale) => {
  const vm = await open(NotifyConfig, locale)
  const row = vm.notifyConfigList[0]
  vm.selectNotifyConfig(row)
  vm.showNotifyDrawer(row)
  vm.notifyForm.configData.secret = 'fixture-draft'
  await flushPromises()
  expect(vm.notifyDrawerVisible).toBe(true)
  expect(vm.canSubmit).toBe(true)
  const delayed = delayChannelRead(path === providerList ? channelList : providerList)
  failedRead = path
  failure = denied
  const refreshing = vm.reload()
  await flushPromises()
  expect(vm.notifyDrawerVisible).toBe(false)
  expect(vm.notifyForm.configData).toEqual({})
  expect(vm.currentProviderFields).toEqual([])
  expect(vm.selectedNotifyId).toBe('')
  expect(vm.notifyConfigList).toEqual([])
  expect(vm.notifyProviders).toEqual([])
  expect(page.get('.el-alert').text()).toContain(language.global.t('error.forbidden'))
  expect(page.find('.read-failure, .notify-container').exists()).toBe(false)
  expect(page.get('.page-heading button').element.disabled).toBe(true)
  delayed.resolve(0)
  await refreshing
  await flushPromises()
  expect(vm.notifyConfigList).toEqual([])
  expect(vm.notifyProviders).toEqual([])
  expect(vm.canSubmit).toBe(false)
  vm.showNotifyDrawer(row)
  await vm.handleNotifySubmit()
  await vm.handleTestNotify(row)
  await vm.handleNotifyStatusChange(row, 'enable')
  expect(vm.notifyDrawerVisible).toBe(false)
  expect(calls('/notify/config/save')).toHaveLength(0)
  expect(calls('/notify/config/test')).toHaveLength(0)
  expect(messages()).toEqual([])
  failedRead = ''
  await vm.reload()
  await flushPromises()
  expect(page.find('.el-alert').exists()).toBe(false)
  expect(page.findAll('.notify-item')).toHaveLength(1)
  vm.showNotifyDrawer(vm.notifyConfigList[0])
  expect(vm.canSubmit).toBe(true)
  expect(vm.notifyForm.configData).toEqual({})
})

test.each(channelReads)('通知读取 %s 旧拒绝不能覆盖新一轮的成功', async path => {
  const vm = await open(NotifyConfig)
  const delayed = delayChannelRead(path)
  const old = vm.reload()
  await flushPromises()
  await vm.reload()
  vm.showNotifyDrawer(vm.notifyConfigList[0])
  delayed.resolve(403)
  await old
  await flushPromises()
  expect(vm.canSubmit).toBe(true)
  expect(vm.notifyDrawerVisible).toBe(true)
  expect(page.find('.read-failure, .el-alert').exists()).toBe(false)
  expect(messages()).toEqual([])
})

test.each(channelReads)('通知读取 %s 网络故障可重试，重试撤权时不再提供重复操作', async path => {
  failedRead = path
  failure = 'ERR_NETWORK'
  const vm = await open(NotifyConfig)
  expect(page.findAll('.read-failure')).toHaveLength(1)
  expect(page.get('.page-heading button').element.disabled).toBe(true)
  expect(messages()).toEqual([])
  failedRead = ''
  await page.get('.read-failure button').trigger('click')
  await flushPromises()
  expect(page.findAll('.notify-item')).toHaveLength(1)
  expect(page.get('.page-heading button').element.disabled).toBe(false)
  failedRead = path
  failure = 503
  await vm.reload()
  await flushPromises()
  failure = 403
  await page.get('.read-failure button').trigger('click')
  await flushPromises()
  expect(page.get('.el-alert').text()).toContain(zh.error.forbidden)
  expect(page.find('.read-failure button, .notify-container').exists()).toBe(false)
  expect(calls(path)).toHaveLength(4)
  expect(messages()).toEqual([])
})

test.each([
  [false, 0], [true, 0], [true, 409], [true, 503]
])('通知读取提供者被拒后，先前启停的回执不得触发旧渠道回读或污染新授权 %#', async (recover, code) => {
  const vm = await open(NotifyConfig)
  const saved = Promise.withResolvers()
  request.defaults.adapter.mockImplementationOnce(async config => {
    await saved.promise
    if (code === 503) throw new AxiosError('raw diagnostic', 'ERR_BAD_RESPONSE', config, undefined, { status: code, config })
    return { config, data: { code } }
  })
  const pending = vm.handleNotifyStatusChange(vm.notifyConfigList[0], 'enable')
  await flushPromises()
  expect(calls('/notify/config/save')).toHaveLength(1)
  failedRead = providerList
  failure = 403
  await vm.reload()
  if (recover) {
    failedRead = ''
    await vm.reload()
  }
  saved.resolve()
  await pending
  await flushPromises()
  expect(calls(channelList)).toHaveLength(recover ? 3 : 2)
  expect(messages()).toEqual([])
  if (recover) {
    expect(vm.notifyConfigList).toHaveLength(1)
    expect(vm.notifyConfigList[0].conflict).toBe(false)
    expect(page.find('.notify-version, .el-alert').exists()).toBe(false)
  } else {
    expect(vm.notifyConfigList).toEqual([])
    expect(page.get('.el-alert').text()).toContain(zh.error.forbidden)
  }
})

async function openPersonalCenter(path) {
  user.role = 'user'
  const vm = await open(Profile, 'en-US')
  if (path.startsWith('/user/token/')) {
    vm.activeTab = 'token'
    await flushPromises()
  }
  return vm
}

test.each([profilePath, tokensPath, scopesPath])('个人中心 %s 拒绝后只显示页内权限提示，不重试且不保留过期内容', async path => {
  const vm = await openPersonalCenter(path)
  failedRead = path
  vm.profileForm.email = 'draft@example.invalid'
  for (const problem of [403, { code: 403 }, { code: 0, data: { code: 403 } }]) {
    failure = problem
    await vm.loadPage(true)
    await flushPromises()
    expect(messages()).toEqual([])
    expect(page.text().split(en.error.forbidden)).toHaveLength(2)
    expect(page.find('.read-failure').exists()).toBe(false)
    if (path === profilePath) {
      expect(vm.editable).toBe(false)
      expect(vm.profileForm.email).toBe('')
    } else {
      expect(vm.editable).toBe(true)
      expect(page.get('.token-toolbar button').element.disabled).toBe(true)
      vm.showCreateTokenDialog()
      expect(vm.tokenDialogVisible).toBe(false)
      if (path === tokensPath) expect(vm.tokens).toEqual([])
      else {
        expect(vm.scopeGroups).toEqual([])
        expect(vm.tokens).toHaveLength(1)
      }
    }
  }
  expect(calls(path)).toHaveLength(4)
  expect(user.logout).not.toHaveBeenCalled()
})

test.each([profilePath, tokensPath, scopesPath])('个人中心 %s 临时失败只保留一个重试入口，恢复后才允许操作', async path => {
  failedRead = path
  failure = 'ERR_NETWORK'
  const vm = await openPersonalCenter(path)
  expect(messages()).toEqual([])
  expect(page.findAll('.read-failure')).toHaveLength(1)
  expect(page.get('.token-toolbar button').element.disabled).toBe(true)
  failedRead = ''
  await page.get('.read-failure button').trigger('click')
  await flushPromises()
  expect(calls(path)).toHaveLength(2)
  expect(page.find('.read-failure').exists()).toBe(false)
  expect(vm.editable).toBe(true)
  if (path !== profilePath) expect(page.get('.token-toolbar button').element.disabled).toBe(false)
  expect(messages()).toEqual([])
})

test.each([
  '/user/profile/update', '/user/avatar/upload', '/user/password/change', '/user/token/create', '/user/token/setStatus'
])('个人中心 %s 保存只反馈一次，拒绝不改状态、不显示原文或误登出', async path => {
  const vm = await openPersonalCenter(path)
  const toggle = () => vm.handleToggleStatus(vm.tokens[0], false)
  let submit = toggle
  if (path === '/user/profile/update') {
    vm.profileForm.email = 'sample@example.invalid'
    vi.spyOn(vm.profileFormRef, 'validate').mockResolvedValue(true)
    submit = () => vm.handleSaveProfile()
  } else if (path === '/user/avatar/upload') {
    submit = () => vm.handleAvatarUpload({ file: new File(['sample'], 'sample.png') })
  } else if (path === '/user/password/change') {
    vm.activeTab = 'password'
    vi.spyOn(vm.pwdFormRef, 'validate').mockResolvedValue(true)
    submit = () => vm.handleChangePassword()
  } else if (path === '/user/token/create') {
    vm.showCreateTokenDialog()
    await flushPromises()
    vm.tokenForm.name = 'sample'
    vi.spyOn(vm.tokenFormRef, 'validate').mockResolvedValue(true)
    submit = () => vm.handleCreateToken()
  }
  for (const [error, key] of [
    [403, 'forbidden'], [{ code: 403, msg: 'raw diagnostic' }, 'forbidden'],
    [{ code: 0, data: { code: 403 }, avatar: 'wrong', token: 'wrong' }, 'forbidden'],
    [503, 'serviceUnavailable'], ['ERR_NETWORK', 'networkError'],
    [401, 'sessionExpired'], [{ code: 401 }, 'sessionExpired'], [{ code: 0, data: { code: 401 } }, 'sessionExpired']
  ]) {
    failure = error
    notify.mockClear()
    user.logout.mockClear()
    await submit()
    await flushPromises()
    expect(messages()).toEqual([en.error[key]])
    expect(user.logout).toHaveBeenCalledTimes(key === 'sessionExpired' ? 1 : 0)
    expect(vm.currentRevealToken).toBe('')
    expect(vm.profileForm.avatar).toBe('')
    if (path === '/user/token/setStatus') expect(vm.tokens[0].status).toBe('enable')
    if (path === '/user/token/create' && key === 'forbidden') {
      expect(vm.tokenDialogVisible).toBe(false)
      expect(vm.tokenForm.name).toBe('')
      expect(vm.canCreateToken).toBe(false)
      expect(vm.editable).toBe(true)
      expect(vm.tokens).toHaveLength(1)
      const before = calls(path).length
      vm.showCreateTokenDialog()
      await submit()
      expect(vm.tokenDialogVisible).toBe(false)
      expect(calls(path)).toHaveLength(before)
      expect(messages()).toEqual([en.error.forbidden])
      await vm.loadPage(true)
      await flushPromises()
      expect(vm.canCreateToken).toBe(true)
      vm.showCreateTokenDialog()
      await flushPromises()
      vm.tokenForm.name = 'sample'
      vi.spyOn(vm.tokenFormRef, 'validate').mockResolvedValue(true)
    }
  }
  expect(calls(path)).toHaveLength(8)
})

test('管理页上传头像同样由编辑器本地化处理拒绝和网络故障，过期由拦截器处理', async () => {
  const vm = await open(UserManagement)
  vm.showUserDialog(vm.userList[0])
  for (const [error, message] of [[403, zh.error.forbidden], [503, zh.error.serviceUnavailable], [401, zh.error.sessionExpired]]) {
    failure = error
    notify.mockClear()
    await vm.handleAvatarUpload({ file: new File(['sample'], 'sample.png') })
    expect(messages()).toEqual([message])
  }
})

test.each([
  [profilePath, 401], [tokensPath, { code: 401 }], [scopesPath, { code: 0, data: { code: 401 } }]
])('个人中心 %s 会话过期只提示一次，清除旧表单且不显示重试', async (path, problem) => {
  failedRead = path
  failure = problem
  const vm = await openPersonalCenter(path)
  expect(messages()).toEqual([en.error.sessionExpired])
  expect(user.logout).toHaveBeenCalledOnce()
  expect(vm.editable).toBe(false)
  expect(vm.profileForm.username).toBe('')
  expect(vm.tokens).toEqual([])
  expect(vm.scopeGroups).toEqual([])
  expect(page.find('.read-failure').exists()).toBe(false)
})

test.each([403, 503])('个人中心令牌列表和范围同时返回 %s，合并提示且只重试临时错误', async code => {
  const vm = await openPersonalCenter(profilePath)
  failReadback = true
  failure = code
  vm.activeTab = 'token'
  await flushPromises()
  vm.activeTab = 'info'
  await flushPromises()
  vm.activeTab = 'token'
  await flushPromises()
  expect(messages()).toEqual([])
  expect(calls(tokensPath)).toHaveLength(1)
  expect(calls(scopesPath)).toHaveLength(1)
  failReadback = false
  if (code === 403) {
    expect(page.find('.read-failure').exists()).toBe(false)
    expect(page.text().split(en.error.forbidden)).toHaveLength(2)
    await vm.loadPage(true)
  } else {
    expect(page.findAll('.read-failure')).toHaveLength(1)
    await page.get('.read-failure button').trigger('click')
  }
  await flushPromises()
  expect(calls(tokensPath)).toHaveLength(2)
  expect(calls(scopesPath)).toHaveLength(2)
  expect(page.get('.token-toolbar button').element.disabled).toBe(false)
})

test.each(['菜单撤销', '切换会话', '关闭抽屉', '离开页面'])('通知隐私：%s 时销毁可输入的凭据和清除标志', async reason => {
  const vm = await open(NotifyConfig)
  const channel = vm.notifyConfigList[0]
  vm.showNotifyDrawer(channel)
  await flushPromises()
  const draft = vm.notifyForm
  draft.configData.secret = 'synthetic-value'
  draft.clearSecrets = ['url']
  const pending = Promise.withResolvers()
  vi.spyOn(vm.notifyFormRef, 'validate').mockReturnValueOnce(pending.promise)
  const saving = vm.handleNotifySubmit()
  if (reason === '关闭抽屉') page.getComponent({ name: 'ElDrawer' }).vm.$emit('close')
  if (reason === '菜单撤销') user.allow = false
  if (reason === '切换会话') user.loginRevision++
  if (reason === '离开页面') {
    page.unmount()
    page = null
  }
  pending.resolve(true)
  await saving
  await flushPromises()
  expect(calls('/notify/config/save')).toHaveLength(0)
  expect(draft.configData).toEqual({})
  expect(draft.clearSecrets).toEqual([])
  expect(vm.notifyForm.configData).toEqual({})
  expect(vm.currentProviderFields).toEqual([])
  if (reason === '关闭抽屉') {
    expect(vm.notifyConfigList).toHaveLength(1)
    vm.showNotifyDrawer(channel)
    expect(vm.canSubmit).toBe(true)
    expect(vm.notifyForm.configData).toEqual({})
    return
  }
  expect(vm.notifyConfigList).toEqual([])
  expect(vm.notifyProviders).toEqual([])
  user.allow = true
  await vm.reload()
  const reads = reason === '菜单撤销' ? 2 : 1
  expect(calls(channelList)).toHaveLength(reads)
  expect(calls(providerList)).toHaveLength(reads)
  expect(vm.notifyDrawerVisible).toBe(false)
  expect(messages()).toEqual([])
})

test.each([
  ['保存', 403], ['抽屉测试', { code: 403 }], ['启停', { code: 0, data: { code: 403 } }],
  ['详情测试', 403], ['删除', 403]
])('通知隐私：%s 收到拒绝后清空授权数据，只保留页内提示', async (action, denied) => {
  const vm = await open(NotifyConfig, 'en-US')
  const row = vm.notifyConfigList[0]
  vm.selectNotifyConfig(row)
  failure = denied
  if (action === '启停') await vm.handleNotifyStatusChange(row, 'enable')
  else if (action === '删除') {
    vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
    await vm.handleDeleteNotify(row)
  } else if (action === '详情测试') await vm.handleTestNotify(row)
  else {
    vm.showNotifyDrawer(row)
    await flushPromises()
    vm.notifyForm.configData.secret = 'synthetic-value'
    if (action === '保存') await vm.handleNotifySubmit()
    else await vm.handleTestNotifyForm()
  }
  await flushPromises()
  expect(vm.notifyDrawerVisible).toBe(false)
  expect(vm.notifyForm.configData).toEqual({})
  expect(vm.selectedNotifyId).toBe('')
  expect(vm.notifyConfigList).toEqual([])
  expect(vm.notifyProviders).toEqual([])
  expect(calls(channelList)).toHaveLength(1)
  expect(messages()).toEqual([])
  expect(page.get('.el-alert').text()).toContain(en.error.forbidden)
  expect(page.find('.read-failure, .notify-container').exists()).toBe(false)
  await vm.handleTestNotify(row)
  await vm.handleNotifyStatusChange(row, 'enable')
  expect(request.defaults.adapter).toHaveBeenCalledTimes(3)
})

test.each([0, 403, 409, 503])('通知隐私：离开页面后忽略启停结果 %s 且不再回读', async code => {
  const vm = await open(NotifyConfig)
  const gate = Promise.withResolvers()
  request.defaults.adapter.mockImplementationOnce(async config => {
    await gate.promise
    if (code === 503) throw new AxiosError('diagnostic', 'ERR_BAD_RESPONSE', config, undefined, { status: 503, config })
    return { config, data: { code } }
  })
  const pending = vm.handleNotifyStatusChange(vm.notifyConfigList[0], 'enable')
  await flushPromises()
  expect(calls('/notify/config/save')).toHaveLength(1)
  page.unmount()
  page = null
  gate.resolve()
  await pending
  expect(messages()).toEqual([])
  expect(calls(channelList)).toHaveLength(1)
})

test('通知隐私：未获通知管理权限时不取配置，撤权再授权后旧操作不能提前释放新版锁', async () => {
  user.allow = false
  const vm = await open(NotifyConfig)
  expect(request.defaults.adapter).not.toHaveBeenCalled()
  expect(page.get('.el-alert').text()).toContain(zh.error.forbidden)
  user.allow = true
  await vm.reload()
  const delayed = () => {
    const gate = Promise.withResolvers()
    request.defaults.adapter.mockImplementationOnce(async config => ({ config, data: { code: await gate.promise } }))
    return gate
  }
  const old = delayed()
  const first = vm.handleTestNotify(vm.notifyConfigList[0])
  await flushPromises()
  user.allow = false
  user.allow = true
  await vm.reload()
  const next = delayed()
  const row = vm.notifyConfigList[0]
  const second = vm.handleTestNotify(row)
  await flushPromises()
  expect(calls('/notify/config/test')).toHaveLength(2)
  old.resolve(403)
  await first
  expect(row.testing).toBe(true)
  expect(vm.notifyConfigList).toHaveLength(1)
  expect(messages()).toEqual([])
  next.resolve(0)
  await second
  expect(row.testing).toBe(false)
  expect(messages()).toEqual([zh.settings.testSuccess])
})

test.each(['同一账号', '其他账号', '本人', '打开中切换'])('重新打开密码重置框时不保留上次的明文开关：%s', async kind => {
  const vm = await open(UserManagement)
  vm.userList = [...vm.userList, { ...vm.userList[0], id: user.userId }, { ...vm.userList[0], id: 'another' }]
  const fields = () => page.findAll('.el-drawer.open input')
  vm.showResetPasswordDialog(vm.userList[kind === '本人' ? 1 : 0])
  await flushPromises()
  expect(fields()).toHaveLength(kind === '本人' ? 3 : 2)
  for (const input of fields()) await input.setValue('Example1234')
  const buttons = page.findAll('.el-input__password')
  expect(buttons).toHaveLength(fields().length)
  for (const button of buttons) await button.trigger('click')
  expect(fields().every(input => input.element.type === 'text')).toBe(true)
  if (kind !== '打开中切换') {
    vm.resetPasswordVisible = false
    await flushPromises()
  }
  vm.showResetPasswordDialog(vm.userList[kind === '本人' ? 1 : kind === '同一账号' ? 0 : 2])
  await flushPromises()
  expect(fields()).toHaveLength(kind === '本人' ? 3 : 2)
  for (const input of fields()) {
    expect(input.element.value).toBe('')
    await input.setValue('Next1234')
    expect(input.element.type).toBe('password')
  }
  expect(calls('/user/resetPassword')).toEqual([])
})

test.each(['切换页签', '刷新失败'])('个人中心口令重新遮掩，%s', async kind => {
  const vm = await open(Profile)
  vm.activeTab = 'password'
  await flushPromises()
  const fields = () => page.findAll('#pane-password input')
  expect(fields()).toHaveLength(3)
  for (const input of fields()) await input.setValue('Example1234')
  for (const button of page.findAll('#pane-password .el-input__password')) await button.trigger('click')
  expect(fields().every(input => input.element.type === 'text')).toBe(true)
  if (kind === '切换页签') {
    vm.activeTab = 'info'
    await flushPromises()
    vm.activeTab = 'password'
  } else {
    failedRead = profilePath
    await vm.loadPage(true)
    failedRead = ''
    await vm.loadPage(true)
  }
  await flushPromises()
  expect(fields()).toHaveLength(3)
  for (const input of fields()) {
    expect(input.element.value).toBe(kind === '切换页签' ? 'Example1234' : '')
    expect(input.element.type).toBe('password')
  }
})

test.each(['handleDeleteUser', 'handleApproveUser'])('%s 的确认文案绑定打开时的账号，切换语言后保留目标', async method => {
  const vm = await open(UserManagement)
  const approve = method === 'handleApproveUser'
  const name = 'Alice-<b>Review</b>'
  const row = { ...vm.userList[0], username: name, status: 'pending' }
  vm.userList = [row]
  const outcome = vm[method](vm.userList[0])
  try {
    for (const locale of ['zh-CN', 'en-US']) {
      vm.$i18n.locale = locale
      await flushPromises()
      const prompt = document.querySelector('.admin-prompt')
      expect(prompt).toBeTruthy()
      expect(prompt.textContent).toContain(name)
      expect(prompt.querySelector('b')).toBeNull()
      expect(prompt.querySelector('.el-dialog__footer .el-button:last-child').textContent.trim())
        .toBe(language.global.t(approve ? 'userManagement.actions.approve' : 'common.delete'))
    }
  } finally {
    vm.access.prompt.value?.finish(false)
    await outcome
  }
  expect(calls(approve ? '/user/approve' : '/user/delete')).toHaveLength(0)
})

test.each(['handleDeleteUser', 'handleApproveUser'])('%s 确认期间同一行改名不再提交', async method => {
  const vm = await open(UserManagement)
  vm.userList = [{ ...vm.userList[0], status: 'pending' }]
  const row = vm.userList[0]
  const pending = vm[method](row)
  row.username = 'replacement'
  expect.soft(vm.access.prompt.value.content().message).toContain('sample')
  vm.access.prompt.value.finish(true)
  await pending
  expect(calls(method === 'handleApproveUser' ? '/user/approve' : '/user/delete')).toEqual([])
  expect(vm.pendingRows.size).toBe(0)
  expect(messages()).toEqual([zh.accountFeedback.accountChanged])
})

test.each(['username', 'role', 'status', 'missing', 'restored'])('重置目标已变化，立即清空旧口令并禁止提交 · %s', async field => {
  const { vm, save } = await prepareWrite('/user/resetPassword', UserManagement, 'handleResetPassword')
  const original = { ...vm.userList[0] }
  if (field === 'missing' || field === 'restored') vm.userList = []
  else vm.userList = [{ ...original, [field]: field === 'role' ? 'admin' : field === 'status' ? 'disable' : 'changed' }]
  if (field === 'restored') vm.userList = [original]
  await flushPromises()
  await save()
  expect(calls('/user/resetPassword')).toHaveLength(0)
  expect(vm.resetForm).toMatchObject({ oldPassword: '', newPassword: '', confirmPassword: '' })
  expect(page.get('.el-drawer.open .el-alert').text()).toContain(zh.accountFeedback.accountChanged)
  expect(page.get('.el-drawer.open .el-drawer__footer .el-button--primary').element.disabled).toBe(true)
  vm.$i18n.locale = 'en-US'
  await flushPromises()
  expect(page.get('.el-drawer.open .el-alert').text()).toContain(en.accountFeedback.accountChanged)
  vm.resetPasswordVisible = false
  vm.userList = [original]
  vm.showResetPasswordDialog(vm.userList[0])
  await flushPromises()
  expect(page.find('.el-drawer.open .el-alert').exists()).toBe(false)
  expect(page.get('.el-drawer.open .el-drawer__footer .el-button--primary').element.disabled).toBe(false)
})

test('重置账号在校验中改名，即使旧校验成功也不能提交', async () => {
  const { vm, save } = await prepareWrite('/user/resetPassword', UserManagement, 'handleResetPassword')
  const check = Promise.withResolvers()
  vi.spyOn(vm.resetFormRef, 'validate').mockReturnValueOnce(check.promise)
  const pending = save()
  vm.userList = [{ ...vm.userList[0], username: 'renamed' }]
  check.resolve(true)
  await pending
  expect(calls('/user/resetPassword')).toHaveLength(0)
  expect(vm.resetForm.newPassword).toBe('')
})

test('重置目标随语言切换仍可识别，重新读取同一账号后提交体只包含原始必要字段', async () => {
  const { vm, save } = await prepareWrite('/user/resetPassword', UserManagement, 'handleResetPassword')
  for (const locale of ['zh-CN', 'en-US']) {
    vm.$i18n.locale = locale
    await flushPromises()
    const target = page.get('.reset-target')
    expect(target.text()).toContain(language.global.t('user.userName'))
    expect(target.get('bdi').text()).toBe('sample')
  }
  await vm.reload()
  await flushPromises()
  await save()
  const sent = calls('/user/resetPassword')
  expect(sent).toHaveLength(1)
  expect(JSON.parse(sent[0][0].data)).toEqual({ id: 'other', newPassword: 'Fixture123' })
  vm.resetPasswordVisible = false
  await flushPromises()
  expect(page.find('.reset-target').exists()).toBe(false)
})

test.each(['zh-CN', 'en-US'])('角色显示名相同，%s 下按角色键区分账号并保留选项值', async locale => {
  const vm = await open(UserManagement, locale)
  const displayName = 'R'.repeat(64)
  const names = ['first-reviewer', 'second-reviewer']
  vm.roleOptions = names.map(name => ({ name, displayName }))
  vm.userList = names.map((role, i) => ({ id: String(i), role, username: 'example' + i, status: 'enable' }))
  await flushPromises()
  expect(vm.roleLabel(names[0])).not.toBe(vm.roleLabel(names[1]))
  names.forEach(name => {
    expect(vm.roleLabel(name)).toContain(displayName)
    expect(vm.roleLabel(name)).toContain(name)
  })
  vm.showUserDialog(vm.userList[1])
  await flushPromises()
  expect(vm.userForm.role).toBe(names[1])
  expect(vm.assignableRoles.map(r => r.name)).toEqual(names)
  vm.roleOptions = [{ name: names[0], displayName }, { name: names[1], displayName: 'Distinct' }]
  expect(vm.roleLabel(names[0])).toBe(displayName)
  expect(vm.roleLabel(names[1])).toBe('Distinct')
})
