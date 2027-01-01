import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { nextTick } from 'vue'
import { createRequire } from 'node:module'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import Profile from '@/views/Profile.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))

// Use the Node entry point so Element Plus can construct async-validator.
const ElementPlus = createRequire(import.meta.url)('element-plus')
const groups = ['one', 'two'].map(value => ({ value, label: value, actions: ['read', 'update'] }))
let page, vm, saved
const writes = () => request.post.mock.calls.filter(([path]) => path === '/user/token/create')

beforeEach(async () => {
  localStorage.clear()
  Object.assign(localStorage, { token: 'fixture', userId: 'fixture', role: 'user', username: 'tester' })
  saved = { code: 0, token: 'synthetic-value' }
  vi.spyOn(feedback, 'error').mockImplementation(() => {})
  request.post.mockReset().mockImplementation(async path => {
    if (path === '/user/token/scopes') return { code: 0, groups }
    if (path === '/user/token/list') return { code: 0, list: [] }
    if (path === '/user/token/create') return saved
    if (path === '/user/profile/get') return { code: 0, id: 'fixture', username: 'tester', role: 'user', status: 'enable' }
    throw new Error('Unexpected fixture request')
  })
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(Profile, {
    attachTo: document.body,
    global: { plugins: [createPinia(), i18n, ElementPlus], stubs: {
      AppDrawer: { props: ['modelValue'], template: '<section v-if="modelValue"><slot/><slot name="footer"/></section>' },
      ElDialog: { props: ['modelValue'], template: '<section v-if="modelValue"><slot/><slot name="footer"/></section>' },
      ElDatePicker: true
    } }
  })
  await flushPromises()
  vm = page.vm
  vm.activeTab = 'token'
  await flushPromises()
  vm.showCreateTokenDialog()
  vm.tokenForm.name = '  test  '
  await flushPromises()
})

afterEach(() => {
  page?.unmount()
  vi.useRealTimers()
  vi.restoreAllMocks()
  localStorage.clear()
})

test('API 分组按标识翻译，保留未知分组，语言切换不改变已选权限和提交值', async () => {
  const known = Object.keys(zh.tokenScopeGroups)
  expect(known).toEqual(expect.arrayContaining(['asset', 'dashboard', 'role', 'readonly', 'cert', 'httpservice']))
  expect(known).not.toContain('mcp')
  expect(Object.keys(en.tokenScopeGroups).sort()).toEqual([...known].sort())
  vm.scopeGroups = [
    ...known.map(value => ({ value, ...zh.tokenScopeGroups[value], actions: ['read'] })),
    { value: 'future', label: '扩展名称', description: '扩展说明', actions: ['read'] }
  ]
  vm.tokenForm.scopeMode = 'custom'
  await nextTick()
  expect(vm.scopeLabel('asset:read')).toBe('查看资产')
  const inputs = page.findAll('.scope-row-actions input')
  await inputs[known.indexOf('asset')].setValue(true)
  await inputs.at(-1).setValue(true)
  vm.$i18n.locale = 'en-US'
  await flushPromises()
  const rows = page.findAll('.scope-row')
  for (const [index, key] of known.entries()) {
    expect(rows[index].text()).toContain(en.tokenScopeGroups[key].label)
    expect(rows[index].get('.scope-row-desc').text()).toBe(en.tokenScopeGroups[key].description)
    expect(rows[index].text()).not.toMatch(/[\u4e00-\u9fff]/)
  }
  expect(rows.at(-1).text()).toContain('扩展说明')
  expect(vm.scopeLabel('asset:read')).toBe('View Assets')
  expect(vm.scopeLabel('future:read')).toBe('View 扩展名称')
  expect(vm.scopeLabel('unlisted:custom')).toBe('unlisted·custom')
  await vm.handleCreateToken()
  expect(writes()[0][1].scopes).toEqual(['asset:read', 'future:read'])
})

