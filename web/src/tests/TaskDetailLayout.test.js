import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { flushPromises, RouterLinkStub, mount } from '@vue/test-utils'
import { h, reactive } from 'vue'
import { useRoute } from 'vue-router'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zhCN from '@/i18n/locales/zh-CN.json'
import enUS from '@/i18n/locales/en-US.json'
import { useUserStore } from '@/stores/user'
import { getTaskDetail, getTaskLogs } from '@/api/task'
import request from '@/api/request'
import { providePageRefresh } from '@/composables/usePageRefresh'
import TaskDetail from '@/views/TaskDetail.vue'

vi.mock('vue-router', () => ({ useRoute: vi.fn(), useRouter: () => ({ push: vi.fn() }) }))
vi.mock('@/stores/user', () => ({ useUserStore: vi.fn() }))
vi.mock('@/api/request', () => ({ default: { post: vi.fn().mockResolvedValue({ code: 0, registrations: [] }) } }))
vi.mock('@/api/task', () => ({
  getTaskDetail: vi.fn(), getTaskLogs: vi.fn(),
  archiveTasks: vi.fn(), restoreTasks: vi.fn(), retryTask: vi.fn(),
  startTask: vi.fn(), pauseTask: vi.fn(), resumeTask: vi.fn(), stopTask: vi.fn()
}))

const record = {
  id: 'record-a', taskId: 'log-a', name: '季度复核', status: 'PARTIAL', statusSource: 'recorded',
  archived: false, progress: 100, createTime: '2026-01-01', startTime: '2026-01-02', endTime: '2026-01-03',
  result: '示例内容'.repeat(200)
}
let route, user, wrapper, i18n

beforeEach(() => {
  vi.clearAllMocks()
  route = reactive({ query: { id: record.id } })
  user = reactive({ reports: true, canAccess(path) { return path !== '/report' || this.reports } })
  useRoute.mockReturnValue(route)
  useUserStore.mockReturnValue(user)
  getTaskDetail.mockResolvedValue({ code: 0, data: record })
  getTaskLogs.mockResolvedValue({ code: 0, list: [{ message: '已保存的日志', level: 'INFO' }] })
  i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zhCN, 'en-US': enUS } })
})
afterEach(() => wrapper?.unmount())

async function render() {
  wrapper = mount(TaskDetail, { global: { plugins: [i18n, ElementPlus], stubs: { RouterLink: RouterLinkStub } } })
  await flushPromises()
}

async function setLogs(open) {
  const details = wrapper.get('details.log-panel')
  details.element.open = open
  await details.trigger('toggle')
  await flushPromises()
}

