import { Blob } from 'node:buffer'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import Report from '@/views/Report.vue'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import { getReportDetail, getPeriodicReport, exportReport } from '@/api/report'
import { validateWorkbook, downloadFile } from '@/components/report/download'
import { usePageRefresh } from '@/composables/usePageRefresh'

const route = reactive({ query: {} })
const user = reactive({
  token: 'fixture', role: 'reviewer', userId: 'a', loginSessionId: 'first', permitted: true,
  current: true, canAccess() { return this.permitted }, isCurrentLogin() { return this.current }
})
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn() }) }))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('@/api/task', () => ({ getTaskList: vi.fn() }))
vi.mock('@/api/report', () => ({
  getReportDetail: vi.fn(), exportReport: vi.fn(), getPeriodicReport: vi.fn(), exportPeriodicReport: vi.fn()
}))
vi.mock('@/components/report/download', () => ({ downloadFile: vi.fn(), validateWorkbook: vi.fn() }))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))

const task = {
  taskId: 'a', versionId: 'v1', taskName: '上个账号的标题', source: 'execution', status: 'SUCCESS',
  evidenceState: 'captured', evidenceAt: '2026-11-18 12:34:56', vulnerabilityConclusion: 'NO_FINDINGS',
  assetCount: 0, vulCount: 0, dirScanCount: 0
}
const mockFile = { type: 'application/octet-stream', size: 8000 }
let view
function render(locale = 'zh-CN') {
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  view = mount(Report, { global: { plugins: [i18n, ElementPlus], stubs: { ElTabs: true, ElDatePicker: true } } })
}
function waitForReply(mock) {
  let resolve
  mock.mockReturnValueOnce(new Promise(done => { resolve = done }))
  return value => resolve(value)
}
const exportButton = () => view.get('.action-section .el-button--primary')
beforeEach(() => {
  vi.resetAllMocks()
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
  vi.spyOn(feedback, 'error').mockImplementation(() => {})
  Object.assign(user, { token: 'fixture', role: 'reviewer', userId: 'a', loginSessionId: 'first', permitted: true, current: true })
  route.query = { kind: 'task', versionId: task.versionId }
  getReportDetail.mockResolvedValue({ code: 0, data: { ...task } })
  validateWorkbook.mockResolvedValue(true)
  exportReport.mockResolvedValue(mockFile)
})
afterEach(() => {
  view?.unmount()
  vi.restoreAllMocks()
})

test('全局刷新重读指定历史版本，页签内容消失时回到概览', async () => {
  render()
  await flushPromises()
  view.vm.activeTab = 'dirscan'
  await usePageRefresh.mock.lastCall[0]()
  expect(getReportDetail.mock.calls).toEqual([[{ versionId: 'v1' }], [{ versionId: 'v1' }]])
  expect(view.vm.activeTab).toBe('overview')
})

test('刷新和失败重试只读取原版本，旧周期链接不能触发读取或重新生成', async () => {
  getReportDetail.mockResolvedValueOnce({ code: 0, data: task }).mockResolvedValueOnce({ code: 500 })
  render()
  await flushPromises()
  await usePageRefresh.mock.lastCall[0]()
  await view.get('.report-notice button').trigger('click')
  await flushPromises()
  expect(view.get('.version-info').text()).toContain(task.versionId)
  expect(getReportDetail.mock.calls).toEqual(Array(3).fill([{ versionId: task.versionId }]))

  for (const period of ['weekly', 'monthly']) {
    route.query = { kind: 'periodic', versionId: task.versionId, period }
    await flushPromises()
    await usePageRefresh.mock.lastCall[0]()
    expect(view.find('.version-info').exists()).toBe(false)
  }
  expect(getReportDetail).toHaveBeenCalledTimes(3)
  expect(getPeriodicReport).not.toHaveBeenCalled()
})

