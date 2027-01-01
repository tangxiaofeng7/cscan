import { expect, test, vi, beforeEach } from 'vitest'
import { reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zhCN from '@/i18n/locales/zh-CN.json'
import { getReportDetail, getPeriodicReport } from '@/api/report'
import Report from '@/views/Report.vue'
import { reportConclusion, reportLabels } from './labels'
import { canExportVersion, matchesPreview } from './preview'

const route = reactive({ query: {} })
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ push: vi.fn() }) }))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ canAccess: () => true, isCurrentLogin: () => true }) }))
vi.mock('@/api/task', () => ({ getTaskList: vi.fn() }))
vi.mock('@/api/report', () => ({
  getReportDetail: vi.fn(), getPeriodicReport: vi.fn(), exportReport: vi.fn(), exportPeriodicReport: vi.fn()
}))
beforeEach(() => {
  vi.clearAllMocks()
  route.query = { taskId: 'task-A' }
})
const task = {
  taskId: 'task-A', status: 'SUCCESS', taskName: '记录甲', source: 'execution', versionId: 'v1',
  assetCount: 1, vulCount: 0, dirScanCount: 0, evidenceState: 'captured', evidenceAt: '2026-11-18 12:34:56',
  vulnerabilityConclusion: 'NO_FINDINGS'
}
function render() {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })
  return mount(Report, { global: { plugins: [i18n, ElementPlus], stubs: { ElTabs: true, ElDatePicker: true } } })
}

test.each([
  [{ status: 'COMPLETED', evidenceState: 'unverified', source: 'current', versionId: '' }, '历史任务已结束'],
  [{ evidenceState: 'incomplete', versionId: '' }, '未能核实一致'],
  [{ source: 'current', evidenceState: 'unverified', versionId: '' }, '历史明细不全']
])('历史或证据不足的任务禁止正式导出 %s', async (overrides, message) => {
  getReportDetail.mockResolvedValueOnce({ code: 0, data: { ...task, ...overrides } })
  const wrapper = render()
  try {
    await flushPromises()
    expect(wrapper.get('.report-notice').text()).toContain(message)
    expect(wrapper.text()).not.toContain('任务尚未完成')
    expect(wrapper.get('.report-conclusion').text()).not.toContain('在已评估范围内未发现风险')
    expect(wrapper.find('.snapshot-limit').exists()).toBe(false)
    expect(wrapper.get('.action-section .el-button--primary').attributes('disabled')).toBeDefined()
  } finally { wrapper.unmount() }
})

test('当前台账独立请求，切回留证不混用数据', async () => {
  const data = { ...task, taskName: '现有台账', versionId: '', evidenceState: 'ledger', source: 'current', evidenceAt: '' }
  getReportDetail.mockResolvedValueOnce({ code: 0, data: task })
    .mockResolvedValueOnce({ code: 0, data }).mockResolvedValueOnce({ code: 0, data: task })
  const wrapper = render()
  try {
    await flushPromises()
    expect(wrapper.get('.report-conclusion').text()).toContain('在已评估范围内未发现风险')
    expect(wrapper.get('.report-conclusion').text()).toContain('原任务评估结论')
    expect(wrapper.get('.snapshot-limit').text()).toContain('无法排除等量替换')
    expect(wrapper.get('.version-info').text()).toContain('按时间范围及资产、风险数量核对')
    expect(wrapper.get('.version-info').text()).toContain(task.evidenceAt)
    await wrapper.get('.report-context button').trigger('click')
    await flushPromises()
    expect(getReportDetail).toHaveBeenLastCalledWith({ taskId: 'task-A', current: true })
    expect(wrapper.get('.report-header').text()).toContain('现有台账')
    expect(wrapper.find('.action-section .el-button--primary').exists()).toBe(false)
    expect(wrapper.find('.report-conclusion').exists()).toBe(false)
    expect(wrapper.find('.snapshot-limit').exists()).toBe(false)
    await wrapper.get('.report-context button').trigger('click')
    await flushPromises()
    expect(getReportDetail).toHaveBeenLastCalledWith({ taskId: 'task-A', refresh: false })
    expect(wrapper.get('.report-header').text()).toContain('记录甲')
    expect(wrapper.get('.version-info').text()).toContain('v1')
  } finally { wrapper.unmount() }
})

