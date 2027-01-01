import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import DirScanView from '@/components/asset/DirScanView.vue'
import JSFinderView from '@/components/asset/JSFinderView.vue'
import AssetSpaceSearch from '@/views/AssetSpaceSearch.vue'
import AssetInventoryCardView from '@/components/asset/AssetInventoryCardView.vue'
import GlobalAssetView from '@/components/asset/GlobalAssetView.vue'
import AssetDetailSheet from '@/components/asset/AssetDetailSheet.vue'
import GlobalAttackSurfaceView from '@/components/asset/GlobalAttackSurfaceView.vue'
import { getAssetTargetList, getAssetInventory, getAssetStat, getAssetDetail, importAssets } from '@/api/asset'
import { formatRelativeTime, formatResultTime } from '@/components/asset/targetViewUtils'
import { importFeedback } from '@/components/asset/importFeedback'
import { sessionCache } from '@/utils/sessionPrivacy'

const route = vi.hoisted(() => ({ path: '/asset-management/space-search', query: {} }))
const user = vi.hoisted(() => ({
  role: 'member', isAdmin: false,
  canAccess(path, adminOnly) {
    return this.isAdmin && path === '/asset-management/space-search' && adminOnly === true
  }
}))
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ replace: vi.fn() })
}))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('@/api/asset', () => ({
  getAssetTargetList: vi.fn(), getAssetStat: vi.fn(), getAssetInventory: vi.fn(), importAssets: vi.fn(),
  getAssetDetail: vi.fn(), getAssetTargetCerts: async () => ({ code: 0, list: [] }),
  getAssetFilterOptions: async () => ({ code: 0, data: {} })
}))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

let wrapper, confirm, success, error
const row = { id: 'row', statusCode: 403, request: 'fixture', createTime: '2026-12-26T16:01:02Z', updateTime: '2026-12-27T00:02:03+08:00' }
const page = { code: 0, list: [row], total: 1 }
async function show(component = DirScanView) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
  wrapper = mount(component, {
    props: { syncUrl: false },
    global: { plugins: [i18n, ElementPlus], stubs: {
      ElDrawer: { props: ['modelValue'], template: '<section v-if="modelValue" class="drawer"><slot/></section>' }
    } }
  })
  await flushPromises()
  return wrapper.vm
}

beforeEach(() => {
  Object.assign(user, { role: 'member', isAdmin: false })
  importAssets.mockReset()
  request.post.mockReset().mockResolvedValue(page)
  confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
  error = vi.spyOn(feedback, 'error').mockImplementation(() => {})
})
afterEach(() => {
  wrapper?.unmount()
  route.query = {}
  wrapper = null
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  sessionStorage.clear()
  localStorage.clear()
})

test.each([
  ['dirScan', DirScanView, '/dirscan/result/list'],
  ['jsFinder', JSFinderView, '/jsfinder/list']
])('%s 历史研判数据和旧批次不会恢复入口、展示结论或触发外发', async (cacheKey, component, api) => {
  localStorage.setItem('token', 'fixture')
  localStorage.setItem('userId', 'test')
  localStorage.setItem('cscan:login-session', 'login')
  sessionCache(cacheKey).set(JSON.stringify({
    taskId: 'old', status: 'running', total: 2, completed: 0, failed: 0, savedAt: Date.now()
  }))
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  const record = { ...row, legacyNote: 'old-reason' }
  request.post.mockResolvedValue({ ...page, list: [record, { ...row, id: 'other' }], total: 2 })
  const vm = await show(component)
  const table = vm.proTableRef
  expect(table.queryReady).toBe(true)
  expect(table.$props.columns.some(column => /^ai[A-Z]/.test(column.prop))).toBe(false)
  expect(table.$props.searchItems.some(item => /^ai[A-Z]/.test(item.prop))).toBe(false)
  table.selectedRows = [record]
  await vm.showDetail(record)
  await flushPromises()
  expect(wrapper.get('.drawer').text()).toContain(record.request)
  expect(wrapper.text()).not.toMatch(/研判|old-reason/)
  expect(wrapper.find('.batch-left .el-input-number').exists()).toBe(false)
  expect(wrapper.get('.batch-left').text()).toContain(zh.common.export)
  await vi.advanceTimersByTimeAsync(5000)
  expect(request.post.mock.calls.map(([path]) => path)).toEqual([api])
  expect(Object.keys(request.post.mock.calls[0][1]).some(key => /^ai[A-Z_]/.test(key))).toBe(false)
  expect(confirm).not.toHaveBeenCalled()
})

