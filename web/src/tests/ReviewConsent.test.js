import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import { clearPrivateCache, sessionCache } from '@/utils/sessionPrivacy'
import DirScanView from '@/components/asset/DirScanView.vue'
import JSFinderView from '@/components/asset/JSFinderView.vue'

const route = vi.hoisted(() => ({ path: '/asset-management/space-search', query: {} }))
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ replace: vi.fn().mockResolvedValue(undefined) })
}))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ role: 'member', isAdmin: false }) }))

const pages = new Set()
const record = {
  id: 'current', authority: 'fixture.test', url: 'https://fixture.test/sample', path: '/sample',
  statusCode: 200, severity: 'info', request: 'original-text', vulName: 'sample'
}
const rows = (row = record) => ({ code: 0, total: 1, list: [row] })
const views = [
  ['目录', DirScanView, 'dirScan', '/dirscan/result/list'],
  ['脚本', JSFinderView, 'jsFinder', '/jsfinder/list']
]

async function open(component, props = {}, locale = 'zh-CN') {
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  const page = mount(component, {
    props: { syncUrl: false, ...props },
    global: { plugins: [i18n, ElementPlus], stubs: {
      AppDrawer: { props: ['modelValue'], template: '<aside v-if="modelValue"><slot/></aside>' }
    } }
  })
  pages.add(page)
  await flushPromises()
  return page
}

function cache(key, status, overrides = {}) {
  sessionCache(key).set(JSON.stringify({
    taskId: 'legacy-receipt', status, total: 3, completed: 0, failedCount: 0,
    savedAt: Date.now(), msg: 'private-message', ...overrides
  }))
}

async function checkOnlyLists(path, count) {
  await vi.advanceTimersByTimeAsync(6100)
  await flushPromises()
  expect(request.post.mock.calls.map(([url]) => url)).toEqual(Array(count).fill(path))
  for (const [, params] of request.post.mock.calls) {
    expect(Object.keys(params).some(key => /^ai[A-Z_]/.test(key))).toBe(false)
  }
  for (const page of pages) {
    expect(page.text()).not.toMatch(/研判|AI (analysis|review|assessment)|legacy-receipt|private-message|private-reason/i)
    expect(page.find('.batch-left .el-input-number').exists()).toBe(false)
    expect(page.vm.handleBatchAnalyze).toBeUndefined()
    expect(page.vm.startBatchPolling).toBeUndefined()
  }
  expect(ElMessageBox.confirm).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.warning).not.toHaveBeenCalled()
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  Object.assign(localStorage, { userId: 'fixture', token: 'fixture', 'cscan:login-session': 'initial' })
  request.post.mockReset().mockResolvedValue(rows())
  vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  for (const kind of ['success', 'warning', 'error']) vi.spyOn(feedback, kind).mockImplementation(() => {})
})
afterEach(() => {
  for (const page of pages) page.unmount()
  pages.clear()
  route.query = {}
  vi.restoreAllMocks()
  vi.useRealTimers()
  sessionStorage.clear()
  localStorage.clear()
})