test('全局刷新和失败重试复用任务报告，不请求强制生成版本', async () => {
  route.query = { taskId: task.taskId }
  getReportDetail.mockResolvedValueOnce({ code: 0, data: task }).mockResolvedValueOnce({ code: 500 })
  render()
  await flushPromises()
  await usePageRefresh.mock.lastCall[0]()
  await view.get('.report-notice button').trigger('click')
  await flushPromises()
  expect(getReportDetail.mock.calls).toEqual(Array(3).fill([{ taskId: task.taskId, refresh: false }]))
  expect(view.text()).not.toMatch(/生成新版本|生成新参考版|周期报告/)
  expect(view.get('.version-info').text()).toContain(task.versionId)
  expect(getPeriodicReport).not.toHaveBeenCalled()
})

test.each([
  ['token', 'second'], ['role', 'user'], ['userId', 'b'], ['loginSessionId', 'second'], ['loginRevision', 1], ['permitted', false]
])('切换 %s 后不展示旧版本，也不自动按旧查询重新读取', async (key, value) => {
  const finish = waitForReply(getReportDetail)
  render()
  user[key] = value
  finish({ code: 0, data: task })
  await flushPromises()
  expect(view.text()).toContain(zh.report.sessionChanged)
  expect(view.text()).not.toContain(task.taskName)
  expect(view.find('.version-info').exists()).toBe(false)
  expect(view.get('.report-notice a').attributes('href')).toBe('/report')
  user.permitted = true
  route.query = { taskId: 'second' }
  await flushPromises()
  expect(getReportDetail).toHaveBeenCalledTimes(1)
})

test.each(['等待文件', '核对版本', '后台换账号未分发事件'])('%s时不再接收上个会话的文件或通知', async phase => {
  const waitForFile = phase === '等待文件'
  const finish = waitForReply(waitForFile ? exportReport : validateWorkbook)
  render()
  await flushPromises()
  await exportButton().trigger('click')
  await flushPromises()
  expect(exportReport).toHaveBeenCalledWith({ taskId: task.taskId, versionId: 'v1' })
  if (phase === '后台换账号未分发事件') user.current = false
  else user.loginSessionId = 'another'
  finish(waitForFile ? mockFile : true)
  await flushPromises()
  expect(view.text()).toContain(zh.report.sessionChanged)
  expect(view.text()).not.toContain(task.taskName)
  expect(validateWorkbook).toHaveBeenCalledTimes(waitForFile ? 0 : 1)
  expect(downloadFile).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
})

test.each([401, 403, 404, 409])('导出 HTTP %i 后移除旧预览并终止自动重试', async status => {
  exportReport.mockRejectedValueOnce({ response: { status } })
  render()
  await flushPromises()
  await exportButton().trigger('click')
  await flushPromises()
  expect(view.find('.version-info').exists()).toBe(false)
  expect(view.text()).not.toContain(task.taskName)
  expect(view.get('.report-notice').find('button').exists()).toBe(false)
  expect(feedback.error).not.toHaveBeenCalled()
  expect(downloadFile).not.toHaveBeenCalled()
  await usePageRefresh.mock.lastCall[0]()
  expect(getReportDetail).toHaveBeenCalledTimes(1)
})

test.each([
  ['zh-CN', 422, '报告中有文本超出 Excel 单元格长度限制，未生成文件', '超出 Excel 单元格长度限制'],
  ['en-US', 422, '报告中有文本超出 Excel 单元格长度限制，未生成文件', 'Excel cell length limit'],
  ['en-US', 200, '明细行数超出 Excel 限制，未生成文件', 'Excel row limit'],
  ['zh-CN', 429, 'Too many requests', '导出请求过于频繁'],
  ['en-US', 500, '报告处理失败，请重试', en.error.serviceUnavailable],
  ['zh-CN', 502, 'Bad gateway', zh.error.serviceUnavailable],
  ['en-US', 504, 'timeout', en.report.timeout],
])('导出错误只显示一次本地化原因 %s %i', async (locale, status, msg, reason) => {
  const data = new Blob([JSON.stringify({ code: status === 200 ? 422 : status, msg })], { type: 'application/json' })
  if (status === 200) exportReport.mockResolvedValueOnce(data)
  else exportReport.mockRejectedValueOnce({ response: { status, data } })
  render(locale)
  await flushPromises()
  await exportButton().trigger('click')
  await flushPromises()
  expect(feedback.error).toHaveBeenCalledOnce()
  expect(feedback.error).toHaveBeenCalledWith(expect.stringContaining(reason))
  expect(feedback.success).not.toHaveBeenCalled()
  expect(downloadFile).not.toHaveBeenCalled()
  expect(validateWorkbook).not.toHaveBeenCalled()
  expect(exportButton().attributes('disabled')).toBeUndefined()
})

