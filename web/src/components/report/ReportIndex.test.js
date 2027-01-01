import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import ElementPlus from 'element-plus'
import zhCN from '@/i18n/locales/zh-CN.json'
import enUS from '@/i18n/locales/en-US.json'
import { useUserStore } from '@/stores/user'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { exportReport, getReportHistory, getCurrentCertAlerts, getReportDetail, getPeriodicReport } from '@/api/report'
import { downloadFile, validateWorkbook } from './download'
import { feedback } from '@/utils/feedback'
import { clearTaskFilters, readTaskFilters, unavailableTaskFilters } from '@/utils/taskListQuery'
import Report from '@/views/Report.vue'
import ReportIndex from './ReportIndex.vue'

vi.mock('@/stores/user', () => ({ useUserStore: vi.fn() }))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))
vi.mock('./download', () => ({ downloadFile: vi.fn(), validateWorkbook: vi.fn() }))
vi.mock('@/utils/feedback', () => ({ feedback: { success: vi.fn(), error: vi.fn(), warning: vi.fn() } }))
vi.mock('@/api/report', () => ({
  getReportHistory: vi.fn(), getCurrentCertAlerts: vi.fn(), getReportDetail: vi.fn(),
  getPeriodicReport: vi.fn(), exportReport: vi.fn()
}))

const task = {
  taskId: 'task-a', taskName: '示例任务', target: 'example.test', createTime: '2026-02-01 08:00:00',
  status: 'SUCCESS', statusSource: 'recorded', source: 'execution', assetCount: 8, vulCount: 0
}
const second = { ...task, taskId: 'task-b', target: 'other.test' }
const saved = { ...task, versionId: 'version-a', taskName: '个人报告', generatedAt: '2026-02-01 10:00:00' }
const detail = {
  ...task, versionId: saved.versionId, evidenceAt: saved.generatedAt, evidenceState: 'captured',
  dirScanCount: 0, vulnerabilityConclusion: 'NO_FINDINGS'
}
const result = (...list) => ({ code: 0, scope: 'tasks', list, total: list.length })
const personal = (...list) => ({ ...result(...list), scope: 'saved' })
const firstRequest = { kind: 'task', byTask: true, page: 1, pageSize: 15 }
const file = { size: 1234, type: 'application/octet-stream' }
let user, router, i18n, wrapper

beforeEach(() => {
  vi.resetAllMocks()
  user = reactive({
    userId: 'first', token: 'test', loginSessionId: 'session-a', role: 'user', tasks: true, active: true,
    canAccess(path) { return path === '/report' || (['/task', '/task/detail'].includes(path) && this.tasks) },
    isCurrentLogin() { return this.active }
  })
  useUserStore.mockReturnValue(user)
  getReportHistory.mockResolvedValue(result(task))
  getReportDetail.mockResolvedValue({ code: 0, data: detail })
  exportReport.mockResolvedValue(file)
  validateWorkbook.mockResolvedValue(true)
  router = createRouter({
    history: createMemoryHistory(),
    routes: ['/report', '/task', '/task/detail'].map(path => ({ path, component: { template: '<div />' } }))
  })
  i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN, 'en-US': enUS } })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  vi.unstubAllGlobals()
  clearTaskFilters()
})
async function render(query = {}, component = ReportIndex) {
  wrapper?.unmount()
  await router.push({ path: '/report', query })
  wrapper = mount(component, {
    attachTo: document.body,
    global: { plugins: [router, i18n, ElementPlus], stubs: { ElTabs: true } }
  })
  await flushPromises()
}
async function search(name) {
  const input = wrapper.get('.report-toolbar input')
  await input.setValue(name)
  await input.trigger('keydown.enter')
  await flushPromises()
}
function waitFor(mock) {
  let resolve
  mock.mockImplementationOnce(() => new Promise(done => { resolve = done }))
  return value => resolve(value)
}
const refresh = () => usePageRefresh.mock.lastCall[0]()

