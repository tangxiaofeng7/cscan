// Both sides of a historical fix must be able to load these tests. Exercise
// the original pages and stores without importing helpers introduced by fixes.
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { saveAs } from 'file-saver'
import { load } from 'js-yaml'
import request from '@/api/request'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('file-saver', () => ({ saveAs: vi.fn() }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/', query: { id: 'fixture', tab: 'custom' } }),
  useRouter: () => ({ replace: vi.fn(), push: vi.fn() })
}))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ canAccess: () => true }) }))

let page
beforeEach(() => {
  saveAs.mockClear()
  request.post.mockReset().mockImplementation(async path => {
    if (path === '/fingerprint/categories') return { code: 0, categories: [] }
    return { code: 0, list: [], total: 0, registrations: [] }
  })
  for (const name of ['error', 'success', 'warning', 'info']) vi.spyOn(feedback, name).mockImplementation(() => {})
  vi.spyOn(ElMessageBox, 'alert').mockResolvedValue('confirm')
})
afterEach(() => {
  page?.unmount()
  page = null
  vi.useRealTimers()
  vi.restoreAllMocks()
  sessionStorage.clear()
  localStorage.clear()
})

async function open(component, renderer = mount, props = {}) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
  page = renderer(component, { props, global: { plugins: [createPinia(), i18n, ElementPlus], stubs: { RouterLink: true } } })
  await flushPromises()
  return page.vm
}

test('8fe2e12 工作台任务状态加总和不可用状态', async () => {
  const { taskStatusRows, normalizeSummary } = await import('@/components/dashboard/summary')
  const sample = {
    taskTotal: 45, taskPending: 1, taskRunning: 2, taskSuccess: 3, taskLegacyCompleted: 0, taskCompleted: 3,
    taskPartial: 4, taskFailed: 5, taskPaused: 6, taskStopped: 7, taskRevoked: 8, taskUnverified: 9
  }
  const rows = taskStatusRows(sample)
  expect(rows.reduce((n, row) => n + row.value, 0)).toBe(sample.taskTotal)
  expect(rows.map(row => row.status)).toEqual(expect.arrayContaining(['PAUSED', 'STOPPED', 'REVOKED', 'UNVERIFIED']))
  expect(taskStatusRows(normalizeSummary({ ...sample, unavailable: ['tasks'] })).every(row => row.value === null)).toBe(true)
})

test('e9af0e0 失败记录按回执展示原因和进度', async () => {
  const { default: TaskDetail } = await import('@/views/TaskDetail.vue')
  const task = await import('@/api/task')
  const data = {
    id: 'fixture', taskId: 'example', status: 'FAILURE', statusSource: 'recorded',
    archived: false, progress: 100, subTaskCount: 6, subTaskDone: 0, currentPhase: '完成',
    result: '示例记录失败', config: '{}'
  }
  vi.spyOn(task, 'getTaskDetail').mockResolvedValue({ code: 0, data })
  await open(TaskDetail)
  const card = page.get('.overview-card')
  expect(card.text()).toContain(data.result)
  expect(card.text()).toContain('0/6')
  expect(card.get('.el-progress').text()).toBe('0%')
  expect(page.find('.workflow-node.is-success').exists()).toBe(false)
})

test.each(['目录', '脚本'])('7c99484 %s批量回执部分失败给出警告并停止读取', async kind => {
  const { default: component } = kind === '目录'
    ? await import('@/components/asset/DirScanView.vue') : await import('@/components/asset/JSFinderView.vue')
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  const vm = await open(component, mount, { syncUrl: false })
  // 旧版本仍按原场景回放。入口退役后，旧回执不能启动轮询或产生成功提示。
  if (vm.startBatchPolling === undefined) {
    const { sessionCache } = await import('@/utils/sessionPrivacy')
    page.unmount()
    Object.assign(localStorage, { userId: 'fixture', token: 'fixture', 'cscan:login-session': 'example' })
    sessionCache(kind === '目录' ? 'dirScan' : 'jsFinder').set(JSON.stringify({
      taskId: 'fixture', status: 'partial', completed: 1, failedCount: 2, total: 3, savedAt: Date.now()
    }))
    request.post.mockClear()
    const current = await open(component, mount, { syncUrl: false })
    await vi.advanceTimersByTimeAsync(4100)
    expect(current.handleBatchAnalyze).toBeUndefined()
    expect(request.post.mock.calls.map(([path]) => path)).toEqual([kind === '目录' ? '/dirscan/result/list' : '/jsfinder/list'])
    expect(page.text()).not.toMatch(/研判|部分完成/)
    expect(feedback.success).not.toHaveBeenCalled()
    return
  }
  request.post.mockResolvedValueOnce({
    code: 0, status: 'partial', completed: 1, failedCount: 2, total: 3, noRiskCount: 1, riskCount: 0, msg: '示例错误(401)'
  })
  vm.batchTaskId = 'fixture'
  vm.batchAnalyzing = true
  vm.startBatchPolling()
  await vi.advanceTimersByTimeAsync(4100)
  expect(vm.batchAnalyzing).toBe(false)
  expect(request.post.mock.calls.filter(([path]) => path.endsWith('/batch-progress'))).toHaveLength(1)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.warning).toHaveBeenCalledOnce()
  const message = feedback.warning.mock.calls[0][0]
  for (const text of ['部分完成', '失败 2 条', '未处理 0 条', '401']) expect(message).toContain(text)
})