test('按用途显示权限时保留不同资源的真实操作，翻译清单逐项对应', async () => {
  for (const [key, group] of Object.entries(zh.tokenScopeGroups)) {
    expect(Object.keys(en.tokenScopeGroups[key]).sort()).toEqual(Object.keys(group).sort())
    expect(Object.values(group).join(' ')).not.toMatch(/cscan|CRUD|[增删改读]/i)
  }
  expect(vm.scopeLabel('role:create')).toBe('同步角色菜单')
  expect(vm.scopeLabel('report:create')).toBe('生成定期报告')
  expect(vm.scopeLabel('organization:update')).toBe('启用或停用组织')
  expect(vm.scopeLabel('worker:delete')).toBe('清空节点日志')
  expect(vm.scopeLabel('readonly:read')).toBe('查询开放 API')
  vm.$i18n.locale = 'en-US'
  await nextTick()
  expect(vm.scopeLabel('report:create')).toBe('Generate periodic reports')
  expect(vm.scopeLabel('worker:delete')).toBe('Clear worker logs')
})

test('旧版目录只提供分组名称时可搜索，不赋予缺失的权限也不改动原响应', async () => {
  const legacy = [{ value: 'legacy', label: '旧版报表' }]
  request.post.mockResolvedValueOnce({ code: 0, groups: legacy })
  await vm.loadScopes()
  vm.tokenForm.scopeMode = 'custom'
  await nextTick()
  await page.get('.scope-matrix .el-input input').setValue('旧版报表')
  expect(page.get('.scope-row').text()).toContain('旧版报表')
  expect(page.findAll('.scope-row input')).toHaveLength(0)
  expect(page.get('.scope-matrix-toolbar input').element.disabled).toBe(true)
  expect(vm.scopeGroups).toEqual([{ value: 'legacy', label: '旧版报表' }])
  await vm.handleCreateToken()
  expect(writes()).toHaveLength(0)
})

test('按权限名称搜索只勾选匹配项，联合授权条件仍完整显示', async () => {
  vm.scopeGroups = [{ value: 'user', actions: ['read', 'update'], routes: [
    { method: 'POST', path: '/api/v1/user/profile/get', actions: ['read'] },
    { method: 'POST', path: '/api/v1/user/onboarding/complete', actions: ['update', 'read'] }
  ] }]
  vm.tokenForm.scopeMode = 'custom'
  await nextTick()
  const search = page.get('.scope-matrix .el-input input')
  await search.setValue('完成新手引导')
  expect(page.get('.scope-row-actions').text()).toBe('完成新手引导')
  expect(page.get('.scope-route').text()).toContain('完成新手引导 + 查看用户资料')
  await page.get('.scope-matrix-toolbar input').setValue(true)
  expect(vm.tokenForm.scopes).toEqual(['user:update'])
  expect(page.get('.scope-summary').text()).toContain('可调用 0 个接口')
  await vm.handleCreateToken()
  expect(writes()).toHaveLength(0)
  await search.setValue('查看用户资料')
  await page.get('.scope-matrix-toolbar input').setValue(true)
  await vm.handleCreateToken()
  expect(writes()[0][1].scopes).toEqual(['user:update', 'user:read'])
})

test('改密时仅重译已显示的错误，旧版服务端的中文提示使用界面语言', async () => {
  vm.tokenDialogVisible = false
  vm.activeTab = 'password'
  vm.$i18n.locale = 'en-US'
  await flushPromises()
  expect(page.find('.pwd-form .el-form-item__error').exists()).toBe(false)
  Object.assign(vm.pwdForm, { oldPassword: 'example', newPassword: 'short', confirmPassword: 'short' })
  await vm.handleChangePassword()
  await vi.waitFor(() => expect(page.get('.pwd-form').text()).toContain('at least 8 characters'))
  vm.$i18n.locale = 'zh-CN'
  await vi.waitFor(() => expect(page.get('.pwd-form').text()).toContain('密码长度不能少于8位'))
  vm.$i18n.locale = 'en-US'
  vm.pwdForm.newPassword = vm.pwdForm.confirmPassword = 'lowercase'
  await vm.handleChangePassword()
  await vi.waitFor(() => expect(page.get('.pwd-form').text()).toContain('an uppercase letter'))
  expect(request.post.mock.calls.some(([path]) => path === '/user/password/change')).toBe(false)
  vm.pwdForm.newPassword = vm.pwdForm.confirmPassword = 'Example123'
  request.post.mockResolvedValueOnce({ code: 400, msg: '原密码错误' })
  await vm.handleChangePassword()
  expect(feedback.error).toHaveBeenCalledWith(en.accountFeedback.incorrectPassword)
})

