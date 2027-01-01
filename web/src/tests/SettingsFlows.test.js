import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import { createRequire } from 'node:module'
import { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import UserManagement from '@/views/settings/UserManagement.vue'
import RoleManagement from '@/views/settings/RoleManagement.vue'
import NotifyConfig from '@/views/settings/NotifyConfig.vue'
import RegistrationConfig from '@/views/settings/RegistrationConfig.vue'
import OrganizationManagement from '@/views/settings/OrganizationManagement.vue'
import Profile from '@/views/Profile.vue'
import Login from '@/views/Login.vue'

let otherTab = false
const fixture = reactive({
  orgAccess: true, loginRevision: 1, isCurrentLogin: () => !otherTab,
  userId: 'me', username: 'fixture', role: 'reviewer', isAdmin: false, profile: {},
  canAccess: path => path === '/organization' ? fixture.orgAccess
    : path === '/registration-config' ? fixture.isAdmin : ['/user', '/settings-role', '/settings-notify'].includes(path),
  setAvatar: vi.fn(), setProfile: vi.fn(), setUsername: vi.fn(), login: vi.fn(), syncMenus: vi.fn()
})
const navigate = vi.hoisted(() => vi.fn())
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => fixture }))
vi.mock('@/stores/theme', () => ({ useThemeStore: () => ({}) }))
vi.mock('@/stores/locale', () => ({ useLocaleStore: () => ({ currentLocale: 'zh-CN' }) }))
vi.mock('@/stores/branding', () => ({
  DEFAULT_TITLE: 'CSCAN', DEFAULT_LOGO: '/logo.svg', useBrandingStore: () => ({ displayTitle: 'Fixture', logoSrc: '/logo.svg' })
}))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: navigate, replace: navigate, currentRoute: { value: { query: {} } } }), onBeforeRouteLeave: vi.fn(), onBeforeRouteUpdate: vi.fn() }))

// Use the Node entry point so Element Plus can construct async-validator.
const ElementPlus = createRequire(import.meta.url)('element-plus')
let page, replies
const calls = path => request.post.mock.calls.filter(([url]) => url === path).map(([, data]) => data)
const waitForRender = async () => { await flushPromises(); await flushPromises() }
async function open(component) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(component, { global: { plugins: [ElementPlus, i18n] } })
  await waitForRender()
  return page.vm
}
const user = { id: 'me', username: 'fixture', status: 'enable', role: 'reviewer', avatar: 'first.png' }
const org = { id: 'org', name: 'test org', status: 'enable', revision: 'rev-1' }
const emptyReferences = { assets: 0, tasks: 0, schedules: 0, history: 0, tokens: 0, businessApps: 0 }
const notice = { id: 'n', revision: 'rev-A', provider: 'local', config: '{}', name: 'A', status: 'disable', messageTemplate: '{{taskName}}' }
beforeEach(() => {
  vi.clearAllMocks()
  for (const method of ['success', 'error', 'warning']) vi.spyOn(feedback, method).mockImplementation(() => {})
  replies = {
    '/user/list': { list: [user], total: 1 },
    '/role/list': { list: [{ name: 'reviewer', displayName: '复核', id: 'r', revision: 'initial' }] },
    '/role/menus/options': { menuPaths: ['/dashboard', '/user', '/settings-mcp'] },
    '/organization/list': { list: [org], total: 1 },
    '/organization/ownership': { ...org, references: emptyReferences },
    '/registration/config/get': { config: { enabled: true, requireApproval: true } },
    '/notify/providers': { list: [{ id: 'local', name: 'fixture', configFields: [] }] },
    '/notify/config/list': { list: [notice] },
    '/user/profile/get': user, '/user/token/list': { list: [] }, '/user/token/scopes': { list: [] }
  }
  request.post.mockImplementation(async (path, data) => {
    const reply = replies[path]
    if (!reply) throw new Error('Unexpected fixture request ' + path)
    return { code: 0, ...await (typeof reply === 'function' ? reply(data) : reply) }
  })
})
afterEach(() => {
  page?.unmount()
  otherTab = false
  Object.assign(fixture, { role: 'reviewer', userId: 'me', isAdmin: false, orgAccess: true, loginRevision: 1 })
  page = null
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

test.each([
  [UserManagement, '/user/list'], [RoleManagement, '/role/list'], [NotifyConfig, '/notify/config/list']
])('%# 读取错误和真正空结果区分，重试失败不显示旧行', async (component, path) => {
  const good = replies[path]
  replies[path] = { code: 500 }
  const vm = await open(component)
  expect(page.find('.read-failure').exists()).toBe(true)
  expect(page.find('.el-table, .notify-select').exists()).toBe(false)
  replies[path] = good
  await page.get('.read-failure button').trigger('click')
  await waitForRender()
  expect(page.find('.el-table__row, .notify-select').exists()).toBe(true)
  replies[path] = () => Promise.reject(new Error('offline'))
  vm.reload()
  await waitForRender()
  expect(page.find('.read-failure').exists()).toBe(true)
  expect(page.find('.el-table__row, .notify-select').exists()).toBe(false)
  replies[path] = { list: [], total: 0 }
  vm.reload()
  await waitForRender()
  expect(page.find('.read-failure').exists()).toBe(false)
  expect(page.find('.el-table__empty-block, .el-empty').exists()).toBe(true)
})

test('用户分页、精确角色、搜索和审核回读保持当前条件，旧请求不能覆盖', async () => {
  const users = Array.from({ length: 101 }, (_, n) => ({
    id: String(n + 1), username: 'sample' + (n + 1), role: n === 100 ? 'reviewer' : 'user',
    status: n === 100 ? 'pending' : 'enable'
  }))
  const gate = Promise.withResolvers()
  replies['/user/list'] = ({ page, pageSize, search, role }) => {
    if (search === 'old') return gate.promise
    const rows = users.filter(r => (!role || role === r.role) && r.username.includes(search))
    return { total: rows.length, list: rows.slice((page - 1) * pageSize, page * pageSize) }
  }
  const vm = await open(UserManagement)
  expect(vm.userTotal).toBe(101)
  vm.currentPage = 11
  await waitForRender()
  expect(vm.userList[0].username).toBe('sample101')
  vm.searchKeyword = 'old'
  await waitForRender()
  vm.searchKeyword = 'sample101'
  vm.filterRole = 'reviewer'
  await waitForRender()
  gate.resolve({ total: 0, list: [] })
  await waitForRender()
  expect(vm.currentPage).toBe(1)
  expect(vm.userTotal).toBe(1)
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  replies['/user/approve'] = () => { users[100].status = 'enable'; return {} }
  await vm.handleApproveUser(vm.userList[0])
  await waitForRender()
  expect(calls('/user/list').at(-1)).toMatchObject({ page: 1, search: 'sample101', role: 'reviewer' })
  expect(vm.userList[0].status).toBe('enable')
})

test('注册配置首次失败禁止写入，保存期间锁定，明确失败和网络中断均回读', async () => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const path = '/registration/config/get'
  const known = replies[path]
  replies[path] = { code: 500 }
  const vm = await open(RegistrationConfig)
  expect(page.find('.el-switch').exists()).toBe(false)
  await vm.handleSave('enabled', false)
  expect(calls('/registration/config/save')).toHaveLength(0)
  replies[path] = known
  await vm.loadConfig()
  const gate = Promise.withResolvers()
  replies['/registration/config/save'] = () => gate.promise
  const pending = vm.handleSave('enabled', false)
  await vm.handleSave('requireApproval', false)
  expect(calls('/registration/config/save')).toHaveLength(1)
  expect(vm.config.enabled).toBe(true)
  gate.resolve({ code: 500 })
  await pending
  expect(vm.config.enabled).toBe(true)
  replies['/registration/config/save'] = () => Promise.reject(new Error('offline'))
  replies[path] = { code: 500 }
  await vm.handleSave('enabled', false)
  expect(vm.failed).toBe(true)
  expect(vm.config).toBeNull()
  replies[path] = known
  await vm.loadConfig()
  replies['/registration/config/save'] = config => ({ config })
  await vm.handleSave('enabled', false)
  expect(vm.config.enabled).toBe(false)
  expect(page.findAll('[role=switch]').at(-1).attributes('aria-disabled')).toBe('true')
})

test('组织状态单次提交，中断后回读，删除取消和失败均不报成功', async () => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  const gate = Promise.withResolvers()
  replies['/organization/updateStatus'] = () => gate.promise
  const pending = vm.handleOrgStatusChange(vm.orgList[0], 'disable')
  await vm.handleOrgStatusChange(vm.orgList[0], 'disable')
  expect(calls('/organization/updateStatus')).toHaveLength(1)
  gate.reject(new Error('offline'))
  await pending
  expect(calls('/organization/list')).toHaveLength(2)
  expect(vm.orgList[0].status).toBe('enable')
  vi.spyOn(vm.access, 'confirm').mockResolvedValueOnce(false).mockResolvedValue(true)
  replies['/organization/delete'] = { code: 404 }
  await vm.handleDeleteOrg(vm.orgList[0])
  await vm.handleDeleteOrg(vm.orgList[0])
  expect(calls('/organization/delete')).toHaveLength(1)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).toHaveBeenCalled()
})

test('通知渠道列表为空时可用键盘聚焦滚动区域', async () => {
  replies['/notify/config/list'] = { list: [] }
  await open(NotifyConfig)
  const list = page.get('.notify-list-content')
  expect(list.attributes('role')).toBe('region')
  expect(list.attributes('aria-label')).toBe(zh.settings.channelList)
  expect(list.element.tabIndex).toBe(0)
})

test('通知只改名保持原文，修改字段后测试和保存一致，回读展示选中的两项', async () => {
  const vm = await open(NotifyConfig)
  replies['/notify/config/test'] = {}
  replies['/notify/config/save'] = data => {
    replies['/notify/config/list'] = { list: [{ ...data, revision: data.revision + '-new' }] }
    return {}
  }
  vm.selectNotifyConfig(vm.notifyConfigList[0])
  expect(vm.notifyFields.filter(f => f.enabled).map(f => f.key)).toEqual(['taskName'])
  for (const addStatus of [false, true]) {
    vm.showNotifyDrawer(vm.selectedNotify)
    await waitForRender()
    vm.notifyForm.name = 'B'
    vm.notifyForm.fields.status = addStatus
    await vm.handleTestNotifyForm()
    await vm.handleNotifySubmit()
    await waitForRender()
    const saved = calls('/notify/config/save').at(-1)
    expect(saved.revision).toBe(addStatus ? 'rev-A-new' : 'rev-A')
    expect(calls('/notify/config/test').at(-1).revision).toBe(saved.revision)
    expect(saved.keepConfig).toBe(true)
    expect(saved.messageTemplate).toBe(calls('/notify/config/test').at(-1).messageTemplate)
    if (!addStatus) expect(saved.messageTemplate).toBe(notice.messageTemplate)
  }
  expect(vm.notifyFields.filter(f => f.enabled).map(f => f.key)).toEqual(['taskName', 'status'])
})

test('用户头像上传绑定弹窗，取消、重选和迟到响应不会污染下一份表单', async () => {
  const other = { ...user, id: 'other', username: 'other', avatar: '' }
  replies['/user/list'] = { list: [user, other], total: 2 }
  const vm = await open(UserManagement)
  const uploads = [Promise.withResolvers(), Promise.withResolvers(), Promise.withResolvers()]
  let index = 0
  replies['/user/avatar/upload'] = () => uploads[index++].promise
  const upload = () => vm.handleAvatarUpload({ file: new File(['sample'], 'pic.png') })
  vm.showUserDialog(user)
  const prior = upload()
  vm.userDialogVisible = false
  vm.showUserDialog(vm.userList[1])
  uploads[0].resolve({ avatar: 'late' })
  await prior
  expect(vm.userForm.avatar).toBe('')
  const older = upload()
  const latest = upload()
  await vm.handleUserSubmit()
  expect(calls('/user/update')).toHaveLength(0)
  uploads[2].resolve({ avatar: 'new' })
  await latest
  uploads[1].resolve({ avatar: 'old' })
  await older
  expect(vm.userForm.avatar).toBe('new')
  replies['/user/update'] = {}
  await vm.handleUserSubmit()
  expect(calls('/user/update')[0]).toEqual({ id: 'other', username: 'other', avatar: 'new', role: 'reviewer', status: 'enable' })
})

function localizedRoles() {
  return [
    ...['superadmin', 'admin', 'user'].map(name => ({
      id: name, name, revision: 'initial', isBuiltIn: true, ...zh.roleManagement.defaults[name]
    })),
    { id: 'r', name: 'reviewer', displayName: '风控组', description: '人工复核', revision: 'initial' }
  ]
}