test('解析下载错误期间切换账号，不向新账号显示旧通知', async () => {
  const text = vi.fn()
  const finish = waitForReply(text)
  exportReport.mockRejectedValueOnce({ response: { status: 422, data: { type: 'application/json', size: 12, text } } })
  render()
  await flushPromises()
  await exportButton().trigger('click')
  await flushPromises()
  expect(text).toHaveBeenCalledOnce()
  user.loginSessionId = 'another'
  finish('{"code":422}')
  await flushPromises()
  expect(feedback.error).not.toHaveBeenCalled()
  expect(downloadFile).not.toHaveBeenCalled()
})

test('英文应用来源包含自定义数量与多种来源，保留用户自定义名称', async () => {
  render('en-US')
  await flushPromises()
  expect(view.vm.getAppSource('Item[httpx+wappalyzer+custom(a,b)+builtin]')).toBe(
    'Detected by httpx + Detected by Wappalyzer + Custom fingerprints (2) + Built-in fingerprint')
  expect(view.vm.getAppSource('Item[custom(a)]')).toBe('Custom fingerprint (1)')
  expect(view.vm.getAppSource('Item[local]')).toBe('local')
  expect(view.vm.getAppSource('Item')).toBe('Unknown source')
})

test.each([
  { kind: 'task', versionId: ['v1', 'v2'] }, { kind: 'task', versionId: '0' },
  { taskId: '' }, { kind: 'periodic', taskId: 'a' }, { kind: 'history', versionId: 'v1' }
])('重复或矛盾的版本链接只显示说明 %j', async query => {
  route.query = query
  render()
  await flushPromises()
  expect(view.text()).toContain(zh.report.invalidLink)
  expect(getReportDetail).not.toHaveBeenCalled()
  expect(getPeriodicReport).not.toHaveBeenCalled()
})

test.each([{ taskId: '' }, { taskId: 'b' }, { versionId: 'v2' }, { kind: 'periodic' }, { evidenceState: 'ledger' }])(
  '同时给出记录与版本时核对两者，异常回执不展示 %j', async patch => {
    route.query = { taskId: 'a', versionId: 'v1' }
    getReportDetail.mockResolvedValueOnce({ code: 0, data: { ...task, ...patch } })
    render()
    await flushPromises()
    expect(getReportDetail).toHaveBeenCalledWith({ taskId: 'a', versionId: 'v1' })
    expect(view.text()).toContain(zh.report.versionMismatch)
    expect(view.text()).not.toContain(task.taskName)
    expect(view.find('.version-info').exists()).toBe(false)
  }
)

test.each(['zh-CN', 'en-US'])('缺少来源的历史内容只读且不下结论 %s', async locale => {
  getReportDetail.mockResolvedValueOnce({ code: 0, data: { ...task, source: '' } })
  render(locale)
  await flushPromises()
  expect(view.text()).toContain((locale === 'zh-CN' ? zh : en).report.unknownSource)
  expect(view.find('.version-source').exists()).toBe(false)
  expect(view.text()).not.toMatch(/未发现风险|No findings within/)
  expect(exportButton().attributes('disabled')).toBeDefined()
})

test('合法旧台账版本可导出参考版，不引用结束快照结论', async () => {
  getReportDetail.mockResolvedValueOnce({ code: 0, data: { ...task, source: 'current', evidenceState: '', evidenceAt: '' } })
  render()
  await flushPromises()
  expect(view.get('.version-source').text()).toBe('台账参考版')
  expect(view.get('.report-conclusion').text()).toContain('证据不足')
  expect(exportButton().text()).toContain('导出参考版')
  await exportButton().trigger('click')
  await flushPromises()
  expect(validateWorkbook).toHaveBeenCalledWith(mockFile, 'v1', false)
  expect(downloadFile).toHaveBeenCalledTimes(1)
})