test('自定义期限只接受有效的未来时间，永久选项必须显式切回', async () => {
  vm.tokenForm.expiresType = 'custom'
  for (const value of [null, new Date(0), new Date(NaN)]) {
    vm.tokenForm.expiresAt = value
    await nextTick()
    await vm.handleCreateToken()
    expect(writes()).toHaveLength(0)
    expect(vm.tokenDialogVisible).toBe(true)
    await vi.waitFor(() => expect([page.text(), ...feedback.error.mock.calls.flat()].join(' ')).toContain(zh.user.tokenFuture))
    feedback.error.mockClear()
  }
  const future = Math.floor(Date.now() / 1000) + 3600
  vm.tokenForm.expiresAt = new Date(future * 1000)
  await vm.handleCreateToken()
  expect(writes()).toHaveLength(1)
  expect(writes()[0][1]).toMatchObject({ name: 'test', expiresType: 'custom', expiresAt: future })
})

test('分组复选框独立于明细，半选与跨组选中仅提交对应的明细', async () => {
  vm.tokenForm.scopeMode = 'custom'
  await nextTick()
  const group = page.findAll('.scope-row-label input')
  expect(group).toHaveLength(2)
  await group[0].setValue(true)
  expect(vm.tokenForm.scopes).toEqual(['one:read', 'one:update'])
  expect(group[1].element.checked).toBe(false)
  await page.findAll('.scope-row-actions input')[2].setValue(true)
  expect(page.findAll('.scope-row-label .is-indeterminate')).toHaveLength(1)
  expect(page.get('.scope-summary').text()).toBe('3 / 4')
  await group[0].setValue(false)
  expect(vm.tokenForm.scopes).toEqual(['two:read'])
  await vm.handleCreateToken()
  expect(writes()[0][1].scopes).toEqual(['two:read'])
})

test('名称限制按 UTF-8 字节计算，回车不刷新，重复提交被拦截，关闭后清除一次性展示', async () => {
  vm.tokenForm.expiresType = 'permanent'
  const input = page.get('.token-form input')
  for (const value of ['　 ', '测'.repeat(86)]) {
    await input.setValue(value)
    const submit = new Event('submit', { bubbles: true, cancelable: true })
    page.get('.token-form').element.dispatchEvent(submit)
    expect(submit.defaultPrevented).toBe(true)
    await flushPromises()
    expect(writes()).toHaveLength(0)
  }
  const gate = Promise.withResolvers()
  saved = gate.promise
  const name = '测'.repeat(85) + 'A'
  await input.setValue(name)
  await input.trigger('keydown.enter')
  await input.trigger('keydown.enter')
  await flushPromises()
  expect(writes()).toHaveLength(1)
  expect(writes()[0][1]).toMatchObject({ name, expiresType: 'permanent', expiresAt: 0 })
  gate.resolve({ code: 0, token: 'synthetic-value' })
  await flushPromises()
  expect(vm.tokenRevealVisible).toBe(true)
  expect(page.text()).toContain(zh.user.tokenCreatedWarn)
  expect(vm.currentRevealToken).toBe('synthetic-value')
  vm.tokenRevealVisible = false
  expect(vm.currentRevealToken).toBe('')
})

test('令牌创建对话框中英文均说明仅显示一次，关闭即清空', async () => {
  await vm.handleCreateToken()
  await flushPromises()
  expect(page.get('.token-reveal input').element.value).toBe(saved.token)
  expect(page.get('.token-reveal input').attributes('type')).toBe('password')
  await page.get('.token-reveal button[aria-label="显示完整凭据"]').trigger('click')
  expect(page.get('.token-reveal input').attributes('type')).toBe('text')
  await page.get('.token-reveal button[aria-label="隐藏完整凭据"]').trigger('click')
  expect(page.get('.token-reveal input').attributes('type')).toBe('password')
  const warning = () => page.get('.token-reveal').element.closest('section').textContent
  expect(warning()).toMatch(/只显示一次.*关闭后无法再次查看/)
  vm.$i18n.locale = 'en-US'
  await flushPromises()
  expect(warning()).toMatch(/shown only once/i)
  expect(warning()).not.toMatch(/at any time/i)
  vm.tokenRevealVisible = false
  await nextTick()
  expect(vm.currentRevealToken).toBe('')
  expect(page.find('.token-reveal').exists()).toBe(false)
})