test.each([
  ['角色', RoleManagement, '/role/list', localizedRoles()[0]],
  ['组织', OrganizationManagement, '/organization/list', org]
])('%s 描述可用键盘聚焦或鼠标查看全文，空描述不产生额外焦点', async (_, component, path, row) => {
  const custom = '内部跨区域复核组 '.repeat(12).trim()
  replies[path] = { list: [
    row,
    { ...row, name: 'custom', id: 'custom', description: custom, isBuiltIn: false },
    { ...row, name: 'empty', id: 'empty', description: '', isBuiltIn: false }
  ], total: 3 }
  const vm = await open(component)
  for (const [locale, dict] of [['zh-CN', zh], ['en-US', en]]) {
    vm.$i18n.locale = locale
    await waitForRender()
    const expected = component === RoleManagement ? [dict.roleManagement.defaults.superadmin.description, custom] : [custom]
    const tips = page.findAllComponents({ name: 'ElTooltip' }).filter(tip => tip.props('popperClass') === 'full-text-tip')
    expect(tips.map(tip => tip.props('content'))).toEqual(expected)
    expect(page.findAll('.list-description[tabindex="0"]').map(cell => cell.text())).toEqual(expected)
    for (const tip of tips) expect(tip.props('trigger')).toEqual(expect.arrayContaining(['focus', 'hover']))
  }
})

test('内置角色名称、说明、菜单分组和搜索随语言切换，保存时不写入译文', async () => {
  replies['/role/list'] = { list: localizedRoles() }
  replies['/role/menus/options'] = { menuPaths: ['/dashboard', '/user', '/task', '/task/create', '/cron-task/create', '/task/detail'] }
  replies['/role/update'] = {}
  const vm = await open(RoleManagement)
  vm.showRoleDialog(vm.roleList[0])
  await waitForRender()
  expect(vm.displayNameInput).toBe('超级管理员')
  vm.$i18n.locale = 'en-US'
  await waitForRender()
  expect(page.findAll('.role-name').map(n => n.text())).toEqual(['Super Administrator', 'Administrator', 'Standard User', '风控组'])
  expect(page.text()).toContain(en.roleManagement.defaults.user.description)
  expect(page.text()).toContain('人工复核')
  expect(vm.displayNameInput).toBe('Super Administrator')
  expect(vm.descriptionInput).toBe(en.roleManagement.defaults.superadmin.description)
  expect(vm.menuGroups.map(group => group.label)).toEqual(['General', 'Scan center', 'System Management', 'Detail / Form Pages'])
  expect(vm.menuGroups.find(group => group.key === 'tasks').children.map(item => item.label))
    .toEqual([en.navigation.taskManagement, en.menu.TaskCreate, en.menu.CronTaskCreate])
  expect(vm.menuGroups.find(group => group.key === 'extra').children.map(item => item.path)).toEqual(['/task/detail'])
  vm.searchKeyword = 'standard'
  expect(vm.filteredRoleList.map(role => role.name)).toEqual(['user'])
  vm.showRoleDialog(vm.roleList[2])
  await waitForRender()
  vm.selectAllMenus()
  await vm.handleRoleSubmit()
  expect(calls('/role/update')[0]).toMatchObject({ name: 'user', ...zh.roleManagement.defaults.user })
  vm.showRoleDialog(vm.roleList[1])
  vm.displayNameInput = '内部管理员'
  vm.descriptionInput = ''
  vm.$i18n.locale = 'zh-CN'
  await waitForRender()
  expect(vm.displayNameInput).toBe('内部管理员')
  expect(vm.descriptionInput).toBe('')
})

test('停用和待审核账号不可提升为锁定状态的内置管理员', async () => {
  replies['/role/list'] = { list: localizedRoles() }
  const vm = await open(UserManagement)
  vm.showUserDialog()
  const roles = () => vm.assignableRoles.map(r => r.name)
  expect(roles()).toContain('admin')
  for (const status of ['disable', 'pending']) {
    vm.userForm.status = status
    expect(roles()).not.toContain('admin')
    expect(roles()).toContain('user')
  }
  vm.userForm.status = 'enable'
  expect(roles()).toContain('admin')
})

test('账号列表、筛选和分配角色保持角色键，内置角色改名后保留自定义文案', async () => {
  const roles = localizedRoles()
  roles[1].displayName = '区域管理员'
  replies['/role/list'] = { list: roles }
  replies['/user/list'] = { list: roles.map(r => ({ ...user, id: r.id, role: r.name })), total: roles.length }
  const vm = await open(UserManagement)
  const roleWidth = () => page.findAllComponents({ name: 'ElTableColumn' })
    .find(column => column.props('prop') === 'role').props('minWidth')
  const initialWidth = roleWidth()
  vm.showUserDialog()
  vm.$i18n.locale = 'en-US'
  await waitForRender()
  expect(roleWidth()).toBeGreaterThan(initialWidth)
  expect(page.findAll('.role-name').map(n => n.text())).toEqual(['Super Administrator', '区域管理员', 'Standard User', '风控组'])
  expect(vm.assignableRoles.map(r => r.name)).not.toContain('superadmin')
  const options = page.findAllComponents({ name: 'ElOption' }).filter(c => c.props('value') === 'user')
  expect(options.map(c => c.props('label'))).toEqual(['Standard User', 'Standard User'])
  vm.filterRole = 'user'
  await waitForRender()
  expect(calls('/user/list').at(-1).role).toBe('user')
  vm.$i18n.locale = 'zh-CN'
  await waitForRender()
  expect(roleWidth()).toBe(initialWidth)
  expect(vm.roleLabel('user')).toBe('普通用户')
  expect(vm.roleLabel('reviewer')).toBe('风控组')
})

test('新建角色不提供管理员选项，编辑可以显式清空描述', async () => {
  const vm = await open(RoleManagement)
  vm.showRoleDialog()
  await waitForRender()
  expect(page.find('.role-form .el-switch').exists()).toBe(false)
  expect(vm.assignablePaths).toEqual(['/dashboard'])
  Object.assign(vm.roleForm, { name: 'finance', displayName: '财务' })
  replies['/role/create'] = {}
  await vm.handleRoleSubmit()
  expect(calls('/role/create')[0]).not.toHaveProperty('isSuperadmin')
  vm.showRoleDialog({ ...vm.roleList[0], description: 'old' })
  await waitForRender()
  vm.roleForm.description = ''
  replies['/role/update'] = {}
  await vm.handleRoleSubmit()
  expect(calls('/role/update')[0].description).toBe('')
  expect(calls('/role/update')[0].revision).toBe('initial')
})

test('角色取消管理员标记时移除专属菜单，旧版本冲突不重试', async () => {
  const vm = await open(RoleManagement)
  vm.showRoleDialog({ ...vm.roleList[0], isSuperadmin: true, menuPaths: ['/dashboard', '/user'] })
  await waitForRender()
  vm.roleForm.isSuperadmin = false
  expect(vm.roleForm.menuPaths).toEqual(['/dashboard'])
  replies['/role/update'] = { code: 409 }
  await vm.handleRoleSubmit()
  expect(calls('/role/update')[0]).toMatchObject({ menuPaths: ['/dashboard'], isSuperadmin: false, revision: 'initial' })
  expect(vm.versionProblem).toBe(true)
  expect(vm.roleDialogVisible).toBe(true)
  await vm.handleRoleSubmit()
  expect(calls('/role/update')).toHaveLength(1)
})

test.each(['降权', '回读被拒', '已离开', '重新登录', '其他标签接管', '保存失败', '其他角色'])(
  '修改当前角色在列表回读前核验原登录的权限，%s', async phase => {
    fixture.isAdmin = true
    const role = { id: 'r', name: phase === '其他角色' ? 'operator' : fixture.role, displayName: '复核', revision: 'initial',
      isSuperadmin: true, menuPaths: ['/settings-role', '/dashboard'] }
    replies['/role/list'] = { list: [role] }
    replies['/role/menus/options'] = { menuPaths: role.menuPaths }
    const original = fixture.canAccess
    fixture.canAccess = path => path === '/settings-role' ? fixture.isAdmin : original(path)
    const actions = []
    fixture.syncMenus.mockImplementation(async () => {
      actions.push('permissions')
      if (phase === '降权') fixture.isAdmin = false
    })
    try {
      const vm = await open(RoleManagement)
      vm.showRoleDialog(vm.roleList[0])
      await waitForRender()
      vm.roleForm.isSuperadmin = false
      const gate = Promise.withResolvers()
      replies['/role/update'] = () => gate.promise
      replies['/role/list'] = () => {
        actions.push('list')
        return phase === '回读被拒' ? { code: 403 } : { list: [role] }
      }
      const saving = vm.handleRoleSubmit()
      await waitForRender()
      expect(calls('/role/update')).toHaveLength(1)
      if (phase === '已离开') {
        page.unmount()
        page = null
      }
      if (phase === '重新登录') fixture.loginRevision++
      if (phase === '其他标签接管') otherTab = true
      gate.resolve(phase === '保存失败' ? { code: 0, data: { code: 403 } } : {})
      await saving
      if (phase === '降权' || phase === '已离开') expect(actions).toEqual(['permissions'])
      else if (phase === '回读被拒') expect(actions).toEqual(['permissions', 'list'])
      else if (phase === '其他角色') expect(actions).toEqual(['list'])
      else expect(actions).toEqual([])
      if (phase === '降权' || phase === '回读被拒') {
        expect(vm.denied).toBe(true)
        expect(vm.roleList).toEqual([])
        expect(vm.roleDialogVisible).toBe(false)
      }
      if (phase === '已离开' || phase === '重新登录' || phase === '其他标签接管') {
        expect(feedback.success).not.toHaveBeenCalled()
        expect(feedback.error).not.toHaveBeenCalled()
      }
    } finally {
      fixture.canAccess = original
      fixture.syncMenus.mockReset()
    }
  }
)

test('角色无版本只读，显示名拒绝空白和超长，保存时清除首尾空白', async () => {
  const vm = await open(RoleManagement)
  vm.showRoleDialog({ ...vm.roleList[0], revision: undefined })
  expect(vm.isReadonlyRole).toBe(true)
  await vm.handleRoleSubmit()
  expect(calls('/role/update')).toEqual([])
  vm.showRoleDialog(vm.roleList[0])
  await waitForRender()
  replies['/role/update'] = {}
  for (const value of [' ', '汉'.repeat(65)]) {
    vm.roleForm.displayName = value
    await vm.handleRoleSubmit()
    expect(calls('/role/update')).toEqual([])
  }
  vm.roleForm.displayName = '  复核组  '
  await vm.handleRoleSubmit()
  expect(calls('/role/update')[0].displayName).toBe('复核组')
})

test('普通用户的用户名在资料读取中、读取失败和保存中均不可编辑', async () => {
  const read = Promise.withResolvers()
  replies['/user/profile/get'] = () => read.promise
  const vm = await open(Profile)
  const username = () => page.get('.profile-form input[type="text"]').element
  expect(username().disabled).toBe(true)
  read.resolve({ code: 500 })
  await waitForRender()
  expect(username().disabled).toBe(true)
  replies['/user/profile/get'] = user
  await page.get('.read-failure button').trigger('click')
  await waitForRender()
  expect(username().value).toBe(user.username)
  expect(username().disabled).toBe(false)
  const write = Promise.withResolvers()
  replies['/user/profile/update'] = () => write.promise
  vm.profileForm.username = 'tester'
  const pending = vm.handleSaveProfile()
  await waitForRender()
  expect(calls('/user/profile/update')).toEqual([{ username: 'tester' }])
  expect(username().disabled).toBe(true)
  write.resolve({ code: 500 })
  await pending
  await waitForRender()
  expect(username().disabled).toBe(false)
  fixture.isAdmin = true
  await waitForRender()
  expect(username().disabled).toBe(true)
})

test('资料读取失败和缺失状态禁止覆盖，显式状态分别展示，删除头像后以回读为准', async () => {
  const path = '/user/profile/get'
  replies[path] = { code: 500 }
  const vm = await open(Profile)
  for (const state of [{ code: 500 }, { username: 'unknown' }]) {
    replies[path] = state
    await vm.loadProfile()
    expect(page.get('.account-summary').text()).toContain('状态未获取')
    expect(page.get('.profile-form .el-button--primary').attributes('disabled')).toBeDefined()
    await vm.handleSaveProfile()
    expect(calls('/user/profile/update')).toHaveLength(0)
  }
  for (const [status, label] of [['disable', '禁用'], ['pending', '待审核'], ['enable', '启用']]) {
    replies[path] = { ...user, status }
    await vm.loadProfile()
    expect(page.get('.account-summary').text()).toContain(label)
  }
  replies['/user/profile/update'] = data => { replies[path] = { ...user, ...data }; return {} }
  vm.clearAvatar()
  await vm.handleSaveProfile()
  expect(calls('/user/profile/update')[0].avatar).toBe('')
  expect(fixture.setAvatar).toHaveBeenLastCalledWith('')
  expect(vm.profileForm.avatar).toBe('')
})