describe('一个主任务对应一个报告', () => {
  test('默认首页直达任务报告，同名不同 ID 保留两条，不批量读取正文', async () => {
    getReportHistory.mockResolvedValueOnce(result(task, { ...second, archived: true }))
    await render({}, Report)
    expect(getReportHistory.mock.calls).toEqual([[firstRequest]])
    expect(getReportDetail).not.toHaveBeenCalled()
    expect(getCurrentCertAlerts).not.toHaveBeenCalled()
    expect(getPeriodicReport).not.toHaveBeenCalled()
    expect(wrapper.text()).not.toMatch(/周期报告|周报|月报|日报|证书提醒|生成新版本|从任务生成|版本号/)
    expect(wrapper.findAll('tbody tr')).toHaveLength(2)
    expect(wrapper.text()).toContain(zhCN.report.archived)
    expect(wrapper.findAll('tbody tr')[0].findAll('.metric').map(cell => cell.text())).toEqual(['资产 8', '漏洞 0', '目录 —'])
    await wrapper.findAll('.open-report')[1].trigger('click', { detail: 1 })
    await flushPromises()
    expect(router.currentRoute.value.query).toEqual({ taskId: second.taskId, from: 'reports' })
    expect(getReportDetail).toHaveBeenCalledWith({ taskId: second.taskId, refresh: false })
    expect(wrapper.text()).toContain(zhCN.report.versionMismatch)
  })

  test.each(['CREATED', 'PENDING', 'STARTED', 'PAUSED', 'STOPPED', 'REVOKED', 'FAILURE', 'COMPLETED'])(
    '%s 仅打开预览，不直接导出', async status => {
      getReportHistory.mockResolvedValueOnce(result({ ...task, status, source: 'preview' }))
      await render()
      expect(wrapper.get('.open-report').text()).toBe(zhCN.report.preview)
      expect(wrapper.find('.row-download').exists()).toBe(false)
      await wrapper.get('.open-report').trigger('click', { detail: 1 })
      expect(wrapper.emitted('open')).toEqual([[{ taskId: task.taskId }, false]])
    }
  )

  test.each(['inferred', 'unknown', undefined])('不把 %s 来源状态作为成功依据', async statusSource => {
    getReportHistory.mockResolvedValueOnce(result({ ...task, statusSource }))
    await render()
    expect(wrapper.get('tbody .report-status').text()).toBe(zhCN.task.statusUnverified)
    expect(wrapper.find('.row-download').exists()).toBe(false)
  })

  test('仅报告权限用本人已保存报告，按任务与保存编号共同打开', async () => {
    user.tasks = false
    getReportHistory.mockResolvedValueOnce(personal(saved))
    await render({}, Report)
    expect(wrapper.text()).toContain(zhCN.report.savedHint)
    expect(wrapper.text()).toContain(saved.generatedAt)
    expect(wrapper.text()).not.toContain(saved.versionId)
    expect(wrapper.text()).not.toContain(task.target)
    await wrapper.get('.open-report').trigger('click')
    await flushPromises()
    expect(getReportDetail).toHaveBeenCalledWith({ taskId: saved.taskId, versionId: saved.versionId })
    expect(wrapper.find('.report-context').exists()).toBe(false)
  })

  test.each([{ ...task, taskId: '' }, { ...task, vulCount: -1 }, { ...task, period: 'weekly' },
    { ...task, kind: 'periodic' }, { ...task, invalid: true }, { ...task, versionId: 'unexpected' }])(
    '损坏或不属于任务模式的行仅占位 %#', async row => {
      getReportHistory.mockResolvedValueOnce(result(row, second))
      await render()
      const [invalid, valid] = wrapper.findAll('tbody tr')
      expect(invalid.text()).toBe(zhCN.report.invalidRow)
      expect(invalid.find('button').exists()).toBe(false)
      expect(valid.text()).toContain(second.target)
    }
  )

  test.each([undefined, '', '  ', ' v1', 'v1 ', '0000', ['v1'], { id: 'v1' }])('个人报告缺少有效版本号 %#', async versionId => {
    user.tasks = false
    getReportHistory.mockResolvedValueOnce(personal({ ...saved, versionId }))
    await render()
    expect(wrapper.get('tbody tr').text()).toBe(zhCN.report.invalidRow)
    expect(wrapper.find('tbody button').exists()).toBe(false)
  })

  test.each([result(task, task), { ...result(task), scope: undefined }, { ...result(task), total: -1 }])(
    '异常列表不能以重复行或错误总数展示 %#', async response => {
      getReportHistory.mockResolvedValueOnce(response)
      await render()
      expect(wrapper.get('.el-alert').text()).toContain(zhCN.report.loadReportFailed)
      expect(wrapper.find('table').exists()).toBe(false)
    }
  )

  test('空列表与搜索无结果分开提示，清除后重新请求第一页', async () => {
    getReportHistory.mockResolvedValue(result())
    await render()
    expect(wrapper.text()).toContain(zhCN.report.noTasks)
    await search('empty')
    expect(wrapper.text()).toContain(zhCN.report.noMatches)
    await wrapper.get('.empty-list button').trigger('click', { detail: 0 })
    await flushPromises()
    expect(getReportHistory).toHaveBeenLastCalledWith(firstRequest)
    expect(document.activeElement).toBe(wrapper.get('.report-toolbar input').element)
    i18n.global.locale.value = 'en-US'
    await flushPromises()
    expect(wrapper.text()).toContain(enUS.report.noTasks)
  })
})