test('目录分组使用当前筛选结果，零、分页及读取失败不混淆', async () => {
  const vm = await show()
  const counts = () => wrapper.findAll('.stat-value').map(n => Number(n.text()))
  expect(counts()).toEqual([1, 0, 0, 1, 0])
  request.post.mockResolvedValueOnce({ ...page, total: 24 })
  await vm.proTableRef.loadData()
  expect(wrapper.text()).toContain('本页分组')
  expect(counts()).toEqual([24, 0, 0, 1, 0, 23])
  expect(wrapper.text()).toContain('其余页面（未分组）')
  vm.proTableRef.searchForm.statusCode = 403
  request.post.mockResolvedValueOnce({ ...page, total: 24 })
  await vm.proTableRef.loadData()
  expect(wrapper.text()).not.toContain('本页分组')
  expect(counts()).toEqual([24, 0, 0, 24, 0])
  request.post.mockResolvedValueOnce({ code: 0, list: [], total: 0 })
  await vm.proTableRef.loadData()
  expect(counts()).toEqual([0, 0, 0, 0, 0])
  request.post.mockResolvedValueOnce({ code: 500 })
  await vm.proTableRef.loadData()
  expect(counts()).toEqual([])
})

test('取消与删除失败分开处理', async () => {
  Object.assign(user, { role: 'admin', isAdmin: true })
  const vm = await show()
  const [record] = vm.proTableRef.tableData
  request.post.mockClear()
  confirm.mockRejectedValueOnce('cancel')
  await vm.handleDelete(record)
  expect(request.post).not.toHaveBeenCalled()
  expect(error).not.toHaveBeenCalled()
  request.post.mockResolvedValueOnce({ code: 400, msg: 'private-database-detail' })
  await vm.handleDelete(record)
  expect(error).toHaveBeenCalledWith(zh.common.deleteFailed)
  expect(success).not.toHaveBeenCalled()
  expect(vm.deletionUnknown).toBe(false)
})

test.each(['ETIMEDOUT', 'ERR_NETWORK', 500, 'invalid'])('删除回执不明 %s，只刷新核对不自动重复提交', async code => {
  Object.assign(user, { role: 'admin', isAdmin: true })
  const vm = await show()
  const [record] = vm.proTableRef.tableData
  request.post.mockClear()
  if (code === 500) request.post.mockResolvedValueOnce({ code, msg: 'private-database-detail' })
  else if (code === 'invalid') request.post.mockResolvedValueOnce({ code: 0, deleted: 0 })
  else request.post.mockRejectedValueOnce({ code })
  await vm.handleDelete(record)
  expect(wrapper.text()).toContain('未能确认删除结果')
  expect(wrapper.text()).not.toContain('private-database-detail')
  await vm.handleDelete(record)
  expect(confirm).toHaveBeenCalledTimes(1)
  await wrapper.get('.el-alert button').trigger('click')
  await flushPromises()
  expect(request.post.mock.calls.map(call => call[0])).toEqual(['/dirscan/result/delete', '/dirscan/result/list'])
  expect(vm.deletionUnknown).toBe(false)
  expect(success).not.toHaveBeenCalled()
})