test.each([
  [400, '用户名已存在', 'usernameTaken'],
  [403, '注册功能未开放，请联系管理员', 'registrationClosed']
])('英文注册页翻译已知错误 %s，不提交登录请求', async (code, msg, key) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, json: async () => ({ code: 0, hasUsers: true, registerEnabled: true }) }))
  const vm = await open(Login)
  vm.$i18n.locale = 'en-US'
  vm.toggleMode()
  await waitForRender()
  replies['/register'] = { code, msg }
  Object.assign(vm.registerForm, { username: 'sample', password: 'Example1234', confirmPassword: 'Example1234' })
  await vm.handleRegister()
  expect(feedback.error).toHaveBeenCalledWith(en.accountFeedback[key])
  expect(fixture.login).not.toHaveBeenCalled()
  expect(vm.isRegisterMode).toBe(code !== 403)
})

test.each([
  [{ status: 'pending' }, null, 'login.pendingApproval'],
  [{ msg: '注册成功，请等待管理员审核' }, null, 'login.pendingApproval'],
  [{ status: 'enable' }, { code: 0 }, ''],
  [{ status: 'enable' }, { code: 500 }, 'accountFeedback.loginAfterRegister']
])('注册回执 %j 仅已启用账号自动登录，登录回执 %j', async (response, login, noticeKey) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValueOnce({ ok: true, json: async () => ({ code: 500 }) })
    .mockResolvedValue({ ok: true, json: async () => ({ code: 0, hasUsers: true, registerEnabled: true }) }))
  const vm = await open(Login)
  expect(page.find('.read-failure').exists()).toBe(true)
  expect(vm.registerEnabled).toBe(false)
  await vm.checkSystemStatus()
  vm.toggleMode()
  await waitForRender()
  replies['/register'] = response
  fixture.login.mockResolvedValue(login)
  Object.assign(vm.registerForm, { username: 'sample', password: 'Example1234', confirmPassword: 'Example1234' })
  await vm.handleRegister()
  await vm.handleRegister()
  expect(calls('/register')).toHaveLength(1)
  expect(fixture.login).toHaveBeenCalledTimes(login ? 1 : 0)
  expect(vm.registrationNotice).toBe(noticeKey)
  expect(vm.isRegisterMode).toBe(false)
  expect(navigate).toHaveBeenCalledTimes(login?.code === 0 ? 1 : 0)
})

test('通知编辑不回填密钥，普通修改保留，清除和替换独立提交，内层失败保留表单', async () => {
  replies['/notify/providers'] = { list: [{ id: 'dingtalk', name: 'fixture', configFields: [
    { name: 'webhookUrl', label: 'Webhook', type: 'text', required: true },
    { name: 'secret', label: 'Secret', type: 'password' }
  ] }] }
  replies['/notify/config/list'] = { list: [{ ...notice, provider: 'dingtalk', configuredSecrets: ['webhookUrl', 'secret'] }] }
  replies['/notify/config/save'] = {}
  const vm = await open(NotifyConfig)
  vm.showNotifyDrawer(vm.notifyConfigList[0])
  await waitForRender()
  expect(vm.notifyForm.configData).toEqual({})
  vm.notifyForm.name = 'rename'
  await vm.handleNotifySubmit()
  expect(calls('/notify/config/save')[0]).toMatchObject({ keepConfig: true, clearSecrets: [], config: '{}' })
  vm.showNotifyDrawer(vm.notifyConfigList[0])
  await waitForRender()
  vm.notifyForm.configData.webhookUrl = 'https://new.invalid/fixture'
  replies['/notify/config/save'] = { data: { code: 400, msg: '请重新输入凭据' } }
  await vm.handleNotifySubmit()
  expect(vm.notifyDrawerVisible).toBe(true)
  expect(feedback.error).toHaveBeenCalledWith('请重新输入凭据', 'channel-save')
  replies['/notify/config/save'] = {}
  vm.setClearSecret('secret', true)
  await vm.handleNotifySubmit()
  const saved = calls('/notify/config/save').at(-1)
  expect(saved).toMatchObject({ keepConfig: false, clearSecrets: ['secret'] })
  expect(JSON.parse(saved.config)).toEqual({ webhookUrl: 'https://new.invalid/fixture' })
  expect(vm.notifyForm.configData).toEqual({})
  expect(calls('/notify/config/test')).toHaveLength(0)
})

test('通知缺失版本行只读，其他行切换状态后回读，删除使用新版', async () => {
  const list = '/notify/config/list'
  const save = '/notify/config/save'
  const remove = '/notify/config/delete'
  const old = { ...notice, id: 'old', revision: undefined }
  replies[list] = { list: [old, { ...old, id: 'empty', revision: '  ' }, { ...old, id: 'number', revision: 7 }, notice] }
  const vm = await open(NotifyConfig)
  const confirm = vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  expect(page.get('.notify-version').text()).toContain(zh.settings.notifyRevisionMissing)
  for (const row of vm.notifyConfigList.slice(0, 3)) {
    vm.showNotifyDrawer(row)
    expect(vm.notifyDrawerVisible).toBe(false)
    await vm.handleNotifyStatusChange(row, 'enable')
    await vm.handleTestNotify(row)
    await vm.handleDeleteNotify(row)
  }
  expect(confirm).not.toHaveBeenCalled()
  for (const path of [save, remove, '/notify/config/test']) expect(calls(path)).toHaveLength(0)
  const active = vm.notifyConfigList[3]
  vm.selectNotifyConfig(active)
  replies[save] = () => {
    replies[list] = { list: [{ ...old, revision: 'recovered' }, { ...notice, revision: 'rev-B', status: 'enable' }] }
    return {}
  }
  await vm.handleNotifyStatusChange(active, 'enable')
  expect(calls(save)).toHaveLength(1)
  expect(calls(save)[0]).toMatchObject({ id: 'n', revision: 'rev-A', status: 'enable', keepConfig: true })
  expect(calls(save)[0]).not.toHaveProperty('clearSecrets')
  expect(vm.selectedNotify).toMatchObject({ id: 'n', revision: 'rev-B', status: 'enable' })
  expect(page.find('.notify-version').exists()).toBe(false)
  await vm.handleNotifyStatusChange(active, 'disable')
  expect(calls(save)).toHaveLength(1)
  replies[remove] = () => {
    replies[list] = { list: [{ ...old, revision: 'recovered' }] }
    return {}
  }
  await vm.handleDeleteNotify(vm.selectedNotify)
  expect(calls(remove)).toEqual([{ id: 'n', revision: 'rev-B' }])
  expect(vm.notifyConfigList.map(row => row.id)).toEqual(['old'])
})

test('通知新版回读后不能提交旧抽屉或迟到的删除确认，新建和新建测试不带版本', async () => {
  const vm = await open(NotifyConfig)
  vm.showNotifyDrawer(vm.notifyConfigList[0])
  await waitForRender()
  vm.notifyForm.configData.secret = 'fixture-private'
  replies['/notify/config/list'] = { list: [{ ...notice, revision: 'rev-B' }] }
  await vm.reload()
  await vm.handleNotifySubmit()
  await vm.handleTestNotifyForm()
  expect(vm.notifyDrawerVisible).toBe(false)
  expect(calls('/notify/config/save')).toHaveLength(0)
  expect(calls('/notify/config/test')).toHaveLength(0)
  const decision = Promise.withResolvers()
  vi.spyOn(vm.access, 'confirm').mockReturnValue(decision.promise)
  const pending = vm.handleDeleteNotify(vm.notifyConfigList[0])
  replies['/notify/config/list'] = { list: [{ ...notice, revision: 'rev-C' }] }
  await vm.reload()
  decision.resolve(true)
  await pending
  expect(calls('/notify/config/delete')).toHaveLength(0)
  replies['/notify/config/test'] = {}
  replies['/notify/config/save'] = {}
  vm.showNotifyDrawer()
  await waitForRender()
  Object.assign(vm.notifyForm, { provider: 'local', name: 'new' })
  await vm.handleTestNotifyForm()
  await vm.handleNotifySubmit()
  for (const path of ['/notify/config/save', '/notify/config/test']) {
    expect(calls(path)).toHaveLength(1)
    expect(calls(path)[0]).not.toHaveProperty('revision')
    expect(calls(path)[0].config).toBe('{}')
  }
})

test.each([10, 20, 50])('删除末页唯一角色自动回退并更新切片，每页 %i 条', async size => {
  const list = Array.from({ length: size + 1 }, (_, i) => ({
    name: 'reviewer' + i, displayName: 'Reviewer ' + i, id: String(i), revision: 'initial'
  }))
  replies['/role/list'] = { list }
  const vm = await open(RoleManagement)
  vm.pageSize = size
  await waitForRender()
  vm.currentPage = 2
  await waitForRender()
  expect(vm.pagedRoleList).toHaveLength(1)
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  replies['/role/delete'] = { code: 0 }
  replies['/role/list'] = { list: list.slice(0, size) }
  await vm.handleDeleteRole(vm.pagedRoleList[0])
  await waitForRender()
  expect(vm.currentPage).toBe(1)
  expect(vm.pagedRoleList.map(r => r.id)).toEqual(list.slice(0, size).map(r => r.id))
})

test('组织已删除时保留草稿，避免提示打开最新版本', async () => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog(vm.orgList[0])
  await waitForRender()
  vm.orgForm.description = 'pending'
  replies['/organization/save'] = { code: 404 }
  replies['/organization/list'] = { list: [], total: 0 }
  await vm.handleOrgSubmit()
  expect(vm.orgConflict).toBe(true)
  expect(vm.conflictText).toContain('已不存在')
  expect(vm.orgForm.description).toBe('pending')
  expect(vm.orgDialogVisible).toBe(true)
})

test('组织编辑放弃确认覆盖关闭和切换，冲突时保留原草稿与版本', async () => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog(vm.orgList[0])
  await waitForRender()
  vm.orgForm.description = '未保存修改'
  const ask = vi.spyOn(vm.access, 'confirm').mockResolvedValue(false)
  const closed = vi.fn()
  await vm.closeOrgDialog(closed)
  await vm.closeOrgDialog()
  await vm.showOrgDialog({ id: 'different', name: 'other' })
  expect(ask).toHaveBeenCalledTimes(3)
  expect(closed).not.toHaveBeenCalled()
  expect(vm.orgDialogVisible).toBe(true)
  expect(vm.orgForm.id).toBe(org.id)
  replies['/organization/save'] = { code: 409, msg: '组织已更新' }
  replies['/organization/list'] = { list: [{ ...org, revision: 'rev-2', description: '新版本' }], total: 1 }
  await vm.handleOrgSubmit()
  expect(calls('/organization/save')[0]).toMatchObject({ revision: org.revision, description: '未保存修改' })
  expect(vm.orgConflict).toBe(true)
  expect(vm.orgDialogVisible).toBe(true)
  expect(vm.orgForm.description).toBe('未保存修改')
  expect(vm.orgList[0].description).toBe('新版本')
  ask.mockResolvedValueOnce(true)
  await vm.closeOrgDialog()
  expect(vm.orgDialogVisible).toBe(false)
})

test('组织切换确认只处理一次，较早的确认不会丢弃后来输入的内容', async () => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog(vm.orgList[0])
  vm.orgForm.description = '初稿'
  const approval = Promise.withResolvers()
  const ask = vi.spyOn(vm.access, 'confirm').mockReturnValueOnce(approval.promise)
  const next = { ...org, id: 'other', name: 'other', description: '另一条记录' }
  const switching = vm.showOrgDialog(next)
  await vm.closeOrgDialog()
  await vm.showOrgDialog()
  expect(ask).toHaveBeenCalledOnce()
  vm.orgForm.description = '后来输入'
  approval.resolve(true)
  await switching
  expect(vm.orgDialogVisible).toBe(true)
  expect(vm.orgForm).toMatchObject({ id: org.id, description: '后来输入' })
  ask.mockResolvedValueOnce(true)
  await vm.showOrgDialog(next)
  expect(vm.orgForm).toMatchObject({ id: next.id, description: next.description })
  await vm.closeOrgDialog()
  expect(ask).toHaveBeenCalledTimes(2)
  expect(vm.orgDialogVisible).toBe(false)
})

