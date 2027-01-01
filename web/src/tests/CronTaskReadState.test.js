import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback, toasts } from '@/utils/feedback'
import { useUserStore } from '@/stores/user'
import { getCronTaskList, deleteCronTask, batchDeleteCronTask, runCronTaskNow } from '@/api/crontask'
import CronTask from '@/views/CronTask.vue'
import zhCN from '@/i18n/locales/zh-CN.json'
import enUS from '@/i18n/locales/en-US.json'

vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))
vi.mock('@/stores/user', () => ({ useUserStore: vi.fn() }))
vi.mock('@/api/crontask', () => ({
  getCronTaskList: vi.fn(),
  deleteCronTask: vi.fn(),
  batchDeleteCronTask: vi.fn(),
  toggleCronTask: vi.fn(),
  runCronTaskNow: vi.fn()
}))

let user, wrapper, i18n
beforeEach(() => {
  vi.clearAllMocks()
  user = reactive({ token: 'test', userId: 'first', role: 'user', access: true, canAccess() { return this.access } })
  useUserStore.mockReturnValue(user)
  i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN, 'en-US': enUS } })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  vi.restoreAllMocks()
})

function page(name = '周会', total = 1) {
  return { code: 0, data: { list: [{ id: name, name, status: 'disable' }], total } }
}
async function render() {
  wrapper = mount(CronTask, { global: { plugins: [i18n, ElementPlus] } })
  await flushPromises()
}
function deferred() {
  let resolve
  const promise = new Promise(done => { resolve = done })
  return { promise, resolve }
}

