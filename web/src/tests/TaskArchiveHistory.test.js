import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import zhCN from '@/i18n/locales/zh-CN.json'
import enUS from '@/i18n/locales/en-US.json'
import { archiveTasks, getTaskDetail, getTaskLogs, restoreTasks } from '@/api/task'
import { feedback } from '@/utils/feedback'
import TaskArchiveHistory from '@/components/TaskArchiveHistory.vue'
import TaskDetail from '@/views/TaskDetail.vue'

vi.mock('@/api/task', () => ({
  getTaskDetail: vi.fn(), getTaskLogs: vi.fn(), archiveTasks: vi.fn(), restoreTasks: vi.fn(),
  startTask: vi.fn(), pauseTask: vi.fn(), resumeTask: vi.fn(), stopTask: vi.fn(), retryTask: vi.fn()
}))
vi.mock('@/components/TaskRegistrationReminder.vue', () => ({ default: { template: '<aside />' } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push: vi.fn(), currentRoute: { value: route } })
}))

let wrapper, i18n, user, route
beforeEach(() => {
  vi.clearAllMocks()
  user = reactive({ userId: 'first', loginRevision: 1, isAdmin: true, canAccess: () => true, isCurrentLogin: () => true })
  route = reactive({ path: '/task/detail', query: { id: 'example' } })
  i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN, 'en-US': enUS } })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
})

const restore = { at: '2026-01-02T00:01:00.123456789Z', fromArchived: true, toArchived: false }
const archive = { at: '2026-01-02T00:00:00Z', fromArchived: false, toArchived: true }
const recent = { recordedCount: 2, truncated: false, events: [restore, archive] }
function render(history, archived = false) {
  wrapper = mount(TaskArchiveHistory, { props: { history, archived }, global: { plugins: [i18n] } })
}

describe('任务归档与恢复记录', () => {
  test('以最新变更在前，保留 UTC 和小数秒，界面不输出操作者或内部标识', async () => {
    render({ ...recent, events: [{ ...restore, actor: 'private-actor', operationId: 'private-id' }, archive] })
    expect(wrapper.attributes('data-state')).toBe('recent')
    expect(wrapper.get('.archive-note').text()).toContain('更早的历史无法核实')
    expect(wrapper.get('.archive-events').attributes('tabindex')).toBe('0')
    expect(wrapper.findAll('li span').map(node => node.text())).toEqual(['恢复', '归档'])
    expect(wrapper.findAll('time').map(node => node.attributes('datetime'))).toEqual([restore.at, archive.at])
    expect(wrapper.get('time').text()).toBe('2026-01-02 00:01:00.123456789 UTC')
    expect(wrapper.html()).not.toContain('private-')
    i18n.global.locale.value = 'en-US'
    await wrapper.vm.$nextTick()
    expect(wrapper.get('h2').text()).toBe('Archive and restore history')
    expect(wrapper.findAll('li span').map(node => node.text())).toEqual(['Restored', 'Archived'])
    expect(wrapper.get('.archive-note').text()).toContain('2 recorded changes')
    await wrapper.setProps({ archived: true, history: { ...recent, recordedCount: 1, events: [archive] } })
    expect(wrapper.get('.archive-note').text()).toContain('One change')
  })

  test.each([undefined, null, { recordedCount: 0, truncated: false, events: [] }])('未提供历史时无法推断从未变更 %#', history => {
    render(history, true)
    expect(wrapper.attributes('data-state')).toBe('unknown')
    expect(wrapper.text()).toContain('无法确认此前是否有变更')
    expect(wrapper.find('li').exists()).toBe(false)
  })

  test.each([50, 51])('按后端窗口标记是否截断 %i', recordedCount => {
    const events = Array.from({ length: 50 }, (_, i) => ({
      ...(i % 2 ? archive : restore), at: new Date(Date.parse(archive.at) - i * 1000).toISOString()
    }))
    render({ recordedCount, truncated: recordedCount > 50, events })
    expect(wrapper.findAll('li')).toHaveLength(50)
    expect(wrapper.attributes('data-state')).toBe(recordedCount > 50 ? 'truncated' : 'recent')
    expect(wrapper.text().includes('仅显示最近 50 次')).toBe(recordedCount > 50)
    expect(wrapper.get('time').attributes('datetime')).toBe(events[0].at)
  })

  test.each([
    { recordedCount: 0, truncated: true, events: [] },
    { recordedCount: 2, truncated: true, events: [] },
    { ...recent, recordedCount: '2' },
    { ...recent, recordedCount: 3 },
    { ...recent, truncated: null },
    { ...recent, events: [null, archive] },
    { ...recent, events: [archive, restore] },
    { ...recent, events: [restore, restore] },
    { ...recent, events: [restore, { ...archive, fromArchived: true }] },
    { ...recent, events: [restore, { ...archive, fromArchived: 0 }] },
    { ...recent, events: [restore, { ...archive, at: '2026-02-30T00:00:00Z' }] },
    { ...recent, events: [restore, { ...archive, at: '2026-01-02T00:00:00' }] },
    { ...recent, events: [restore, { ...archive, at: '0001-01-01T00:00:00Z' }] },
    { recordedCount: 51, truncated: true, events: Array(51).fill(archive) }
  ])('不展示缺失、损坏或断链的明细 %#', history => {
    render(history)
    expect(wrapper.attributes('data-state')).toBe('invalid')
    expect(wrapper.text()).toContain('无法核实变更明细')
    expect(wrapper.find('li').exists()).toBe(false)
  })

  test('被动读取详情回执，不触发日志请求。刷新失败标旧，权限失效不留明细', async () => {
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: {
      id: 'example', taskId: 'log-id', archived: false, archiveHistory: recent,
      status: 'SUCCESS', statusSource: 'recorded'
    } }).mockResolvedValueOnce({ code: 500 }).mockResolvedValueOnce({ code: 403 })
    wrapper = mount(TaskDetail, { global: { plugins: [i18n, ElementPlus] } })
    await flushPromises()
    expect(getTaskDetail).toHaveBeenCalledOnce()
    expect(wrapper.get('.archive-history').findAll('li')).toHaveLength(2)
    await wrapper.vm.loadDetail()
    expect(wrapper.get('.archive-history').text()).toContain('上次读取')
    await wrapper.vm.loadDetail()
    expect(wrapper.find('.archive-history').exists()).toBe(false)
    expect(getTaskLogs).not.toHaveBeenCalled()
  })
})