test('组织名称错误显示在字段下，后端归一化重名不关闭编辑框', async () => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog()
  await waitForRender()
  vm.orgForm.name = '不支持<'
  await vm.handleOrgSubmit()
  expect(calls('/organization/save')).toHaveLength(0)
  vm.orgForm.name = '另一个组织'
  replies['/organization/save'] = { code: 409, msg: '该组织名称已存在，请使用其他名称' }
  await vm.handleOrgSubmit()
  expect(vm.orgNameError).toContain('已存在')
  expect(vm.orgDialogVisible).toBe(true)
  expect(vm.orgConflict).toBe(false)
})

test('组织仅改说明时保留历史名称原文，新建或改名仍校验相同的非法字符', async () => {
  const name = '  Team  Ａ & Partners  '
  replies['/organization/list'] = { list: [{ ...org, name }], total: 1 }
  replies['/organization/save'] = {}
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog(vm.orgList[0])
  await waitForRender()
  vm.orgForm.name = name.trim()
  await vm.handleOrgSubmit()
  expect(vm.orgNameError).toContain('不支持')
  expect(calls('/organization/save')).toEqual([])
  vm.orgForm.name = name
  vm.orgForm.description = '仅改说明'
  await vm.handleOrgSubmit()
  expect(calls('/organization/save')).toEqual([{ id: org.id, revision: org.revision, name, description: '仅改说明' }])
  await waitForRender()
  await vm.showOrgDialog()
  await waitForRender()
  vm.orgForm.name = name
  await vm.handleOrgSubmit()
  expect(vm.orgNameError).toContain('不支持')
  expect(calls('/organization/save')).toHaveLength(1)
})

test.each(['已保存', '回执中断', '版本冲突', '记录已删除'])('组织%s后列表不可用，抽屉内只重试读取，保留原输入与冲突信息', async result => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog(vm.orgList[0])
  await waitForRender()
  vm.orgForm.description = '保留输入'
  replies['/organization/save'] = result === '回执中断' ? () => Promise.reject(new Error('offline'))
    : { code: { 已保存: 0, 版本冲突: 409, 记录已删除: 404 }[result] }
  replies['/organization/list'] = { code: 500 }
  await vm.handleOrgSubmit()
  await waitForRender()
  expect(vm.orgDialogVisible).toBe(true)
  expect(vm.orgForm.description).toBe('保留输入')
  expect(vm.orgForm.revision).toBe(org.revision)
  expect(calls('/organization/list')).toHaveLength(2)
  const drawer = page.get('.app-drawer:has(.el-form)')
  const retry = drawer.get('.read-failure button')
  if (result === '已保存' || result === '回执中断') {
    expect(drawer.get('textarea').element.readOnly).toBe(true)
    expect(drawer.get('textarea').element.disabled).toBe(false)
  }
  expect(drawer.get('.el-drawer__footer .el-button--primary').element.disabled).toBe(true)
  expect(feedback.success).toHaveBeenCalledTimes(result === '已保存' ? 1 : 0)
  await vm.handleOrgSubmit()
  const pending = Promise.withResolvers()
  replies['/organization/list'] = () => pending.promise
  await retry.trigger('click')
  await vm.handleOrgSubmit()
  expect(calls('/organization/list')).toHaveLength(3)
  expect(calls('/organization/save')).toHaveLength(1)
  pending.resolve({ list: [{ ...org, revision: 'rev-2', description: '最新值' }], total: 1 })
  await waitForRender()
  expect(vm.orgList[0].description).toBe('最新值')
  expect(vm.orgDialogVisible).toBe(result !== '已保存')
  if (result !== '已保存') {
    expect(vm.orgForm.description).toBe('保留输入')
    expect(vm.orgForm.revision).toBe(org.revision)
    expect(drawer.get('.el-drawer__footer .el-button--primary').element.disabled).toBe(true)
    expect(drawer.text()).toContain({ 回执中断: '保存结果未确认', 版本冲突: '组织已更新', 记录已删除: '组织已不存在' }[result])
    await vm.handleOrgSubmit()
  }
  expect(calls('/organization/save')).toHaveLength(1)
  expect(feedback.success).toHaveBeenCalledTimes(result === '已保存' ? 1 : 0)
})

test.each([{ data: {} }, { code: '0' }, { code: 504 }])('新建组织保存无法确认时保留只读输入，列表回读成功不重复提交 %#', async reply => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog()
  await waitForRender()
  vm.orgForm.name = '待核对的新组织'
  vm.orgForm.description = '保留说明'
  replies['/organization/save'] = reply
  replies['/organization/list'] = { list: [], total: 0 }
  await vm.handleOrgSubmit()
  await waitForRender()
  expect(calls('/organization/list')).toHaveLength(2)
  expect(vm.orgDialogVisible).toBe(true)
  expect(vm.orgForm.name).toBe('待核对的新组织')
  expect(vm.orgForm.description).toBe('保留说明')
  expect(page.get('.app-drawer:has(.el-form) input').element.readOnly).toBe(true)
  vm.$i18n.locale = 'en-US'
  await waitForRender()
  expect(page.get('.app-drawer:has(.el-form)').text()).toContain('Save unconfirmed')
  await vm.handleOrgSubmit()
  expect(calls('/organization/save')).toHaveLength(1)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('组织编辑收到空的内层回执时保留草稿并阻止重复保存', async () => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog(vm.orgList[0])
  await waitForRender()
  vm.orgForm.description = '尚未确认的编辑'
  replies['/organization/save'] = { data: null }
  await vm.handleOrgSubmit()
  await waitForRender()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(vm.saveOutcome).toBe('unconfirmed')
  expect(vm.orgDialogVisible).toBe(true)
  expect(vm.orgForm.description).toBe('尚未确认的编辑')
  expect(vm.saveBlocked).toBe(true)
  await vm.handleOrgSubmit()
  expect(calls('/organization/save')).toHaveLength(1)
  expect(calls('/organization/list')).toHaveLength(2)
})

test.each(['updateStatus', 'delete'])('组织 %s 回执内层为空时只回读，不宣称写入成功', async action => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  const path = '/organization/' + action
  replies[path] = { data: null }
  const list = action === 'delete' ? [] : [{ ...org, status: 'disable', revision: 'rev-2' }]
  replies['/organization/list'] = { list, total: list.length }
  if (action === 'delete') await vm.handleDeleteOrg(vm.orgList[0])
  else await vm.handleOrgStatusChange(vm.orgList[0], 'disable')
  await waitForRender()
  expect(calls(path)).toHaveLength(1)
  expect(calls('/organization/list')).toHaveLength(2)
  expect(vm.orgList).toEqual(list)
  expect(vm.pendingRows.size).toBe(0)
  expect(vm.actions.has(org.id)).toBe(false)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.warning).toHaveBeenCalledExactlyOnceWith(zh.accountFeedback.checkWrite, orgOperation(action))
})

test('组织保存后重试列表期间撤权，清空输入和保存状态，不接收旧回执', async () => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog(vm.orgList[0])
  await waitForRender()
  vm.orgForm.description = '旧账号的编辑'
  replies['/organization/save'] = {}
  replies['/organization/list'] = { code: 500 }
  await vm.handleOrgSubmit()
  await waitForRender()
  const pending = Promise.withResolvers()
  replies['/organization/list'] = () => pending.promise
  await page.get('.app-drawer .read-failure button').trigger('click')
  fixture.orgAccess = false
  expect(vm.orgForm.description).toBe('')
  expect(vm.orgDialogVisible).toBe(false)
  expect(vm.saveOutcome).toBe('')
  fixture.orgAccess = true
  pending.resolve({ list: [org], total: 1 })
  await waitForRender()
  expect(vm.orgList).toEqual([])
  expect(calls('/organization/save')).toHaveLength(1)
  expect(calls('/organization/list')).toHaveLength(3)
})

test('自定义管理员可读组织列表，无法核对引用时不请求删除预检', async () => {
  Object.assign(fixture, { role: 'custom-admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  expect(page.get('.org-title').text()).toBe(org.name)
  expect(page.get('.org-delete-note').text()).toContain('内置管理员')
  expect(page.get('.row-actions .el-button--danger').element.disabled).toBe(true)
  await vm.handleDeleteOrg(vm.orgList[0])
  expect(calls('/organization/ownership')).toHaveLength(0)
  expect(calls('/organization/delete')).toHaveLength(0)
  expect(feedback.error).not.toHaveBeenCalled()
})

test('组织删除前核实名称、版本及引用数，缺失计数或仍有引用时均不删除', async () => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  replies['/organization/ownership'] = { ...org, references: { ...emptyReferences, tasks: 2 } }
  await vm.handleDeleteOrg(vm.orgList[0])
  expect(vm.access.prompt.value).toBeNull()
  expect(vm.dependencyWarning).toContain('任务 2')
  expect(vm.dependencyWarning).toContain(org.name)
  replies['/organization/ownership'] = { ...org, references: {} }
  await vm.handleDeleteOrg(vm.orgList[0])
  expect(calls('/organization/delete')).toHaveLength(0)
  replies['/organization/ownership'] = { ...org, references: emptyReferences }
  replies['/organization/delete'] = {}
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  await vm.handleDeleteOrg(vm.orgList[0])
  expect(calls('/organization/delete')).toEqual([{ id: org.id, revision: org.revision, confirmName: org.name }])
})

test('仅 MCP 服务引用也阻止删除，切换中英文无需重新预检', async () => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  replies['/organization/ownership'] = { ...org, references: { ...emptyReferences, services: 2 } }
  const vm = await open(OrganizationManagement)
  const confirm = vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  await vm.handleDeleteOrg(vm.orgList[0])
  expect(confirm).not.toHaveBeenCalled()
  expect(page.get('.inline-feedback').text()).toContain('MCP 服务 2')
  vm.$i18n.locale = 'en-US'
  await waitForRender()
  expect(page.get('.inline-feedback').text()).toContain('MCP services 2')
  expect(calls('/organization/ownership')).toHaveLength(1)
  expect(calls('/organization/delete')).toEqual([])
})

test.each([
  ['仅待核对', { pending: 1 }, false],
  ['已有引用', { tasks: 1 }, true],
  ['两者都有', { services: 1, pending: 2 }, true]
])('已停用组织%s时区分提示，完整显示当前编号且不允许删除', async (_, counts, referenced) => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const current = { ...org, status: 'disable', id: '123456789012345678abcdef' }
  const peer = { ...current, id: '987654321098765432abcdef' }
  replies['/organization/list'] = { list: [peer, current], total: 2 }
  replies['/organization/ownership'] = { ...current, references: { ...emptyReferences, ...counts } }
  const vm = await open(OrganizationManagement)
  const confirm = vi.spyOn(vm.access, 'confirm').mockResolvedValue(false)
  await vm.handleDeleteOrg(vm.orgList[1])
  expect(confirm).not.toHaveBeenCalled()
  for (const language of ['zh-CN', 'en-US']) {
    vm.$i18n.locale = language
    await waitForRender()
    const text = page.get('.inline-feedback').text()
    expect(text).toContain(current.id)
    expect(text).not.toContain(peer.id)
    expect(text).not.toMatch(/停用|disable/i)
    expect(text.includes(language === 'zh-CN' ? '解除或转移' : 'remove or transfer')).toBe(referenced)
    expect(text.includes(language === 'zh-CN' ? '管理员' : 'administrator')).toBe(!!counts.pending)
    if (counts.pending) expect(text).toContain((language === 'zh-CN' ? '待核对的写入 ' : 'Pending writes ') + counts.pending)
  }
  expect(calls('/organization/ownership')).toEqual([{ id: current.id, referencesOnly: true }])
  expect(calls('/organization/delete')).toEqual([])
})

test('组织同名且编号末位碰撞时，删除确认展示选中组织的完整编号', async () => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const current = { ...org, id: '123456789012345678abcdef' }
  const peer = { ...current, id: '987654321098765432abcdef' }
  replies['/organization/list'] = { list: [peer, current], total: 2 }
  replies['/organization/ownership'] = { ...current, references: { ...emptyReferences, pending: 0 } }
  const vm = await open(OrganizationManagement)
  const job = vm.handleDeleteOrg(vm.orgList[1])
  await waitForRender()
  const dialog = visibleDecisions()[0]
  expect(dialog.textContent).toContain(current.id)
  expect(dialog.textContent).not.toContain(peer.id)
  expect(dialog.textContent).toContain('待核对的写入 0')
  vm.$i18n.locale = 'en-US'
  await waitForRender()
  expect(dialog.textContent).toContain(current.id)
  expect(dialog.textContent).toContain('Pending writes 0')
  vm.access.prompt.value.finish(false)
  await job
  expect(calls('/organization/delete')).toEqual([])
})