test('到期时自动停用操作，不额外读取，不接受过期项目切换', async () => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date(1700000000000))
  const row = { id: 'sample', status: 'enable', expiresAt: 1700000001 }
  vm.tokens = [row]
  expect(vm.tokenExpired(row)).toBe(false)
  request.post.mockClear()
  vi.advanceTimersByTime(1000)
  expect(vm.tokenExpired(row)).toBe(true)
  await vm.handleToggleStatus(row, true)
  expect(request.post).not.toHaveBeenCalled()
})

test('撤销后的令牌不能再启用', async () => {
  const row = { id: 'sample', name: 'fixture', status: 'revoked', expiresAt: 0 }
  vm.tokens = [row]
  await flushPromises()
  expect(page.get('.token-table').text()).toContain(zh.user.tokenRevoked)
  expect(page.find('.token-table .el-switch').exists()).toBe(false)
  request.post.mockClear()
  await vm.handleToggleStatus(row, true)
  expect(request.post).not.toHaveBeenCalled()
})

test('资料停用后不得重新打开令牌表单或提交改密，清除此前的敏感草稿', async () => {
  Object.assign(vm.pwdForm, { oldPassword: 'before', newPassword: 'Example123', confirmPassword: 'Example123' })
  request.post.mockResolvedValueOnce({ code: 0, id: 'fixture', username: 'tester', role: 'user', status: 'disable' })
  await vm.loadProfile()
  await flushPromises()
  vm.showCreateTokenDialog()
  expect(vm.tokenDialogVisible).toBe(false)
  expect(vm.tokenForm.name).toBe('')
  expect(Object.values(vm.pwdForm).every(value => value === '')).toBe(true)
  Object.assign(vm.pwdForm, { oldPassword: 'before', newPassword: 'Example123', confirmPassword: 'Example123' })
  await vm.handleChangePassword()
  expect(request.post.mock.calls.filter(([path]) => path === '/user/password/change')).toHaveLength(0)
})

test('密码验证期间连续提交只发一次，其他标签接管后旧回执不影响新登录', async () => {
  vm.tokenDialogVisible = false
  vm.activeTab = 'password'
  await flushPromises()
  const gate = Promise.withResolvers()
  request.post.mockImplementation(async () => gate.promise)
  Object.assign(vm.pwdForm, { oldPassword: 'before', newPassword: 'Example123', confirmPassword: 'Example123' })
  const attempts = [vm.handleChangePassword(), vm.handleChangePassword()]
  await flushPromises()
  const counts = request.post.mock.calls.filter(([path]) => path === '/user/password/change').length
  localStorage.setItem('token', 'other-login')
  gate.resolve({ code: 0 })
  await Promise.all(attempts)
  expect(counts).toBe(1)
  expect(localStorage.getItem('token')).toBe('other-login')
  expect(Object.values(vm.pwdForm).every(value => value === '')).toBe(true)
})

test('账号切换时撤回一次性展示并清除改密草稿', async () => {
  vm.currentRevealToken = 'synthetic-value'
  vm.tokenRevealVisible = true
  Object.assign(vm.pwdForm, { oldPassword: 'before', newPassword: 'Example123', confirmPassword: 'Example123' })
  localStorage.setItem('token', 'other-login')
  await vm.handleChangePassword()
  expect(vm.currentRevealToken).toBe('')
  expect(vm.tokenRevealVisible).toBe(false)
  expect(Object.values(vm.pwdForm).every(value => value === '')).toBe(true)
  expect(request.post.mock.calls.filter(([path]) => path === '/user/password/change')).toHaveLength(0)
})

test('本人改密成功后仅结束当前登录并清空密码表单', async () => {
  vm.tokenDialogVisible = false
  vm.activeTab = 'password'
  await flushPromises()
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
  request.post.mockResolvedValueOnce({ code: 0 })
  Object.assign(vm.pwdForm, { oldPassword: 'before', newPassword: 'Example123', confirmPassword: 'Example123' })
  await vm.handleChangePassword()
  expect(request.post.mock.calls.filter(([path]) => path === '/user/password/change')).toHaveLength(1)
  expect(feedback.success).toHaveBeenCalledOnce()
  expect(localStorage.getItem('token')).toBeNull()
  expect(Object.values(vm.pwdForm).every(value => value === '')).toBe(true)
})

test.each(['superadmin', 'admin', 'user', 'A'.repeat(32)])('资料卡按界面语言区分角色 %s', async role => {
  vm.userStore.role = role
  for (const [locale, messages] of [['zh-CN', zh], ['en-US', en]]) {
    vm.$i18n.locale = locale
    await nextTick()
    expect(page.get('.account-summary dd').text()).toBe(messages.roleManagement.defaults[role]?.displayName ?? role)
  }
})

