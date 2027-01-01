import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { nextTick } from 'vue'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { i18n } from '@/i18n'
import MainLayout from '@/layouts/MainLayout.vue'

vi.mock('@/stores/user', () => ({
  useUserStore: () => ({ userId: 'example', username: 'Example', canAccess: () => true, isAdmin: true, refreshProfile: vi.fn() })
}))
vi.mock('@/stores/branding', () => ({ useBrandingStore: () => ({ displayTitle: 'Example', logoSrc: '/logo.svg' }) }))
vi.mock('@/api/auth', () => ({ getOnboardingStatus: async () => ({ code: 0, done: true }) }))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

let wrapper, router
beforeEach(async () => {
  const paths = ['/profile', '/settings-branding', '/user']
  localStorage.setItem('cscan:tabs:example', JSON.stringify(paths))
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', redirect: '/profile' },
      ...paths.map(path => ({ path, meta: { title: 'menu.Profile' }, component: { render: () => null } }))
    ]
  })
  await router.push('/profile')
  wrapper = mount(MainLayout, {
    attachTo: document.body,
    global: {
      plugins: [router, createPinia(), i18n, ElementPlus],
      stubs: {
        ElMenu: true, ElDropdown: true, ThemeSwitcher: true, LanguageSwitcher: true, BrandWordmark: true,
        ElDialog: { template: '<div><slot /></div>' }
      }
    }
  })
  await flushPromises()
})

afterEach(() => {
  wrapper?.unmount()
  localStorage.clear()
  document.body.innerHTML = ''
})

test('输入法选词的方向键与回车不会改动当前菜单选项或阻止合成', async () => {
  const input = wrapper.get('.menu-search-dialog input').element
  const selected = () => wrapper.get('.search-results .selected').element
  const first = selected()
  for (const key of ['ArrowDown', 'ArrowUp', 'Enter']) {
    const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, isComposing: true })
    expect(input.dispatchEvent(event)).toBe(true)
    await nextTick()
    expect(selected()).toBe(first)
  }
  expect(router.currentRoute.value.path).toBe('/profile')
})

test('方向键移动选择后 Tab 聚焦其他结果，只突出实际焦点项', async () => {
  const input = wrapper.get('.menu-search-dialog input')
  const buttons = wrapper.findAll('.search-results button')
  await input.trigger('keydown', { key: 'ArrowDown' })
  expect(buttons[1].classes()).toContain('selected')
  buttons[0].element.focus()
  await nextTick()
  expect(wrapper.get('.search-results .selected').element).toBe(document.activeElement)
})

test.each(['.active', ':not(.active)'])('键盘关闭 %s 标签后将焦点留在当前标签链接', async selector => {
  const close = wrapper.get('.visit-tab' + selector + ' button')
  close.element.focus()
  await close.trigger('click')
  await flushPromises()
  expect(wrapper.findAll('.visit-tab')).toHaveLength(2)
  expect(document.activeElement).toBe(wrapper.get('.visit-tab.active a').element)
})

test('关闭标签期间已将焦点移到其他控件时不打断', async () => {
  const close = wrapper.get('.visit-tab.active button')
  close.element.focus()
  const elsewhere = wrapper.get('.menu-toggle').element
  router.beforeEach(() => { elsewhere.focus() })
  await close.trigger('click')
  await flushPromises()
  expect(wrapper.findAll('.visit-tab')).toHaveLength(2)
  expect(document.activeElement).toBe(elsewhere)
})