test('组织删除确认不能改指另一条同名记录，原编号的操作锁始终释放', async () => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const first = { ...org, id: 'original-id' }
  const peer = { ...org, id: 'another-id' }
  replies['/organization/list'] = { list: [{ ...first }, peer], total: 2 }
  replies['/organization/ownership'] = { ...first, references: emptyReferences }
  replies['/organization/delete'] = {}
  const vm = await open(OrganizationManagement)
  const row = vm.orgList[0]
  const pending = vm.handleDeleteOrg(row)
  await waitForRender()
  const prompt = vm.access.prompt.value
  vm.orgList.pop()
  row.id = peer.id
  vm.$i18n.locale = 'en-US'
  await waitForRender()
  expect.soft(prompt.content().message).toContain(first.id)
  expect.soft(prompt.content().message).not.toContain(peer.id)
  prompt.finish(true)
  await pending
  expect.soft(calls('/organization/delete')).toEqual([])
  expect.soft(vm.pendingRows.size).toBe(0)
  replies['/organization/list'] = { list: [first, peer], total: 2 }
  await vm.loadOrgList()
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  await vm.handleDeleteOrg(vm.orgList[0])
  expect(calls('/organization/delete')).toEqual([{ id: first.id, revision: first.revision, confirmName: first.name }])
})

test.each(['名称变化', '版本变化', '状态变化', '编号重复', '刷新列表'])('组织删除确认时%s，原确认作废', async change => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  replies['/organization/list'] = { list: [{ ...org, status: 'enable' }], total: 1 }
  replies['/organization/delete'] = {}
  const vm = await open(OrganizationManagement)
  const row = vm.orgList[0]
  const pending = vm.handleDeleteOrg(row)
  await waitForRender()
  const prompt = vm.access.prompt.value
  const original = prompt.content().title
  if (change === '名称变化') row.name = 'new-name'
  if (change === '版本变化') row.revision = 'rev-2'
  if (change === '状态变化') row.status = 'disable'
  if (change === '编号重复') vm.orgList.push({ ...row, name: 'duplicate' })
  if (change === '刷新列表') await vm.loadOrgList()
  expect.soft(prompt.content().title).toBe(original)
  prompt.finish(true)
  await pending
  expect(calls('/organization/delete')).toEqual([])
  expect(vm.pendingRows.size).toBe(0)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('组织编号已有歧义时不进行删除预检', async () => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  replies['/organization/list'] = { list: [org, { ...org, name: 'duplicate' }], total: 2 }
  const vm = await open(OrganizationManagement)
  const confirm = vi.spyOn(vm.access, 'confirm').mockResolvedValue(false)
  await vm.handleDeleteOrg(vm.orgList[0])
  expect(calls('/organization/ownership')).toEqual([])
  expect(confirm).not.toHaveBeenCalled()
  expect(vm.pendingRows.size).toBe(0)
})

test.each(['预检', '提交'])('组织删除%s期间编号改变时释放原操作锁', async phase => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  replies['/organization/list'] = { list: [{ ...org }], total: 1 }
  const vm = await open(OrganizationManagement)
  const gate = Promise.withResolvers()
  const path = phase === '预检' ? '/organization/ownership' : '/organization/delete'
  replies[path] = () => gate.promise
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  const row = vm.orgList[0]
  const pending = vm.handleDeleteOrg(row)
  await waitForRender()
  expect(calls(path)).toHaveLength(1)
  row.id = 'replacement'
  gate.resolve(phase === '预检' ? { ...org, references: emptyReferences } : {})
  await pending
  expect(vm.pendingRows.size).toBe(0)
  expect(calls('/organization/delete')).toHaveLength(phase === '预检' ? 0 : 1)
})

test('组织兼容旧版计数，新增计数类型非法或缺少原有字段时阻止删除', async () => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  const confirm = vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  const invalid = [null, undefined, false, -1, 1.5, '0', Number.MAX_SAFE_INTEGER + 1]
  const references = invalid.flatMap(value => [
    { ...emptyReferences, services: value }, { ...emptyReferences, services: 0, pending: value }
  ])
  for (const key of Object.keys(emptyReferences)) {
    const missing = { ...emptyReferences, services: 0 }
    delete missing[key]
    references.push(missing)
  }
  for (const refs of references) {
    replies['/organization/ownership'] = { ...org, references: refs }
    await vm.handleDeleteOrg(vm.orgList[0])
  }
  expect(feedback.warning).toHaveBeenCalledTimes(references.length)
  expect(confirm).not.toHaveBeenCalled()
  expect(calls('/organization/delete')).toEqual([])
  for (const refs of [emptyReferences, { ...emptyReferences, services: 0 }, { ...emptyReferences, pending: 0 },
    { ...emptyReferences, services: 0, pending: 0 }]) {
    replies['/organization/ownership'] = { ...org, references: refs }
    replies['/organization/delete'] = {}
    await vm.handleDeleteOrg(vm.orgList[0])
  }
  expect(confirm).toHaveBeenCalledTimes(4)
  expect(calls('/organization/delete')).toHaveLength(4)
})

test('组织权限不足无重试按钮，连接失败只保留一个页面提示', async () => {
  replies['/organization/list'] = { code: 403 }
  const vm = await open(OrganizationManagement)
  expect(page.get('.organization-denied').text()).toContain(zh.error.forbidden)
  expect(page.find('.read-failure').exists()).toBe(false)
  replies['/organization/list'] = () => Promise.reject({ response: { status: 403 } })
  await vm.loadOrgList()
  expect(vm.orgDenied).toBe(true)
  replies['/organization/list'] = () => Promise.reject(new Error('Network Error'))
  await vm.loadOrgList()
  expect(page.findAll('.read-failure')).toHaveLength(1)
  expect(page.find('.organization-denied').exists()).toBe(false)
  expect(feedback.error).not.toHaveBeenCalled()
  expect(request.post).toHaveBeenLastCalledWith('/organization/list', expect.anything(), { silentError: true })
})

test.each(['save', 'updateStatus', 'delete'])('组织 %s 只用本地文案，外层失败优先于内层成功', async action => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  page.vm.$i18n.locale = 'en-US'
  const path = '/organization/' + action
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  if (action === 'save') {
    await vm.showOrgDialog(vm.orgList[0])
    await waitForRender()
    vm.orgForm.description = 'local draft'
  }
  for (const [reply, expected] of [
    [{ code: 403, data: { code: 0 } }, en.error.forbidden],
    [{ code: 422, msg: 'internal diagnostic' }, action === 'save' ? en.common.saveFailed : en.common.operationFailed],
    [{ data: { code: 403, msg: 'internal diagnostic' } }, en.error.forbidden]
  ]) {
    replies[path] = reply
    if (action === 'save') await vm.handleOrgSubmit()
    else if (action === 'delete') await vm.handleDeleteOrg(vm.orgList[0])
    else await vm.handleOrgStatusChange(vm.orgList[0], 'disable')
    await waitForRender()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.error).toHaveBeenCalledExactlyOnceWith(expected, orgOperation(action))
    feedback.error.mockClear()
    if (action === 'save') {
      expect(vm.orgDialogVisible).toBe(true)
      expect(vm.orgForm.description).toBe('local draft')
    }
  }
  expect(calls(path)).toHaveLength(3)
})

function orgOperation(action) {
  if (action === 'save') return 'organization-save'
  return (action === 'updateStatus' ? 'organization-status-' : 'organization-delete-') + org.id
}

function orgConflictReply(source, reason, msg = 'private-diagnostic') {
  const reply = { code: 409, reason, msg }
  if (source === 'http') return () => Promise.reject({ response: { status: 409, data: reply } })
  return source === 'nested' ? { data: reply } : reply
}

test.each([
  ['flat', 'ORG_NAME_CONFLICT', 'duplicate'],
  ['http', 'ORG_NAME_CONFLICT', 'duplicate'],
  ['http', undefined, 'duplicate', '该组织名称已存在，请使用其他名称'],
  ['flat', 'ORG_PENDING_WRITES', 'pending'],
  ['http', 'ORG_PENDING_WRITES', 'pending'],
  ['nested', 'ORG_IN_USE', 'inUse'],
  ['http', 'ORG_REVISION_CONFLICT', 'revision'],
  ['flat', 'private-unknown', 'unknown', '该组织名称已存在，请使用其他名称']
])('组织写入冲突保存 %s %s 保留草稿并只显示对应本地提示', async (source, reason, key, msg) => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog(vm.orgList[0])
  await waitForRender()
  vm.orgForm.description = '保留草稿'
  replies['/organization/save'] = orgConflictReply(source, reason, msg)
  await vm.handleOrgSubmit()
  const duplicate = key === 'duplicate'
  expect(vm.orgDialogVisible).toBe(true)
  expect(vm.orgConflict).toBe(!duplicate)
  expect(vm.orgForm).toMatchObject({ description: '保留草稿', revision: org.revision })
  for (const [locale, messages] of [['zh-CN', zh], ['en-US', en]]) {
    vm.$i18n.locale = locale
    await waitForRender()
    const drawer = page.get('.app-drawer:has(.el-form)')
    await vi.waitFor(() => expect(drawer.text()).toContain(messages.organization.conflicts[key]))
    expect(drawer.text()).not.toContain('private-')
    if (!duplicate) {
      expect(drawer.text()).toContain(messages.organization.conflicts.draft)
      await vm.handleOrgSubmit()
    }
  }
  expect(calls('/organization/list')).toHaveLength(duplicate ? 1 : 2)
  expect(calls('/organization/save')).toHaveLength(1)
  expect(feedback.error).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each([
  ['updateStatus', 'flat', 'ORG_PENDING_WRITES', 'pending'],
  ['updateStatus', 'http', 'ORG_PENDING_WRITES', 'pending'],
  ['updateStatus', 'nested', 'ORG_REVISION_CONFLICT', 'revision'],
  ['updateStatus', 'http', 'private-unknown', 'unknown'],
  ['delete', 'flat', 'ORG_IN_USE', 'inUse'],
  ['delete', 'http', 'ORG_IN_USE', 'inUse'],
  ['delete', 'nested', 'ORG_PENDING_WRITES', 'pending'],
  ['delete', 'http', 'ORG_REVISION_CONFLICT', 'revision'],
  ['delete', 'flat', undefined, 'unknown']
])('组织写入冲突 %s %s %s 回读后保留双语原因，不重复提交', async (action, source, reason, key) => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const disabled = { ...org, status: 'disable' }
  replies['/organization/list'] = { list: [disabled], total: 1 }
  const vm = await open(OrganizationManagement)
  const path = '/organization/' + action
  const confirm = vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  replies[path] = orgConflictReply(source, reason)
  if (action === 'delete') await vm.handleDeleteOrg(vm.orgList[0])
  else {
    expect.soft(page.text()).toMatch(/重新启用.*恢复/)
    await vm.handleOrgStatusChange(vm.orgList[0], 'enable')
  }
  expect(confirm).toHaveBeenCalledTimes(action === 'delete' ? 1 : 0)
  for (const [locale, messages] of [['zh-CN', zh], ['en-US', en]]) {
    vm.$i18n.locale = locale
    await waitForRender()
    const text = page.get('.inline-feedback').text()
    expect(text).toContain(disabled.name)
    expect(text).toContain(disabled.id)
    expect(text).toContain(messages.organization.conflicts[key])
    expect(page.text()).not.toContain('private-')
    expect(page.text()).toContain(messages.organization.reactivationHint)
  }
  expect(vm.actions.has(org.id)).toBe(false)
  expect(vm.orgList[0].status).toBe('disable')
  expect(calls(path)).toHaveLength(1)
  expect(calls('/organization/list')).toHaveLength(2)
  expect(feedback.error).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.warning).not.toHaveBeenCalled()
  fixture.orgAccess = false
  expect(vm.dependencyWarning).toBe('')
})

test.each(['flat', 'http', 'nested'])('组织删除预检 %s 遇到无法核对的写入时仅显示本地提示', async source => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  const confirm = vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  replies['/organization/ownership'] = orgConflictReply(source, 'ORG_PENDING_WRITES')
  await vm.handleDeleteOrg(vm.orgList[0])
  expect(confirm).not.toHaveBeenCalled()
  expect(calls('/organization/delete')).toHaveLength(0)
  expect(calls('/organization/ownership')).toHaveLength(1)
  for (const [locale, messages] of [['zh-CN', zh], ['en-US', en]]) {
    vm.$i18n.locale = locale
    await waitForRender()
    expect(page.text()).toContain(messages.organization.conflicts.pending)
    expect(page.text()).not.toContain('private-')
  }
  expect(feedback.error).not.toHaveBeenCalled()
})

