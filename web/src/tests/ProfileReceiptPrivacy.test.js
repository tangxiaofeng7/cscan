import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import request from '@/api/request'
import zh from '@/i18n/locales/zh-CN.json'
import { useUserStore } from '@/stores/user'
import { feedback } from '@/utils/feedback'
import Profile from '@/views/Profile.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
const navigate = vi.hoisted(() => vi.fn())
vi.mock('vue-router', () => ({ useRouter: () => ({ push: navigate }) }))

const receipts = [
  ['空值', { code: 0, data: null, msg: 'private-detail' }, false],
  ['空对象', { code: 0, data: {}, msg: 'private-detail' }, false],
  ['仅诊断信息', { code: 0, data: { msg: 'private-detail' } }, false],
  ['直接成功', { code: 0 }, true],
  ['嵌套成功', { code: 0, data: { code: 0 } }, true]
]
let page, user

beforeEach(async () => {
  navigate.mockClear()
  Object.assign(localStorage, { token: 'fixture', userId: 'u', role: 'user', username: 'alice' })
  const pinia = createPinia()
  user = useUserStore(pinia)
  for (const method of ['success', 'error', 'announce']) vi.spyOn(feedback, method).mockImplementation(() => {})
  request.post.mockReset().mockImplementation(async path => {
    if (path === '/user/profile/get') return { code: 0, id: 'u', role: 'user', username: 'alice', status: 'enable' }
    if (path === '/user/token/list') return { code: 0, list: [{ id: 'row', status: 'enable' }] }
    if (path === '/user/token/scopes') return { code: 0, list: [] }
    throw new Error('Unexpected fixture request')
  })
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  page = shallowMount(Profile, { global: { plugins: [pinia, i18n, ElementPlus] } })
  await flushPromises()
})

afterEach(() => {
  page?.unmount()
  localStorage.clear()
})

test.each(receipts)('本人改密仅在明确成功后退出登录，回执为%s', async (_, receipt, ok) => {
  const vm = page.vm
  vm.activeTab = 'password'
  vm.pwdFormRef = { validate: async () => true }
  request.post.mockResolvedValueOnce(receipt)
  await vm.handleChangePassword()
  expect(request.post.mock.lastCall[0]).toBe('/user/password/change')
  expect(vm.pwdSaving).toBe(false)
  expect(user.isLoggedIn).toBe(!ok)
  expect(localStorage.getItem('token')).toBe(ok ? null : 'fixture')
  expect(navigate.mock.calls).toEqual(ok ? [['/login']] : [])
  expect(feedback.success.mock.calls).toEqual(ok ? [[zh.profile.passwordChanged]] : [])
  expect(feedback.error.mock.calls).toEqual(ok ? [] : [[zh.user.passwordResetFailed]])
})

test.each(receipts)('个人令牌状态仅在明确成功后更新，回执为%s', async (_, receipt, ok) => {
  const vm = page.vm
  vm.activeTab = 'token'
  await flushPromises()
  const row = vm.tokens[0]
  request.post.mockResolvedValueOnce(receipt)
  await vm.handleToggleStatus(row, false)
  expect(request.post.mock.lastCall[0]).toBe('/user/token/setStatus')
  expect(row._statusLoading).toBe(false)
  expect(row.status).toBe(ok ? 'disable' : 'enable')
  expect(vm.actions.has(row.id)).toBe(ok)
  expect(feedback.announce.mock.calls).toEqual(ok ? [[zh.common.statusUpdateSuccess]] : [])
  expect(feedback.error.mock.calls).toEqual(ok ? [] : [[zh.common.operationFailed, 'token-status-row']])
})