describe('报告筛选及权限', () => {
  test('输入法选词和松开回车不重复提交查询', async () => {
    await render()
    const input = wrapper.get('.report-toolbar input')
    await input.setValue('未完成')
    await input.trigger('keydown.enter', { isComposing: true })
    await input.trigger('keyup.enter')
    expect(getReportHistory).toHaveBeenCalledOnce()
  })

  test('搜索在服务端分页前生效，条件仅用会话引用传递', async () => {
    getReportHistory.mockResolvedValue({ ...result(task), total: 16 })
    await render({ status: 'PARTIAL' })
    await search('  internal-name  ')
    const { fullPath, query } = router.currentRoute.value
    expect(query.reportFilters).toMatch(/^[a-f0-9]{24}$/)
    expect(fullPath).not.toContain('internal-name')
    expect(readTaskFilters(user, query.reportFilters).name).toBe('internal-name')
    await wrapper.get('.report-toolbar input').setValue('未提交条件')
    await wrapper.get('.btn-next').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query).toEqual({ status: 'PARTIAL', reportFilters: query.reportFilters, page: '2' })
    expect(getReportHistory).toHaveBeenLastCalledWith({ ...firstRequest, page: 2, keyword: 'internal-name', status: 'PARTIAL' })
    await render({ ...query, page: '99' })
    expect(wrapper.get('.report-toolbar input').element.value).toBe('internal-name')
    expect(router.currentRoute.value.query.page).toBe('2')
    user.loginSessionId = 'other'
    getReportHistory.mockClear()
    await render(query)
    expect(wrapper.get('.filter-notice').text()).toBe(zhCN.task.lostFilters)
    expect(wrapper.html()).not.toContain('internal-name')
    expect(getReportHistory).not.toHaveBeenCalled()
  })

  test('浏览器不允许保存时仍可本页搜索，返回不静默扩大查询', async () => {
    vi.stubGlobal('sessionStorage', { getItem: () => null, setItem() { throw new Error('disabled') } })
    await render()
    await search('internal-name')
    const { query } = router.currentRoute.value
    expect(query.reportFilters).toBe(unavailableTaskFilters)
    expect(wrapper.get('.filter-notice').text()).toBe(zhCN.task.temporaryFilters)
    await search('new-name')
    expect(getReportHistory).toHaveBeenLastCalledWith({ ...firstRequest, keyword: 'new-name' })
    getReportHistory.mockClear()
    await render(query)
    expect(wrapper.get('.filter-notice').text()).toBe(zhCN.task.lostFilters)
    expect(getReportHistory).not.toHaveBeenCalled()
    await search('other')
    expect(getReportHistory).toHaveBeenLastCalledWith({ ...firstRequest, keyword: 'other' })
  })

  test.each([{ search: 'private-term' }, { reportFilters: 'bad' }, { taskId: '' }, { versionId: '' }])('不重放旧输入 %#', async query => {
    await render(query)
    expect(getReportHistory).not.toHaveBeenCalled()
    expect(wrapper.get('.report-toolbar input').element.value).toBe('')
  })

  test.each(['userId', 'token', 'role', 'loginSessionId', 'active', 'tasks'])('切换 %s 清空筛选和旧响应，不自动重试', async key => {
    await render()
    await search('internal-name')
    const ref = router.currentRoute.value.query.reportFilters
    const finish = waitFor(getReportHistory)
    const pending = refresh()
    user[key] = ['tasks', 'active'].includes(key) ? false : 'changed'
    finish(result(task))
    await pending
    await flushPromises()
    expect(wrapper.text()).not.toContain(task.taskName)
    expect(wrapper.find('.report-toolbar input').exists()).toBe(false)
    expect(readTaskFilters(user, ref)).toBeNull()
    const calls = getReportHistory.mock.calls.length
    user.tasks = true
    await router.push('/report?page=2')
    await refresh()
    expect(getReportHistory).toHaveBeenCalledTimes(calls)
  })

  test.each(['business', 'http', 'nested', 'scope'])('拒绝访问后停止重试 %s', async kind => {
    if (kind === 'business') getReportHistory.mockResolvedValueOnce({ code: 403 })
    if (kind === 'http') getReportHistory.mockRejectedValueOnce({ response: { status: 403 } })
    if (kind === 'nested') getReportHistory.mockResolvedValueOnce({ ...result(task), data: { ...result(task), code: 403 } })
    if (kind === 'scope') user.tasks = false
    await render()
    await router.push('/report?page=2')
    await flushPromises()
    expect(wrapper.get('.el-alert').text()).toContain(zhCN.report.forbidden)
    expect(wrapper.find('button').exists()).toBe(false)
    expect(getReportHistory).toHaveBeenCalledOnce()
  })

  test('服务异常不显示旧内容，可按原条件重试', async () => {
    getReportHistory.mockResolvedValueOnce({ ...result(task), data: { ...result(task), code: 500 } })
    await render({ status: 'SUCCESS' })
    expect(wrapper.text()).not.toContain(task.taskName)
    await wrapper.get('.el-alert button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(task.taskName)
    expect(getReportHistory).toHaveBeenLastCalledWith({ ...firstRequest, status: 'SUCCESS' })
  })
})