test.each(['reload', 'updateStatus'])('组织归属查询在 %s 时清空并忽略在途旧结果', async action => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  const row = vm.orgList[0]
  const ownership = { id: row.id, addresses: 1, assigned: 1, conflicting: 0, incomplete: 0, businessApps: 0 }
  replies['/organization/ownership'] = ownership
  await vm.checkOwnership(row)
  expect(vm.ownership.summary).toMatchObject(ownership)
  const old = Promise.withResolvers()
  replies['/organization/ownership'] = () => old.promise
  const result = vm.checkOwnership(row)
  const current = Promise.withResolvers()
  replies['/organization/list'] = () => current.promise
  replies['/organization/updateStatus'] = () => current.promise
  const change = action === 'reload' ? vm.loadOrgList() : vm.handleOrgStatusChange(row, 'disable')
  expect(vm.ownership).toBeNull()
  old.resolve(ownership)
  await result
  await vm.checkOwnership(row)
  expect(calls('/organization/ownership')).toHaveLength(2)
  current.resolve({ list: [{ ...row, status: 'disable' }], total: 1 })
  await change
  expect(vm.ownership).toBeNull()
})

const orgWrites = ['updateStatus', 'delete']
test.each(orgWrites.flatMap(action => [401, 403].flatMap(code =>
  ['HTTP', '外层', '内层'].map(source => [action, code, source])
)))('组织 %s 遇到 %i（%s）只处理一次，不自动回读列表', async (action, code, source) => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  const row = vm.orgList[0]
  const path = '/organization/' + action
  const messages = action === 'delete' ? en : zh
  if (messages === en) page.vm.$i18n.locale = 'en-US'
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  // 若误发回读，会再遇到拒绝，并清空已获准查看的列表。
  replies['/organization/list'] = { code: 403 }
  replies[path] = source === 'HTTP' ? () => Promise.reject({ response: { status: code } })
    : source === '外层' ? { code, data: { code: 0 } } : { data: { code } }
  if (action === 'delete') await vm.handleDeleteOrg(row)
  else await vm.handleOrgStatusChange(row, 'disable')
  await waitForRender()
  expect(calls(path)).toHaveLength(1)
  expect(calls('/organization/ownership')).toHaveLength(action === 'delete' ? 1 : 0)
  expect(calls('/organization/list')).toHaveLength(1)
  expect(vm.orgList[0]).toBe(row)
  expect(row.status).toBe('enable')
  expect(vm.rowBusy(row)).toBe(false)
  expect(vm.orgDenied).toBe(false)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.warning).not.toHaveBeenCalled()
  if (code === 403) expect(feedback.error).toHaveBeenCalledExactlyOnceWith(messages.error.forbidden, orgOperation(action))
  else expect(feedback.error).not.toHaveBeenCalled()
})

test.each(orgWrites.flatMap(action => [true, false].map(confirmed => [action, confirmed])))(
  '组织 %s 写入成功或中断后仅回读一次，收到成功回执为 %s', async (action, confirmed) => {
    Object.assign(fixture, { role: 'admin', isAdmin: true })
    const vm = await open(OrganizationManagement)
    vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
    const path = '/organization/' + action
    const list = action === 'delete' ? [] : [{ ...org, status: 'disable', revision: 'rev-2' }]
    replies['/organization/list'] = { list, total: list.length }
    replies[path] = confirmed ? { data: { code: 0 } } : () => Promise.reject(new Error('offline'))
    if (action === 'delete') await vm.handleDeleteOrg(vm.orgList[0])
    else await vm.handleOrgStatusChange(vm.orgList[0], 'disable')
    await waitForRender()
    expect(calls(path)).toHaveLength(1)
    expect(calls('/organization/list')).toHaveLength(2)
    expect(vm.orgList).toEqual(list)
    expect(vm.orgTotal).toBe(list.length)
    expect(feedback.error).not.toHaveBeenCalled()
    expect(feedback.success).toHaveBeenCalledTimes(confirmed && action === 'delete' ? 1 : 0)
    expect(vm.actions.has(org.id)).toBe(confirmed && action === 'updateStatus')
    if (confirmed) expect(feedback.warning).not.toHaveBeenCalled()
    else expect(feedback.warning).toHaveBeenCalledExactlyOnceWith(zh.accountFeedback.checkWrite, orgOperation(action))
  }
)

test('组织引用预检外层拒绝，内层即使有完整计数也不得确认删除', async () => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  const confirm = vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  replies['/organization/ownership'] = { code: 403, data: { code: 0, ...org, references: emptyReferences } }
  await vm.handleDeleteOrg(vm.orgList[0])
  expect(confirm).not.toHaveBeenCalled()
  expect(calls('/organization/delete')).toHaveLength(0)
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.error.forbidden)
})

test.each(['http', 'nested'])('组织列表 %s 撤权后收起编辑和引用详情，忽略迟到的保存结果', async source => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  const gate = Promise.withResolvers()
  replies['/organization/save'] = () => gate.promise
  await vm.showOrgDialog(vm.orgList[0])
  await waitForRender()
  vm.orgForm.description = 'local draft'
  vm.appsText = 'local application'
  await vm.checkOwnership(vm.orgList[0])
  const save = vm.handleOrgSubmit()
  await waitForRender()
  expect(calls('/organization/save')).toHaveLength(1)
  replies['/organization/list'] = source === 'http'
    ? () => Promise.reject({ response: { status: 403 } })
    : { data: { code: 403 } }
  await vm.loadOrgList()
  expect(vm.orgDenied).toBe(true)
  expect(vm.orgDialogVisible).toBe(false)
  expect(vm.orgForm.name + vm.orgForm.description + vm.appsText).toBe('')
  expect(vm.ownership).toBeNull()
  expect(vm.orgList).toEqual([])
  gate.resolve({ code: 0 })
  await save
  expect(feedback.success).not.toHaveBeenCalled()
  expect(calls('/organization/list')).toHaveLength(2)
  await vm.showOrgDialog(org)
  expect(vm.orgDialogVisible).toBe(false)
})

test('组织表单等待校验期间列表失效，不发送保存', async () => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog(vm.orgList[0])
  await waitForRender()
  const gate = Promise.withResolvers()
  vi.spyOn(vm.orgFormRef, 'validate').mockReturnValueOnce(gate.promise)
  const save = vm.handleOrgSubmit()
  replies['/organization/list'] = { code: 500 }
  await vm.loadOrgList()
  gate.resolve(true)
  await save
  expect(calls('/organization/save')).toHaveLength(0)
  expect(vm.orgDialogVisible).toBe(true)
})

test.each(['save', 'updateStatus', 'delete'])('组织 %s 会话过期不重复提示或回读', async action => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  const path = '/organization/' + action
  replies[path] = () => Promise.reject({ response: { status: 401 }, sessionExpiredHandled: true })
  if (action === 'save') {
    await vm.showOrgDialog(vm.orgList[0])
    await waitForRender()
    await vm.handleOrgSubmit()
  } else if (action === 'delete') {
    vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
    await vm.handleDeleteOrg(vm.orgList[0])
  } else await vm.handleOrgStatusChange(vm.orgList[0], 'disable')
  expect(calls(path)).toHaveLength(1)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
  expect(feedback.warning).not.toHaveBeenCalled()
  expect(calls('/organization/list')).toHaveLength(1)
})

test.each(['zh-CN', 'en-US'])('通知测试成功时不回显渠道消息 %s', async locale => {
  const vm = await open(NotifyConfig)
  page.vm.$i18n.locale = locale
  replies['/notify/config/test'] = { code: 0, msg: 'private provider reply' }
  await vm.handleTestNotify(vm.notifyConfigList[0])
  expect(calls('/notify/config/test')).toHaveLength(1)
  expect(feedback.success).toHaveBeenCalledExactlyOnceWith((locale === 'zh-CN' ? zh : en).settings.testSuccess, 'channel-test')
})

test('组织列表会话过期时不再显示重试，也不留下先前的编辑内容', async () => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog(vm.orgList[0])
  replies['/organization/list'] = () => Promise.reject({ code: 401, sessionExpiredHandled: true })
  await vm.loadOrgList()
  await waitForRender()
  expect(vm.orgDialogVisible).toBe(false)
  expect(vm.orgList).toEqual([])
  expect(page.find('.read-failure, .organization-denied, .el-table').exists()).toBe(false)
  expect(feedback.error).not.toHaveBeenCalled()
})

// A list read can also be granted to a different page. The editor needs its own menu permission.
test.each(['zh-CN', 'en-US'])('组织管理入口缺少本页权限时不请求列表或展示旧操作 %s', async locale => {
  fixture.orgAccess = false
  const vm = await open(OrganizationManagement)
  page.vm.$i18n.locale = locale
  await waitForRender()
  expect(calls('/organization/list')).toHaveLength(0)
  expect(page.get('.organization-denied').text()).toContain((locale === 'zh-CN' ? zh : en).error.forbidden)
  expect(page.find('.el-input, .el-table, .el-pagination').exists()).toBe(false)
  expect(feedback.error).not.toHaveBeenCalled()
  await vm.showOrgDialog()
  expect(vm.orgDialogVisible).toBe(false)
})

test.each(['权限撤销', '同账号重新登录', '用户改变', '角色改变'])('组织管理在%s时清空资料并停止过期读取', async kind => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  const gate = Promise.withResolvers()
  replies['/organization/list'] = () => gate.promise
  const row = vm.orgList[0]
  await vm.showOrgDialog(row)
  vm.keyword = vm.appliedKeyword = 'old-search'
  vm.orgForm.description = 'old-description'
  vm.appsText = 'old-display'
  await vm.checkOwnership(row)
  const old = vm.loadOrgList()
  if (kind === '权限撤销') fixture.orgAccess = false
  if (kind === '同账号重新登录') fixture.loginRevision++
  if (kind === '用户改变') fixture.userId = 'other'
  if (kind === '角色改变') fixture.role = 'reviewer'
  expect(vm.orgList).toEqual([])
  expect(vm.orgTotal).toBe(0)
  expect(vm.orgLoading).toBe(false)
  expect(vm.orgDialogVisible).toBe(false)
  expect(vm.keyword + vm.appliedKeyword + vm.orgForm.description + vm.appsText).toBe('')
  expect(vm.ownership).toBeNull()
  fixture.orgAccess = true
  gate.resolve({ list: [row], total: 1 })
  await old
  expect(vm.orgList).toEqual([])
  expect(calls('/organization/list')).toHaveLength(2)
  replies['/organization/list'] = { list: [{ ...org, name: 'current' }], total: 1 }
  await vm.loadOrgList()
  expect(vm.orgList.map(item => item.name)).toEqual(kind === '权限撤销' ? ['current'] : [])
})

test.each(['save', 'updateStatus'])('组织 %s 撤权前的旧结果不能解锁重新授权后的新操作', async action => {
  const vm = await open(OrganizationManagement)
  const path = '/organization/' + action
  const first = Promise.withResolvers()
  const second = Promise.withResolvers()
  const submit = async () => {
    if (action === 'updateStatus') return vm.handleOrgStatusChange(vm.orgList[0], 'disable')
    await vm.showOrgDialog(vm.orgList[0])
    await waitForRender()
    return vm.handleOrgSubmit()
  }
  replies[path] = () => first.promise
  const old = submit()
  await waitForRender()
  await waitForRender()
  expect(calls(path)).toHaveLength(1)
  fixture.orgAccess = false
  fixture.orgAccess = true
  await vm.loadOrgList()
  replies[path] = () => second.promise
  const fresh = submit()
  await waitForRender()
  await waitForRender()
  expect(calls(path)).toHaveLength(2)
  first.resolve({})
  await old
  expect(feedback.success).not.toHaveBeenCalled()
  expect(calls('/organization/list')).toHaveLength(2)
  expect(action === 'save' ? vm.orgSubmitting : vm.pendingRows.has(org.id)).toBe(true)
  if (action === 'updateStatus') replies['/organization/list'] = { list: [{ ...org, status: 'disable' }], total: 1 }
  second.resolve({})
  await fresh
  expect(feedback.success).toHaveBeenCalledTimes(action === 'save' ? 1 : 0)
  expect(vm.actions.has(org.id)).toBe(action === 'updateStatus')
  expect(calls('/organization/list')).toHaveLength(3)
})

