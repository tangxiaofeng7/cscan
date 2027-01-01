import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, RouterLinkStub, mount, shallowMount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElTooltip } from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import Dashboard from '@/views/Dashboard.vue'
import DashboardChart from '@/components/dashboard/DashboardChart.vue'

const setOption = vi.hoisted(() => vi.fn())
vi.mock('echarts/core', () => ({
  use: vi.fn(),
  init: () => ({ setOption, dispose: vi.fn() }),
  graphic: { LinearGradient: class {} }
}))
vi.mock('vue-router', () => ({ useRouter: () => ({}) }))
vi.mock('@/stores/theme', () => ({ useThemeStore: () => ({}) }))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ canAccess: () => false }) }))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))
vi.mock('@/components/dashboard/useDashboardStory', () => ({
  useDashboardStory: () => ({ chapters: ['overviewTitle'], active: 0, observeSections: vi.fn() })
}))
vi.mock('@/api/request', () => ({ default: { post: async () => ({
  code: 0, assetTotal: 4, workerOnline: 0, taskTotal: 1, vulnOpen: 2,
  asset: { total: 4, newInWindow: 1, growthRate: 25 }, risk: { newInWindow: 2, fixedInWindow: 1, netChange: 1 }
}) } }))

let wrapper
beforeEach(() => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  setOption.mockClear()
})
afterEach(() => {
  wrapper?.unmount()
  vi.unstubAllGlobals()
})

function plugins(locale) {
  return [createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } }), ElementPlus]
}

test.each([
  ['zh-CN', /7.*滚动/, /7.*自然日.*上海/],
  ['en-US', /7.*rolling/i, /7.*calendar.*Shanghai/i]
])('风险滚动统计与资产自然日分别标注时间窗口 %s', async (locale, rolling, calendar) => {
  wrapper = shallowMount(Dashboard, { global: { plugins: plugins(locale), stubs: { RouterLink: RouterLinkStub } } })
  await flushPromises()
  const [risk, asset] = wrapper.findAll('.triplet > article')
  expect(risk.text()).toMatch(rolling)
  expect(asset.text()).toMatch(calendar)
})

test.each(['zh-CN', 'en-US'])('评分说明支持键盘聚焦并列出所有分数上限 %s', async locale => {
  wrapper = shallowMount(Dashboard, { global: { plugins: plugins(locale), stubs: { RouterLink: RouterLinkStub } } })
  await flushPromises()
  const tooltip = wrapper.get('.triplet').findComponent(ElTooltip)
  expect(tooltip.props('trigger')).toEqual(expect.arrayContaining(['hover', 'focus']))
  for (const cap of ['69', '89', '99']) expect(tooltip.props('content')).toContain(cap)
})

test.each([
  ['zh-CN', /新增.*占比/, /新增.*减.*修复/, /增长率|净变化/],
  ['en-US', /added.*%/i, /new minus fixed/i, /growth rate|net change/i]
])('统计项说明新增占比和差额，不推断增长率或净变化 %s', async (locale, share, difference, misleading) => {
  wrapper = shallowMount(Dashboard, { global: { plugins: plugins(locale), stubs: { RouterLink: RouterLinkStub } } })
  await flushPromises()
  const [risk, asset] = wrapper.findAll('.triplet > article')
  expect(asset.text()).toMatch(share)
  expect(risk.text()).toMatch(difference)
  expect(asset.text()).not.toMatch(misleading)
  expect(risk.text()).not.toMatch(misleading)
})

test.each(['severity', 'ports', 'apps', 'services'])('只读图形使用普通光标且保留提示 %s', type => {
  wrapper = mount(DashboardChart, { global: { plugins: plugins('zh-CN') }, props: {
    type, rows: [{ name: 'fixture', count: 1 }]
  } })
  const [options] = setOption.mock.lastCall
  expect(options.tooltip).toBeTruthy()
  expect(options.series).not.toHaveLength(0)
  for (const series of options.series) expect(series.cursor).toBe('default')
})

test.each([['zh-CN', zh.worker, /需要重启/], ['en-US', en.worker, /requires.*restart/i]])(
  '调整并发数的说明不再要求重启 %s', (_, copy, restart) => {
    expect(copy.concurrencyNote.trim()).not.toBe('')
    expect(copy.concurrencyNote).not.toMatch(restart)
  })

test.each([
  ['zh-CN', zh.worker, /不会.*断开/, /环境变量/],
  ['en-US', en.worker, /keeps.*connections open/i, /environment/i]
])('密钥刷新说明区分当前连接与独立配置的环境变量 %s', (_, copy, remains, environment) => {
  expect(copy.refreshKeyConfirmMsg).toMatch(remains)
  expect(copy.refreshKeyConfirmMsg).toMatch(environment)
})