test.each([['目录', DirScanView], ['JavaScript', JSFinderView]])('%s 记录在列表、单列详情、导出均显示同一上海时间', async (_, component) => {
  vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
  const create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:local-summary')
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
  const vm = await show(component)
  expect(wrapper.text()).toContain('2026-12-27 00:01:02')
  await vm.showDetail(row)
  await flushPromises()
  expect(wrapper.get('.drawer').text()).toContain('2026-12-27 00:01:02')
  expect(wrapper.get('.drawer').text()).toContain('2026-12-27 00:02:03')
  expect(wrapper.getComponent({ name: 'ElDescriptions' }).props()).toMatchObject({ column: 1, direction: 'vertical' })
  await vm.handleExport('csv')
  const csv = new TextDecoder().decode(await create.mock.calls[0][0].arrayBuffer())
  expect(csv).toContain('2026-12-27 00:01:02,2026-12-27 00:02:03')
  expect(formatResultTime('2026-12-26 16:01:02')).toBe('2026-12-27 00:01:02')
})

test('相对时间及导入原因随语言切换', () => {
  const now = Date.parse('2026-12-27T12:34:56Z')
  vi.spyOn(Date, 'now').mockReturnValue(now)
  for (const [elapsed, chinese, english] of [
    [59999, '刚刚', 'Just now'], [60000, '1分钟前', '1 minute ago'],
    [360000, '6分钟前', '6 minutes ago'], [3600000, '1小时前', '1 hour ago'],
    [43200000, '12小时前', '12 hours ago'], [86400000, '1天前', '1 day ago'],
    [604800000, '1周前', '1 week ago']
  ]) {
    expect(formatRelativeTime(now - elapsed, 'zh-CN').replaceAll(' ', '')).toBe(chinese)
    expect(formatRelativeTime(now - elapsed, 'en-US')).toBe(english)
  }
  for (const value of [null, '', 0, 'invalid']) expect(formatRelativeTime(value, 'en-US')).toBe('-')
  for (const [message, english] of [['保存失败', 'Could not save'], ['无效的目标格式', 'Invalid target'], ['端口格式错误：异常', 'valid port']]) {
    expect(importFeedback({ message }, 'en-US')).toContain(english)
    expect(importFeedback({ message }, 'zh-CN')).toBe(message)
  }
})

async function showLocalized(component, locale = 'zh-CN') {
  if (component === AssetSpaceSearch) Object.assign(user, { role: 'custom-admin', isAdmin: true })
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  wrapper = mount(component, { global: { plugins: [i18n, ElementPlus], stubs: {
    TargetSettingsDrawer: true, TargetSwitcher: true, AttackSurfaceInventory: true, InventoryArchiveDialog: true,
    AssetDetailSheet: true, AssetInventoryCardView: component === AssetSpaceSearch,
    AppDrawer: { props: ['modelValue'], template: '<aside v-if="modelValue"><slot /></aside>' }
  } } })
  await flushPromises()
  return async lang => {
    i18n.global.locale.value = lang
    await flushPromises()
  }
}

test.each([['zh-CN', zh], ['en-US', en]])('资产详情只读标签 · %s 展示所有标签并在切换记录时清除', async (locale, messages) => {
  const labels = ['finance', 'archive', 'internal', 'active', 'manual', '<b>last</b>']
  getAssetDetail.mockResolvedValueOnce({ code: 0, data: { id: 'a', host: 'one.test', port: 80, labels } })
  const i18n = createI18n({ legacy: false, locale, messages: { [locale]: messages } })
  wrapper = mount(AssetDetailSheet, {
    props: { modelValue: true, assetId: 'a' },
    global: { plugins: [i18n, ElementPlus], stubs: { ElDrawer: { template: '<section><slot/></section>' } } }
  })
  await flushPromises()
  const detail = wrapper.get('.asset-labels')
  expect(detail.text()).toContain(messages.asset.targetView.labels)
  for (const text of labels) expect(detail.text()).toContain(text)
  expect(detail.find('b, button, input').exists()).toBe(false)
  getAssetDetail.mockResolvedValueOnce({ code: 403, data: { id: 'b', labels: ['private'] } })
  await wrapper.setProps({ assetId: 'b' })
  await flushPromises()
  expect(wrapper.text()).not.toContain('finance')
  expect(wrapper.text()).not.toContain('private')
})

