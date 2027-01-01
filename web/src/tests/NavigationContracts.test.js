import { afterEach, expect, test, vi } from 'vitest'
import { h } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus from 'element-plus'
import { i18n } from '@/i18n'
import request from '@/api/request'
import appRouter, { lazyLoad } from '@/router'
import { buildMenu } from '@/config/menu'
import Dashboard from '@/views/Dashboard.vue'
import Layout from '@/layouts/MainLayout.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('echarts', () => ({
  init: () => ({ setOption() {}, dispose() {}, resize() {} }),
  graphic: { LinearGradient: class {} }
}))

let page
afterEach(() => {
  page?.unmount()
  page = undefined
  sessionStorage.clear()
  request.post.mockReset()
  vi.unstubAllGlobals()
})

test('布局分包先加载成功时保留重试限制，完整导航成功后释放', async () => {
  setActivePinia(createPinia())
  const reload = vi.spyOn(window.location, 'reload').mockImplementation(() => {})
  const path = '/fixture-missing'
  const key = 'cscan:chunk-reload:' + path
  const missing = lazyLoad(async () => { throw new Error('Failed to fetch dynamically imported module') })
  const register = component => appRouter.addRoute({ path, component, meta: { requiresAuth: false } })
  let remove = register(missing)
  try {
    await appRouter.push(path)
    expect(reload).toHaveBeenCalledOnce()
    const [layout] = appRouter.resolve('/profile').matched
    await layout.components.default()
    expect(sessionStorage.getItem(key)).toBe('1')
    await appRouter.push(path + '?retry=1')
    expect(reload).toHaveBeenCalledOnce()
    remove()
    remove = register({ render: () => null })
    await appRouter.push(path + '?retry=2')
    expect(sessionStorage.getItem(key)).toBeNull()
  } finally {
    remove()
    reload.mockRestore()
  }
})

test('所有菜单均指向可加载的注册路由', () => {
  const items = buildMenu(key => key).flatMap(group => group.items || (group.type === 'item' ? [group] : []))
  expect(items.length).toBeGreaterThan(0)
  for (const { index, adminOnly } of items) {
    const route = appRouter.resolve(index)
    expect(route.name, index).not.toBe('NotFound')
    expect(route.matched.at(-1).components.default, index).toBeDefined()
    expect(route.meta.requiresAuth, index).toBe(true)
    expect(Boolean(route.meta.roles), index).toBe(Boolean(adminOnly))
  }
})

test('工作台读取汇总接口，风险卡片跳到已注册页面并保留筛选', async () => {
  const router = createRouter({ history: createMemoryHistory(), routes: appRouter.options.routes })
  const push = vi.spyOn(router, 'push').mockResolvedValue(undefined)
  const revision = 'a'.repeat(40)
  const run = { conclusion: 'success', event: 'push', head_branch: 'main', head_sha: revision }
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(Response.json({ workflow_runs: [run] }))
    .mockRejectedValueOnce(new Error('offline'))
    .mockResolvedValueOnce(new Response('9.9')))
  request.post.mockResolvedValue({ code: 0, siteCount: 115, assetTotal: 115, taskTotal: 1, vulnOpen: 2, workerOnline: 1 })
  page = mount(Dashboard, { global: {
    plugins: [createPinia(), i18n, ElementPlus, router],
    stubs: { SystemResources: true, DashboardChart: true }
  } })
  await flushPromises()
  expect(request.post).toHaveBeenCalledExactlyOnceWith('/dashboard/summary', {})
  expect(page.find('.asset-grid .count-value[aria-label="115"]').exists()).toBe(true)
  expect(fetch).not.toHaveBeenCalled()
  await page.get('.check-version').trigger('click')
  await flushPromises()
  expect(fetch).toHaveBeenCalledTimes(3)
  expect(fetch.mock.calls[1][0]).not.toBe(fetch.mock.calls[2][0])
  for (const [url] of fetch.mock.calls.slice(1)) expect(url).toContain('/' + revision + '/VERSION')
  expect(page.get('.version-bar a').text()).toBe('9.9')
  await page.get('.metric.risk .face').trigger('click')
  const route = router.resolve(push.mock.lastCall[0])
  expect(route.name).toBe('AssetSpaceSearch')
  expect(route.query).toMatchObject({ view: 'global', tab: 'vuln' })
})

test('只改变查询参数和锚点时保留页面草稿', async () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', redirect: '/draft' }, { path: '/draft', meta: { title: 'menu.Profile' }, component: { render: () => h('input', { id: 'draft' }) } }]
  })
  request.post.mockResolvedValue({ code: 0, completed: true })
  await router.push('/draft')
  page = mount(Layout, {
    global: {
      plugins: [createPinia(), i18n, ElementPlus, router],
      stubs: { teleport: true, ElMenu: true, ElDropdown: true, ThemeSwitcher: true, LanguageSwitcher: true, OnboardingGuide: true }
    }
  })
  await page.get('#draft').setValue('unsaved')
  await router.push('/draft?page=2#here')
  await flushPromises()
  expect(page.get('#draft').element.value).toBe('unsaved')
})
