import { afterEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createRequire } from 'node:module'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { feedback } from '@/utils/feedback'
import request from '@/api/request'
import zh from '@/i18n/locales/zh-CN.json'
import { useUserStore } from '@/stores/user'
import Login from '@/views/Login.vue'

const ElementPlus = createRequire(import.meta.url)('element-plus')
const redirect = vi.hoisted(() => vi.fn())
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('vue-router', () => ({ useRouter: () => ({ replace: redirect }) }))

let page
afterEach(() => {
  page?.unmount()
  localStorage.clear()
  sessionStorage.clear()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  vi.clearAllMocks()
})

test.each(['token', 'userId', 'username', 'role'])('登录成功回执缺少有效的 %s 时只提示一次失败且不建立会话', async field => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue({
    ok: true, json: async () => ({ code: 0, hasUsers: true, registerEnabled: false })
  }))
  for (const method of ['error', 'success', 'warning']) vi.spyOn(feedback, method).mockImplementation(() => {})
  const pinia = createPinia()
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  page = mount(Login, { global: { plugins: [pinia, i18n, ElementPlus] } })
  await flushPromises()
  const receipt = { code: 0, token: 'fixture', userId: 'user', username: 'sample', role: 'user' }
  if (field === 'username') receipt.username = '   '
  else delete receipt[field]
  request.post.mockResolvedValueOnce(receipt)
  await page.get('input[name=username]').setValue('sample')
  await page.get('input[name=password]').setValue('Example1234')
  await page.get('form').trigger('submit')
  await flushPromises()
  expect(request.post).toHaveBeenCalledExactlyOnceWith('/login', { username: 'sample', password: 'Example1234' })
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.auth.loginFailed)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.warning).not.toHaveBeenCalled()
  expect(redirect).not.toHaveBeenCalled()
  expect(useUserStore(pinia).isLoggedIn).toBe(false)
  for (const key of ['token', 'userId', 'username', 'role']) expect(localStorage.getItem(key)).toBeNull()
  expect(page.get('input[name=password]').element.value).toBe('')
  expect(page.get('.login-btn').element.disabled).toBe(false)
})
