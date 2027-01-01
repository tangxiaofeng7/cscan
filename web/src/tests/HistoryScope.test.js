import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import zhCN from '@/i18n/locales/zh-CN.json'
import enUS from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import { getLogHistory } from '@/api/container'
import WorkerLogs from '@/views/WorkerLogs.vue'
import VulView from '@/components/asset/VulView.vue'
import DirScanView from '@/components/asset/DirScanView.vue'
import JSFinderView from '@/components/asset/JSFinderView.vue'

vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/asset-management/space-search', query: { view: 'global' } }),
  useRouter: () => ({ replace: vi.fn().mockResolvedValue(undefined) })
}))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({
  useUserStore: () => ({
    isAdmin: true,
    canAccess: (path, adminOnly) => ['/worker-logs', '/asset-management/space-search'].includes(path) && adminOnly,
    isCurrentLogin: () => true
  })
}))
vi.mock('@/api/container', () => ({
  getLogDates: vi.fn().mockResolvedValue({ code: 0, dates: ['2026-03-12'] }),
  getLogFiles: vi.fn().mockResolvedValue({ code: 0, files: [{ name: 'A' }, { name: 'B' }] }),
  getLogHistory: vi.fn()
}))

let wrapper
async function show(component, props) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN, 'en-US': enUS } })
  wrapper = mount(component, { props, global: { plugins: [i18n, ElementPlus] } })
  await flushPromises()
  return wrapper.vm
}

beforeEach(() => {
  request.post.mockReset().mockResolvedValue({ code: 0, total: 2, list: [] })
})
afterEach(() => {
  wrapper?.unmount()
  vi.restoreAllMocks()
})

describe.each([
  [VulView, '/vul'], [DirScanView, '/dirscan/result'], [JSFinderView, '/jsfinder']
])('record scope for %s', (component, path) => {
  test('requires a global unfiltered view and a confirmed count', async () => {
    const vm = await show(component, { syncUrl: false, extraParams: { targetId: 'A' } })
    expect(wrapper.find('.global-clear').exists()).toBe(false)
    await wrapper.setProps({ extraParams: {} })
    await flushPromises()
    const confirm = vi.spyOn(ElMessageBox, 'confirm').mockRejectedValueOnce('cancel')
    request.post.mockResolvedValueOnce({ code: 0, count: 42, previewId: 'f'.repeat(64) })
    await wrapper.get('.global-clear').trigger('click')
    await flushPromises()
    expect(request.post).toHaveBeenLastCalledWith(path + '/clear/review', { scope: 'global', preview: true }, { silentError: true })
    expect(confirm.mock.calls[0][0]).toContain('全部目标')
    expect(confirm.mock.calls[0][0]).toContain('42')
    vm.proTableRef.searchForm.authority = 'A'
    await vm.proTableRef.loadData()
    expect(wrapper.find('.global-clear').exists()).toBe(false)
  })

  test('uses the displayed keyword and target for every export page', async () => {
    request.post.mockImplementation(async (url, params) => {
      const size = params.page === 1 ? params.pageSize : 2
      return { code: 0, list: params.pageSize === 100 ? Array.from({ length: size }, (_, i) => ({ id: i })) : [], total: 102 }
    })
    const vm = await show(component, { syncUrl: false, extraParams: { targetId: 'A' } })
    const input = wrapper.get('.global-search input')
    await input.setValue('alpha')
    expect(vm.proTableRef.queryReady).toBe(false)
    await vm.proTableRef.loadData()
    const confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
    const rows = await vm.proTableRef.fetchAllExportRows()
    expect(rows).toHaveLength(102)
    expect(confirm.mock.calls[0][0]).toMatch(/102.*alpha/)
    const pages = request.post.mock.calls.slice(-2)
    expect(pages.map(([url, p]) => [url, p.query, p.targetId, p.page])).toEqual([
      [path + '/list', 'alpha', 'A', 1], [path + '/list', 'alpha', 'A', 2]
    ])
  })
})

test('global cleanup refuses a preview with no identifier and sends a verified preview unchanged', async () => {
  await show(VulView, { syncUrl: false })
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  request.post.mockResolvedValueOnce({ code: 0, count: 2 })
  await wrapper.get('.global-clear').trigger('click')
  await flushPromises()
  expect(confirm).not.toHaveBeenCalled()
  const previewId = 'a'.repeat(64)
  request.post.mockResolvedValueOnce({ code: 0, count: 2, previewId })
    .mockResolvedValueOnce({ code: 409, msg: '记录已变化' })
  await wrapper.get('.global-clear').trigger('click')
  await flushPromises()
  expect(request.post).toHaveBeenCalledWith('/vul/clear/review', { scope: 'global', confirm: true, expectedCount: 2, previewId }, { silentError: true })
})

test('dashboard status and quick filters apply to stats and reset pagination', async () => {
  const vm = await show(VulView, { syncUrl: false, initialStatus: 'open', extraParams: { targetId: 'A' } })
  expect(vm.activeFilter).toBe('open')
  for (const api of ['/vul/list', '/vul/stat']) {
    expect(request.post).toHaveBeenCalledWith(api, expect.objectContaining({ targetId: 'A', status: 'open' }))
  }
  vm.activeFilter = 'openHigh'
  await flushPromises()
  for (const api of ['/vul/list', '/vul/stat']) {
    expect(request.post).toHaveBeenCalledWith(api, expect.objectContaining({ status: 'open', criticalOrHigh: true }))
  }
  vm.proTableRef.pagination.page = 3
  vm.activeFilter = 'fixed'
  await flushPromises()
  for (const api of ['/vul/list', '/vul/stat']) {
    expect(request.post).toHaveBeenCalledWith(api, expect.objectContaining({ targetId: 'A', status: 'fixed', page: 1 }))
  }
})

test('container logs reject late responses and block export after failure', async () => {
  let resolveA
  getLogHistory.mockImplementationOnce(() => new Promise(resolve => { resolveA = resolve }))
    .mockResolvedValueOnce({ code: 0, lines: ['line B'], total: 1 })
  const vm = await show(WorkerLogs)
  expect(vm.canExport).toBe(false)
  vm.historyContainer = 'B'
  await vm.loadHistoryLogs()
  resolveA({ code: 0, lines: ['line A'], total: 1 })
  await flushPromises()
  expect(wrapper.get('.log-box').text()).toContain('line B')
  expect(vm.loadedHistory.name).toBe('B')
  expect(vm.canExport).toBe(true)
  vm.historyContainer = 'A'
  expect(vm.canExport).toBe(false)
  getLogHistory.mockResolvedValueOnce({ code: 500 })
  await vm.loadHistoryLogs()
  expect(vm.historyLines).toEqual([])
  expect(vm.canExport).toBe(false)
  expect(wrapper.text()).toContain('日志加载失败')
})