test.each([[false, '未完成 1 条'], [true, '预计未完成 1 条']])('768ce26 部分导入回执区分估算与确数 %s', async (estimated, label) => {
  const { default: OnlineSearch } = await import('@/views/OnlineSearch.vue')
  const { sessionCache } = await import('@/utils/sessionPrivacy')
  localStorage.setItem('token', 'fixture')
  localStorage.setItem('userId', 'example')
  localStorage.setItem('cscan:login-session', 'login')
  const receipt = {
    code: 0, taskId: 'A', status: 'partial', total: 5, imported: 4, repaired: 0,
    failed: 1, estimated, remaining: 1, skipped: 0, importType: 'all', platform: 'fixture'
  }
  sessionCache('onlineImport').set(JSON.stringify(receipt))
  const vm = await open(OnlineSearch)
  const bar = page.get('.persistent-task-bar').text()
  expect(bar).toContain('资产导入部分完成')
  expect(bar).toContain(label)
  if (!estimated) expect(bar).not.toContain('预计')
  request.post.mockResolvedValueOnce(receipt)
  await vm.showImportResultDialog()
  await flushPromises()
  expect(vm.importResultDialogVisible).toBe(true)
  expect(vm.importResult.status).toBe('partial')
  expect(page.get('.import-result').text()).toContain(label)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('65edd30 导出全量分页使用已应用的筛选条件和原始文本', async () => {
  const { default: library } = await import('@/views/Fingerprint.vue')
  const vm = await open(library, shallowMount)
  const list = Array.from({ length: 101 }, (_, i) => ({
    id: String(i), name: '中文 "样例" ' + i, rule: "一行 '甲'\n# 二行", isBuiltin: false, description: 'private'
  }))
  request.post.mockResolvedValueOnce({ code: 0, total: 101, list: list.slice(0, 20) })
  Object.assign(vm.customFilter, { keyword: '中文', enabled: false })
  await vm.loadCustomFingerprints()
  vm.customFilter.keyword = '未应用'
  request.post.mockClear().mockResolvedValueOnce({ code: 0, total: 101, list: list.slice(0, 100) })
    .mockResolvedValueOnce({ code: 0, data: { code: 0, total: 101, list: list.slice(100) } })
  await vm.handleExportFingerprints()
  expect(request.post.mock.calls.map(([, query]) => query)).toEqual([1, 2].map(page => ({
    keyword: '中文', category: '', enabled: false, isBuiltin: false, page, pageSize: 100
  })))
  expect(saveAs).toHaveBeenCalledOnce()
  expect(load(await saveAs.mock.calls[0][0].text())).toEqual(list.map(({ name, rule }) => ({ name, rule })))
})

const ok = { code: 0, imported: 2, skipped: 0 }
const skipped = { code: 0, imported: 0, skipped: 3 }
const partial = { code: 206, imported: 1, skipped: 2 }
const denied = { code: 500, imported: 0, skipped: 1 }
test.each([
  ['导入成功，新增 2 条，跳过 3 条', [ok, skipped], 'success', []],
  ['全部跳过，共 3 条', [skipped], 'info', []],
  ['部分导入，新增 3 条，跳过 3 条', [ok, denied, partial], 'warning', [2, 3]],
  ['导入失败，新增 0 条，跳过 2 条', [denied, denied], 'error', [1, 2]],
  ['无法确认导入结果，已确认新增 1 条，跳过 3 条', [partial, null, denied], 'warning', [1, 2, 3]]
])('cc804a2 多文件回执 %s', async (label, replies, level, issues) => {
  const { default: library } = await import('@/views/Fingerprint.vue')
  const vm = await open(library, shallowMount)
  vm.showImportDialog()
  vm.importFiles = replies.map(() => ({ name: 'fixture', content: 'example' }))
  for (const reply of replies) {
    if (reply) request.post.mockResolvedValueOnce(reply)
    else request.post.mockRejectedValueOnce(new Error('offline'))
  }
  await vm.handleImportFingerprints()
  expect(ElMessageBox.alert).not.toHaveBeenCalled()
  if (issues.length) {
    expect(vm.importResults.custom.type).toBe(level)
    expect(vm.importResults.custom.message.split('\n')).toEqual([label, ...issues.map(index => '请核对第 ' + index + ' 个文件')])
    expect(feedback[level]).not.toHaveBeenCalled()
  } else {
    expect(feedback[level]).toHaveBeenCalledExactlyOnceWith(label)
    expect(vm.importResults.custom).toBeNull()
  }
  expect(vm.importDialogVisible).toBe(issues.length > 0)
})