test.each(['created', 'skipped', 'repaired'])('归档目标登记 · %s 显示去向，保留原归档状态', async status => {
  const warning = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
  const change = await showLocalized(AssetSpaceSearch)
  const vm = wrapper.vm
  vm.addDialogVisible = true
  vm.addForm.targets = '# comment\nhidden.qa-t101.test'
  importAssets.mockResolvedValueOnce({
    code: 0, total: 1, newCount: Number(status === 'created'), skipCount: Number(status === 'skipped'),
    repairedCount: Number(status === 'repaired'), errorCount: 0,
    rows: [{ index: 0, status, targetArchive: 'archived' }]
  })
  await vm.handleAddSubmit()
  await flushPromises()
  expect(warning).toHaveBeenCalledWith(expect.stringContaining('已归档'))
  expect(success).not.toHaveBeenCalled()
  expect(vm.addDialogVisible).toBe(true)
  expect(vm.addForm.targets).toBe(status === 'skipped' ? '# comment\nhidden.qa-t101.test' : '')
  expect(wrapper.get('.import-results').element.open).toBe(true)
  expect(wrapper.get('.import-results').text()).toMatch(/2.*hidden\.qa-t101\.test.*已归档/)
  expect(wrapper.get('[role="alert"]').text()).toMatch(/已归档.*全局视图/)
  await change('en-US')
  expect(wrapper.get('[role="alert"]').text()).toMatch(/Archived.*Global View/)
  expect(wrapper.get('.import-results').text()).toContain('Archived')
})

test('归档目标登记 · 混合回执标记对应行，保留失败行，重试成功清除旧提示', async () => {
  vi.spyOn(feedback, 'warning').mockImplementation(() => {})
  await showLocalized(AssetSpaceSearch)
  const vm = wrapper.vm
  vm.addDialogVisible = true
  vm.addForm.targets = 'first.test\nsecond.test\nthird.test\nretry.test'
  importAssets.mockResolvedValueOnce({
    code: 207, total: 4, newCount: 3, skipCount: 0, errorCount: 1,
    rows: [{ index: 0, status: 'created', targetArchive: 'archived' }, { index: 1, status: 'created' },
      { index: 2, status: 'created', targetArchive: 'unknown' }, { index: 3, status: 'failed' }]
  })
  await vm.handleAddSubmit()
  await flushPromises()
  const rows = wrapper.findAll('.import-results .add-error-line').map(row => row.text())
  expect(wrapper.get('.el-alert').text()).toContain('归档状态未确认')
  expect(rows[0]).toMatch(/first\.test.*已归档/)
  expect(rows[1]).not.toContain('已归档')
  expect(rows[2]).toMatch(/third\.test.*未确认/)
  expect(rows[3]).not.toContain('已归档')
  expect(vm.addForm.targets).toBe('retry.test')
  importAssets.mockResolvedValueOnce({ code: 0, total: 1, newCount: 1, skipCount: 0, errorCount: 0,
    rows: [{ index: 0, status: 'created' }] })
  await vm.handleAddSubmit()
  await flushPromises()
  expect(importAssets).toHaveBeenLastCalledWith({ targets: ['retry.test'] })
  expect(vm.addDialogVisible).toBe(false)
})

test('归档目标登记 · 详情显示已归档标识，恢复后清除', async () => {
  const target = { id: 'domain:qa-t101.test', targetValue: 'qa-t101.test', archived: true }
  route.query = { view: 'global', tab: 'service', targetId: target.id }
  getAssetStat.mockResolvedValueOnce({ code: 0, data: { metrics: [], target } })
  const change = await showLocalized(GlobalAttackSurfaceView)
  expect(wrapper.get('.workbench-header').text()).toContain('已归档')
  await change('en-US')
  expect(wrapper.get('.workbench-header').text()).toContain('Archived')
  getAssetStat.mockResolvedValueOnce({ code: 0, data: { metrics: [], target: { ...target, archived: false } } })
  await wrapper.vm.fetchStats()
  await flushPromises()
  expect(wrapper.get('.workbench-header').text()).not.toContain('Archived')
})

