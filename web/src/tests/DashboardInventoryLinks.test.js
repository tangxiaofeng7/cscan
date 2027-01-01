import { afterEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import Dashboard from '@/views/Dashboard.vue'
import GlobalAttackSurfaceView from '@/components/asset/GlobalAttackSurfaceView.vue'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import { getAssetStat } from '@/api/asset'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/api/asset', () => ({ getAssetStat: vi.fn() }))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ canAccess: () => true }) }))
vi.mock('@/components/dashboard/DashboardChart.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/dashboard/useDashboardStory', () => ({
  useDashboardStory: () => ({ chapters: ['overviewTitle'], active: 0, observeSections: vi.fn() })
}))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))
vi.mock('@/components/asset/AttackSurfaceInventory.vue', () => ({ default: {
  props: ['modelValue', 'metricFilters'], template: '<div class="active-list">{{ modelValue }}</div>'
} }))
vi.mock('@/components/asset/TargetSettingsDrawer.vue', () => ({ default: {} }))

const path = '/asset-management/space-search'
const counts = { assetTotal: 565, domainCount: 365, ipCount: 82, assetNew: 199, portCount: 10 }
const metrics = [['exposure.subdomains', 365], ['exposure.ips', 82], ['exposure.ports', 10]]
  .map(([key, value]) => ({ key, value, label: key, applicable: true, drilldown: { tab: 'service', filters: {} } }))
let root, router

async function open(locale) {
  request.post.mockResolvedValue({ code: 0, ...counts, taskTotal: 0, workerOnline: 1, vulnOpen: 0 })
  getAssetStat.mockResolvedValue({ code: 0, data: { metrics } })
  router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/dashboard', component: Dashboard }, { path, component: GlobalAttackSurfaceView }
  ] })
  await router.push('/dashboard?query=fixture-private')
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  root = mount(RouterView, { global: { plugins: [router, i18n, ElementPlus], stubs: {
    SystemResources: true, SeverityRing: true, WelcomePanel: true, VersionStatus: true,
    CountValue: { props: ['to'], template: '<span>{{ to }}</span>' }
  } } })
  await flushPromises()
}
afterEach(() => { root?.unmount() })

test.each([
  ['资产记录', '.metric.assets', 565, {}],
  ['域名', '.asset-grid', 365, { metric: 'exposure.subdomains' }],
  ['唯一 IP', '.asset-grid', 82, { metric: 'exposure.ips' }],
  ['端口种类', '.asset-grid', 10, { metric: 'exposure.ports' }],
  ['端口概览', '.flow-container', 10, { metric: 'exposure.ports' }],
  ['近 24 小时新增', '.asset-grid', 199, { summary: 'new24h' }]
])('工作台资产统计跳转保持对应范围 %s', async (_, selector, count, extra) => {
  await open('zh-CN')
  const push = vi.spyOn(router, 'push')
  const entry = root.findAll(selector + ' button').find(button => button.text().includes(String(count)))
  expect(entry).toBeDefined()
  await entry.trigger('click')
  await flushPromises()
  expect(push).toHaveBeenCalledWith({ path, query: { view: 'global', tab: 'service', ...extra } })
  expect(router.currentRoute.value.path).toBe(path)
  expect(router.currentRoute.value.query).toEqual({ view: 'global', tab: 'service', ...extra })
  expect(root.get('.active-list').text()).toBe('service')
  if (extra.metric) {
    expect(root.get('.metric-bubble[aria-pressed="true"] strong').text()).toBe(String(count))
    expect(root.text()).toContain('列表按服务逐行展示')
  }
  if (extra.summary) expect(root.text()).toContain(zh.dashboard.newAssetScope)
})

test.each([['zh-CN', zh], ['en-US', en]])('工作台资产统计明确说明去重和首次发现口径 %s', async (locale, messages) => {
  await open(locale)
  const panel = root.get('.asset-grid').element.parentElement
  expect(panel.textContent).toContain(messages.dashboard.inventoryCountHint)
  expect(panel.textContent).toContain(messages.dashboard.newAssetScope)
  await router.push(path + '?view=global&tab=service&summary=new24h')
  await flushPromises()
  expect(root.text()).toContain(messages.dashboard.newAssetScope)
  expect(root.getComponent(GlobalAttackSurfaceView).vm.metricFilters).toEqual({})
  await router.push(path + '?view=global&tab=service')
  await flushPromises()
  expect(root.text()).not.toContain(messages.dashboard.newAssetScope)
  router.back()
  await flushPromises()
  expect(root.text()).toContain(messages.dashboard.newAssetScope)
})