describe('任务报告导出', () => {
  test.each([false, true])('只导出当前行对应的报告，已保存 %s', async personalOnly => {
    if (personalOnly) {
      user.tasks = false
      getReportHistory.mockResolvedValueOnce(personal(saved))
    }
    await render()
    await wrapper.get('.row-download').trigger('click')
    await flushPromises()
    if (personalOnly) expect(getReportDetail).not.toHaveBeenCalled()
    else expect(getReportDetail).toHaveBeenCalledWith({ taskId: task.taskId, refresh: false })
    expect(exportReport).toHaveBeenCalledWith({ taskId: task.taskId, versionId: saved.versionId })
    expect(validateWorkbook).toHaveBeenCalledWith(file, saved.versionId, false)
    expect(downloadFile).toHaveBeenCalledWith(file, expect.stringContaining(saved.versionId))
    expect(feedback.success).toHaveBeenCalledOnce()
  })

  test.each([{ taskId: second.taskId }, { status: 'STARTED', versionId: '' }, { unavailable: ['vuls'] },
    { source: 'current', evidenceState: 'unverified' }, { vulCount: 1 }])('详情错号、已重跑或未核实，中止下载 %#', async patch => {
    getReportDetail.mockResolvedValueOnce({ code: 0, data: { ...detail, ...patch } })
    await render()
    await wrapper.get('.row-download').trigger('click')
    await flushPromises()
    expect(exportReport).not.toHaveBeenCalled()
    expect(downloadFile).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.error.mock.calls.length + feedback.warning.mock.calls.length).toBe(1)
  })

  test.each([401, 403, 404, 409, 500])('下载错误 %i 不接收文件，权限撤销后清空列表', async code => {
    exportReport.mockRejectedValueOnce({ response: { status: code } })
    await render()
    await wrapper.get('.row-download').trigger('click')
    await flushPromises()
    expect(downloadFile).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(wrapper.find('.open-report').exists()).toBe(code === 500)
    if (code === 401 || code === 403) expect(wrapper.find('table').exists()).toBe(false)
    if (code === 409 || code === 404) expect(wrapper.get('.invalid-report').text()).toBe(zhCN.report.invalidRow)
  })

  test.each(['detail', 'export', 'workbook'])('在 %s 阶段切换身份，丢弃在途结果', async phase => {
    const finish = waitFor({ detail: getReportDetail, export: exportReport, workbook: validateWorkbook }[phase])
    await render()
    await wrapper.get('.row-download').trigger('click')
    await flushPromises()
    user.userId = 'other'
    finish({ detail: { code: 0, data: detail }, export: file, workbook: true }[phase])
    await flushPromises()
    if (phase === 'detail') expect(exportReport).not.toHaveBeenCalled()
    expect(downloadFile).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.error).not.toHaveBeenCalled()
  })
})

