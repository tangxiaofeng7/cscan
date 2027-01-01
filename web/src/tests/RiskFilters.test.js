import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import GlobalAttackSurfaceView from '@/components/asset/GlobalAttackSurfaceView.vue'
import VulView from '@/components/asset/VulView.vue'
import { riskTargetStore } from '@/components/asset/riskFilters'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ isAdmin: false }) }))
vi.mock('@/api/asset', () => ({ getAssetStat: async () => ({ code: 0, data: { metrics: [] } }) }))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))
vi.mock('@/components/asset/TargetSettingsDrawer.vue', () => ({ default: { render: () => null } }))
vi.mock('@/components/asset/GlobalAssetView.vue', () => ({ default: {} }))

const path = '/asset-management/space-search'
const base = path + '?view=global&tab=vuln'
let root, router
const view = () => root.getComponent(VulView).vm
function expectBlockedTarget() {
  expect(root.get('.risk-target-missing').text()).toContain(zh.asset.attackSurface.riskTargetMissing)
  expect(root.findComponent(VulView).exists()).toBe(false)
  expect(request.post).not.toHaveBeenCalled()
  expect(router.currentRoute.value.query).toHaveProperty('riskRef')
}
beforeEach(() => {
  localStorage.setItem('userId', 'fixture')
  localStorage.setItem('cscan:login-session', 'initial')
  localStorage.setItem('token', 'fixture')
})
async function visit(url = base) {
  root?.unmount()
  request.post.mockReset().mockResolvedValue({ code: 0, total: 1, list: [{ id: 'one' }] })
  router = createRouter({ history: createMemoryHistory(), routes: [{ path, component: GlobalAttackSurfaceView }] })
  await router.push(url)
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  root = mount(RouterView, { global: {
    plugins: [router, i18n, ElementPlus],
    stubs: { ElTable: true, TargetSwitcher: true }
  } })
  await flushPromises()
}
afterEach(() => {
  root?.unmount()
  root = null
  vi.unstubAllGlobals()
  sessionStorage.clear()
  localStorage.clear()
})

test.each([
  ['new', { isNew: true }], ['critical', { severity: 'critical' }], ['high', { severity: 'high' }],
  ['medium', { severity: 'medium' }], ['pending', { verifyPending: true }],
  ['openHigh', { status: 'open', criticalOrHigh: true }],
  ...['open', 'fixed', 'marked_fixed', 'ignored', 'accepted', 'deferred', 'false_positive'].map(value => [value, { status: value }])
])('风险筛选链接恢复列表和统计并可切回全部 %s', async (filter, params) => {
  await visit()
  view().activeFilter = filter
  view().onFilterChange()
  await flushPromises()
  const link = router.currentRoute.value.fullPath
  expect(link).not.toBe(base)
  await visit(link)
  expect(view().activeFilter).toBe(filter)
  for (const api of ['/vul/list', '/vul/stat']) {
    expect(request.post).toHaveBeenCalledWith(api, expect.objectContaining(params))
  }
  await router.push(base)
  await flushPromises()
  expect(view().activeFilter).toBe('all')
  router.back()
  await flushPromises()
  expect(view().activeFilter).toBe(filter)
  view().activeFilter = 'all'
  view().onFilterChange()
  await flushPromises()
  expect(router.currentRoute.value.fullPath).toBe(base)
})

test('风险筛选面板应用后刷新仍保留目标、等级和状态，快捷切换清除冲突项', async () => {
  await visit()
  const filters = { severity: 'medium', status: 'fixed', authority: 'example.test:8080' }
  Object.assign(view().proTableRef.searchForm, filters)
  await root.get('.pro-table-top-toolbar button').trigger('click')
  await root.get('.filter-actions-row button').trigger('click')
  await flushPromises()
  const link = router.currentRoute.value.fullPath
  expect(link).not.toBe(base)
  expect(decodeURIComponent(link)).not.toContain('example.test')
  await visit(link)
  expect(view().proTableRef.searchForm).toMatchObject(filters)
  expect(request.post).toHaveBeenCalledWith('/vul/list', expect.objectContaining(filters))
  view().activeFilter = 'openHigh'
  view().onFilterChange()
  await flushPromises()
  await visit(router.currentRoute.value.fullPath)
  expect(view().proTableRef.searchForm).toEqual({ authority: 'example.test:8080' })
  expect(view().filterParams).toEqual({ status: 'open', criticalOrHigh: true })
  localStorage.setItem('cscan:login-session', 'next')
  await visit(link)
  expectBlockedTarget()
  expect(root.text()).not.toContain(filters.authority)
})

test('切换快捷筛选保留可用的复验状态，重置时清除面板条件和链接', async () => {
  await visit(base + '&riskStatus=marked_fixed&riskReverifyStatus=unreachable')
  const form = view().proTableRef.searchForm
  expect(form).toMatchObject({ status: 'marked_fixed', reverifyStatus: 'unreachable' })
  view().activeFilter = 'pending'
  view().onFilterChange()
  await flushPromises()
  expect(view().vulSearchItems.find(item => item.prop === 'reverifyStatus').options.map(o => o.value))
    .toEqual(['unreachable', 'reachable_untested', 'inconclusive'])
  for (const api of ['/vul/list', '/vul/stat']) {
    expect(request.post).toHaveBeenCalledWith(api, expect.objectContaining({
      verifyPending: true, reverifyStatus: 'unreachable', status: 'marked_fixed'
    }))
  }
  await root.get('.pro-table-top-toolbar button').trigger('click')
  await root.get('.filter-actions-row button:last-child').trigger('click')
  await flushPromises()
  expect(form).toEqual({})
  expect(router.currentRoute.value.query).toEqual({ view: 'global', tab: 'vuln', riskFilter: 'pending' })
})

