import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { reactive } from 'vue'
import ElementPlus from 'element-plus'
import en from '@/i18n/locales/en-US.json'
import zh from '@/i18n/locales/zh-CN.json'
import TargetSwitcher from '@/components/asset/TargetSwitcher.vue'
import GlobalAttackSurfaceView from '@/components/asset/GlobalAttackSurfaceView.vue'
import { getAssetStat, getAssetTargetList } from '@/api/asset'

const route = reactive({ query: {} })
const user = reactive({ isAdmin: true, canAccess: () => user.isAdmin })
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace: vi.fn() }) }))
vi.mock('@/api/asset', () => ({ getAssetStat: vi.fn(), getAssetTargetList: vi.fn() }))
vi.mock('@/components/asset/AttackSurfaceInventory.vue', () => ({ default: { template: '<div class="mock-list"/>' } }))
vi.mock('@/components/asset/TargetSettingsDrawer.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))

const sample = { id: 'domain:fixture.invalid', targetValue: 'fixture.invalid' }
const record = { assetAffiliation: '项目组', responsiblePerson: '陈嘉' }
const result = target => ({ code: 0, data: { metrics: [], target } })
let view, i18n
beforeEach(() => {
  vi.resetAllMocks()
  route.query = { view: 'global', targetId: sample.id, tab: 'service' }
  user.isAdmin = true
  i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
})
afterEach(() => {
  view?.unmount()
})
async function show(target) {
  getAssetStat.mockResolvedValueOnce(result(target))
  view = mount(GlobalAttackSurfaceView, { global: { plugins: [i18n, ElementPlus] } })
  await flushPromises()
}

test.each([['全局', null], ['当前目标', sample]])('%s 台账变更后立即重读指标，迟到的旧请求不能覆盖新计数', async (_, target) => {
  if (!target) delete route.query.targetId
  const summary = value => ({
    code: 0, data: { target, metrics: [{ key: 'count', label: 'Records', applicable: true, value }] }
  })
  let finishPrevious
  getAssetStat.mockReturnValueOnce(new Promise(resolve => { finishPrevious = resolve }))
    .mockResolvedValueOnce(summary(0))
  view = mount(GlobalAttackSurfaceView, { global: { plugins: [i18n, ElementPlus] } })
  view.getComponent('.mock-list').vm.$emit('data-changed')
  await flushPromises()
  expect(getAssetStat).toHaveBeenCalledTimes(2)
  expect(getAssetStat).toHaveBeenLastCalledWith(target ? { targetId: target.id } : {})
  expect(view.get('.metric-bubble strong').text()).toBe('0')
  finishPrevious(summary(5))
  await flushPromises()
  expect(view.get('.metric-bubble strong').text()).toBe('0')
})

test('目标切换与缺失状态 · 初次打开与切换只显示名称，切换器单独报告读取失败和无匹配', async () => {
  await show(sample)
  expect(view.get('.target-switcher').text()).toContain(sample.targetValue)
  expect(view.text()).not.toContain(sample.id)
  const selector = view.getComponent(TargetSwitcher)
  getAssetTargetList.mockResolvedValueOnce({ code: 500, list: [] })
  await selector.get('.el-select__wrapper').trigger('click')
  await flushPromises()
  expect(selector.text()).toContain('目标列表加载失败')
  expect(selector.text()).not.toContain(zh.asset.targetView.switcherNoMatch)
  getAssetTargetList.mockResolvedValueOnce({ code: 0, list: [] })
  await selector.get('.switch-error button').trigger('click')
  await flushPromises()
  expect(selector.text()).toContain(zh.asset.targetView.switcherNoMatch)
  expect(selector.find('.switch-error').exists()).toBe(false)
  const next = { id: 'domain:next.invalid', targetValue: 'next.invalid' }
  getAssetStat.mockResolvedValueOnce(result(next))
  route.query.targetId = next.id
  await flushPromises()
  expect(view.get('.target-switcher').text()).toContain(next.targetValue)
  expect(view.text()).not.toContain(next.id)
})

test('目标切换与缺失状态 · 缺失元数据的记录与空记录、加载失败分开提示', async () => {
  await show({ ...sample, missing: true })
  expect(view.text()).toContain('找不到该目标')
  expect(view.find('.metric-list, .registration-summary').exists()).toBe(false)
  expect(view.find('.mock-list').exists()).toBe(false)
  getAssetStat.mockResolvedValueOnce(result(sample))
  await view.vm.fetchStats()
  expect(view.text()).toContain(zh.common.noData)
  expect(view.text()).not.toContain('找不到该目标')
  getAssetStat.mockResolvedValueOnce({ code: 500 })
  await view.vm.fetchStats()
  expect(view.text()).toContain(zh.asset.attackSurface.statsLoadFailed)
})

test('目标切换与缺失状态 · 拒绝其他目标的统计和缺少名称的选项，允许原查询重试', async () => {
  await show({ id: 'domain:other.test', targetValue: 'other.test', memo: 'private' })
  expect(view.text()).not.toContain('private')
  expect(view.text()).toContain(zh.asset.attackSurface.statsLoadFailed)
  const selector = view.getComponent(TargetSwitcher)
  getAssetTargetList.mockResolvedValueOnce({ code: 0, list: [{ id: 'domain:internal.test' }] })
  await selector.vm.searchTargets('fixture')
  expect(selector.text()).toContain('目标列表加载失败')
  expect(selector.vm.options).toEqual([])
  getAssetTargetList.mockResolvedValueOnce({ code: 0, list: [sample] })
  await selector.get('.switch-error button').trigger('click')
  await flushPromises()
  expect(getAssetTargetList).toHaveBeenLastCalledWith(expect.objectContaining({ query: 'fixture', refresh: true }))
  expect(selector.vm.options).toEqual([sample])
})

test.each([
  ['登记资产', null],
  ['登记资产', { assetAffiliation: '', responsiblePerson: '   ' }],
  ['编辑登记', { ...record, responsiblePerson: '' }],
  ['编辑登记', { ...record, assetAffiliation: '' }],
  ['编辑登记', record],
])('管理员可从目标详情打开“%s” %j', async (action, registration) => {
  await show({ ...sample, registration })
  const summary = view.get('.registration-summary')
  const button = summary.get('button')
  expect(button.text()).toBe(action)
  for (const value of Object.values(registration || {})) {
    if (value.trim()) expect(summary.text()).toContain(value)
  }
  await button.trigger('click')
  expect(view.vm.settingsOpen).toBe(true)
})

test('没有编辑权限时仅显示登记摘要', async () => {
  user.isAdmin = false
  await show({ ...sample, registration: record })
  const summary = view.get('.registration-summary')
  expect(summary.text()).toContain(record.assetAffiliation)
  expect(summary.text()).toContain(record.responsiblePerson)
  expect(summary.find('button').exists()).toBe(false)
})