test.each(['预检中', '等待确认'])('组织删除在%s失去再恢复权限，不再采纳原来的确认', async stage => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  const gate = Promise.withResolvers()
  const confirm = vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  if (stage === '预检中') replies['/organization/ownership'] = () => gate.promise
  else confirm.mockReturnValueOnce(gate.promise)
  const old = vm.handleDeleteOrg(vm.orgList[0])
  await waitForRender()
  fixture.orgAccess = false
  fixture.orgAccess = true
  gate.resolve(stage === '预检中' ? { ...org, references: emptyReferences } : true)
  await old
  expect(confirm).toHaveBeenCalledTimes(stage === '预检中' ? 0 : 1)
  expect(calls('/organization/delete')).toHaveLength(0)
  expect(vm.pendingRows.size).toBe(0)
})

test('组织表单校验时另一标签接管，早于 storage 事件也不会保存', async () => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog(vm.orgList[0])
  await waitForRender()
  const gate = Promise.withResolvers()
  vi.spyOn(vm.orgFormRef, 'validate').mockReturnValueOnce(gate.promise)
  const save = vm.handleOrgSubmit()
  otherTab = true
  gate.resolve(true)
  await save
  expect(calls('/organization/save')).toHaveLength(0)
  expect(vm.orgList).toEqual([])
  expect(vm.orgDialogVisible).toBe(false)
  expect(feedback.warning).not.toHaveBeenCalled()
})

test.each([403, { code: 403 }, { data: { code: 403 } }])('组织引用可选详情被拒时保留允许查看的列表，只显示局部权限提示 %#', async denied => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  replies['/organization/ownership'] = denied === 403 ? () => Promise.reject({ response: { status: 403 } }) : denied
  await vm.checkOwnership(vm.orgList[0])
  await waitForRender()
  expect(page.get('[data-testid="ownership-error"]').text()).toContain(zh.error.forbidden)
  page.vm.$i18n.locale = 'en-US'
  await waitForRender()
  expect(page.get('[data-testid="ownership-error"]').text()).toContain(en.error.forbidden)
  expect(vm.ownership.summary).toBeNull()
  expect(vm.orgList).toHaveLength(1)
  expect(feedback.error).not.toHaveBeenCalled()
  expect(calls('/organization/ownership')).toHaveLength(1)
})

test.each([
  ['新建账号', UserManagement, 'userFormRef', vm => vm.showUserDialog(), 'username', en.user.pleaseEnterUsername],
  ['重置口令', UserManagement, 'resetFormRef', vm => vm.showResetPasswordDialog(vm.userList[0]), 'newPassword', en.user.pleaseEnterNewPassword],
  ['新建角色', RoleManagement, 'roleFormRef', vm => vm.showRoleDialog(), 'name', en.roleManagement.roleNameTip],
  ['通知渠道', NotifyConfig, 'notifyFormRef', vm => vm.showNotifyDrawer(), 'name', en.settings.enterConfigName],
  ['新建组织', OrganizationManagement, 'orgFormRef', vm => vm.showOrgDialog(), 'name', en.organization.pleaseEnterOrgName]
])('管理表单切换语言仅翻译已显示的错误，不校验未触碰字段 · %s', async (_, component, ref, show, prop, expected) => {
  const vm = await open(component)
  await show(vm)
  await waitForRender()
  const form = vm[ref]
  const errors = () => form.fields.filter(f => f.validateState === 'error').map(f => f.validateMessage)
  const count = request.post.mock.calls.length
  await form.validateField(prop).catch(() => {})
  await waitForRender()
  expect(errors()).toHaveLength(1)
  const original = errors()[0]
  expect(original).toMatch(/[\u4e00-\u9fff]/)
  vm.$i18n.locale = 'en-US'
  await waitForRender()
  expect.soft(errors()).toEqual([expected])
  vm.$i18n.locale = 'zh-CN'
  await waitForRender()
  expect(errors()).toEqual([original])
  expect(request.post.mock.calls).toHaveLength(count)
})

test.each(['不支持的字符', '同名冲突'])('管理表单切换语言保留组织名称和拒绝原因 · %s', async reason => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog()
  const duplicate = reason === '同名冲突'
  const name = duplicate ? 'Example' : 'Example!'
  vm.orgForm.name = name
  replies['/organization/save'] = { code: 409, msg: '该组织名称已存在，请使用其他名称' }
  await waitForRender()
  await vm.handleOrgSubmit()
  await waitForRender()
  const first = vm.orgNameError
  expect(first).toContain(duplicate ? '已存在' : '不支持')
  vm.$i18n.locale = 'en-US'
  await waitForRender()
  expect.soft(vm.orgNameError).toContain(duplicate ? 'already in use' : 'unsupported character')
  expect.soft(vm.orgFormRef.fields[0].validateMessage).toBe(vm.orgNameError)
  vm.$i18n.locale = 'zh-CN'
  await waitForRender()
  expect(vm.orgNameError).toBe(first)
  expect(vm.orgForm.name).toBe(name)
  expect(calls('/organization/save')).toHaveLength(duplicate ? 1 : 0)
})

test.each([
  ['smtp', '邮件 (SMTP)', 'Email (SMTP)', 'username', '用户名', 'Username'],
  ['feishu', '飞书', 'Feishu', 'secret', '签名密钥', 'Signing secret'],
  ['dingtalk', '钉钉', 'DingTalk', 'secret', '签名密钥', 'Signing secret'],
  ['wecom', '企业微信', 'WeCom', 'webhookUrl', 'Webhook URL', 'Webhook URL'],
  ['slack', 'Slack', 'Slack', 'username', '机器人名称', 'Bot name'],
  ['discord', 'Discord', 'Discord', 'username', '机器人名称', 'Bot name'],
  ['telegram', 'Telegram', 'Telegram', 'parseMode', '解析模式', 'Parse mode'],
  ['teams', 'Microsoft Teams', 'Microsoft Teams', 'webhookUrl', 'Webhook URL', 'Webhook URL'],
  ['gotify', 'Gotify', 'Gotify', 'priority', '优先级', 'Priority'],
  ['webhook', '自定义Webhook', 'Custom webhook', 'method', '请求方法', 'Request method']
])('通知内置渠道显示名、字段和列表随语言更新 · %s', async (id, zhName, enName, name, label, expected) => {
  const provider = { id, name: zhName, configFields: [{ name, label, type: 'text' }] }
  replies['/notify/providers'] = { list: [provider] }
  replies['/notify/config/list'] = { list: [{ ...notice, provider: id, name: '团队 A' }] }
  const vm = await open(NotifyConfig)
  vm.showNotifyDrawer(vm.notifyConfigList[0])
  await waitForRender()
  const check = (channel, title) => {
    expect(page.get('.notify-item-provider').text()).toBe(channel)
    expect(vm.currentProviderFields[0]).toMatchObject({ name, label: title })
    expect(page.get('.notify-item-name').text()).toBe('团队 A')
  }
  check(zhName, label)
  vm.$i18n.locale = 'en-US'
  await waitForRender()
  check(enName, expected)
  vm.$i18n.locale = 'zh-CN'
  await waitForRender()
  check(zhName, label)
  expect(provider.configFields[0].label).toBe(label)
  expect(request.post).toHaveBeenCalledTimes(2)
})

test('通知动态必填提示与字段说明切换语言，保留草稿、密钥状态及自定义元数据', async () => {
  const provider = {
    id: 'smtp', name: '邮件 (SMTP)', description: '通过SMTP服务器发送邮件通知',
    configFields: [
      { name: 'server', type: 'text', required: true, label: 'SMTP服务器', placeholder: 'mail.invalid' },
      { name: 'toAddresses', type: 'textarea', label: '收件人地址', placeholder: '每行一个邮箱地址' },
      { name: 'password', type: 'password', required: true, label: '密码' },
      { name: 'username', type: 'text', label: '自定义名称' }
    ]
  }
  const external = { id: 'custom', name: '飞书', description: '自定义说明' }
  replies['/notify/providers'] = { list: [provider, external] }
  replies['/notify/config/list'] = { list: [{ ...notice, provider: 'smtp', configuredSecrets: ['password'] }] }
  const vm = await open(NotifyConfig)
  vm.showNotifyDrawer(vm.notifyConfigList[0])
  await waitForRender()
  vm.notifyForm.configData.username = '草稿'
  const draft = JSON.stringify(vm.notifyForm)
  const form = vm.notifyFormRef
  const errors = () => form.fields.filter(f => f.validateState === 'error').map(f => f.validateMessage)
  await form.validateField('configData.server').catch(() => {})
  await waitForRender()
  expect(errors()).toEqual(['请输入SMTP服务器'])
  vm.$i18n.locale = 'en-US'
  await waitForRender()
  expect.soft(errors()).toEqual(['SMTP server is required.'])
  expect.soft(vm.notifyProviders[0].description).toBe('Send email through an SMTP server.')
  expect.soft(vm.currentProviderFields[0]).toMatchObject({ label: 'SMTP server', placeholder: 'mail.invalid' })
  expect.soft(vm.currentProviderFields[1].placeholder).toBe('One email address per line')
  expect(vm.currentProviderFields[3].label).toBe('自定义名称')
  expect(vm.notifyProviders[1]).toMatchObject(external)
  expect(JSON.stringify(vm.notifyForm)).toBe(draft)
  vm.$i18n.locale = 'zh-CN'
  await waitForRender()
  expect(errors()).toEqual(['请输入SMTP服务器'])
  expect(vm.currentProviderFields).toEqual(provider.configFields)
  expect(JSON.stringify(vm.notifyForm)).toBe(draft)
  expect(request.post).toHaveBeenCalledTimes(2)
})

const promptCases = [
  ['用户', UserManagement, vm => vm.handleDeleteUser(vm.userList[0])],
  ['审核', UserManagement, vm => vm.handleApproveUser(vm.userList[0])],
  ['角色', RoleManagement, vm => vm.handleDeleteRole(vm.roleList[0])],
  ['通知', NotifyConfig, vm => vm.handleDeleteNotify(vm.notifyConfigList[0])],
  ['组织', OrganizationManagement, vm => vm.handleDeleteOrg(vm.orgList[0])],
  ['引用', OrganizationManagement, vm => {
    replies['/organization/ownership'] = { ...org, references: { ...emptyReferences, tokens: 1 } }
    return vm.handleDeleteOrg(vm.orgList[0])
  }]
]

function visibleDecisions() {
  return Array.from(document.querySelectorAll('.el-message-box, .admin-prompt'))
}

test.each(promptCases.flatMap(([name, component, launch]) => [
  [name, '离页', component, launch], [name, '登录更替', component, launch]
]))('%s 提示在%s时应清除内容并释放等待，不能继续写入', async (name, change, component, launch) => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(component)
  const settled = vi.fn()
  const job = launch(vm).then(settled)
  await waitForRender()
  const inline = name === '引用'
  expect(visibleDecisions()).toHaveLength(inline ? 0 : 1)
  if (inline) expect(page.get('.inline-feedback').text()).toContain('授权 1')
  const count = request.post.mock.calls.length
  if (change === '离页') {
    page.unmount()
    page = null
  } else fixture.loginRevision++
  await waitForRender()
  expect(visibleDecisions()).toHaveLength(0)
  if (inline) expect(vm.dependencyWarning).toBe('')
  expect(settled).toHaveBeenCalledOnce()
  await job
  expect(request.post).toHaveBeenCalledTimes(count)
})

test('组织编辑丢弃确认在撤权时消失，不继续切换组织', async () => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog(vm.orgList[0])
  await waitForRender()
  vm.orgForm.description = 'synthetic-draft'
  const switching = vm.showOrgDialog({ ...org, id: 'other' })
  await waitForRender()
  expect(visibleDecisions()).toHaveLength(1)
  fixture.orgAccess = false
  await waitForRender()
  expect(visibleDecisions()).toHaveLength(0)
  await switching
  expect(vm.orgDialogVisible).toBe(false)
  expect(vm.orgForm.id).toBe('')
  expect(calls('/organization/save')).toHaveLength(0)
})

test('通知重复触发只显示一个确认，取消后可再次打开', async () => {
  const vm = await open(NotifyConfig)
  const ask = () => vm.handleDeleteNotify(vm.notifyConfigList[0])
  const jobs = [ask(), ask()]
  await waitForRender()
  expect(visibleDecisions()).toHaveLength(1)
  const cancel = () => Array.from(visibleDecisions()[0].querySelectorAll('button'))
    .find(button => button.textContent.trim() === zh.common.cancel).click()
  cancel()
  await Promise.all(jobs)
  await waitForRender()
  expect(visibleDecisions()).toHaveLength(0)
  const again = ask()
  await waitForRender()
  expect(visibleDecisions()).toHaveLength(1)
  cancel()
  await again
  expect(calls('/notify/config/delete')).toHaveLength(0)
})