describe('任务报告导航', () => {
  test.each(['records', 'record-detail'])('从 %s 进入时返回原记录或详情，保留来源页', async from => {
    await render({ taskId: task.taskId, from, page: '3', origin: 'records', status: 'PARTIAL' }, Report)
    await wrapper.get('.page-heading button').trigger('click')
    await flushPromises()
    const route = router.currentRoute.value
    expect(route.path).toBe(from === 'records' ? '/task' : '/task/detail')
    expect(route.query).toMatchObject({ status: 'PARTIAL', page: '3' })
    expect(getReportHistory).not.toHaveBeenCalled()
    if (from === 'record-detail') expect(route.query).toMatchObject({ id: task.taskId, from: 'records' })
  })

  test.each(['records', 'record-detail'])('无 %s 来源权限时只返回报告列表', async from => {
    user.tasks = false
    getReportHistory.mockResolvedValueOnce(personal(saved))
    await render({ from, taskId: task.taskId, versionId: saved.versionId, page: '3' }, Report)
    const back = wrapper.get('.page-heading button')
    expect(back.text()).toBe(zhCN.report.backList)
    await back.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/report')
  })

  async function openPreview(clicks = 0) {
    getReportHistory.mockResolvedValue(result(second, task))
    await render({}, Report)
    const button = wrapper.findAll('.open-report')[1]
    button.element.focus()
    await button.trigger('click', { detail: clicks })
    await flushPromises()
    expect(wrapper.get('.version-info').text()).toContain(detail.versionId)
    return wrapper.get('.page-heading button')
  }

  test('键盘打开和返回后按主任务标识聚焦，列表顺序变化不影响定位', async () => {
    const back = await openPreview()
    expect(document.activeElement).toBe(back.element)
    getReportHistory.mockResolvedValueOnce(result(task, second))
    await back.trigger('click', { detail: 0 })
    await flushPromises()
    expect(document.activeElement).toBe(wrapper.findAll('.open-report')[0].element)
  })

  test('浏览器后退时任务消失，焦点回到标题', async () => {
    await openPreview()
    getReportHistory.mockResolvedValueOnce(result(second))
    router.back()
    await flushPromises()
    expect(document.activeElement).toBe(wrapper.get('h1').element)
  })

  test('鼠标进入和退出时不自动聚焦', async () => {
    const back = await openPreview(1)
    expect(document.activeElement).not.toBe(back.element)
    await back.trigger('click', { detail: 1 })
    await flushPromises()
    expect(document.activeElement).toBe(document.body)
  })

  test.each(['移动焦点', '更换会话'])('列表未返回时%s，迟到的响应不会夺走焦点', async action => {
    const back = await openPreview()
    const finish = waitFor(getReportHistory)
    await back.trigger('click')
    await flushPromises()
    const input = wrapper.get('.report-toolbar input')
    if (action === '移动焦点') input.element.focus()
    else user.loginSessionId = 'other'
    finish(result(task))
    await flushPromises()
    if (action === '移动焦点') {
      expect(wrapper.get('.task-name').text()).toBe(task.taskName)
      expect(document.activeElement).toBe(input.element)
    } else {
      expect(wrapper.text()).toContain(zhCN.report.sessionChanged)
      expect(wrapper.find('.open-report').exists()).toBe(false)
      expect(document.activeElement).toBe(document.body)
    }
  })
})
