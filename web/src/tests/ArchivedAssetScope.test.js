import { afterEach, describe, expect, test, vi } from 'vitest'
import { nextTick, reactive } from 'vue'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import InventoryArchiveDialog from '@/components/asset/InventoryArchiveDialog.vue'
import GlobalAttackSurfaceView from '@/components/asset/GlobalAttackSurfaceView.vue'
import MetricCard from '@/components/dashboard/MetricCard.vue'
import { deleteAssetTarget, getAssetStat } from '@/api/asset'

const route = reactive({ query: {} })
const user = reactive({ isAdmin: false, loginRevision: 1, canAccess: () => true })
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({}) }))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('@/api/asset', () => ({ getAssetStat: vi.fn(), deleteAssetTarget: vi.fn() }))
vi.mock('@/components/asset/AttackSurfaceInventory.vue', () => ({ default: {} }))
vi.mock('@/components/asset/TargetSettingsDrawer.vue', () => ({ default: {} }))

let view
afterEach(() => {
  view?.unmount()
  user.isAdmin = false
  vi.clearAllMocks()
  vi.unstubAllGlobals()
})

test.each([true, false])('归档清理按原因区分待补历史与一般冲突，拒绝后需重新预览（预览=%s）', async preview => {
  user.isAdmin = true
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
  const global = { plugins: [i18n, ElementPlus], stubs: { AppDrawer: { template: '<div><slot /></div>' } } }
  view = shallowMount(InventoryArchiveDialog, { global })
  const rows = ['pending', 'unknown', 'legacy', 'failed'].map(name => ({ id: `domain:${name}.invalid`, targetValue: `${name}.invalid` }))
  view.vm.open(rows)
  view.vm.cascade = true
  const results = Object.fromEntries(['asset', 'vul', 'dirscan_result', 'jsfinder'].map(key => [key, { count: 1, state: 'pending' }]))
  const valid = { code: 0, results, sharedCount: 0, previewId: 'a'.repeat(64) }
  if (!preview) {
    for (const _ of rows) deleteAssetTarget.mockResolvedValueOnce(valid)
    await view.vm.run(true)
    expect(view.vm.reviewed).toBe(true)
  }
  const msg = 'private-diagnostic'
  deleteAssetTarget.mockResolvedValueOnce({ code: 409, reason: 'history_pending', msg })
    .mockResolvedValueOnce({ code: 409, reason: 'HISTORY_PENDING', msg })
    .mockResolvedValueOnce({ code: 409, msg })
    .mockResolvedValueOnce({ code: 500, reason: 'history_pending', msg })
  await view.vm.run(preview)
  expect(view.vm.reviewed).toBe(false)
  expect(view.vm.rows.every(row => row.state === 'failed')).toBe(true)
  for (const [locale, pending, conflict] of [
    ['zh-CN', /历史记录.*重新预览/, /记录或清理范围已变化/],
    ['en-US', /asset history.*preview.*again/i, /record or cleanup scope has changed/i],
  ]) {
    i18n.global.locale.value = locale
    await nextTick()
    const messages = view.findAll('.impact section').map(row => row.text())
    expect(messages[0]).toMatch(pending)
    expect(messages[0]).not.toMatch(conflict)
    expect(messages[1]).toMatch(conflict)
    expect(messages[2]).toMatch(conflict)
    expect(messages[3]).not.toMatch(pending)
    expect(view.text()).not.toContain(msg)
    expect(view.text()).not.toContain('HISTORY_PENDING')
  }
  const count = deleteAssetTarget.mock.calls.length
  await view.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledTimes(count)
  for (const _ of rows) deleteAssetTarget.mockResolvedValueOnce(valid)
  view.vm.retry()
  await flushPromises()
  expect(view.vm.reviewed).toBe(true)
  expect(deleteAssetTarget.mock.calls.slice(count).map(([req]) => req.preview)).toEqual(rows.map(() => true))
  expect(view.text()).not.toMatch(/asset history|cleanup scope has changed/i)
})

describe.each([
  ['zh-CN', /全局视图和工作台/, /永久清理需另行勾选/, /已归档目标保留的资产/, /导出按当前条件筛选/],
  ['en-US', /Global View and on the Dashboard/, /Permanent cleanup requires a separate selection/, /assets retained for archived targets/, /filters apply to the service list and its export/],
])('%s 归档资产口径', (locale, counted, cleanup, retained, filters) => {
  function options() {
    const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
    return { plugins: [i18n, ElementPlus] }
  }

  test('归档说明保留与清理的区别，恢复时不显示清理选项', async () => {
    user.isAdmin = true
    const rows = [{ id: 'domain:sample.invalid', targetValue: 'sample.invalid' }]
    const global = { ...options(), stubs: { AppDrawer: { template: '<div><slot /></div>' } } }
    view = shallowMount(InventoryArchiveDialog, { global })
    view.vm.open(rows)
    await nextTick()
    expect(view.get('p').text()).toMatch(counted)
    expect(view.get('p').text()).toMatch(cleanup)
    expect(view.get('.cascade-choice').attributes('modelvalue')).toBe('false')
    view.vm.open(rows, true)
    await nextTick()
    expect(view.get('p').text()).not.toMatch(cleanup)
    expect(view.find('.cascade-choice').exists()).toBe(false)
    expect(deleteAssetTarget).not.toHaveBeenCalled()
  })

  test('全局页解释统计和导出范围，单目标页不显示全局说明', async () => {
    route.query = { view: 'global', tab: 'service' }
    getAssetStat.mockResolvedValue({ code: 0, data: { metrics: [] } })
    view = shallowMount(GlobalAttackSurfaceView, { global: options() })
    await flushPromises()
    expect(view.get('.workbench-header p').text()).toMatch(retained)
    expect(view.get('.workbench-header p').text()).toMatch(filters)
    route.query.targetId = 'sample'
    await flushPromises()
    expect(view.get('.workbench-header').text()).not.toMatch(retained)
  })

  test('工作台资产卡直接显示口径，其他指标不受影响', async () => {
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
    const item = { kind: 'assets', label: 'A', count: 10, note: 'B', detail: 2 }
    view = shallowMount(MetricCard, { props: { item }, global: options() })
    expect(view.get('.face').text()).toMatch(retained)
    expect(view.get('.number').attributes('to')).toBe('10')
    expect(view.get('.detail').attributes('to')).toBe('2')
    await view.setProps({ item: { ...item, kind: 'tasks' } })
    expect(view.text()).not.toMatch(retained)
  })
})