for (const [name, component, key, path] of views) {
  test.each([
    ['执行中', 'running', {}], ['停止中', 'stopping', { completed: 1 }],
    ['已过期', 'running', { savedAt: 1 }]
  ])(name + ' 旧批次不再恢复轮询 · %s', async (_, status, overrides) => {
    cache(key, status, overrides)
    const page = await open(component)
    expect(page.vm.proTableRef.tableData).toEqual([record])
    expect(page.find('.persistent-task-bar').exists()).toBe(false)
    await checkOnlyLists(path, 1)
  })

  test.each([
    ['其他记录', { id: 'unrelated' }],
    ['缺失编号', { id: undefined }],
    ['异常结论', { legacyNote: { reason: 'private-reason' } }]
  ])(name + ' 旧标注不生成行操作或进入详情 · %s', async (_, fields) => {
    const legacy = { ...record, legacyNote: 'private-reason', ...fields }
    request.post.mockResolvedValueOnce({ code: 0, list: [record, legacy], total: 2 })
    const page = await open(component)
    const table = page.vm.proTableRef
    expect(table.tableData[0]).toEqual(record)
    expect(table.$props.columns.some(c => /^ai[A-Z]/.test(c.prop))).toBe(false)
    await page.vm.showDetail(table.tableData[1])
    await flushPromises()
    expect(page.get('aside').text()).toContain(record.request)
    expect(table.tableData[1]).toEqual(legacy)
    await checkOnlyLists(path, 1)
  })

  test(name + ' 部分失败的历史回执不再提示成功', async () => {
    cache(key, 'partial', { completed: 1, failedCount: 2, noRiskCount: 1 })
    const page = await open(component)
    expect(page.text()).not.toContain('部分完成')
    await checkOnlyLists(path, 1)
  })

  test(name + ' 全部失败的历史回执不再提示成功或重试', async () => {
    cache(key, 'failed', { failedCount: 3 })
    const page = await open(component, {}, 'en-US')
    expect(page.get('.batch-left').text()).toContain(en.common.export)
    expect(feedback.error).not.toHaveBeenCalled()
    await checkOnlyLists(path, 1)
  })

  test.each([
    ['关键字', { query: 'sample' }], ['目标', { targetId: 'fixture' }],
    ['组合条件', { targetId: 'fixture', query: 'sample', ...(component === DirScanView ? { path: '/sample' } : { severity: 'info' }) }]
  ])(name + ' 历史链接仅按有效条件读取列表 · %s', async (_, conditions) => {
    const { targetId, ...form } = conditions
    route.query = { ...form, legacyNote: 'unused' }
    const page = await open(component, { syncUrl: true, extraParams: targetId ? { targetId } : {} })
    expect(request.post.mock.calls[0][1]).toMatchObject(conditions)
    expect(page.vm.proTableRef.queryReady).toBe(true)
    expect(page.vm.proTableRef.$props.searchItems.some(item => /^ai[A-Z]/.test(item.prop))).toBe(false)
    expect(request.post.mock.calls[0][1]).not.toHaveProperty('legacyNote')
    await checkOnlyLists(path, 1)
  })

  test.each(['翻页', '筛选', '切换目标'])(name + ' 变更范围仅刷新当前列表 · %s', async change => {
    cache(key, 'running')
    const page = await open(component)
    const table = page.vm.proTableRef
    table.selectedRows = [record]
    const filters = component === DirScanView ? { statusCode: 200 } : { severity: 'info' }
    if (change === '切换目标') await page.setProps({ extraParams: { targetId: 'another' } })
    else {
      if (change === '翻页') table.pagination.page = 2
      else Object.assign(table.searchForm, filters)
      await table.loadData()
    }
    await flushPromises()
    expect(table.selectedRows).toEqual([])
    expect(request.post.mock.calls.at(-1)[1]).toMatchObject(
      change === '切换目标' ? { targetId: 'another' } : change === '翻页' ? { page: 2 } : filters)
    await checkOnlyLists(path, 2)
  })

  test(name + ' 当前页选择只用于本地导出', async () => {
    const page = await open(component)
    page.vm.proTableRef.selectedRows = [page.vm.proTableRef.tableData[0]]
    await checkOnlyLists(path, 1)
    const blob = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:fixture')
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    await page.vm.handleExport('selected-url')
    expect(await blob.mock.calls[0][0].text()).toBe(record.url)
    expect(request.post).toHaveBeenCalledOnce()
  })

  test.each(['running', 'stopping'])(name + ' 两个标签同时加载也不外发 · %s', async status => {
    cache(key, status)
    const [first, second] = await Promise.all([open(component), open(component)])
    first.vm.proTableRef.selectedRows = [record]
    expect(second.vm.proTableRef.selectedRows).toEqual([])
    second.vm.proTableRef.selectedRows = [record]
    await checkOnlyLists(path, 2)
  })

  test.each(['会话', '选择'])(name + ' 页面状态改变后旧批次保持停用 · %s', async change => {
    cache(key, 'running')
    const page = await open(component)
    page.vm.proTableRef.selectedRows = [record]
    if (change === '会话') {
      clearPrivateCache()
      localStorage.setItem('cscan:login-session', 'next')
      page.unmount()
      pages.delete(page)
      await open(component)
      expect(sessionCache(key).get()).toBeNull()
    } else {
      page.vm.proTableRef.selectedRows = []
      await page.vm.showDetail(record)
    }
    await checkOnlyLists(path, change === '会话' ? 2 : 1)
  })
}