test('状态开关保留本地化读屏名称，同名记录也能区分且不暴露内部标识', async () => {
  vm.tokens = ['enable', 'disable'].map((status, index) => ({ id: 'private-' + index, name: 'example', status }))
  for (const [locale, messages] of [['zh-CN', zh], ['en-US', en]]) {
    vm.$i18n.locale = locale
    await flushPromises()
    const inputs = page.findAll('.token-table input[role="switch"]')
    expect(inputs).toHaveLength(2)
    const names = inputs.map(input => input.attributes('aria-label'))
    for (const name of names) {
      expect(name).toContain(messages.common.status)
      expect(name).toContain('example')
      expect(name).not.toContain('private-')
    }
    expect(new Set(names).size).toBe(2)
  }
})

test('默认签发 30 天只读范围，不传组织权限，明文不写入持久存储', async () => {
  const now = Math.floor(Date.now() / 1000)
  await vm.handleCreateToken()
  const payload = writes()[0][1]
  expect(payload).toMatchObject({ kind: 'api', name: 'test', expiresType: 'custom', scopes: ['one:read', 'two:read'] })
  expect(payload.expiresAt - now).toBeGreaterThanOrEqual(30 * 86400)
  expect(payload.expiresAt - now).toBeLessThanOrEqual(30 * 86400 + 2)
  expect(payload).not.toHaveProperty('mcpOrgIds')
  expect(JSON.stringify(localStorage)).not.toContain(saved.token)
  expect(JSON.stringify(sessionStorage)).not.toContain(saved.token)
  vm.activeTab = 'info'
  await nextTick()
  expect(vm.currentRevealToken).toBe('')
})

test.each([
  ['关闭后成功', 'close', false], ['关闭后失败', 'close', true],
  ['重新展示后成功', 'reopen', false], ['切换账号后失败', 'switch', true],
  ['当前窗口成功', 'current', false], ['当前窗口失败', 'current', true]
])('复制操作%s仅提示仍有效的结果', async (_, action, failed) => {
  const old = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
  const gate = Promise.withResolvers()
  const writeText = vi.fn(() => gate.promise)
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
  try {
    vi.spyOn(feedback, 'success').mockImplementation(() => {})
    vi.spyOn(feedback, 'warning').mockImplementation(() => {})
    vm.currentRevealToken = 'fixture-only'
    vm.tokenRevealVisible = true
    const copy = vm.copyCurrentToken()
    expect(writeText).toHaveBeenCalledOnce()
    if (action === 'switch') localStorage.setItem('token', 'other-login')
    if (action === 'close' || action === 'reopen') vm.tokenRevealVisible = false
    if (action === 'reopen') {
      vm.currentRevealToken = 'fixture-only'
      vm.tokenRevealVisible = true
    }
    if (failed) gate.reject(new Error('clipboard unavailable'))
    else gate.resolve()
    await copy
    expect(vm.clipboard.has('copy')).toBe(action === 'current' && !failed)
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.warning).toHaveBeenCalledTimes(action === 'current' && failed ? 1 : 0)
    if (action === 'switch') expect(vm.currentRevealToken).toBe('')
  } finally {
    if (old) Object.defineProperty(navigator, 'clipboard', old)
    else delete navigator.clipboard
  }
})

test('创建遇到暂时错误可用当前草稿重试', async () => {
  saved = { code: 503 }
  await vm.handleCreateToken()
  expect(vm.tokenDialogVisible).toBe(true)
  expect(vm.tokenForm.name.trim()).toBe('test')
  expect(vm.canCreateToken).toBe(true)
  saved = { code: 0, token: 'fixture-only' }
  await vm.handleCreateToken()
  expect(writes()).toHaveLength(2)
  expect(vm.tokenRevealVisible).toBe(true)
})

test('旧服务仅返回扁平清单时，只允许已列出的个人权限', async () => {
  request.post.mockResolvedValueOnce({ code: 0, actions: ['read', 'update', 'delete'], list: [
    { value: 'user:read' }, 'user:read', 'dashboard:read', 'asset:update', '*', 'mcp:read'
  ] })
  await vm.loadScopes()
  expect(vm.scopeGroups).toEqual([
    { value: 'user', actions: ['read'] }, { value: 'dashboard', actions: ['read'] }, { value: 'asset', actions: ['update'] }
  ])
  await vm.handleCreateToken()
  expect(writes()[0][1].scopes).toEqual(['user:read', 'dashboard:read'])
})

