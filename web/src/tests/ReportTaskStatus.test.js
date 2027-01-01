import { beforeEach, expect, test, vi } from 'vitest'
import { reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zhCN from '@/i18n/locales/zh-CN.json'
import { getReportDetail, getPeriodicReport } from '@/api/report'
import { readFileSync } from 'node:fs'
import JSZip from 'jszip'
import { Blob as NodeBlob } from 'node:buffer'
import { validateWorkbook } from '@/components/report/download'
import Report from '@/views/Report.vue'

const route = reactive({ query: {} })
beforeEach(() => { route.query = { taskId: 'example-task' } })
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ canAccess: () => true, isCurrentLogin: () => true }) }))
vi.mock('@/api/task', () => ({ getTaskList: vi.fn() }))
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push: vi.fn() })
}))
vi.mock('@/api/report', () => ({
  getReportDetail: vi.fn(),
  exportReport: vi.fn(),
  getPeriodicReport: vi.fn(),
  exportPeriodicReport: vi.fn()
}))

test.each(['PARTIAL', 'SUCCESS'])('任务报告仅在部分完成时提示结果不完整，状态为 %s', async status => {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })
  getReportDetail.mockResolvedValueOnce({
    code: 0,
    data: { taskId: 'example-task', taskName: '测试任务', versionId: 'v1', status, assetCount: 0, vulCount: 0, dirScanCount: 0 }
  })
  const wrapper = mount(Report, { global: { plugins: [i18n, ElementPlus], stubs: { ElTabs: true } } })
  try {
    await flushPromises()
    const header = wrapper.get('.report-header')
    const tag = header.get('.title-section .el-tag')
    if (status === 'PARTIAL') {
      expect(tag.text()).toBe('部分完成')
      expect(tag.classes()).toContain('el-tag--warning')
      expect(header.get('.el-alert').text()).toContain(zhCN.task.partialHint)
    } else {
      expect(tag.text()).toBe('已完成')
      expect(header.find('.el-alert').exists()).toBe(false)
    }
  } finally {
    wrapper.unmount()
  }
})

function render() {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN } })
  return mount(Report, { global: { plugins: [i18n, ElementPlus], stubs: { ElTabs: true, ElDatePicker: true } } })
}
test('同一路由切换任务，旧响应不能覆盖新报告，缺项不能导出', async () => {
  let finish
  getReportDetail.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
  const wrapper = render()
  try {
    getReportDetail.mockResolvedValueOnce({ code: 0, data: {
      taskId: 'second', taskName: '第二项', status: 'SUCCESS', assetCount: 8, dirScanCount: 0, vulCount: 0, unavailable: ['vuls']
    } })
    route.query = { taskId: 'second' }
    await flushPromises()
    finish({ code: 0, data: { taskName: '旧任务', versionId: 'old' } })
    await flushPromises()
    expect(wrapper.get('.title-section').text()).toContain('第二项')
    expect(wrapper.findAll('.stat-number').map(item => item.text())).toEqual(['8', '—', '0'])
    expect(wrapper.get('.action-section .el-button--primary').attributes('disabled')).toBeDefined()
    expect(wrapper.get('.report-notice').text()).toContain('漏洞列表')
  } finally { wrapper.unmount() }
})

test.each([[404, 'notFound'], [500, 'loadReportFailed'], ['ECONNABORTED', 'timeout']])('报告查询失败单独识别 %s', async (code, message) => {
  getReportDetail.mockRejectedValueOnce({ code })
  const wrapper = render()
  try {
    await flushPromises()
    expect(wrapper.get('.report-notice').text()).toContain(zhCN.report[message])
    expect(wrapper.find('.report-header').exists()).toBe(false)
  } finally { wrapper.unmount() }
})

test.each(['STARTED', 'FAILURE', 'REVOKED', 'PAUSED', 'STOPPED'])('%s 任务只读预览，不可生成版本或下载', async status => {
  getReportDetail.mockResolvedValueOnce({ code: 0, data: {
    taskId: 'example-task', taskName: '预览任务', status, source: 'current', evidenceState: 'preview',
    assetCount: 0, vulCount: 0, dirScanCount: 0
  } })
  const wrapper = render()
  try {
    await flushPromises()
    expect(wrapper.text()).toContain('预览任务')
    expect(wrapper.get('.report-notice').text()).toMatch(/仅供预览|仅供诊断/)
    expect(wrapper.findAll('.action-section button')).toHaveLength(1)
    expect(wrapper.get('.action-section button').attributes('disabled')).toBeDefined()
    expect(getPeriodicReport).not.toHaveBeenCalled()
  } finally { wrapper.unmount() }
})

test('拒绝 JSON 错误和伪装成工作簿的文本', async () => {
  const type = 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'
  const invalid = JSON.stringify({ code: 500, msg: 'export error' })
  expect(await validateWorkbook(new NodeBlob([invalid], { type: 'application/json' }), 'version-a')).toBe(false)
  expect(await validateWorkbook(new NodeBlob([invalid], { type }), 'version-a')).toBe(false)
  expect(await validateWorkbook(new NodeBlob([Uint8Array.of(80, 75, 3, 4), new Uint8Array(32)], { type }), 'version-a')).toBe(false)
  const workbook = readFileSync('e2e/fixtures/report.xlsx')
  expect(await validateWorkbook(new NodeBlob([workbook], { type }), 'version-a')).toBe(true)
  expect(await validateWorkbook(new NodeBlob([workbook.subarray(0, -40)], { type }), 'version-a')).toBe(false)
  const zip = await new JSZip().file('hello.txt', 'hello').generateAsync({ type: 'uint8array' })
  expect(await validateWorkbook(new NodeBlob([zip], { type }), 'version-a')).toBe(false)
})