test.each([
  ['目标列表', AssetInventoryCardView, 6, /6\s*分钟前/, '6 minutes ago'],
  ['目标详情', GlobalAttackSurfaceView, 18, /18\s*分钟前/, '18 minutes ago'],
  ['服务列表', GlobalAssetView, 720, /12\s*小时前/, '12 hours ago']
])('相对时间及导入原因随语言切换 · %s', async (_, component, minutes, chinese, english) => {
  const now = Date.now()
  vi.spyOn(Date, 'now').mockReturnValue(now)
  const stamp = now - minutes * 60000
  const target = { id: 'domain:example.test', targetValue: 'example.test', lastScanTime: stamp }
  const service = { id: 'service', host: 'example.test', updatedAtMs: stamp, lastUpdated: '12小时前' }
  if (component === GlobalAttackSurfaceView) route.query = { view: 'global', tab: 'service', targetId: target.id }
  getAssetTargetList.mockResolvedValue({ code: 0, total: 1, list: [target] })
  getAssetInventory.mockResolvedValue({ code: 0, total: 1, list: [service] })
  getAssetStat.mockResolvedValue({ code: 0, data: { metrics: [], target } })
  const change = await showLocalized(component)
  expect(wrapper.text()).toMatch(chinese)
  await change('en-US')
  expect(wrapper.text()).toContain(english)
  expect(wrapper.text()).not.toMatch(chinese)
  await change('zh-CN')
  expect(wrapper.text()).toMatch(chinese)
  expect(wrapper.text()).not.toContain(english)
})

test('相对时间及导入原因随语言切换 · 导入行原文和无原因回执', async () => {
  const change = await showLocalized(AssetSpaceSearch, 'en-US')
  const vm = wrapper.vm
  vm.addDialogVisible = true
  vm.addForm.targets = 'bad host!!\nftp://x'
  await vm.handleAddSubmit()
  const resultFeedback = () => wrapper.get('.add-errors').text()
  expect(resultFeedback()).toContain(en.asset.importInvalidTarget)
  expect(resultFeedback()).toContain(en.asset.importHttpOnly)
  expect(importAssets).not.toHaveBeenCalled()
  await change('zh-CN')
  expect(resultFeedback()).toContain(zh.asset.importInvalidTarget)
  expect(resultFeedback()).toContain(zh.asset.importHttpOnly)
  await change('en-US')
  // 重放验收 F03-101 的旧校验消息与后端回执。新表单已在提交前拒绝这两种写法。
  vm.addErrors = [{ line: 2, target: 'ftp://x', message: '无效的CIDR格式' }]
  await flushPromises()
  expect(resultFeedback()).toContain('Invalid CIDR format')
  await change('zh-CN')
  expect(resultFeedback()).toContain('无效的CIDR格式')
  await change('en-US')
  const message = '无效的主机名或IP：192.0.2.0/30'
  vm.showImportResult({
    code: 422, total: 2, newCount: 0, skipCount: 0, errorCount: 2,
    rows: [{ index: 0, status: 'failed', message }, { index: 1, status: 'failed' }]
  }, ['192.0.2.0/30', 'example.test'].map((target, index) => ({ target, raw: target, line: index + 1 })))
  await flushPromises()
  expect(resultFeedback()).toContain('Invalid hostname or IP address')
  expect(resultFeedback()).not.toMatch(/\p{Script=Han}/u)
  expect(resultFeedback()).toContain('Import failed')
  await change('zh-CN')
  expect(resultFeedback()).toContain(message)
  expect(resultFeedback()).toContain('导入失败')
  expect(resultFeedback()).not.toContain('Import failed')
  expect(importAssets).not.toHaveBeenCalled()
})