test('切换当前台账收到错号数据后清除旧上下文与无效切换入口', async () => {
  getReportDetail.mockResolvedValueOnce({ code: 0, data: task }).mockResolvedValueOnce({
    code: 0, data: { ...task, taskId: 'task-B', source: 'current', evidenceState: 'ledger', versionId: '' }
  })
  const wrapper = render()
  try {
    await flushPromises()
    await wrapper.get('.report-context button').trigger('click')
    await flushPromises()
    expect(wrapper.get('.report-notice').text()).toContain(zhCN.report.versionMismatch)
    expect(wrapper.find('.report-context,.report-header,.report-notice button').exists()).toBe(false)
    expect(getReportDetail).toHaveBeenCalledTimes(2)
  } finally { wrapper.unmount() }
})

test.each(['zh-CN', 'en-US'])('仅来源一致且无缺项时可引用原任务结论 %s', locale => {
  const labels = reportLabels(locale)
  expect(reportConclusion(task, labels)).toBe(labels.clear)
  for (const change of [
    { source: 'current' }, { evidenceAt: '' }, { status: 'PARTIAL' },
    { unavailable: ['vuls'] }, { vulCount: 1 }, { vuls: [{}] }
  ]) {
    expect(reportConclusion({ ...task, ...change }, labels)).toBe(labels.noEvidence)
  }
})

test.each([
  ['matched', 'contentMatched'], ['recorded', 'contentRecorded'], ['legacy', 'contentLegacy'], [undefined, 'contentUnknown']
])('个人版本核对状态 %s 与原始证据限制分别显示', async (contentCheck, key) => {
  getReportDetail.mockResolvedValueOnce({ code: 0, data: { ...task, contentCheck } })
  const wrapper = render()
  try {
    await flushPromises()
    expect(wrapper.get('.body-check').text()).toBe(zhCN.report[key])
    expect(wrapper.get('.snapshot-limit').text()).toContain('无法排除等量替换')
  } finally { wrapper.unmount() }
})

test.each([
  { vulnerabilityConclusion: 'FINDINGS' },
  { status: 'PARTIAL' },
  { vulnerabilityConclusion: 'unexpected' },
  { vulStats: { unknown: 1 } },
  { vulStats: { low: -1 } },
  { vulStats: { unexpected: 0 } },
  { vulCount: 1, vuls: [{ severity: 'high' }], vulnerabilityConclusion: 'FINDINGS', vulStats: { medium: 1 } },
  { vulCount: 1, vuls: [{ severity: 'low' }], vulnerabilityConclusion: 'FINDINGS', vulStats: {} },
  { vulCount: 1, vuls: [] },
  { vulCount: 0, vuls: [{}] },
  { contentCheck: 'failed' }
])('结论、明细或状态矛盾，不能展示或下载 %#', changes => {
  const data = { ...task, ...changes }
  expect(matchesPreview(data, { versionId: task.versionId }, false)).toBe(false)
  expect(canExportVersion(data, false)).toBe(false)
})

test.each([
  { vulnerabilityConclusion: 'FINDINGS', status: 'PARTIAL', vulCount: 1, vuls: [{ severity: ' High ' }], vulStats: { high: 1 } },
  { vulnerabilityConclusion: 'FINDINGS', vulCount: 1, vuls: [{ severity: 'other' }], vulStats: { unknown: 1 } },
  { vulnerabilityConclusion: 'PARTIALLY_EVALUATED', status: 'PARTIAL', vulStats: {} },
  { vulnerabilityConclusion: 'NOT_EVALUATED', status: 'SUCCESS' }
])('摘要与明细一致可核对原记录，兼容未提供分级的旧版本 %#', changes => {
  const data = { ...task, ...changes }
  expect(matchesPreview(data, { versionId: task.versionId }, false)).toBe(true)
  expect(canExportVersion(data, false)).toBe(true)
})

test.each(['periodic', 'certs'])('旧版 %s 链接不能读取或生成其他类型的报告', async kind => {
  route.query = { kind, versionId: 'old' }
  const wrapper = render()
  try {
    await flushPromises()
    expect(wrapper.text()).toContain(zhCN.report.invalidLink)
    expect(wrapper.find('.report-header, .periodic-form, .version-info').exists()).toBe(false)
    expect(getReportDetail).not.toHaveBeenCalled()
    expect(getPeriodicReport).not.toHaveBeenCalled()
  } finally { wrapper.unmount() }
})