test('复验无结论快捷筛选清除冲突项，刷新链接不能恢复冲突或未知值', async () => {
  await visit(base + '&riskReverifyStatus=still_vuln')
  expect(view().proTableRef.searchForm.reverifyStatus).toBe('still_vuln')
  view().activeFilter = 'pending'
  view().onFilterChange()
  await flushPromises()
  expect(view().proTableRef.searchForm).toEqual({})
  expect(router.currentRoute.value.query).not.toHaveProperty('riskReverifyStatus')
  await visit(base + '&riskFilter=pending&riskReverifyStatus=fixed')
  expect(view().proTableRef.searchForm).toEqual({})
  await router.push(base + '&riskReverifyStatus=invalid')
  await flushPromises()
  expect(view().proTableRef.searchForm).toEqual({})
})

test('风险筛选快捷切换将本次查询使用的面板主机同步到刷新链接', async () => {
  await visit()
  const authority = 'current.example.test'
  await root.get('.pro-table-top-toolbar button').trigger('click')
  await root.get('.filters-panel input').setValue(authority)
  await root.get('.vul-filter-tabs input[value="high"]').setValue()
  await flushPromises()
  expect(request.post).toHaveBeenCalledWith('/vul/list', expect.objectContaining({ authority, severity: 'high' }))
  const link = router.currentRoute.value.fullPath
  expect(link).not.toContain(authority)
  await visit(link)
  expect(view().proTableRef.queryReady).toBe(true)
  for (const api of ['/vul/list', '/vul/stat']) {
    expect(request.post).toHaveBeenCalledWith(api, expect.objectContaining({ authority, severity: 'high' }))
  }
})

test('风险筛选历史超出保留上限时，明确移除主机前暂停查询和导出，之后仍保留其他范围', async () => {
  const history = riskTargetStore()
  const ref = history.remember('old.example.test')
  for (let i = 0; i < 20; i++) history.remember('host-' + i + '.example.test')
  await visit(base + '&riskRef=' + ref + '&targetId=domain:example.test&riskSeverity=low&status=fixed')
  expectBlockedTarget()
  await root.get('.risk-target-missing button').trigger('click')
  await flushPromises()
  expect(router.currentRoute.value.query).not.toHaveProperty('riskRef')
  expect(view().proTableRef.queryReady).toBe(true)
  for (const api of ['/vul/list', '/vul/stat']) {
    expect(request.post).toHaveBeenCalledWith(api, expect.objectContaining({
      targetId: 'domain:example.test', severity: 'low', status: 'fixed'
    }))
  }
  for (const [, params] of request.post.mock.calls) expect(params.authority).toBeUndefined()
})

test.each(['&riskRef=', '&riskRef=old&riskRef=duplicate&serviceTab=port'])(
  '风险筛选空引用或重复引用不能在导航中被静默清除 %s', async suffix => {
    await visit()
    expect(view().proTableRef.queryReady).toBe(true)
    request.post.mockClear()
    await router.push(base + suffix)
    await flushPromises()
    expectBlockedTarget()
    router.back()
    await flushPromises()
    expect(view().proTableRef.queryReady).toBe(true)
  }
)

test('面板历史只还原合法字段，不覆盖目标限制或重放搜索文本', async () => {
  await visit(base + '&riskFilter=unknown&riskSeverity=medium&riskSeverity=low&riskTarget=unsafe%2Fvalue&query=private')
  expect(view().activeFilter).toBe('all')
  expect(view().proTableRef.searchForm).toEqual({})
  await router.push(base + '&riskSeverity=low&riskStatus=ignored')
  await flushPromises()
  expect(view().proTableRef.searchForm).toEqual({ severity: 'low', status: 'ignored' })
  router.back()
  await flushPromises()
  expect(view().proTableRef.searchForm).toEqual({})
  for (const [, params] of request.post.mock.calls) expect(params.query).toBe('')
})

test('风险筛选在会话存储被禁用时保留当前筛选，不把目标写入链接', async () => {
  vi.stubGlobal('sessionStorage', {
    getItem: () => null,
    setItem() { throw new Error('blocked') }
  })
  await visit()
  const filters = { severity: 'low', authority: 'private.example.test' }
  Object.assign(view().proTableRef.searchForm, filters)
  await root.get('.pro-table-top-toolbar button').trigger('click')
  await root.get('.filter-actions-row button').trigger('click')
  await flushPromises()
  const link = router.currentRoute.value.fullPath
  expect(decodeURIComponent(link)).not.toContain(filters.authority)
  expect(view().proTableRef.searchForm).toMatchObject(filters)
  await visit(link)
  expectBlockedTarget()
})