test('权限组接口字段无效时阻止签发，不能从扁平清单恢复过时权限', async () => {
  request.post.mockResolvedValueOnce({ code: 0, list: ['user:read'], groups: [
    { value: 'user', actions: ['read'], routes: [{ method: 'POST', path: '/sample', actions: ['update'] }] }
  ] })
  await vm.loadScopes()
  expect(vm.scopesFailed).toBe(true)
  expect(vm.scopeGroups).toEqual([])
  expect(vm.canCreateToken).toBe(false)
  expect(vm.tokenDialogVisible).toBe(false)
})

test('成功回执缺少明文时重读列表并提醒核对，防止重复签发', async () => {
  saved = { code: 0, data: { code: 0, token: ' ' }, token: 'stale' }
  await vm.handleCreateToken()
  await vm.handleCreateToken()
  expect(vm.tokenRevealVisible).toBe(false)
  expect(vm.currentRevealToken).toBe('')
  expect(vm.tokenDialogVisible).toBe(false)
  expect(feedback.error).toHaveBeenCalledWith(zh.apiTokens.invalidReceipt)
  expect(writes()).toHaveLength(1)
  expect(request.post.mock.calls.filter(([path]) => path === '/user/token/list')).toHaveLength(2)
})

test('并发签发用完名额后重读配额，禁止启用已停用的令牌', async () => {
  vi.spyOn(feedback, 'warning').mockImplementation(() => {})
  saved = { code: 400, msg: '每个用户最多 10 个有效 Token' }
  request.post.mockResolvedValueOnce(saved).mockResolvedValueOnce({
    code: 0, used: 10, limit: 10, list: [{ id: 'disabled', name: 'Disabled', status: 'disable' }]
  })
  await vm.handleCreateToken()
  await flushPromises()
  expect(vm.usedCount).toBe(10)
  expect(vm.canCreateToken).toBe(false)
  expect(page.get('.token-switch input').element.disabled).toBe(true)
  await vm.handleToggleStatus(vm.tokens[0], true)
  expect(request.post.mock.calls.some(([path]) => path === '/user/token/setStatus')).toBe(false)
  expect(feedback.warning).toHaveBeenCalledWith(zh.apiTokens.quotaFull)
})

test('只读模式去掉需要组合授权才有可用接口的分组，兼容无路径的历史清单', async () => {
  vm.scopeGroups = [
    { value: 'role', actions: ['read', 'create'], routes: [
      { method: 'POST', path: '/api/v1/role/menus/sync', actions: ['read', 'create'] }
    ] },
    { value: 'user', actions: ['read', 'update'], routes: [
      { method: 'POST', path: '/api/v1/user/profile/get', actions: ['read'] },
      { method: 'POST', path: '/api/v1/user/onboarding/complete', actions: ['update', 'read'] }
    ] },
    { value: 'dashboard', actions: ['read'] }
  ]
  await vm.handleCreateToken()
  expect(writes()[0][1].scopes).toEqual(['user:read', 'dashboard:read'])
})

test('路径筛选只选中匹配动作，显示所有受影响的接口并保留其他分组', async () => {
  vm.scopeGroups = [
    { value: 'user', actions: ['read', 'update'], routes: [
      { method: 'POST', path: '/api/v1/user/profile/get', actions: ['read'] },
      { method: 'POST', path: '/api/v1/user/onboarding/status', actions: ['read'] },
      { method: 'POST', path: '/api/v1/user/onboarding/complete', actions: ['update', 'read'] }
    ] },
    { value: 'readonly', actions: ['read'], routes: [{ method: 'GET', path: '/api/open/v1/assets', actions: ['read'] }] }
  ]
  vm.tokenForm.scopeMode = 'custom'
  await nextTick()
  await page.findAll('.scope-row-actions input')[2].setValue(true)
  await page.get('.scope-matrix .el-input input').setValue('PROFILE')
  expect(page.findAll('.scope-row')).toHaveLength(1)
  expect(page.get('.scope-row details').element.open).toBe(true)
  expect(page.findAll('.scope-route')).toHaveLength(1)
  expect(page.findAll('.scope-row-actions input')).toHaveLength(1)
  expect(page.get('.scope-row').text()).toContain('/api/v1/user/profile/get')
  await page.get('.scope-matrix-toolbar input').setValue(true)
  expect(vm.tokenForm.scopes).toEqual(['readonly:read', 'user:read'])
  expect(page.get('.scope-summary').text()).toContain('可调用 3 个接口')
  expect(page.get('.scope-summary').text()).toContain('2 / 3')
  await page.get('.scope-matrix .el-input input').setValue('POST /api/v1/user/onboarding/complete')
  expect(page.findAll('.scope-row-actions input')).toHaveLength(2)
  await page.get('.scope-matrix-toolbar input').setValue(true)
  expect(page.get('.scope-summary').text()).toContain('可调用 4 个接口')
  expect(page.get('.scope-summary').text()).toContain('3 / 3')
  await vm.handleCreateToken()
  expect(writes()[0][1].scopes).toEqual(['readonly:read', 'user:read', 'user:update'])
})