describe('已保存任务的归档与恢复回执', () => {
  beforeEach(() => {
    vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
    for (const method of ['success', 'error', 'warning']) vi.spyOn(feedback, method).mockImplementation(() => {})
  })

  async function open(archived) {
    getTaskDetail.mockImplementation(async ({ id }) => ({ code: 0, data: {
      id, archived, archivable: !archived, status: 'SUCCESS', statusSource: 'recorded'
    } }))
    wrapper = mount(TaskDetail, { global: { plugins: [i18n, ElementPlus] } })
    await flushPromises()
  }

  function expectNoFeedback() {
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.error).not.toHaveBeenCalled()
    expect(feedback.warning).not.toHaveBeenCalled()
  }

  test.each([
    [false, { code: 500, msg: 'private' }], [true, { code: 409, msg: 'private' }], [true, {}]
  ])('内层拒绝或缺失状态不能报成功，原页面重新核对 %#', async (archived, data) => {
    await open(archived)
    const send = archived ? restoreTasks : archiveTasks
    send.mockResolvedValueOnce({ code: 0, msg: 'private', data })
    await wrapper.vm.handleArchive()
    expect(send).toHaveBeenCalledWith(['example'])
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.error).not.toHaveBeenCalled()
    expect(feedback.warning).toHaveBeenCalledWith('操作结果未确认，请核对任务列表和已归档列表。')
    expect(getTaskDetail).toHaveBeenCalledTimes(2)
  })

  test.each([
    ['zh-CN', false, zhCN.error.forbidden], ['en-US', true, enUS.error.forbidden]
  ])('%s 归档和恢复遇到 HTTP 403 只显示本地权限提示并重新读取', async (locale, archived, denied) => {
    i18n.global.locale.value = locale
    await open(archived)
    const send = archived ? restoreTasks : archiveTasks
    send.mockRejectedValueOnce({ response: { status: 403, data: { code: 0, msg: 'private' } } })
    await wrapper.vm.handleArchive()
    expect(feedback.error.mock.calls).toEqual([[denied]])
    expect(feedback.warning).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(getTaskDetail).toHaveBeenCalledTimes(2)
  })

  test.each([
    [{ code: 0, data: { code: 403, msg: 'private' } }, zhCN.error.forbidden],
    [{ code: 409, msg: '仅确认恢复 0/1 条任务，请刷新核对剩余记录' }, '仅确认恢复 0/1 条任务，请刷新核对剩余记录']
  ])('恢复只显示已核实的部分回执或权限提示 %#', async (response, message) => {
    await open(true)
    restoreTasks.mockResolvedValueOnce(response)
    await wrapper.vm.handleArchive()
    expect(feedback.error.mock.calls).toEqual([[message]])
    expect(feedback.warning).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(getTaskDetail).toHaveBeenCalledTimes(2)
  })

  test.each([
    [500, 'private'], [409, '仅确认归档 0/1 条任务 private'], [409, '仅确认恢复 0/1 条任务'],
    [409, '仅确认归档 1/1 条任务'], [409, '仅确认归档 1/2 条任务']
  ])('归档不回显原始错误或与操作不符的数量 %#', async (code, msg) => {
    await open(false)
    archiveTasks.mockResolvedValueOnce({ code, msg })
    await wrapper.vm.handleArchive()
    expect(feedback.warning.mock.calls).toEqual([['操作结果未确认，请核对任务列表和已归档列表。']])
    expect(feedback.error).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(getTaskDetail).toHaveBeenCalledTimes(2)
  })

  test('全局已处理登录过期时不重复提示或重读历史记录', async () => {
    await open(true)
    restoreTasks.mockRejectedValueOnce({ response: { status: 401 }, sessionExpiredHandled: true })
    await wrapper.vm.handleArchive()
    expectNoFeedback()
    expect(getTaskDetail).toHaveBeenCalledOnce()
  })

  test('确认期间管理员权限撤销又恢复，旧确认失效', async () => {
    await open(false)
    const dialog = Promise.withResolvers()
    ElMessageBox.confirm.mockReturnValueOnce(dialog.promise)
    const pending = wrapper.vm.handleArchive()
    user.isAdmin = false
    user.isAdmin = true
    dialog.resolve('confirm')
    await pending
    expect(archiveTasks).not.toHaveBeenCalled()
    expectNoFeedback()
  })

  test('归档断线后仅提示未确认并重读原记录，不重发写入', async () => {
    await open(false)
    archiveTasks.mockRejectedValueOnce(new Error('private'))
    await wrapper.vm.handleArchive()
    expect(archiveTasks).toHaveBeenCalledOnce()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.error).not.toHaveBeenCalled()
    expect(feedback.warning).toHaveBeenCalledWith('操作结果未确认，请核对任务列表和已归档列表。')
    expect(getTaskDetail).toHaveBeenCalledTimes(2)
    expect(wrapper.vm.changingArchive).toBe(false)
  })

  test('刷新已替换同一记录快照时，迟到的恢复回执不再通知或重读', async () => {
    await open(true)
    const receipt = Promise.withResolvers()
    restoreTasks.mockReturnValueOnce(receipt.promise)
    const pending = wrapper.vm.handleArchive()
    await flushPromises()
    expect(restoreTasks).toHaveBeenCalledOnce()
    await wrapper.vm.loadDetail()
    receipt.resolve({ code: 0 })
    await pending
    expectNoFeedback()
    expect(getTaskDetail).toHaveBeenCalledTimes(2)
  })

  test.each(['重新登录', '切换账号', '其他标签页退出', '卸载'])('%s后恢复回执不提示也不触发旧页面重读', async action => {
    await open(true)
    const receipt = Promise.withResolvers()
    restoreTasks.mockReturnValueOnce(receipt.promise)
    const pending = wrapper.vm.handleArchive()
    await flushPromises()
    expect(restoreTasks).toHaveBeenCalledWith(['example'])
    if (action === '重新登录') user.loginRevision++
    if (action === '切换账号') user.userId = 'second'
    if (action === '其他标签页退出') user.isCurrentLogin = () => false
    if (action === '卸载') {
      wrapper.unmount()
      wrapper = null
    }
    await flushPromises()
    const reads = getTaskDetail.mock.calls.length
    if (action === '卸载') receipt.reject({ response: { status: 403 } })
    else if (action === '其他标签页退出') receipt.reject(new Error('Login session changed'))
    else receipt.resolve(action === '切换账号' ? { code: 409, msg: 'private' } : { code: 0 })
    await pending
    expectNoFeedback()
    expect(getTaskDetail).toHaveBeenCalledTimes(reads)
  })

  test('切换详情后旧归档回执不能解锁新操作，新回执仍可核对', async () => {
    await open(false)
    const old = Promise.withResolvers()
    const next = Promise.withResolvers()
    archiveTasks.mockReturnValueOnce(old.promise).mockReturnValueOnce(next.promise)
    const first = wrapper.vm.handleArchive()
    await flushPromises()
    route.query.id = 'next'
    await flushPromises()
    const second = wrapper.vm.handleArchive()
    await flushPromises()
    expect(archiveTasks.mock.calls).toEqual([[['example']], [['next']]])
    old.resolve({ code: 0 })
    await first
    expectNoFeedback()
    expect(getTaskDetail).toHaveBeenCalledTimes(2)
    expect(wrapper.vm.changingArchive).toBe(true)
    next.resolve({ code: 0, data: { code: 0 } })
    await second
    expect(feedback.success).toHaveBeenCalledWith('任务已归档')
    expect(getTaskDetail).toHaveBeenCalledTimes(3)
    expect(getTaskDetail).toHaveBeenLastCalledWith({ id: 'next' })
    expect(wrapper.vm.changingArchive).toBe(false)
  })
})