test('组织提示跟随界面语言，确认只处理一次且仅使用已核对的版本', async () => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  replies['/organization/delete'] = {}
  const vm = await open(OrganizationManagement)
  const job = vm.handleDeleteOrg(vm.orgList[0])
  await waitForRender()
  const dialog = visibleDecisions()[0]
  expect(dialog.textContent).toContain('资产 0')
  expect(dialog.textContent).toContain(org.name)
  page.vm.$i18n.locale = 'en-US'
  await waitForRender()
  expect(dialog.textContent).toContain('Assets 0')
  expect(dialog.textContent).not.toContain('资产 0')
  expect(calls('/organization/ownership')).toHaveLength(1)
  const button = dialog.querySelector('.el-button--danger')
  button.click()
  button.click()
  await job
  expect(calls('/organization/delete')).toEqual([{ id: org.id, revision: org.revision, confirmName: org.name }])
})

test('撤权和重新授权后，旧组织确认的迟到点击不能影响新对话框', async () => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const vm = await open(OrganizationManagement)
  const first = vm.handleDeleteOrg(vm.orgList[0])
  await waitForRender()
  const stale = vm.access.prompt.value
  fixture.orgAccess = false
  fixture.orgAccess = true
  await vm.loadOrgList()
  await first
  const second = vm.handleDeleteOrg(vm.orgList[0])
  await waitForRender()
  const next = vm.access.prompt.value
  expect(next).not.toBe(stale)
  stale.finish(true)
  expect(vm.access.prompt.value).toBe(next)
  next.finish(false)
  await second
  expect(calls('/organization/delete')).toHaveLength(0)
})

test('组织引用提醒只允许关闭，不提供继续删除的入口', async () => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  replies['/organization/ownership'] = { ...org, references: { ...emptyReferences, businessApps: 3 } }
  const vm = await open(OrganizationManagement)
  const job = vm.handleDeleteOrg(vm.orgList[0])
  await waitForRender()
  expect(visibleDecisions()).toHaveLength(0)
  const notice = page.get('.inline-feedback')
  expect(notice.text()).toContain('业务应用 3')
  expect(notice.findAll('button')).toHaveLength(1)
  await notice.get('button').trigger('click')
  expect(vm.dependencyWarning).toBe('')
  await job
  expect(calls('/organization/delete')).toHaveLength(0)
})

test('组织预检中立即离页，迟到的结果不会打开新弹层', async () => {
  Object.assign(fixture, { role: 'admin', isAdmin: true })
  const gate = Promise.withResolvers()
  replies['/organization/ownership'] = () => gate.promise
  const vm = await open(OrganizationManagement)
  const pending = vm.handleDeleteOrg(vm.orgList[0])
  page.unmount()
  page = null
  gate.resolve({ ...org, references: emptyReferences })
  await pending
  await waitForRender()
  expect(visibleDecisions()).toHaveLength(0)
  expect(calls('/organization/delete')).toHaveLength(0)
})

test('管理页退出不会关闭另一个组件的确认框', async () => {
  const vm = await open(RoleManagement)
  const other = ElMessageBox.confirm('independent', 'other').catch(() => 'dismissed')
  await waitForRender()
  const globalBox = document.querySelector('.el-message-box')
  expect(globalBox.textContent).toContain('independent')
  const job = vm.handleDeleteRole(vm.roleList[0])
  await waitForRender()
  expect(visibleDecisions()).toHaveLength(2)
  page.unmount()
  page = null
  await job
  await waitForRender()
  expect(visibleDecisions()).toEqual([globalBox])
  globalBox.querySelector('.el-message-box__headerbtn').click()
  await expect(other).resolves.toBe('dismissed')
  expect(calls('/role/delete')).toHaveLength(0)
})

test('待审核用户的编辑状态随语言切换，已启用的账号和新建表单不提供待审核选项', async () => {
  const pending = { ...user, id: 'waiting', username: 'waiting', status: 'pending' }
  replies['/user/list'] = { list: [pending, user], total: 2 }
  const vm = await open(UserManagement)
  const status = () => page.findAll('.el-drawer.open .el-select').at(-1)
  const pendingOptions = () => page.findAllComponents({ name: 'ElOption' })
    .filter(option => option.props('value') === 'pending')
  vm.showUserDialog(vm.userList[0])
  for (const [locale, label] of [['zh-CN', '待审核'], ['en-US', 'Pending'], ['zh-CN', '待审核']]) {
    vm.$i18n.locale = locale
    await waitForRender()
    expect(status().get('.el-select__placeholder').text()).toBe(label)
    expect(pendingOptions().map(option => option.props('label'))).toEqual([label])
    expect(vm.userForm.status).toBe('pending')
  }
  for (const row of [vm.userList[1], null]) {
    vm.showUserDialog(row)
    await waitForRender()
    expect(status().get('.el-select__placeholder').text()).toBe(zh.common.enabled)
    expect(pendingOptions()).toHaveLength(0)
    expect(vm.userForm.status).toBe('enable')
  }
  expect(pending.status).toBe('pending')
  expect(request.post).toHaveBeenCalledTimes(2)
})

test('新建角色名提示和字段校验同时说明首字符和长度，切换语言保留输入', async () => {
  const vm = await open(RoleManagement)
  vm.showRoleDialog()
  await waitForRender()
  const form = vm.roleFormRef
  for (const name of ['a', '1aa', 'a'.repeat(33)]) {
    vm.roleForm.name = name
    await form.validateField('name').catch(() => {})
    for (const [locale, start] of [['zh-CN', '小写字母开头'], ['en-US', 'Start with a lowercase letter']]) {
      vm.$i18n.locale = locale
      await waitForRender()
      const tip = page.get('.role-form .form-tip').text()
      expect(tip).toContain('2–32')
      expect(tip).toContain(start)
      await vi.waitFor(() => expect(page.get('.role-form .el-form-item__error').text()).toBe(tip))
      expect(vm.roleForm.name).toBe(name)
    }
  }
  for (const name of ['a1', 'b' + '_'.repeat(31)]) {
    vm.roleForm.name = name
    await expect(form.validateField('name')).resolves.toBe(true)
  }
  expect(request.post).toHaveBeenCalledTimes(2)
})

test('角色弹窗将可见勾选项去重计数，另列未显示的历史项且不改动原权限数组', async () => {
  const paths = ['/dashboard', '/retired', '/dashboard']
  replies['/role/list'].list[0].menuPaths = [...paths]
  const vm = await open(RoleManagement)
  vm.showRoleDialog(vm.roleList[0])
  for (const [locale, selected, hidden] of [
    ['zh-CN', '已选 1 项', '未显示 1 项'],
    ['en-US', '1 selected', 'Not shown: 1']
  ]) {
    vm.$i18n.locale = locale
    await waitForRender()
    expect(page.findAll('.menu-perm-items .el-checkbox.is-checked')).toHaveLength(1)
    expect(page.get('.menu-perm-count').text()).toContain(selected)
    expect(page.get('.unavailable-count').text()).toBe(hidden)
    expect(vm.roleForm.menuPaths).toEqual(paths)
    expect(vm.roleList[0].menuPaths).toEqual(paths)
  }
  vm.showRoleDialog()
  await waitForRender()
  expect(page.get('.menu-perm-count').text()).toContain('0 selected')
  expect(page.find('.unavailable-count').exists()).toBe(false)
  expect(vm.roleList[0].menuPaths).toEqual(paths)
  expect(request.post).toHaveBeenCalledTimes(2)
})

test('角色表按首次出现顺序展示权限，同名路径不额外生成展开按钮', async () => {
  const paths = ['/retired-a', '/retired-a', '/retired-b']
  replies['/role/list'].list[0].menuPaths = [...paths]
  const vm = await open(RoleManagement)
  const preview = page.get('.el-table__row .permission-list')
  expect.soft(preview.findAll('span').map(tag => tag.text())).toEqual(['/retired-a', '/retired-b'])
  expect(preview.find('button').exists()).toBe(false)
  expect(vm.roleList[0].menuPaths).toEqual(paths)
})

test('角色表展开、明细、辅助标签共用去重权限，切换语言及仅改显示名保留原数据', async () => {
  const paths = ['/retired-a', '/retired-b', '/retired-a', '/retired-c']
  replies['/role/list'].list[0].menuPaths = [...paths]
  replies['/role/update'] = {}
  const vm = await open(RoleManagement)
  const trigger = page.get('.el-table__row .permission-list button')
  expect.soft(trigger.text()).toBe('+1')
  expect.soft(trigger.attributes('aria-label')).toBe(zh.roleManagement.menuPermissions + ' 3')
  await trigger.trigger('click')
  await vi.waitFor(() => expect(document.querySelector('.permission-details')).not.toBeNull())
  const labels = () => Array.from(document.querySelectorAll('.permission-details span'), tag => tag.textContent)
  expect.soft(labels()).toEqual(['/retired-a', '/retired-b', '/retired-c'])
  vm.$i18n.locale = 'en-US'
  await waitForRender()
  expect.soft(trigger.attributes('aria-label')).toBe(en.roleManagement.menuPermissions + ' 3')
  expect.soft(labels()).toEqual(['/retired-a', '/retired-b', '/retired-c'])
  await trigger.trigger('click')
  vm.showRoleDialog(vm.roleList[0])
  await waitForRender()
  expect(vm.roleList[0].menuPaths).toEqual(paths)
  expect(vm.roleForm.menuPaths).toEqual(paths)
  vm.displayNameInput = 'Review'
  await vm.handleRoleSubmit()
  expect(calls('/role/update')).toHaveLength(1)
  expect(calls('/role/update')[0]).not.toHaveProperty('menuPaths')
})

test.each(['新建', '编辑'])('角色表单取消再打开%s框不残留上次的校验错误', async kind => {
  const vm = await open(RoleManagement)
  vm.showRoleDialog()
  await waitForRender()
  const errors = () => vm.roleFormRef.fields.filter(field => field.validateState === 'error')
  await vm.roleFormRef.validateField('name').catch(() => {})
  await waitForRender()
  expect(errors()).toHaveLength(1)
  vm.roleDialogVisible = false
  await waitForRender()
  vm.showRoleDialog(kind === '编辑' ? vm.roleList[0] : null)
  await waitForRender()
  expect.soft(errors()).toHaveLength(0)
  vm.$i18n.locale = 'en-US'
  await waitForRender()
  expect.soft(errors()).toHaveLength(0)
  expect(vm.roleForm.name).toBe(kind === '编辑' ? 'reviewer' : '')
  expect(request.post).toHaveBeenCalledTimes(2)
})

test.each(['create', 'reset'])('重开 %s 对话框不展示上一次未通过的校验', async action => {
  const vm = await open(UserManagement)
  const show = () => action === 'reset' ? vm.showResetPasswordDialog(vm.userList[0]) : vm.showUserDialog()
  const form = () => action === 'reset' ? vm.resetFormRef : vm.userFormRef
  show()
  await waitForRender()
  await form().validateField(action === 'reset' ? 'newPassword' : 'username').catch(() => {})
  await waitForRender()
  const errors = () => form().fields.filter(item => item.validateState === 'error')
  expect(errors()).toHaveLength(1)
  vm[action === 'reset' ? 'resetPasswordVisible' : 'userDialogVisible'] = false
  await waitForRender()
  show()
  await waitForRender()
  expect(errors()).toHaveLength(0)
  expect(page.findAll('.el-form-item__error')).toHaveLength(0)
})

test('权限明细从键盘打开后允许 Escape 关闭，重复关闭不能再次展开', async () => {
  replies['/role/list'].list[0].menuPaths = ['/one', '/two', '/three']
  await open(RoleManagement)
  const button = page.get('.el-table__row .permission-list button')
  const visible = () => {
    const popup = document.querySelector('.permission-details')?.closest('.el-popper')
    return !!popup && popup.style.display !== 'none'
  }
  await button.trigger('keydown', { key: 'Enter', code: 'Enter' })
  await vi.waitFor(() => expect(visible()).toBe(true))
  await button.trigger('keydown', { key: 'Escape', code: 'Escape' })
  await vi.waitFor(() => expect(visible()).toBe(false))
  await button.trigger('keydown', { key: 'Escape', code: 'Escape' })
  await waitForRender()
  expect(visible()).toBe(false)
})
