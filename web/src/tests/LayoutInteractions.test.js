import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import MainLayout from '@/layouts/MainLayout.vue'
import { useAppearanceStore } from '@/stores/appearance'
import zh from '@/i18n/locales/zh-CN.json'

vi.mock('@/stores/user', () => ({
  useUserStore: () => ({ userId: 'sample', username: 'Taylor', isAdmin: true, canAccess: () => true, refreshProfile: vi.fn() })
}))
vi.mock('@/stores/branding', () => ({ useBrandingStore: () => ({ displayTitle: 'Example', logoSrc: '/logo.svg' }) }))
vi.mock('@/api/auth', () => ({
  getOnboardingStatus: async () => ({ code: 0, done: true, guideAvailable: true }),
  completeOnboarding: vi.fn()
}))
vi.mock('@/api/task', () => ({ quickCreateTask: vi.fn() }))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

let wrapper, router, delayed, loadPage
const noDataPage = { template: '<p />' }
beforeEach(async () => {
  localStorage.setItem('cscan:tabs:sample', JSON.stringify(['/profile', '/settings-branding']))
  delayed = Promise.withResolvers()
  loadPage = vi.fn(() => delayed.promise)
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', redirect: '/profile' },
      { path: '/profile', component: noDataPage, meta: { title: 'menu.Profile' } },
      { path: '/settings-branding', component: loadPage, meta: { title: 'menu.brandingConfig' } }
    ]
  })
  await router.push('/profile')
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  wrapper = mount(MainLayout, {
    attachTo: document.body,
    global: {
      plugins: [router, createPinia(), i18n, ElementPlus],
      stubs: {
        ElMenu: true, ElWatermark: true, ElDropdown: true, MenuSearch: true, BrandWordmark: true,
        LanguageSwitcher: true, ApplicationSettings: true
      }
    }
  })
  await flushPromises()
})
afterEach(() => {
  delayed.resolve(noDataPage)
  wrapper?.unmount()
  vi.useRealTimers()
  localStorage.clear()
  document.body.innerHTML = ''
})

test.each([['Enter', 'Enter'], [' ', 'Space']])('引导按钮不阻止原生 %s 激活，关闭恢复焦点', async (key, code) => {
  const button = wrapper.get('.scan-guide-btn').element
  button.focus()
  const down = new KeyboardEvent('keydown', { key, code, bubbles: true, cancelable: true })
  expect(button.dispatchEvent(down)).toBe(true)
  button.dispatchEvent(new KeyboardEvent('keyup', { key, code, bubbles: true }))
  // happy-dom 不会根据按键触发浏览器的默认按钮点击。
  if (!wrapper.vm.showOnboarding) button.click()
  await flushPromises()
  expect(wrapper.findAll('.og-overlay')).toHaveLength(1)
  await wrapper.get('.og-overlay').trigger('keydown', { key: 'Escape' })
  await flushPromises()
  expect(wrapper.find('.og-overlay').exists()).toBe(false)
  expect(document.activeElement).toBe(button)
})

test('双击关闭后台标签，延迟页面不会导航或重新打开', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const link = wrapper.get('.visit-tab:not(.active) a')
  await link.trigger('click', { detail: 1 })
  vi.advanceTimersByTime(180)
  await link.trigger('click', { detail: 2 })
  await link.trigger('dblclick', { detail: 2 })
  vi.advanceTimersByTime(1000)
  delayed.resolve(noDataPage)
  await flushPromises()
  expect(loadPage).not.toHaveBeenCalled()
  expect(router.currentRoute.value.path).toBe('/profile')
  expect(wrapper.findAll('.visit-tab')).toHaveLength(1)
})

test.each([0, 1])('键盘和鼠标单击标签仍可正常导航，点击次数 %s', async detail => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const link = wrapper.get('.visit-tab:not(.active) a')
  await link.trigger('click', { detail })
  await flushPromises()
  expect(loadPage).toHaveBeenCalledTimes(detail === 0 ? 1 : 0)
  vi.advanceTimersByTime(800)
  delayed.resolve(noDataPage)
  await flushPromises()
  expect(loadPage).toHaveBeenCalledOnce()
  expect(router.currentRoute.value.path).toBe('/settings-branding')
})

test('表格后的返回按钮将焦点和滚动位置一起带回内容开头，不触发导航', async () => {
  const main = wrapper.get('main')
  const workspace = wrapper.get('.workspace')
  const jump = wrapper.get('.back-to-content')
  const scrollMain = vi.spyOn(main.element, 'scrollTo')
  const scrollWorkspace = vi.spyOn(workspace.element, 'scrollTo')
  expect(main.attributes('tabindex')).toBe('-1')
  expect(main.attributes('aria-label')).toBe(wrapper.vm.fullPageTitle)
  expect(main.element.nextElementSibling).toBe(jump.element)
  expect(jump.attributes('type')).toBe('button')
  expect(jump.text()).toBe(zh.common.backToContent)
  jump.element.focus()
  await jump.trigger('click')
  expect(document.activeElement).toBe(main.element)
  expect(scrollMain).toHaveBeenCalledWith(0, 0)
  expect(scrollWorkspace).toHaveBeenCalledWith(0, 0)
  expect(router.currentRoute.value.path).toBe('/profile')
})

test('窄屏优先显示当前页，聚焦面包屑可读完整路径', async () => {
  wrapper.vm.mobile = true
  await flushPromises()
  const crumb = wrapper.get('.breadcrumb .page-crumb')
  expect(wrapper.get('.breadcrumb').attributes('role')).toBe('list')
  expect(crumb.attributes('role')).toBe('listitem')
  expect(crumb.attributes('tabindex')).toBe('0')
  expect(crumb.attributes('aria-current')).toBe('page')
  expect(crumb.text()).toBe(wrapper.vm.pageTitle)
  expect(crumb.attributes('aria-label')).toBe([wrapper.vm.current?.parent, wrapper.vm.pageTitle].filter(Boolean).join(' / '))
  crumb.element.focus()
  expect(document.activeElement).toBe(crumb.element)
})

test.each(['side-inset', 'top', 'rail'])('设置入口占据顶栏位置，隐藏顶栏时从 %s 导航区打开设置', async navMode => {
  expect(wrapper.find('.workspace-header .tools .app-settings-btn').exists()).toBe(true)
  expect(document.querySelector('body > .app-settings-btn')).toBeNull()
  Object.assign(useAppearanceStore().options, { navMode, tabs: false, toolbar: false, showCollapse: false })
  await flushPromises()
  expect(wrapper.vm.showHeader).toBe(false)
  await wrapper.get('#desktop-settings .app-settings-btn').trigger('click')
  await flushPromises()
  expect(wrapper.get('.app-settings-btn').attributes('aria-expanded')).toBe('true')
})