describe('任务详情的信息层级', () => {
  test('概览先于长内容并分别展示进度、评估结论和限制', async () => {
    await render()
    const summary = wrapper.get('.overview-card')
    expect(summary.get('.task-title').text()).toBe(record.name)
    expect(summary.get('time').attributes('datetime')).toBeTruthy()
    expect(summary.get('code').text()).toBe(record.id)
    expect(summary.get('.assessment-note').text()).toBe('评估证据不足')
    expect(summary.get('.partial-hint').text()).toContain(zhCN.task.partialHint)
    expect(summary.get('.el-progress').text()).toContain('100%')
    expect(summary.findAll('dd').map(node => node.text())).toEqual([record.createTime, record.startTime, record.endTime])
    expect(wrapper.text().indexOf(record.name)).toBeLessThan(wrapper.text().indexOf(zhCN.task.detailEvidence))
    expect(wrapper.get('details.result-panel').attributes('open')).toBeUndefined()
    expect(wrapper.get('.result-content').attributes('tabindex')).toBe('0')
    expect(wrapper.get('.result-content').text()).toBe(record.result)
    expect(summary.text()).toContain(zhCN.task.detailReportSource)
    user.reports = false
    i18n.global.locale.value = 'en-US'
    await wrapper.vm.$nextTick()
    expect(summary.text()).not.toContain(enUS.task.detailReportSource)
    expect(wrapper.get('.evidence-card h2').text()).toBe(enUS.task.detailEvidence)
    expect(wrapper.get('.log-panel summary').text()).toBe(enUS.task.detailLogs)
  })

  test('日志按需读取，收起后不再随详情刷新', async () => {
    await render()
    expect(getTaskLogs).not.toHaveBeenCalled()
    await setLogs(true)
    expect(getTaskLogs).toHaveBeenCalledTimes(1)
    expect(wrapper.get('.log-box').attributes('tabindex')).toBe('0')
    expect(wrapper.get('.log-box').text()).toContain('已保存的日志')
    expect(wrapper.get('.log-panel .source-hint').text()).toBe(zhCN.task.detailLogScope)
    await setLogs(false)
    await wrapper.vm.loadDetail()
    expect(getTaskLogs).toHaveBeenCalledTimes(1)
    expect(wrapper.find('.log-box').exists()).toBe(false)
  })

  test('全局刷新重读当前详情、登记提醒及已展开的日志', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    try {
      const data = { ...record, target: 'sample.invalid' }
      getTaskDetail.mockResolvedValue({ code: 0, data })
      let refreshPage
      wrapper = mount({
        setup() {
          refreshPage = providePageRefresh()
          return () => h(TaskDetail)
        }
      }, { global: { plugins: [i18n, ElementPlus], stubs: { RouterLink: RouterLinkStub } } })
      await flushPromises()
      await setLogs(true)
      await vi.advanceTimersByTimeAsync(500)
      expect(wrapper.find('.log-toolbar button').exists()).toBe(false)
      expect(request.post).toHaveBeenCalledOnce()
      getTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...data, name: '本次更新' } })
      getTaskLogs.mockResolvedValueOnce({ code: 0, list: [{ message: '最新日志', level: 'INFO' }] })
      await refreshPage()
      await vi.advanceTimersByTimeAsync(500)
      expect(getTaskDetail).toHaveBeenCalledTimes(2)
      expect(getTaskLogs).toHaveBeenCalledTimes(2)
      expect(request.post).toHaveBeenCalledTimes(2)
      expect(wrapper.get('.task-title').text()).toBe('本次更新')
      expect(wrapper.get('.log-box').text()).toContain('最新日志')
    } finally { vi.useRealTimers() }
  })

  test('旧请求在面板收起后返回时不显示旧内容', async () => {
    let finish
    getTaskLogs.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await render()
    await setLogs(true)
    await setLogs(false)
    finish({ code: 0, list: [{ message: '过时内容' }] })
    await flushPromises()
    expect(wrapper.text()).not.toContain('过时内容')
    await setLogs(true)
    expect(wrapper.get('.log-box').text()).toContain('已保存的日志')
  })

  test('读取失败标明快照，不再读取新日志，权限失效后移除全部敏感区', async () => {
    await render()
    getTaskDetail.mockResolvedValueOnce({ code: 500 }).mockResolvedValueOnce({ code: 403 })
    await wrapper.vm.loadDetail()
    await setLogs(true)
    expect(wrapper.get('.detail-toolbar').text()).toContain(zhCN.task.detailReadOnly)
    expect(wrapper.get('.overview-card').text()).toContain(record.name)
    expect(getTaskLogs).not.toHaveBeenCalled()
    await wrapper.vm.loadDetail()
    await flushPromises()
    expect(wrapper.find('.overview-card, .evidence-card, .log-panel, .toolbar-actions').exists()).toBe(false)
    expect(wrapper.text()).toContain(zhCN.task.readDenied)
  })

  test('切换记录后不沿用上一条展开的日志', async () => {
    await render()
    await setLogs(true)
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...record, id: 'record-b', taskId: 'log-b', name: '新记录' } })
    route.query.id = 'record-b'
    await flushPromises()
    expect(wrapper.get('.overview-card').text()).toContain('新记录')
    expect(wrapper.get('details.log-panel').attributes('open')).toBeUndefined()
    expect(wrapper.text()).not.toContain('已保存的日志')
    expect(getTaskLogs).toHaveBeenCalledTimes(1)
  })
})