test('拒绝空权限、过期选项和不能满足任一接口的组合，只有主动选择全部才传通配符', async () => {
  vm.scopeGroups = [{ value: 'user', actions: ['read', 'update'], routes: [
    { method: 'POST', path: '/api/v1/user/onboarding/complete', actions: ['update', 'read'] }
  ] }]
  vm.tokenForm.scopeMode = 'custom'
  for (const scopes of [[], ['user:update'], ['unknown:read'], ['mcp:read'], ['*']]) {
    vm.tokenForm.scopes = scopes
    await vm.handleCreateToken()
    expect(writes()).toHaveLength(0)
  }
  vm.tokenForm.scopeMode = 'all'
  await nextTick()
  expect(page.text()).toContain(zh.apiTokens.allHint)
  await vm.handleCreateToken()
  expect(writes()[0][1].scopes).toEqual(['*'])
})

test('只显示个人令牌，支持按前缀检索和查看多项授权，禁用成功释放配额', async () => {
  vm.tokenDialogVisible = false
  const rows = [
    { id: 'a', name: 'API report', prefix: 'cscan_pat_AA', scopes: ['user:read', 'asset:read'], status: 'enable', lastUsedAt: 1700000000, lastUsedIp: '192.0.2.1' },
    { id: 'b', name: 'App B', prefix: 'cscan_pat_BB', scopes: ['*'], status: 'disable' },
    { id: 'c', name: 'MCP client', scopes: ['mcp:read'], mcpOrgIds: ['private-org'], status: 'enable' }
  ]
  request.post.mockResolvedValueOnce({ code: 0, list: rows, used: 2, limit: 2 })
  await vm.loadTokens()
  await flushPromises()
  expect(vm.canCreateToken).toBe(false)
  expect(page.text()).toContain(zh.apiTokens.quotaFull)
  expect(page.text()).not.toMatch(/MCP|private-org/)
  const search = page.get('.token-filters input')
  expect(page.get('.token-table tbody').text()).not.toContain('cscan')
  expect(page.get('.token-table tbody').text()).toContain('…pat_AA…')
  await search.setValue('cscan_pat_AA')
  expect(page.findAll('.token-table tbody tr')).toHaveLength(1)
  await search.setValue('_aa')
  expect(page.get('.token-table tbody').text()).toContain('API report')
  expect(page.get('.token-table tbody').text()).not.toContain('App B')
  expect(page.get('.token-table tbody').text()).toContain('192.0.2.1')
  expect(page.findAll('.token-table details li')).toHaveLength(2)
  request.post.mockResolvedValueOnce({ code: 0 })
  await vm.handleToggleStatus(vm.tokens[0], false)
  expect(vm.usedCount).toBe(1)
  expect(vm.canCreateToken).toBe(true)
  await search.setValue('nothing')
  expect(page.text()).toContain(zh.apiTokens.noResults)
  await page.get('.token-empty button').trigger('click')
  expect(page.findAll('tbody tr')).toHaveLength(2)
})

test('跨标签登录已替换时不能修改旧会话的令牌', async () => {
  vm.tokens = [{ id: 'a', name: 'Previous', status: 'enable' }]
  await flushPromises()
  localStorage.setItem('token', 'next-login')
  await vm.handleToggleStatus(vm.tokens[0], false)
  await flushPromises()
  expect(page.find('.token-table').exists()).toBe(false)
  expect(request.post.mock.calls.some(([path]) => path === '/user/token/setStatus')).toBe(false)
})
