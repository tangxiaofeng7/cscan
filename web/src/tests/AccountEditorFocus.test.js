import { createRequire } from 'node:module'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import Profile from '@/views/Profile.vue'
import Login from '@/views/Login.vue'
import UserManagement from '@/views/settings/UserManagement.vue'
import RoleManagement from '@/views/settings/RoleManagement.vue'
import OrganizationManagement from '@/views/settings/OrganizationManagement.vue'
import NotifyConfig from '@/views/settings/NotifyConfig.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => account }))
vi.mock('@/stores/theme', () => ({ useThemeStore: () => ({}) }))
vi.mock('@/stores/locale', () => ({ useLocaleStore: () => ({ currentLocale: 'zh-CN' }) }))
vi.mock('@/stores/branding', () => ({
  DEFAULT_TITLE: 'CSCAN', DEFAULT_LOGO: '/logo.svg',
  useBrandingStore: () => ({ displayTitle: 'Fixture', logoSrc: '/logo.svg' })
}))
vi.mock('vue-router', () => ({
  useRouter: () => ({ currentRoute: { value: { query: {} } } }),
  onBeforeRouteLeave: vi.fn(), onBeforeRouteUpdate: vi.fn()
}))

const ElementPlus = createRequire(import.meta.url)('element-plus')
const account = {
  userId: 'me', username: 'Reviewer', role: 'reviewer', profile: {}, isAdmin: false,
  isCurrentLogin: () => true, canAccess: () => true,
  setUsername: vi.fn(), setProfile: vi.fn(), setAvatar: vi.fn()
}
let page
const settle = async () => { await flushPromises(); await flushPromises() }
async function open(component) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  page = mount(component, { attachTo: document.body, global: { plugins: [ElementPlus, i18n] } })
  await settle()
  return page.vm
}
beforeEach(() => {
  vi.stubGlobal('fetch', vi.fn(async () => ({
    ok: true, json: async () => ({ code: 0, hasUsers: true, registerEnabled: true })
  })))
  const replies = {
    '/user/profile/get': { id: 'me', username: 'Reviewer', role: 'reviewer', status: 'enable' },
    '/user/list': { list: [], total: 0 },
    '/role/list': { list: [{ name: 'user', displayName: '用户', id: 'r', revision: 'initial' }] },
    '/role/menus/options': { menuPaths: ['/dashboard'] },
    '/organization/list': { list: [], total: 0 },
    '/notify/providers': { list: [{ id: 'local', name: 'Local', configFields: [] }] },
    '/notify/config/list': { list: [] }
  }
  request.post.mockReset().mockImplementation(async path => {
    if (!replies[path]) throw new Error('Unexpected request: ' + path)
    return { code: 0, ...replies[path] }
  })
})
afterEach(() => {
  page?.unmount()
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

test('键盘在登录和注册间切换后，可直接填写新表单', async () => {
  await open(Login)
  for (const action of ['注册', '登录']) {
    const toggle = page.get('.toggle-link')
    toggle.element.focus()
    await toggle.trigger('click')
    await settle()
    expect(document.activeElement === page.get('input[name=username]').element, action).toBe(true)
  }
})

test.each(['登录', '注册'])('%s空表单提交后可从第一个错误字段继续填写', async action => {
  await open(Login)
  if (action === '注册') {
    await page.get('.toggle-link').trigger('click')
    await settle()
  }
  page.get('.login-btn').element.focus()
  await page.get('.login-form').trigger('submit')
  await settle()
  const username = page.get('input[name=username]').element
  expect(username.closest('.is-error')).toBeTruthy()
  expect(document.activeElement === username).toBe(true)
  expect(request.post).not.toHaveBeenCalled()
})

test('资料保存校验后，焦点回到首个错误字段且不发请求', async () => {
  await open(Profile)
  const email = page.findAll('.profile-form input.el-input__inner')[1]
  await email.setValue('invalid')
  const save = page.get('.profile-form .el-button--primary')
  save.element.focus()
  await save.trigger('click')
  await settle()
  expect(email.element.closest('.is-error')).toBeTruthy()
  expect(document.activeElement === email.element).toBe(true)
  expect(request.post).toHaveBeenCalledTimes(1)
})

test('编辑资料后切换页签，旧校验结束时不抢占新页签的焦点', async () => {
  const vm = await open(Profile)
  const pending = Promise.withResolvers()
  const form = vm.profileFormRef
  const email = page.findAll('.profile-form input.el-input__inner')[1]
  await email.setValue('invalid')
  await form.validate().catch(() => false)
  expect(email.element.closest('.is-error')).toBeTruthy()
  vi.spyOn(form, 'validate').mockReturnValueOnce(pending.promise)
  const save = vm.handleSaveProfile()
  vm.activeTab = 'password'
  await settle()
  const tab = page.get('#tab-password').element
  tab.focus()
  pending.resolve(false)
  await save
  await settle()
  expect(document.activeElement === tab).toBe(true)
  expect(request.post).toHaveBeenCalledTimes(1)
})

test.each([
  ['用户', UserManagement, 'showUserDialog'],
  ['角色', RoleManagement, 'showRoleDialog'],
  ['组织', OrganizationManagement, 'showOrgDialog'],
  ['通知', NotifyConfig, 'showNotifyDrawer']
])('%s抽屉点击确认后聚焦首个错误，保留当前表单', async (_, component, show) => {
  const vm = await open(component)
  await vm[show]()
  await settle()
  const save = document.querySelector('.app-drawer .el-drawer__footer .el-button--primary')
  const calls = request.post.mock.calls.length
  save.focus()
  save.click()
  await settle()
  const error = document.querySelector('.app-drawer .el-form-item.is-error')
  expect(error).toBeTruthy()
  expect(error.contains(document.activeElement)).toBe(true)
  expect(request.post).toHaveBeenCalledTimes(calls)
})

test('关闭再打开通知抽屉不会显示上次放弃填写时的错误', async () => {
  const vm = await open(NotifyConfig)
  vm.showNotifyDrawer()
  await settle()
  await vm.handleNotifySubmit()
  await settle()
  expect(document.querySelector('.app-drawer .is-error')).toBeTruthy()
  vm.closeEditor()
  await settle()
  vm.showNotifyDrawer()
  await settle()
  expect(document.querySelector('.app-drawer .is-error') === null).toBe(true)
})

test('组织表单拦截原生提交，按回车不会跳转或丢失未保存内容', async () => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog()
  await settle()
  const form = document.querySelector('.app-drawer form')
  const submit = new Event('submit', { bubbles: true, cancelable: true })
  form.dispatchEvent(submit)
  await settle()
  expect(submit.defaultPrevented).toBe(true)
  expect(vm.orgDialogVisible).toBe(true)
  expect(request.post).toHaveBeenCalledTimes(1)
})

test('组织名称重名后，恢复可编辑状态再聚焦名称并保留说明', async () => {
  const vm = await open(OrganizationManagement)
  await vm.showOrgDialog()
  vm.orgForm.name = '示例组织'
  vm.orgForm.description = '本次编辑'
  await settle()
  request.post.mockResolvedValueOnce({ code: 409, msg: '该组织名称已存在，请使用其他名称' })
  await vm.handleOrgSubmit()
  await settle()
  const name = document.querySelector('.app-drawer .el-form-item.is-error input')
  expect(name?.disabled).toBe(false)
  expect(document.activeElement === name).toBe(true)
  expect(vm.orgForm.description).toBe('本次编辑')
  expect(request.post.mock.calls.map(([url]) => url)).toEqual(['/organization/list', '/organization/save'])
})