test('目录详情先展示摘要，切换或关闭抽屉后忽略迟到的正文', async () => {
  const page = await open(DirScanView)
  const first = Promise.withResolvers()
  const next = Promise.withResolvers()
  request.post.mockReturnValueOnce(first.promise).mockReturnValueOnce(next.promise)
  const previous = page.vm.showDetail({ id: 'a', path: '/first' })
  await flushPromises()
  expect(page.get('aside').text()).toContain('/first')
  const current = page.vm.showDetail({ id: 'b', path: '/second' })
  first.resolve({ code: 0, data: { id: 'a', response: 'stale' } })
  await previous
  expect(page.get('aside').text()).toContain('/second')
  expect(page.get('aside').text()).not.toContain('stale')
  page.vm.detailVisible = false
  next.resolve({ code: 0, data: { id: 'b', response: 'late' } })
  await current
  expect(page.find('aside').exists()).toBe(false)
  expect(page.vm.currentDetail).not.toHaveProperty('response')
})

test('目录详情不展示错配记录，重试原记录时拒绝访问会清除摘要', async () => {
  const page = await open(DirScanView)
  request.post.mockResolvedValueOnce({ code: 0, data: { id: 'b', response: 'foreign' } })
    .mockResolvedValueOnce({ code: 403 })
  await page.vm.showDetail({ id: 'a', path: '/first' })
  await flushPromises()
  const drawer = page.get('aside')
  expect(drawer.text()).not.toContain('foreign')
  expect(drawer.text()).toContain('详情读取失败')
  await drawer.get('button').trigger('click')
  await flushPromises()
  expect(request.post.mock.calls.at(-1).slice(0, 2)).toEqual(['/dirscan/result/detail', { id: 'a' }])
  expect(drawer.text()).toContain(zh.asset.attackSurface.dataForbidden)
  expect(drawer.text()).not.toContain('/first')
})

test.each([
  ['历史同步', ['info-leak', 'dirscan'], '路径: /sample | 状态码: 200', true],
  ['原文', ['dirscan'], '原文', false],
  ['非数字状态', ['dirscan'], '路径: /sample | 状态码: 未知', false],
  ['非目录来源', ['jsfinder'], '路径: /sample | 状态码: 200', false]
])('脚本详情只隐藏旧版目录附注，原始响应保持不变 · %s', async (_, tags, prefix, annotated) => {
  const page = await open(JSFinderView)
  const result = prefix + ' | AI研判: private-reason\nmore'
  const data = { ...record, tags, result, response: result }
  request.post.mockResolvedValueOnce({ code: 0, data })
  await page.vm.showDetail({ id: record.id })
  await flushPromises()
  const blocks = page.get('aside').findAll('.result-pre')
  expect(blocks[0].element.textContent).toBe(annotated ? prefix : result)
  expect(blocks.at(-1).element.textContent).toBe(result)
  expect(data.result).toBe(result)
})

test.each(['fixture.test', '目标.test'])('脚本保留原目标筛选且不启动旧批次 · %s', async authority => {
  cache('jsFinder', 'running')
  route.query = { authority, legacyNote: 'unused' }
  const page = await open(JSFinderView, { syncUrl: true })
  expect(page.vm.proTableRef.searchForm).toEqual({ authority })
  expect(request.post.mock.calls[0][1].authority).toBe(authority)
  await checkOnlyLists('/jsfinder/list', 1)
})
