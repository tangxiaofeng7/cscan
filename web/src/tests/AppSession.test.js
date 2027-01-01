import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { nextTick, reactive } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus, { ElConfigProvider, ElMessageBox, ElNotification } from 'element-plus'
import App from '@/App.vue'
import LanguageSwitcher from '@/components/LanguageSwitcher.vue'
import { syncRoleMenus } from '@/api/auth'
import { i18n, setLocale } from '@/i18n'
import { useUserStore } from '@/stores/user'
import { announcement, banner, feedback, toasts } from '@/utils/feedback'
import { sessionCache } from '@/utils/sessionPrivacy'

const route = reactive({})
const router = { replace: vi.fn() }
const theme = reactive({ preview: false })
vi.mock('vue-router', () => ({ useRouter: () => router, useRoute: () => route }))
vi.mock('@/router', () => import('@/router/routeAccess'))
vi.mock('@/stores/theme', () => ({ useThemeStore: () => theme }))
vi.mock('@/api/auth', () => ({ login: vi.fn(), getUserProfile: vi.fn(), syncRoleMenus: vi.fn() }))

const menus = { code: 0, allPaths: ['/dashboard', '/report'], menuPaths: ['/dashboard', '/report'] }
let view, pinia, user

function render() {
  view = mount(App, {
    global: {
      plugins: [pinia, i18n, ElementPlus],
      stubs: { RouterView: { components: { LanguageSwitcher }, template: '<main>私有资料<LanguageSwitcher /></main>' } }
    }
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.spyOn(ElMessageBox, 'close')
  vi.spyOn(ElNotification, 'closeAll')
  localStorage.clear()
  setLocale('zh-CN')
  for (const [key, value] of Object.entries({ token: 'first', userId: '1', role: 'user', 'cscan:login-session': 'A' })) {
    localStorage.setItem(key, value)
  }
  pinia = createPinia()
  setActivePinia(pinia)
  user = useUserStore()
  user.setManagedPaths(menus.allPaths)
  user.setMenuPaths(menus.menuPaths)
  syncRoleMenus.mockResolvedValue(menus)
  Object.assign(route, { path: '/dashboard', name: 'Dashboard', matched: [], query: {}, meta: {}, hash: '' })
  theme.preview = false
})

afterEach(() => {
  view?.unmount()
  view = null
  localStorage.clear()
  sessionStorage.clear()
  document.documentElement.removeAttribute('lang')
})

test.each(['storage', 'pageshow', 'focus'])('%s 发现登录批次变化，销毁旧页面和提示且保留新会话', async event => {
  render()
  user.setProfile({ email: 'old@example.invalid' })
  const cache = sessionCache('draft')
  cache.set('draft')
  feedback.success('旧提示')
  feedback.banner('旧横幅')
  expect(view.get('main').text()).toContain('私有资料')
  expect(cache.get()).toBe('draft')
  // Re-login can return the same token for the same account.
  localStorage.setItem('cscan:login-session', 'B')
  window.dispatchEvent(new Event(event))
  expect(toasts.value).toEqual([])
  expect(banner.value).toBeNull()
  expect(announcement.value).toBeNull()
  await nextTick()
  expect(view.find('main').exists()).toBe(false)
  expect(view.get('.session-changed[role=alert] a').attributes('href')).toBe('/dashboard')
  expect(user.profile.email).toBe('')
  expect(user.token).toBe('')
  expect(localStorage.getItem('token')).toBe('first')
  expect(localStorage.getItem('cscan:login-session')).toBe('B')
  expect(sessionStorage.length).toBe(0)
  expect(ElMessageBox.close).toHaveBeenCalled()
  expect(ElNotification.closeAll).toHaveBeenCalled()
  window.dispatchEvent(new Event('focus'))
  expect(syncRoleMenus).not.toHaveBeenCalled()
})

test('失去页面授权立即移除内容，未离开路由也不能继续查看', async () => {
  render()
  feedback.info('旧结果')
  syncRoleMenus.mockResolvedValueOnce({ ...menus, menuPaths: ['/report'] })
  window.dispatchEvent(new Event('focus'))
  await flushPromises()
  expect(toasts.value).toEqual([])
  expect(ElMessageBox.close).toHaveBeenCalled()
  expect(view.find('main').exists()).toBe(false)
  expect(view.get('.access-lost').text()).toContain('权限已变化')
  expect(view.get('.access-lost a').attributes('href')).toBe('/profile')
  expect(view.find('button').exists()).toBe(false)
  expect(router.replace).not.toHaveBeenCalled()
  user.logout()
  await nextTick()
  expect(view.get('.access-lost a').attributes('href')).toBe('/login')
  expect(view.get('.access-lost').text()).toContain('登录已过期')
})

test('权限核验暂时不可用时只响应 Alt+R，点击和窗口聚焦共享同一重试', async () => {
  render()
  syncRoleMenus.mockRejectedValueOnce(new Error('offline'))
  route.path = '/report'
  await flushPromises()
  expect(view.get('.access-lost').text()).toContain('暂时无法核对')
  const pending = Promise.withResolvers()
  syncRoleMenus.mockReturnValueOnce(pending.promise)
  const key = options => window.dispatchEvent(new KeyboardEvent('keydown', { key: 'R', cancelable: true, ...options }))
  expect(key({})).toBe(true)
  expect(key({ altKey: true, ctrlKey: true })).toBe(true)
  expect(key({ altKey: true, metaKey: true })).toBe(true)
  expect(key({ altKey: true, key: 'x' })).toBe(true)
  expect(syncRoleMenus).toHaveBeenCalledTimes(1)
  expect(key({ altKey: true })).toBe(false)
  await view.get('.access-lost button').trigger('click')
  window.dispatchEvent(new Event('focus'))
  expect(syncRoleMenus).toHaveBeenCalledTimes(2)
  pending.resolve(menus)
  await flushPromises()
  expect(view.get('main').text()).toContain('私有资料')
  expect(key({ altKey: true })).toBe(true)
})

test('已退出的标签显示登录页，其他标签登录后停止使用旧表单', async () => {
  user.logout()
  Object.assign(route, { path: '/login', name: 'Login', meta: { requiresAuth: false } })
  render()
  expect(view.find('main').exists()).toBe(true)
  window.dispatchEvent(new Event('focus'))
  expect(syncRoleMenus).not.toHaveBeenCalled()
  localStorage.setItem('token', 'other')
  window.dispatchEvent(new Event('storage'))
  await nextTick()
  expect(view.find('main').exists()).toBe(false)
  expect(view.get('.session-changed').text()).toContain('登录状态已变化')
  expect(localStorage.getItem('token')).toBe('other')
})

test('卸载时解除窗口监听，后续事件不更改用户状态', () => {
  render()
  view.unmount()
  view = null
  window.dispatchEvent(new Event('focus'))
  localStorage.removeItem('token')
  window.dispatchEvent(new Event('storage'))
  window.dispatchEvent(new Event('pageshow'))
  expect(syncRoleMenus).not.toHaveBeenCalled()
  expect(user.token).toBe('first')
})

test('退出主题预览只移除预览参数且保留原锚点', async () => {
  theme.preview = true
  Object.assign(route, { query: { preview: 'fantastic', page: '2' }, hash: '#items' })
  render()
  theme.preview = false
  await nextTick()
  expect(router.replace).toHaveBeenCalledWith({ query: { page: '2' }, hash: '#items' })
  expect(route.query.preview).toBe('fantastic')
})

test('语言切换同步菜单、页面语言与组件库，不接受未知语言', async () => {
  render()
  const picker = view.getComponent(LanguageSwitcher)
  const dropdown = picker.getComponent({ name: 'ElDropdown' })
  const language = () => view.getComponent(ElConfigProvider).props('locale').name
  expect(language()).toBe('zh-cn')
  expect(picker.get('button').attributes('title')).toBe('简体中文')
  dropdown.vm.$emit('command', 'en-US')
  await nextTick()
  expect(picker.get('button').attributes('title')).toBe('English')
  expect(document.documentElement.lang).toBe('en-US')
  expect(language()).toBe('en')
  dropdown.vm.$emit('command', 'unknown')
  await nextTick()
  expect(localStorage.getItem('locale')).toBe('en-US')
  dropdown.vm.$emit('command', 'zh-CN')
  await nextTick()
  expect(language()).toBe('zh-cn')
  expect(localStorage.getItem('locale')).toBeNull()
})