describe('定时计划读取状态', () => {
  test('开关拒绝和回读不符时保留失败提示，重试确认后只标记当前行', async () => {
    const before = page()
    const after = page()
    after.data.list[0].status = 'enable'
    getCronTaskList.mockResolvedValueOnce(before).mockResolvedValueOnce(before).mockResolvedValueOnce(after)
    await render()
    const vm = wrapper.vm
    const save = vi.fn().mockResolvedValueOnce({ code: 0, data: { code: 500, msg: 'private' } })
      .mockResolvedValue({ code: 0 })
    const toggle = () => vm.changePlanStatus(vm.tableData[0], 'enable', save)
    try {
      await Promise.all([toggle(), toggle()])
      expect(save).toHaveBeenCalledTimes(1)
      expect(vm.statusFeedback.has('周会')).toBe(false)
      expect(toasts.value.map(item => item.message)).toEqual([zhCN.feedback.statusFailed])
      await toggle()
      expect(vm.statusFeedback.has('周会')).toBe(false)
      expect(toasts.value.map(item => item.message)).toEqual([zhCN.feedback.statusChanged])
      await toggle()
      expect(vm.statusFeedback.has('周会')).toBe(true)
      expect(vm.toggling.size).toBe(0)
      expect(toasts.value).toEqual([])
    } finally {
      feedback.closeAll()
    }
  })

  test.each([
    ['zh-CN', { code: 0 }, /已提交.*任务记录.*核对/],
    ['en-US', { code: 0, data: { code: 0 } }, /submitted.*task history/i],
    ['zh-CN', { code: 0, data: { code: 500, msg: 'private-fixture' } }, null],
    ['en-US', { code: 500, msg: 'private-fixture' }, null]
  ])('计划提交回执不证明任务已经启动 %s %#', async (locale, reply, expected) => {
    i18n.global.locale.value = locale
    getCronTaskList.mockResolvedValue(page())
    vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
    for (const kind of ['success', 'info', 'error']) vi.spyOn(feedback, kind).mockImplementation(() => {})
    runCronTaskNow.mockResolvedValueOnce(reply)
    await render()
    await wrapper.get('.plan-actions button').trigger('click')
    await flushPromises()
    expect(runCronTaskNow).toHaveBeenCalledOnce()
    expect(feedback.success).not.toHaveBeenCalled()
    if (expected) {
      expect(feedback.info).toHaveBeenCalledWith(expect.stringMatching(expected))
      expect(feedback.info.mock.calls[0][0]).not.toMatch(/已启动|已开始|task started/i)
      expect(feedback.error).not.toHaveBeenCalled()
    } else {
      expect(feedback.info).not.toHaveBeenCalled()
      expect(feedback.error).toHaveBeenCalledWith(i18n.global.t('cronTask.runFailed'))
    }
  })

  test('计划状态、更新时间和单次时间分开显示，保留长名称和原始时间', async () => {
    const name = '季度复核'.repeat(40)
    const last = '2026-01-01 12:34:56'
    const next = '2026-01-03 12:34:56'
    getCronTaskList.mockResolvedValueOnce({
      code: 0, data: { total: 2, list: [
        { id: 'a', name, status: 'enable', lastRunTime: last, nextRunTime: next, runCount: 0 },
        { id: 'b', name: '已停用', status: 'disable', lastRunTime: last, nextRunTime: next, runCount: null }
      ] }
    })
    await render()
    expect(wrapper.get('time.last-read').attributes('datetime')).toBeTruthy()
    expect(wrapper.get('.plan-notice').text()).toBe(zhCN.cronTask.planNotice)
    const [enabled, disabled] = wrapper.findAll('.el-table__row')
    expect(enabled.get('.plan-title').text()).toBe(name)
    expect(disabled.get('.plan-source').text()).toContain(zhCN.task.unknown)
    expect(disabled.get('.plan-rule').text()).toContain(zhCN.task.unknown)
    expect(enabled.get('.plan-status').text()).toContain(zhCN.cronTask.planEnabled)
    expect(disabled.get('.plan-status').text()).toContain(zhCN.cronTask.disabled)
    expect(enabled.findAll('.plan-times dd').map(node => node.text())).toEqual([last, next, '0'])
    expect(disabled.findAll('.plan-times dd').map(node => node.text())).toEqual([last, '—', '—'])
    expect(wrapper.find('.el-table-fixed-column--right').exists()).toBe(false)
    expect(wrapper.get('.counter-note').text()).toBe(zhCN.cronTask.temporaryCountHint)
    i18n.global.locale.value = 'en-US'
    await wrapper.vm.$nextTick()
    expect(wrapper.get('.plan-notice').text()).toBe(enUS.cronTask.planNotice)
    expect(enabled.get('.plan-status').text()).toContain(enUS.cronTask.planEnabled)
    expect(wrapper.get('.counter-note').text()).toBe(enUS.cronTask.temporaryCountHint)
  })

  test('状态缺失显示未知，不将记录误示为停用', async () => {
    getCronTaskList.mockResolvedValueOnce({ code: 0, total: 1, list: [{ id: 'a', name: '示例' }] })
    await render()
    const state = wrapper.get('.el-table__row .plan-status')
    expect(state.text()).toContain(zhCN.task.unknown)
    expect(state.find('.el-switch').exists()).toBe(false)
  })

  test('列表权限不自动提供新建和编辑入口', async () => {
    user.canAccess = path => path === '/cron-task'
    getCronTaskList.mockResolvedValueOnce(page())
    await render()
    expect(wrapper.get('.el-table').text()).toContain('周会')
    expect(wrapper.find('.heading-actions button').exists()).toBe(false)
    expect(wrapper.findAll('.el-table button').some(b => b.text() === zhCN.common.edit)).toBe(false)
  })

  test.each([
    { code: 500, data: { list: [], total: 0 } },
    { code: 0, data: { list: null, total: 0 } },
    { code: 0, list: [], total: '0' },
    { code: 0, list: [], total: 1 },
    { code: 0, list: [null], total: 1 },
    { code: 0, list: [{ id: 'x', target: {} }], total: 1 },
    null
  ])('首次读取异常不呈现为零条成功结果 %#', async response => {
    getCronTaskList.mockResolvedValueOnce(response)
    await render()
    expect(wrapper.get('.read-alert').text()).toContain('加载失败')
    expect(wrapper.find('.el-empty').exists()).toBe(false)
    expect(wrapper.find('.el-pagination').exists()).toBe(false)
    expect(wrapper.get('.heading-actions button').element.disabled).toBe(true)
  })

  test('上次结果为空，刷新失败时不再显示实时空态', async () => {
    const empty = { code: 0, list: [], total: 0 }
    getCronTaskList.mockResolvedValueOnce(empty).mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(empty)
    await render()
    expect(wrapper.find('.el-empty').exists()).toBe(true)
    await wrapper.vm.loadData()
    expect(wrapper.get('.read-alert').text()).toContain('上次更新时间')
    expect(wrapper.find('.el-table__empty-block').exists()).toBe(false)
    await wrapper.vm.loadData()
    expect(wrapper.find('.el-empty').exists()).toBe(true)
  })

  test('超时后可重试，兼容直接返回的空列表及中英文', async () => {
    getCronTaskList.mockRejectedValueOnce({ response: { status: 504 } }).mockResolvedValueOnce({ code: 0, list: [], total: 0 })
    await render()
    expect(wrapper.get('.read-alert').text()).toContain(zhCN.task.planListLoadTimeout)
    expect(wrapper.find('.el-empty').exists()).toBe(false)
    i18n.global.locale.value = 'en-US'
    await wrapper.vm.$nextTick()
    expect(wrapper.get('.read-alert').text()).toContain(enUS.task.planListLoadTimeout)
    await wrapper.get('.table-toolbar button:last-child').trigger('click')
    await flushPromises()
    expect(wrapper.find('.read-alert').exists()).toBe(false)
    expect(wrapper.get('.el-empty').text()).toContain(enUS.common.noData)
    expect(wrapper.get('.heading-actions button').element.disabled).toBe(false)
  })

  test.each([
    [{ code: 'ECONNABORTED' }, '刷新超时', 'Refresh timed out'],
    [{ code: 500 }, '刷新失败', 'Refresh failed']
  ])('%s 只读显示上次成功副本，恢复后解除限制', async (error, zh, en) => {
    getCronTaskList.mockResolvedValueOnce(page()).mockRejectedValueOnce(error).mockResolvedValueOnce(page('例会'))
    await render()
    const row = wrapper.vm.tableData[0]
    wrapper.vm.handleCronSelectionChange([row])
    expect(wrapper.vm.selectedRows).toHaveLength(1)
    row.name = '未确认的修改'
    await wrapper.vm.loadData()
    await flushPromises()
    expect(wrapper.get('.read-alert').text()).toContain(zh)
    expect(wrapper.get('.read-alert').text()).toMatch(/只读。上次更新时间 .*\d{2}:\d{2}/)
    expect(wrapper.find('.last-read').exists()).toBe(false)
    expect(wrapper.get('.el-table').text()).toContain('周会')
    expect(wrapper.vm.selectedRows).toHaveLength(0)
    expect(wrapper.get('.el-table .el-switch').classes()).toContain('is-disabled')
    expect(wrapper.get('.el-table__row input[type=checkbox]').element.disabled).toBe(true)
    expect(wrapper.get('.table-toolbar').text()).not.toContain(zhCN.common.batchDelete)
    expect(wrapper.get('.table-toolbar button').element.disabled).toBe(false)
    expect(wrapper.findAll('.el-table__row button').every(button => button.element.disabled)).toBe(true)
    i18n.global.locale.value = 'en-US'
    await wrapper.vm.$nextTick()
    expect(wrapper.get('.read-alert').text()).toContain(en)
    expect(wrapper.get('.read-alert').text()).toMatch(/read-only.*\d{2}:\d{2}/)
    await wrapper.vm.loadData()
    await flushPromises()
    expect(wrapper.find('.read-alert').exists()).toBe(false)
    expect(wrapper.get('.el-table').text()).toContain('例会')
    expect(wrapper.get('.el-table .el-switch').classes()).not.toContain('is-disabled')
    expect(wrapper.get('.el-table__row input[type=checkbox]').element.disabled).toBe(false)
  })

  test.each([
    ['业务码', () => Promise.resolve({ code: 403 })],
    ['HTTP', () => Promise.reject({ response: { status: 403 } })]
  ])('%s 403 清除记录和选择，不再请求', async (_, deny) => {
    getCronTaskList.mockResolvedValueOnce(page()).mockImplementationOnce(deny)
    await render()
    wrapper.vm.handleCronSelectionChange(wrapper.vm.tableData)
    await wrapper.vm.loadData()
    await flushPromises()
    expect(wrapper.get('.read-alert').text()).toContain('无权限')
    expect(wrapper.text()).not.toContain('周会')
    expect(wrapper.vm.selectedRows).toHaveLength(0)
    expect(wrapper.vm.pagination.total).toBe(0)
    expect(wrapper.find('button').exists()).toBe(false)
    await wrapper.vm.loadData()
    expect(getCronTaskList).toHaveBeenCalledTimes(2)
  })

  test.each([[401, '登录已过期'], [404, '不存在']])('%i 不得展示旧记录', async (code, text) => {
    getCronTaskList.mockResolvedValueOnce(page()).mockResolvedValueOnce({ code })
    await render()
    await wrapper.vm.loadData()
    expect(wrapper.get('.read-alert').text()).toContain(text)
    expect(wrapper.vm.tableData).toEqual([])
  })

  test('已知无权限时不发送列表请求', async () => {
    user.access = false
    await render()
    expect(wrapper.get('.read-alert').text()).toContain('无权限')
    expect(getCronTaskList).not.toHaveBeenCalled()
  })

  test('新请求已拒绝访问，旧成功响应不得还原数据', async () => {
    const earlier = deferred()
    getCronTaskList.mockReturnValueOnce(earlier.promise).mockResolvedValueOnce({ code: 403 })
    await render()
    await wrapper.vm.loadData()
    earlier.resolve(page())
    await flushPromises()
    expect(wrapper.get('.read-alert').text()).toContain('无权限')
    expect(wrapper.vm.tableData).toEqual([])
  })

  test('最后一页失效后只回退到最后有效页', async () => {
    getCronTaskList.mockResolvedValueOnce(page('第一页', 41))
      .mockResolvedValueOnce({ code: 0, data: { list: [], total: 40 } })
      .mockResolvedValueOnce(page('第二页', 40))
    await render()
    wrapper.vm.pagination.page = 3
    await flushPromises()
    expect(getCronTaskList.mock.calls.map(([params]) => params.page)).toEqual([1, 3, 2])
    expect(wrapper.get('.el-table').text()).toContain('第二页')
  })

  test('首次请求迟到的超时不覆盖重新读取成功的计划记录', async () => {
    const earlier = deferred()
    getCronTaskList.mockReturnValueOnce(earlier.promise).mockResolvedValueOnce(page())
    await render()
    await wrapper.vm.loadData()
    earlier.resolve({ code: 408 })
    await flushPromises()
    expect(wrapper.find('.read-alert').exists()).toBe(false)
    expect(wrapper.get('.plan-title').text()).toBe('周会')
    expect(wrapper.get('.el-table__row input[type=checkbox]').element.disabled).toBe(false)
  })

  test('切页后丢弃上一页，旧请求无法覆盖当前页', async () => {
    const earlier = deferred()
    getCronTaskList.mockResolvedValueOnce(page('第一页', 21)).mockReturnValueOnce(earlier.promise)
      .mockRejectedValueOnce({ code: 'ETIMEDOUT' }).mockResolvedValueOnce(page('第二页', 21))
    await render()
    const pending = wrapper.vm.loadData()
    wrapper.vm.pagination.page = 2
    await flushPromises()
    expect(wrapper.vm.tableData).toEqual([])
    expect(wrapper.get('.read-alert').text()).toContain(zhCN.task.planListLoadTimeout)
    await wrapper.vm.loadData()
    earlier.resolve(page('旧结果', 21))
    await pending
    await flushPromises()
    expect(wrapper.get('.el-table').text()).toContain('第二页')
    expect(wrapper.text()).not.toContain('旧结果')
    expect(getCronTaskList).toHaveBeenLastCalledWith(expect.objectContaining({ page: 2 }))
  })

  test('身份切换清空旧记录并忽略在途响应', async () => {
    const earlier = deferred()
    getCronTaskList.mockResolvedValueOnce(page()).mockReturnValueOnce(earlier.promise)
    await render()
    const pending = wrapper.vm.loadData()
    user.userId = 'second'
    earlier.resolve(page())
    await pending
    expect(wrapper.vm.tableData).toEqual([])
    expect(wrapper.get('.read-alert').text()).toContain('已变更')
    user.access = false
    await wrapper.vm.$nextTick()
    expect(wrapper.get('.read-alert').text()).toContain('无权限')
  })

  test.each(['single', 'batch'])('刷新失败后旧确认失效 %s', async mode => {
    const confirmation = deferred()
    vi.spyOn(ElMessageBox, 'confirm').mockReturnValue(confirmation.promise)
    getCronTaskList.mockResolvedValueOnce(page()).mockResolvedValueOnce({ code: 503 })
    await render()
    const row = wrapper.vm.tableData[0]
    wrapper.vm.handleCronSelectionChange([row])
    if (mode === 'batch') wrapper.vm.handleBatchDelete()
    else wrapper.vm.handleDelete(row)
    expect(ElMessageBox.confirm).toHaveBeenCalledOnce()
    await wrapper.vm.loadData()
    confirmation.resolve('confirm')
    await flushPromises()
    expect(deleteCronTask).not.toHaveBeenCalled()
    expect(batchDeleteCronTask).not.toHaveBeenCalled()
  })
})
