import { describe, expect, test, vi } from 'vitest'
import { flushPromises, RouterLinkStub, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { useRoute } from 'vue-router'
import { useUserStore } from '@/stores/user'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { phaseLabels } from '@/utils/taskPresentation'
import zhCN from '@/i18n/locales/zh-CN.json'
import enUS from '@/i18n/locales/en-US.json'
import Task from '@/views/Task.vue'
import TaskDetail from '@/views/TaskDetail.vue'
import { getTaskList, getTaskDetail, getTaskLogs, archiveTasks, restoreTasks, retryTask, stopTask, pauseTask, startTask, resumeTask } from '@/api/task'

const push = vi.hoisted(() => vi.fn())

vi.mock('@/stores/user', () => ({ useUserStore: vi.fn(() => ({ isAdmin: true, canAccess: () => true })) }))
vi.mock('vue-router', () => ({
  useRoute: vi.fn(() => ({ path: '/task', query: { id: 'partial-task' } })),
  useRouter: () => ({ back: vi.fn(), push, replace: vi.fn() })
}))

vi.mock('@/api/task', () => ({
  getTaskList: vi.fn().mockResolvedValue({
    code: 0,
    list: [{ id: 'partial-task', name: 'completed partial task', target: 'example.com', status: 'PARTIAL', statusSource: 'recorded', archived: false, archivable: true, progress: 100, subTaskDone: 6, subTaskCount: 6 }],
    total: 1
  }),
  getTaskDetail: vi.fn().mockResolvedValue({
    code: 0,
    data: { id: 'partial-task', taskId: 'partial-task', name: 'completed partial task', target: 'example.com', status: 'PARTIAL', statusSource: 'recorded', archived: false, archivable: true, progress: 100, subTaskDone: 6, subTaskCount: 6 }
  }),
  createTask: vi.fn(),
  archiveTasks: vi.fn(),
  restoreTasks: vi.fn(),
  retryTask: vi.fn(),
  startTask: vi.fn(),
  pauseTask: vi.fn(),
  resumeTask: vi.fn(),
  stopTask: vi.fn(),
  updateTask: vi.fn(),
  getTaskLogs: vi.fn().mockResolvedValue({ code: 0, list: [] }),
  getWorkerList: vi.fn().mockResolvedValue({ code: 0, list: [] }),
  saveScanConfig: vi.fn(),
  getScanConfig: vi.fn()
}))

vi.mock('@/api/request', () => ({
  default: { post: vi.fn().mockResolvedValue({ code: 0, list: [] }) }
}))

function mountStatusMapper(component) {
  const i18n = createI18n({
    legacy: false,
    locale: 'zh-CN',
    messages: { 'zh-CN': zhCN, 'en-US': enUS }
  })
  const wrapper = mount(component, { global: { plugins: [i18n, ElementPlus], stubs: { RouterLink: RouterLinkStub } } })
  return { i18n, wrapper }
}

describe('task PARTIAL status localization', () => {
  test('状态标签的颜色和文字取自同一行的已记录状态', async () => {
    const states = [
      ['FAILURE', 'danger', 'execFailed'],
      ['SUCCESS', 'success', 'completed'],
      ['STOPPED', 'info', 'stopped'],
      ['PARTIAL', 'warning', 'partial']
    ]
    const list = states.map(([status], index) => ({
      id: String(index + 1), name: 'example', status, statusSource: 'recorded', archived: false
    }))
    getTaskList.mockResolvedValueOnce({ code: 0, list, total: list.length })
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      const tags = wrapper.findAll('.el-table__body .row-state .el-tag')
      expect(tags).toHaveLength(states.length)
      states.forEach(([, type, key], index) => {
        expect(tags[index].classes()).toContain('el-tag--' + type)
        expect(tags[index].text()).toBe(zhCN.task[key])
      })
    } finally {
      wrapper.unmount()
    }
  })

  test.each([Task, TaskDetail])('distinguishes PARTIAL from complete results in %s', async (component) => {
    const { i18n, wrapper } = mountStatusMapper(component)

    expect(wrapper.vm.getStatusText({ status: 'PARTIAL' })).toBe('部分完成')
    expect(wrapper.vm.getStatusText({ status: 'SUCCESS' })).toBe('已完成')
    expect(wrapper.vm.getStatusText({ status: 'COMPLETED' })).toBe('历史任务已结束')
    i18n.global.locale.value = 'en-US'
    await wrapper.vm.$nextTick()
    expect(wrapper.vm.getStatusText({ status: 'PARTIAL' })).toBe('Partially completed')
    expect(wrapper.vm.getStatusText({ status: 'SUCCESS' })).toBe('Completed')
    expect(wrapper.vm.getStatusText({ status: 'COMPLETED' })).toBe('Legacy task ended')
    expect(wrapper.vm.getStatusText({ status: 'ARCHIVED' })).toBe('Status unverified')

    wrapper.unmount()
  })

  test.each([
    { component: Task, tagSelector: '.el-table .row-state .el-tag', request: getTaskList },
    { component: TaskDetail, tagSelector: '.detail-toolbar .el-tag', request: getTaskDetail }
  ])('renders a localized warning even at 100% in $component.__name', async ({ component, tagSelector, request }) => {
    const { i18n, wrapper } = mountStatusMapper(component)
    await flushPromises()

    expect(wrapper.get(tagSelector).classes()).toContain('el-tag--warning')
    expect(wrapper.get(tagSelector).text()).toBe('部分完成')
    expect(wrapper.get('.assessment-note').text()).toBe('评估证据不足')
    if (component === TaskDetail) expect(wrapper.get('.registration-review').text()).toContain('资产登记')
    expect(wrapper.get(component === Task ? '[role="progressbar"]' : '.el-progress').text()).toContain('100%')

    const requestCount = request.mock.calls.length
    i18n.global.locale.value = 'en-US'
    await wrapper.vm.$nextTick()
    expect(wrapper.get(tagSelector).text()).toBe('Partially completed')

    i18n.global.locale.value = 'zh-CN'
    await wrapper.vm.$nextTick()
    expect(wrapper.get(tagSelector).text()).toBe('部分完成')
    expect(request).toHaveBeenCalledTimes(requestCount)

    wrapper.unmount()
  })

  test('详情中的模块计数与实际启用卡片一致，忽略未知字段和非布尔值', async () => {
    const keys = Object.keys(phaseLabels)
    const config = Object.fromEntries(keys.map(key => [key, { enable: false }]))
    config.jsfinder = { enable: true }
    config.brutescan = { enable: true }
    config.domainscan = { enable: 'false' }
    config.unknown = { enable: true }
    getTaskDetail.mockResolvedValueOnce({
      code: 0, data: { id: 'partial-task', status: 'COMPLETED', statusSource: 'recorded', config: JSON.stringify(config) }
    })
    const { wrapper } = mountStatusMapper(TaskDetail)
    try {
      await flushPromises()
      const panel = wrapper.get('.config-panel')
      const cards = panel.findAll('.module-card')
      expect(cards).toHaveLength(keys.length)
      const active = cards.filter(card => card.classes().includes('active'))
      expect(active.map(card => card.get('.module-name').text()).sort())
        .toEqual([zhCN.task.jsfinderScan, zhCN.task.weakpassScan].sort())
      const count = panel.findAll('.stat-item').find(item => item.text().includes(zhCN.task.enabledModules))
      expect(count.get('.stat-value').text()).toBe(`2/${cards.length}`)
      expect(count.get('small').text()).toContain('未确认 1')
    } finally {
      wrapper.unmount()
    }
  })

  test('warns in both the list and the log panel', async () => {
    const { wrapper } = mountStatusMapper(Task)
    await flushPromises()
    const progress = wrapper.get('.el-table [role="progressbar"]')
    expect(progress.classes()).toContain('is-warning')
    expect(progress.attributes('aria-valuenow')).toBe('100')
    expect(progress.attributes('aria-label')).toBe(zhCN.task.progress)
    await wrapper.vm.showLogs({ ...wrapper.vm.tableData[0], taskId: 'partial-task' })
    await flushPromises()
    expect(wrapper.get('.log-panel-title .el-tag').text()).toBe('部分完成')
    expect(wrapper.get('.task-log-panel-card .el-progress').classes()).toContain('is-warning')
    wrapper.unmount()
  })

  test('explains incomplete results without claiming every phase succeeded', async () => {
    const data = { id: 'partial-task', statusSource: 'recorded', progress: 100, currentPhase: '完成', config: '{"domainscan":{"enable":true},"portscan":{"enable":true}}' }
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...data, status: 'PARTIAL' } })
    const { wrapper, i18n } = mountStatusMapper(TaskDetail)
    await flushPromises()
    expect(wrapper.get('.partial-hint').text()).toContain(zhCN.task.partialHint)
    expect(wrapper.findAll('.workflow-node')).toHaveLength(2)
    expect(wrapper.find('.workflow-node.is-success, .connector-line.active').exists()).toBe(false)
    expect(wrapper.get('.el-progress-circle__path').attributes('stroke')).toBe(wrapper.vm.getProgressColor('PENDING'))
    i18n.global.locale.value = 'en-US'
    await wrapper.vm.$nextTick()
    expect(wrapper.get('.partial-hint').text()).toContain(enUS.task.partialHint)

    getTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...data, status: 'SUCCESS', scanSummary: { phases: {
      one: { phase: 'domainscan', status: 'COMPLETE' }, two: { phase: 'portscan', status: 'COMPLETE' }
    } } } })
    await wrapper.vm.loadDetail()
    await flushPromises()
    expect(wrapper.find('.partial-hint').exists()).toBe(false)
    expect(wrapper.get('.workflow-node').classes()).toContain('is-success')
    expect(wrapper.find('.connector-line.active').exists()).toBe(true)
    wrapper.unmount()
  })
})

describe('任务记录可信度与只读保护', () => {
  const draft = { id: 'partial-task', status: 'CREATED', statusSource: 'recorded', archived: false, name: '核对草稿' }
  function reply(component, row) {
    if (component === Task) getTaskList.mockResolvedValueOnce({ code: 0, list: [row], total: 1 })
    else getTaskDetail.mockResolvedValueOnce({ code: 0, data: row })
  }
  const actions = wrapper => wrapper.findAll('.task-row-actions button, .toolbar-actions button')
    .filter(btn => !btn.element.disabled).map(btn => btn.text())

  for (const component of [Task, TaskDetail]) {
    test.each([
      ['zh-CN', { code: 500, msg: 'private-diagnostic' }, /可能已排队.*请勿重复提交/],
      ['en-US', { code: 0, data: { code: 503, msg: 'private-diagnostic' } }, /may already be queued.*do not resubmit/i]
    ])('启动回执无法确认时提醒避免重复提交 ' + component.__name + ' %s', async (locale, result, text) => {
      reply(component, draft)
      const { wrapper, i18n } = mountStatusMapper(component)
      try {
        i18n.global.locale.value = locale
        await flushPromises()
        const warning = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
        const success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
        const error = vi.spyOn(feedback, 'error').mockImplementation(() => {})
        startTask.mockReset().mockResolvedValueOnce(result)
        await wrapper.vm.handleStart(wrapper.vm.tableData?.[0])
        expect(startTask).toHaveBeenCalledOnce()
        expect(warning).toHaveBeenCalledExactlyOnceWith(expect.stringMatching(text))
        expect(warning.mock.calls[0][0]).not.toContain('private-diagnostic')
        expect(success).not.toHaveBeenCalled()
        expect(error).not.toHaveBeenCalled()
      } finally {
        wrapper.unmount()
        startTask.mockReset()
        vi.restoreAllMocks()
      }
    })
  }

  for (const [action, send, status, label] of [
    ['handleStart', startTask, 'CREATED', 'start'],
    ['handleResume', resumeTask, 'PAUSED', 'resume']
  ]) {
    for (const component of [TaskDetail, Task]) {
      test.each(['conflict', 'network', 'session', 'accepted'])(
        '同一记录拒绝重复提交 ' + component.__name + ' ' + action + ' %s', async scenario => {
          const user = reactive({ isAdmin: true, loginRevision: 1, canAccess: () => true })
          useUserStore.mockReturnValueOnce(user)
          const record = { ...draft, status }
          reply(component, record)
          const result = Promise.withResolvers()
          send.mockReset().mockReturnValue(result.promise)
          const success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
          const error = vi.spyOn(feedback, 'error').mockImplementation(() => {})
          const { wrapper } = mountStatusMapper(component)
          try {
            await flushPromises()
            const invoke = () => wrapper.vm[action](wrapper.vm.tableData?.[0])
            if (component === TaskDetail) {
              const button = wrapper.findAll('.toolbar-actions button').find(b => b.text() === zhCN.task[label])
              button.element.click()
              button.element.click()
            } else {
              invoke()
              invoke()
            }
            expect(send).toHaveBeenCalledExactlyOnceWith({ id: record.id })
            await flushPromises()
            if (component === TaskDetail) expect(actions(wrapper)).not.toContain(zhCN.task[label])
            // 刷新替换行对象，仍然不能绕过同一编号的提交保护。
            reply(component, { ...record })
            await wrapper.vm[component === Task ? 'loadData' : 'loadDetail']()
            invoke()
            expect(send).toHaveBeenCalledOnce()
            if (scenario === 'session') user.loginRevision++
            if (scenario === 'network') result.reject(new Error('private-diagnostic'))
            else if (scenario === 'accepted' || scenario === 'session') result.resolve({ code: 0 })
            else result.resolve({ code: 409, msg: 'private-diagnostic' })
            await flushPromises()
            if (scenario === 'accepted') {
              expect(success).toHaveBeenCalledExactlyOnceWith(label === 'start' ? zhCN.task.taskStarted : zhCN.task.taskResumed)
              expect(error).not.toHaveBeenCalled()
              return
            }
            expect(success).not.toHaveBeenCalled()
            if (scenario === 'conflict') expect(error).toHaveBeenCalledExactlyOnceWith(zhCN.common.operationFailed)
            else expect(error).not.toHaveBeenCalled()
            if (scenario !== 'session') {
              send.mockResolvedValueOnce({ code: 409 })
              await invoke()
              expect(send).toHaveBeenCalledTimes(2)
            }
          } finally {
            wrapper.unmount()
            send.mockReset()
            vi.restoreAllMocks()
          }
        })
    }
  }

  test('列表把进度缺失与零分开，超出上限只展示 100% 且不改变已知状态', async () => {
    const list = [undefined, -1, 0, 50, 102].map((progress, index) => ({ ...draft, id: 'item-' + index, progress }))
    getTaskList.mockResolvedValueOnce({ code: 0, list, total: list.length })
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      const bars = wrapper.findAll('[role="progressbar"]')
      expect(bars.map(b => b.text())).toEqual(['—', '—', '0%', '50%', '100%'])
      expect(bars.map(b => b.attributes('aria-valuenow'))).toEqual([undefined, undefined, '0', '50', '100'])
      expect(wrapper.findAll('.task-status').map(tag => tag.text())).toEqual(Array(5).fill('待启动'))
    } finally { wrapper.unmount() }
  })

  test('任务记录与评估证据分别判定，缺省的零计数不影响有充分依据的结论', async () => {
    const scanSummary = {
      complete: true, vulnerabilityConclusion: 'NO_FINDINGS',
      phases: { sample: { phase: 'poc', status: 'COMPLETE', coverage: { succeeded: 1 } } }
    }
    const row = { ...draft, status: 'SUCCESS', scanSummary }
    const list = [
      row,
      { ...row, id: 'missing', scanSummary: { ...scanSummary, phases: {} } },
      { ...row, id: 'conflicting', scanSummary: { ...scanSummary, vulnerabilities: 2 } },
      { ...row, id: 'inferred', statusSource: 'inferred' },
      { ...row, id: 'legacy', status: 'COMPLETED' }
    ]
    getTaskList.mockResolvedValueOnce({ code: 0, list, total: list.length })
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      expect(wrapper.findAll('.row-assessment .assessment-note').map(el => el.text())).toEqual([
        '评估范围内未发现风险', '评估证据不足', '评估证据不足', '暂无最终结论', '评估证据不足'
      ])
    } finally { wrapper.unmount() }
  })

  test('摘要或阶段计数损坏时不显示已完成或肯定的风险结论', async () => {
    const phase = { phase: 'poc', status: 'COMPLETE', coverage: { succeeded: 1 } }
    const list = [
      [{ assets: -1 }], [{ vulnerabilities: -1 }], [{ vulnerabilities: '0' }],
      [{ assets: 0.1 }], [{ assets: null }], [{}, { assets: -1 }],
      [{}, { vulnerabilities: '1', vulnerabilityConclusion: 'FINDINGS' }],
      [{ vulnerabilityConclusion: 'NO_FINDINGS', vulnerabilities: 1 },
        { vulnerabilities: 1, vulnerabilityConclusion: 'FINDINGS' }]
    ].map(([item, totals], i) => ({ ...draft, status: 'SUCCESS', id: 'invalid-count-' + i,
      scanSummary: { complete: true, vulnerabilityConclusion: 'NO_FINDINGS', ...totals, phases: { p: { ...phase, ...item } } } }))
    getTaskList.mockResolvedValueOnce({ code: 0, list, total: list.length })
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      expect(wrapper.findAll('.task-status').map(el => el.text())).toEqual(list.map(() => '部分完成'))
      const notes = wrapper.findAll('.row-assessment .assessment-note').map(el => el.text())
      expect(notes).toHaveLength(list.length)
      expect(notes.slice(0, -1).join('')).not.toMatch(/未发现风险|有风险记录/)
      expect(notes.at(-1)).toBe('有风险记录')
    } finally { wrapper.unmount() }
  })

  test('旧查询即使最后成功返回也不能覆盖新条件下的失败提示', async () => {
    let finish
    getTaskList.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      wrapper.vm.filterTags = ['新条件']
      getTaskList.mockResolvedValueOnce({ code: 0, list: [], total: 1 })
      await wrapper.vm.onTagsChange()
      finish({ code: 0, list: [draft], total: 1 })
      await flushPromises()
      expect(wrapper.text()).toContain('任务列表加载失败')
      expect(wrapper.text()).not.toContain(draft.name)
    } finally { wrapper.unmount() }
  })

  test('旧成功记录有部分、失败或超时回执时不展示已完成和未发现风险', async () => {
    const p = { phase: 'poc', status: 'COMPLETE', coverage: { succeeded: 1 } }
    const list = [
      { phases: { p: { ...p, status: 'PARTIAL' } } },
      { phases: { p: { ...p, coverage: { succeeded: 1, timedOut: 1 } } } },
      { phases: { p: { ...p, coverage: { succeeded: 1, input: 2 } } } },
      { phases: { p: { ...p, coverage: { succeeded: '1' } } } },
      { phases: { p, end: { phase: 'complete', status: 'FAILED' } } },
      { phases: { p }, warningCodes: ['result_persistence_degraded'] },
      { phases: { p }, outcome: 'PARTIAL' },
      { phases: { p: { ...p, reasonCodes: ['parse_error'] } } }
    ].map((item, index) => ({ ...draft, status: 'SUCCESS', id: 'old-' + index, progress: 100,
      scanSummary: { complete: true, vulnerabilityConclusion: 'NO_FINDINGS', ...item } }))
    getTaskList.mockResolvedValueOnce({ code: 0, list, total: list.length })
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      expect(wrapper.findAll('.task-status').map(el => el.text())).toEqual(list.map(() => '部分完成'))
      expect(wrapper.findAll('.row-assessment .assessment-note').map(el => el.text())).toEqual(
        list.map((_, i) => i === 3 ? '评估证据不足' : '部分评估'))
      expect(list.every(row => row.status === 'SUCCESS')).toBe(true)
    } finally { wrapper.unmount() }
  })

  test.each([Task, TaskDetail])('非管理员不能批量选择或归档记录 %s', async component => {
    useUserStore.mockReturnValueOnce({ isAdmin: false, canAccess: () => true })
    const { wrapper } = mountStatusMapper(component)
    try {
      await flushPromises()
      expect(wrapper.find('.row-check').exists()).toBe(false)
      expect(actions(wrapper)).not.toContain('归档')
      const confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
      archiveTasks.mockClear()
      await wrapper.vm.handleArchive(wrapper.vm.tableData)
      expect(confirm).not.toHaveBeenCalled()
      expect(archiveTasks).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
      vi.restoreAllMocks()
    }
  })

  test.each([Task, TaskDetail])('归档确认期间撤销管理员权限，旧确认不得提交 %s', async component => {
    const user = reactive({ isAdmin: true, canAccess: () => true })
    useUserStore.mockReturnValueOnce(user)
    const confirm = Promise.withResolvers()
    vi.spyOn(ElMessageBox, 'confirm').mockReturnValueOnce(confirm.promise)
    const { wrapper } = mountStatusMapper(component)
    try {
      await flushPromises()
      archiveTasks.mockClear()
      const pending = wrapper.vm.handleArchive(wrapper.vm.tableData)
      expect(ElMessageBox.confirm).toHaveBeenCalled()
      user.isAdmin = false
      confirm.resolve('confirm')
      await pending
      expect(archiveTasks).not.toHaveBeenCalled()
      expect(actions(wrapper)).not.toContain('归档')
    } finally {
      wrapper.unmount()
      vi.restoreAllMocks()
    }
  })

  test('归档确认期间账号切换，旧确认不能更改新账号看到的同名记录', async () => {
    const user = reactive({ token: 'example', userId: 'first', isAdmin: true, canAccess: () => true })
    useUserStore.mockReturnValueOnce(user)
    let accept
    vi.spyOn(ElMessageBox, 'confirm').mockImplementationOnce(() => new Promise(resolve => { accept = resolve }))
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      archiveTasks.mockClear()
      const pending = wrapper.vm.handleArchive(wrapper.vm.tableData)
      user.userId = 'next'
      await flushPromises()
      accept('confirm')
      await pending
      expect(archiveTasks).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
      vi.restoreAllMocks()
    }
  })

  // 每个输入各自挂载和清理。避免将多次完整渲染的耗时累积在一个用例中。
  const unverifiedStatuses = [
    ['SUCCESS', 'inferred'],
    ['CREATED', 'inferred'],
    ['', 'unknown'],
    ['CREATED', undefined],
    ['NEW_STATE', 'recorded']
  ]
  for (const [view, component] of [['列表', Task], ['详情', TaskDetail]]) {
    test.each(unverifiedStatuses)(`${view}：推断成功、空状态或旧接口均不得推导出可写状态 [%s, %s]`, async (status, statusSource) => {
      reply(component, { ...draft, status, statusSource, archivable: true, progress: 100, subTaskDone: 5, subTaskCount: 5 })
      const { wrapper } = mountStatusMapper(component)
      try {
        await flushPromises()
        expect(wrapper.get('.task-status, .detail-toolbar .el-tag').text()).toBe('状态待核对')
        if (component === Task) {
          expect(actions(wrapper)).toEqual(['详情', '更多'])
          expect(wrapper.find('.task-row-actions .el-dropdown').exists()).toBe(false)
          await wrapper.get('.task-row-actions [aria-haspopup="menu"]').trigger('click')
          await flushPromises()
          expect(wrapper.findAllComponents({ name: 'ElDropdownItem' }).map(item => item.text())).toEqual(['日志', '报告'])
        } else expect(actions(wrapper)).toEqual(['报告'])
        expect(wrapper.text()).not.toContain('未发现风险')
      } finally { wrapper.unmount() }
    })
  }

  test.each([Task, TaskDetail])('仅允许有编辑权限的已确认草稿使用正式编辑入口 %s', async component => {
    for (const allowed of [true, false]) {
      useUserStore.mockReturnValueOnce({ canAccess: path => allowed || path !== '/task/edit/:id' })
      reply(component, draft)
      const { wrapper } = mountStatusMapper(component)
      try {
        await flushPromises()
        expect(actions(wrapper).includes('编辑')).toBe(allowed)
        if (allowed) {
          await wrapper.findAll('button').find(btn => btn.text() === '编辑').trigger('click')
          expect(push).toHaveBeenLastCalledWith({ name: 'TaskEdit', params: { id: draft.id } })
        }
      } finally { wrapper.unmount() }
    }
  })

  test.each([Task, TaskDetail])('403 清除快照，不保留旧记录或继续定时读取 %s', async component => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
    const request = component === Task ? getTaskList : getTaskDetail
    reply(component, { ...draft, status: 'STARTED' })
    const { wrapper } = mountStatusMapper(component)
    try {
      await flushPromises()
      expect(wrapper.text()).toContain(draft.name)
      if (component === Task) {
        request.mockResolvedValueOnce({ code: 403 })
        await wrapper.vm.loadData()
      } else {
        request.mockRejectedValueOnce({ response: { status: 403 } })
        await wrapper.vm.loadDetail()
      }
      await flushPromises()
      expect(wrapper.text()).not.toContain(draft.name)
      expect(wrapper.text()).toContain('无权查看')
      const count = request.mock.calls.length
      await vi.advanceTimersByTimeAsync(60000)
      expect(request).toHaveBeenCalledTimes(count)
    } finally { wrapper.unmount(); vi.useRealTimers() }
  })

  test.each([
    { component: Task, request: getTaskList, read: 'loadData', selector: '.task-read-issue', retry: '.refresh-actions button', key: 'listLoadTimeout' },
    { component: TaskDetail, request: getTaskDetail, read: 'loadDetail', selector: '.detail-error', retry: '.detail-error button', key: 'detailLoadTimeout' }
  ])('$key 首次超时可重读，刷新超时仅展示旧副本，随后成功恢复', async ({ component, request, read, selector, retry, key }) => {
    request.mockRejectedValueOnce({ code: 'ETIMEDOUT' })
    const { wrapper, i18n } = mountStatusMapper(component)
    try {
      await flushPromises()
      expect(wrapper.get(selector).text()).toContain(zhCN.task[key])
      expect(wrapper.find('.el-empty, .overview-card, .el-table').exists()).toBe(false)
      i18n.global.locale.value = 'en-US'
      await wrapper.vm.$nextTick()
      expect(wrapper.get(selector).text()).toContain(enUS.task[key])
      reply(component, draft)
      await wrapper.get(retry).trigger('click')
      await flushPromises()
      expect(wrapper.find(selector).exists()).toBe(false)
      expect(actions(wrapper)).toContain(enUS.task.edit)

      request.mockResolvedValueOnce({ code: 408 })
      await wrapper.vm[read]()
      await flushPromises()
      expect(wrapper.get(selector).text()).toMatch(/Refresh timed out.*read-only.*\d{2}:\d{2}/)
      expect(wrapper.text()).toContain(draft.name)
      expect(actions(wrapper)).not.toContain(enUS.task.edit)
      i18n.global.locale.value = 'zh-CN'
      await wrapper.vm.$nextTick()
      expect(wrapper.get(selector).text()).toMatch(/刷新超时.*只读.*\d{2}:\d{2}/)
      reply(component, { ...draft, name: '重新读取的草稿' })
      await wrapper.get(retry).trigger('click')
      await flushPromises()
      expect(wrapper.find(selector).exists()).toBe(false)
      expect(wrapper.text()).toContain('重新读取的草稿')
      expect(actions(wrapper)).toContain(zhCN.task.edit)
    } finally { wrapper.unmount() }
  })

  test.each([
    { component: Task, request: getTaskList, read: 'loadData', selector: '.task-read-issue', retry: '.refresh-actions button' },
    { component: TaskDetail, request: getTaskDetail, read: 'loadDetail', selector: '.detail-error', retry: '.detail-error button' }
  ])('$component.__name 拒绝内层失败附带的完整记录，恢复后遇到内层 403 清空快照', async ({ component, request, read, selector, retry }) => {
    const stale = { ...draft, name: '失败回执附带的旧行' }
    const failed = code => component === Task
      ? { code: 0, list: [stale], total: 1, data: { code } }
      : { code: 0, data: { ...stale, code } }
    request.mockResolvedValueOnce(failed(500))
    const { wrapper } = mountStatusMapper(component)
    try {
      await flushPromises()
      expect(wrapper.get(selector).text()).toContain(component === Task ? zhCN.task.listLoadFailed : zhCN.task.detailLoadFailed)
      expect(wrapper.text()).not.toContain(stale.name)
      expect(actions(wrapper)).not.toContain(zhCN.task.edit)
      reply(component, draft)
      await wrapper.get(retry).trigger('click')
      await flushPromises()
      expect(wrapper.find(selector).exists()).toBe(false)
      expect(actions(wrapper)).toContain(zhCN.task.edit)

      request.mockResolvedValueOnce(failed(500))
      await wrapper.vm[read]()
      await flushPromises()
      expect(wrapper.get(selector).text()).toContain('刷新失败')
      expect(wrapper.text()).toContain(component === Task ? '当前为只读' : zhCN.task.detailReadOnly)
      expect(wrapper.text()).toContain(draft.name)
      expect(wrapper.text()).not.toContain(stale.name)
      expect(actions(wrapper)).not.toContain(zhCN.task.edit)

      request.mockResolvedValueOnce(failed(403))
      await wrapper.get(retry).trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain(zhCN.task.readDenied)
      expect(wrapper.text()).not.toContain(draft.name)
      expect(wrapper.text()).not.toContain(stale.name)
      expect(wrapper.vm.lastSuccess).toBeNull()
    } finally { wrapper.unmount() }
  })

  test.each([Task, TaskDetail])('迟到的超时回执不能覆盖新记录 %s', async component => {
    let finish
    const read = component === Task ? getTaskList : getTaskDetail
    read.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const { wrapper } = mountStatusMapper(component)
    try {
      await flushPromises()
      reply(component, draft)
      if (component === Task) await wrapper.vm.loadData()
      else await wrapper.vm.loadDetail()
      finish({ code: 504 })
      await flushPromises()
      expect(wrapper.find('.task-read-issue, .detail-error').exists()).toBe(false)
      expect(wrapper.text()).toContain(draft.name)
      expect(actions(wrapper)).toContain(zhCN.task.edit)
    } finally { wrapper.unmount() }
  })

  test('同条件刷新失败保留只读快照，换条件后不保留旧记录，错误不当空列表', async () => {
    reply(Task, draft)
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      getTaskList.mockRejectedValueOnce(new Error('Network Error'))
      await wrapper.vm.loadData()
      expect(wrapper.text()).toContain(draft.name)
      expect(wrapper.text()).toContain('刷新失败')
      expect(actions(wrapper)).not.toContain('编辑')
      wrapper.vm.filterTags = ['新条件']
      getTaskList.mockResolvedValueOnce({ code: 0, list: null, total: 0 })
      await wrapper.vm.onTagsChange()
      expect(wrapper.text()).not.toContain(draft.name)
      expect(wrapper.text()).toContain('任务列表加载失败')
      getTaskList.mockResolvedValueOnce({ code: 0, list: [], total: 0 })
      await wrapper.vm.loadData()
      expect(wrapper.text()).toContain('未找到匹配任务')
    } finally { wrapper.unmount() }
  })
})

describe('task history filters', () => {
  test.each([Task, TaskDetail])('hides reports without report access in %s', async component => {
    useUserStore.mockReturnValueOnce({ canAccess: path => path !== '/report' })
    const { wrapper } = mountStatusMapper(component)
    await flushPromises()
    expect(wrapper.findAll('button').some(button => button.text() === '报告')).toBe(false)
    wrapper.unmount()
  })

  test.each([
    ['重复 ID', [{ id: 'one' }, { id: 'one' }]],
    ['与当前归档视图矛盾', [{ id: 'one', archived: true }]]
  ])('%s 的列表只显示读取错误，不能按错误行编辑', async (_, list) => {
    getTaskList.mockResolvedValueOnce({ code: 0, total: list.length, list })
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      expect(wrapper.text()).toContain('任务列表加载失败')
      expect(wrapper.vm.tableData).toEqual([])
      expect(wrapper.find('.task-row-actions button').exists()).toBe(false)
    } finally { wrapper.unmount() }
  })

  test('列表返回 404 后重试仍使用原查询，不扩大读取范围', async () => {
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      wrapper.vm.filterTags = ['部门复核']
      wrapper.vm.filterStatus = 'UNVERIFIED'
      getTaskList.mockResolvedValueOnce({ code: 404 })
      await wrapper.vm.onTagsChange()
      expect(wrapper.text()).toContain('任务列表加载失败')
      await wrapper.vm.loadData()
      expect(getTaskList).toHaveBeenLastCalledWith({
        archived: false, status: 'UNVERIFIED', tags: ['部门复核'], page: 1, pageSize: 20
      }, expect.any(AbortSignal))
    } finally { wrapper.unmount() }
  })

  test('retains tag options across pages and resets the selected page', async () => {
    getTaskList.mockResolvedValueOnce({ code: 0, total: 21, list: [{ id: 'example' }], availableTags: ['A', 'B'] })
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      expect(wrapper.vm.allTags).toEqual(['A', 'B'])
      wrapper.vm.pagination.page = 2
      wrapper.vm.filterTags = ['B']
      getTaskList.mockResolvedValueOnce({ code: 0, total: 0, list: [], availableTags: ['A'] })
      await wrapper.vm.onTagsChange()
      expect(getTaskList).toHaveBeenLastCalledWith(expect.objectContaining({ tags: ['B'], page: 1 }), expect.any(AbortSignal))
      expect(wrapper.vm.allTags).toEqual(['A', 'B'])
    } finally {
      wrapper.unmount()
    }
  })

  test('日志下拉保留已读各页节点，切换筛选不会丢失其他选项', async () => {
    const { wrapper } = mountStatusMapper(Task)
    const logs = (...names) => ({ code: 0, total: 501, list: names.map(workerName => ({ workerName, message: 'entry', level: 'INFO' })) })
    try {
      await flushPromises()
      getTaskLogs.mockClear().mockResolvedValueOnce(logs('A', 'A', 'B'))
      await wrapper.vm.showLogs({ id: 'one', taskId: 'one' })
      expect(wrapper.vm.logWorkers).toEqual(['A', 'B'])
      getTaskLogs.mockResolvedValueOnce(logs('C'))
      wrapper.vm.changeLogPage(2)
      await flushPromises()
      expect(wrapper.vm.logWorkers).toEqual(['A', 'B', 'C'])
      wrapper.vm.logWorkerFilter = 'B'
      getTaskLogs.mockResolvedValueOnce(logs('B'))
      await wrapper.vm.loadTaskLogs()
      expect(wrapper.vm.logWorkers).toEqual(['A', 'B', 'C'])
      expect(wrapper.vm.taskLogs).toEqual(logs('B').list)
      expect(getTaskLogs).toHaveBeenCalledTimes(3)
    } finally { wrapper.unmount() }
  })

  test.each(['关闭', '切换记录', '撤权'])('日志下拉在%s后清空既往选项', async reason => {
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      getTaskLogs.mockResolvedValueOnce({ code: 0, list: [{ workerName: 'private', message: 'entry', level: 'INFO' }] })
      await wrapper.vm.showLogs({ id: 'one', taskId: 'one' })
      expect(wrapper.vm.logWorkers).toEqual(['private'])
      if (reason === '关闭') wrapper.vm.closeLogPanel()
      else if (reason === '切换记录') await wrapper.vm.showLogs({ id: 'two', taskId: 'two' })
      else {
        getTaskLogs.mockResolvedValueOnce({ code: 403 })
        await wrapper.vm.loadTaskLogs()
      }
      expect(wrapper.vm.logWorkers).toEqual([])
    } finally { wrapper.unmount() }
  })

  test('a late log response for A cannot overwrite B', async () => {
    const { wrapper } = mountStatusMapper(Task)
    let resolveA
    try {
      await flushPromises()
      getTaskLogs.mockImplementationOnce(() => new Promise(resolve => { resolveA = resolve }))
        .mockResolvedValueOnce({ code: 0, list: [{ message: 'message B', level: 'INFO' }], total: 1 })
      const first = wrapper.vm.showLogs({ id: 'a', taskId: 'a', name: 'Task A' })
      await wrapper.vm.showLogs({ id: 'b', taskId: 'b', name: 'Task B' })
      resolveA({ code: 0, list: [{ message: 'message A', level: 'INFO' }], total: 1 })
      await first
      await flushPromises()
      expect(wrapper.get('.log-container').text()).toContain('message B')
      expect(wrapper.get('.log-container').text()).not.toContain('message A')
    } finally {
      wrapper.unmount()
    }
  })

  test('searches stored logs, pages matches and distinguishes unavailable logs from no matches', async () => {
    const { wrapper } = mountStatusMapper(TaskDetail)
    try {
      await flushPromises()
      wrapper.vm.logSearch = 'example'
      wrapper.vm.logLevelFilter = 'ERROR'
      getTaskLogs.mockResolvedValueOnce({ code: 0, list: [{ level: 'ERROR', message: 'example' }], total: 501 })
      await wrapper.vm.loadTaskLogs()
      expect(getTaskLogs).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, search: 'example', level: 'ERROR' }))
      expect(wrapper.text()).toContain('共 501 条日志')
      getTaskLogs.mockResolvedValueOnce({ code: 503 })
      wrapper.vm.changeLogPage(2)
      await flushPromises()
      expect(getTaskLogs).toHaveBeenLastCalledWith(expect.objectContaining({ page: 2, search: 'example', level: 'ERROR' }))
      expect(wrapper.text()).toContain('日志读取服务未就绪')
      getTaskLogs.mockResolvedValueOnce({ code: 500 })
      await wrapper.vm.loadTaskLogs()
      expect(wrapper.text()).toContain('日志读取失败')
      await wrapper.vm.loadTaskLogs()
      expect(wrapper.text()).toContain('没有匹配的日志')
    } finally {
      wrapper.unmount()
    }
  })
})

describe('task detail load failures', () => {
  test('ignores a late 404 from the previous task when navigating between details', async () => {
    const route = reactive({ query: { id: 'previous' } })
    useRoute.mockReturnValueOnce(route)
    let respond
    getTaskDetail.mockImplementationOnce(() => new Promise(resolve => { respond = resolve }))
    const { wrapper } = mountStatusMapper(TaskDetail)
    try {
      route.query.id = 'partial-task'
      await flushPromises()
      expect(wrapper.get('.overview-card').text()).toContain('completed partial task')
      respond({ code: 404 })
      await flushPromises()
      expect(wrapper.get('.overview-card').text()).toContain('completed partial task')
      expect(wrapper.text()).not.toContain('任务不存在')

      route.query.id = ''
      await flushPromises()
      expect(wrapper.find('.overview-card').exists()).toBe(false)
      expect(wrapper.text()).toContain('缺少任务 ID')
    } finally {
      wrapper.unmount()
    }
  })

  test('continues polling after a timeout and stops once the task has ended', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: { id: 'partial-task', status: 'PENDING', statusSource: 'recorded' } })
      .mockRejectedValueOnce({ code: 'ECONNABORTED' })
    const { wrapper } = mountStatusMapper(TaskDetail)
    try {
      await flushPromises()
      await vi.advanceTimersByTimeAsync(5000)
      expect(wrapper.get('.detail-error').text()).toContain('刷新超时')
      await vi.advanceTimersByTimeAsync(5000)
      expect(wrapper.find('.detail-error').exists()).toBe(false)
      expect(wrapper.get('.overview-card').text()).toContain('completed partial task')
      const calls = getTaskDetail.mock.calls.length
      await vi.advanceTimersByTimeAsync(10000)
      expect(getTaskDetail).toHaveBeenCalledTimes(calls)
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })

  test.each(['500', 'network'])('allows retry after an initial %s error', async (failure) => {
    if (failure === '500') getTaskDetail.mockResolvedValueOnce({ code: 500, msg: '查询失败' })
    else getTaskDetail.mockRejectedValueOnce(new Error('timeout'))

    const { wrapper } = mountStatusMapper(TaskDetail)
    await flushPromises()
    expect(wrapper.text()).not.toContain('任务不存在或已被删除')
    expect(wrapper.find('.overview-card').exists()).toBe(false)
    await wrapper.get('.detail-error button').trigger('click')
    await flushPromises()
    expect(wrapper.find('.detail-error').exists()).toBe(false)
    expect(wrapper.find('.overview-card').exists()).toBe(true)
    wrapper.unmount()
  })

  test('keeps the last successful detail read-only until refresh succeeds', async () => {
    const running = { code: 0, data: { id: 'partial-task', taskId: 'partial-task', name: '测试任务', status: 'STARTED', statusSource: 'recorded', archived: false } }
    getTaskDetail.mockResolvedValueOnce(running).mockResolvedValueOnce({ code: 500 })
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date(2026, 0, 1, 10, 23, 45))
    const { wrapper } = mountStatusMapper(TaskDetail)
    const disabled = () => Object.fromEntries(wrapper.findAll('.toolbar-actions button').map(b => [b.text(), b.element.disabled]))
    try {
      await flushPromises()
      vi.setSystemTime(new Date(2026, 0, 1, 10, 44, 12))
      await wrapper.vm.loadDetail()
      await flushPromises()
      const error = wrapper.get('.detail-error').text()
      expect(error).toContain('刷新失败')
      expect(error).toContain('10:23')
      expect(wrapper.get('.overview-card').text()).toContain('测试任务')
      expect(disabled()).toEqual({ 暂停: true, 停止: true, 报告: false, 归档: true })

      getTaskDetail.mockResolvedValueOnce(running)
      await wrapper.get('.detail-error button').trigger('click')
      await flushPromises()
      expect(wrapper.find('.detail-error').exists()).toBe(false)
      expect(disabled()).toEqual({ 暂停: false, 停止: false, 报告: false, 归档: true })
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })

  test('clears the previous task only after a confirmed 404', async () => {
    const { wrapper } = mountStatusMapper(TaskDetail)
    await flushPromises()
    expect(wrapper.find('.overview-card').exists()).toBe(true)
    getTaskDetail.mockResolvedValueOnce({ code: 404 })
    await wrapper.vm.loadDetail()
    await flushPromises()
    expect(wrapper.vm.task?.id).toBeFalsy()
    expect(wrapper.find('.toolbar-actions').exists()).toBe(false)
    expect(wrapper.find('.overview-card').exists()).toBe(false)
    expect(wrapper.find('.detail-error').exists()).toBe(false)
    expect(wrapper.text()).toContain('任务不存在或已被删除')
    wrapper.unmount()
  })

  test('blocks a pending modification if refresh fails while the confirmation is open', async () => {
    const { wrapper } = mountStatusMapper(TaskDetail)
    let confirm
    vi.spyOn(ElMessageBox, 'confirm').mockImplementationOnce(() => new Promise(resolve => { confirm = resolve }))
    try {
      await flushPromises()
      const pending = wrapper.vm.handleArchive()
      getTaskDetail.mockRejectedValueOnce(new Error('timeout'))
      await wrapper.vm.loadDetail()
      confirm('confirm')
      await pending
      expect(archiveTasks).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
    }
  })
})

describe('task archive and retry results', () => {
  test.each(['刷新', '消失', '取消'])('确认归档期间%s，失效时告知用户且不再提交', async action => {
    const { wrapper } = mountStatusMapper(Task)
    let finish
    vi.spyOn(ElMessageBox, 'confirm').mockImplementationOnce(() => new Promise((resolve, reject) => {
      finish = action === '取消' ? reject : resolve
    }))
    const warning = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
    try {
      await flushPromises()
      archiveTasks.mockClear()
      const pending = wrapper.vm.handleArchive(wrapper.vm.tableData)
      if (action === '消失') getTaskList.mockResolvedValueOnce({ code: 0, list: [], total: 0 })
      await wrapper.vm.loadData()
      finish()
      await pending
      expect(archiveTasks).not.toHaveBeenCalled()
      if (action === '取消') expect(warning).not.toHaveBeenCalled()
      else expect(warning).toHaveBeenCalledWith(expect.stringContaining('重新确认'))
    } finally {
      wrapper.unmount()
      vi.restoreAllMocks()
    }
  })
  test('refreshes the list after a partial change without reporting full success', async () => {
    const rows = [{ id: 'one', status: 'PARTIAL' }, { id: 'two', status: 'STOPPED' }]
      .map(row => ({ ...row, archived: false, archivable: true, statusSource: 'recorded' }))
    getTaskList.mockResolvedValueOnce({ code: 0, total: 2, list: rows })
      .mockResolvedValueOnce({ code: 0, total: 1, list: rows.slice(1) })
    vi.spyOn(ElMessageBox, 'confirm').mockResolvedValueOnce('confirm')
    vi.spyOn(feedback, 'success').mockImplementation(() => {})
    vi.spyOn(feedback, 'error').mockImplementation(() => {})
    archiveTasks.mockResolvedValueOnce({ code: 409, msg: '仅确认归档 1/2 条任务' })
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      await wrapper.vm.handleArchive(wrapper.vm.tableData)
      expect(archiveTasks).toHaveBeenLastCalledWith(['one', 'two'])
      expect(feedback.success).not.toHaveBeenCalled()
      expect(feedback.error).toHaveBeenCalledWith('仅确认归档 1/2 条任务')
      expect(wrapper.vm.tableData.map(row => row.id)).toEqual(['two'])
      wrapper.vm.pagination.page = 3
      getTaskList.mockResolvedValueOnce({ code: 0, total: 1, list: [{ ...rows[0], archived: true }] })
      await wrapper.findAll('.table-toolbar input[type="radio"]')[1].setValue()
      await flushPromises()
      expect(getTaskList).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, archived: true }), expect.any(AbortSignal))
      expect(wrapper.get('.el-table__row .task-row-actions .cell').text()).not.toContain(zhCN.task.retry)
      expect(wrapper.text()).toContain('恢复')
    } finally {
      wrapper.unmount()
      vi.restoreAllMocks()
    }
  })

  test('rejects active or inferred states even when progress is 100 percent', async () => {
    getTaskList.mockResolvedValueOnce({
      code: 0, total: 5, list: [
        { id: 'running', status: 'STARTED', statusSource: 'recorded', archived: false, progress: 100 },
        { id: 'unknown', status: 'SUCCESS', statusSource: 'inferred', progress: 100, archived: false, archivable: true },
        { id: 'missing', status: 'SUCCESS', statusSource: 'recorded', progress: 100, archived: false },
        { id: 'unsupported', status: 'SUCCESS', progress: 100, archived: false, archivable: true },
        { id: 'finished', status: 'SUCCESS', statusSource: 'recorded', progress: 100, archived: false, archivable: true }
      ]
    })
    const { wrapper } = mountStatusMapper(Task)
    try {
      await flushPromises()
      const buttons = wrapper.findAll('.el-table__row .task-row-actions button').filter(btn => btn.text() === '归档')
      expect(buttons.map(button => button.element.disabled)).toEqual([true, true, true, true, false])
    } finally {
      wrapper.unmount()
    }
  })

  test('archived details are read-only and restoring does not start a task', async () => {
    getTaskDetail.mockResolvedValueOnce({ code: 0, data: { id: 'partial-task', status: 'PARTIAL', statusSource: 'recorded', archived: true } })
    vi.spyOn(ElMessageBox, 'confirm').mockResolvedValueOnce('confirm')
    vi.spyOn(feedback, 'success').mockImplementation(() => {})
    restoreTasks.mockResolvedValueOnce({ code: 0 })
    const { wrapper } = mountStatusMapper(TaskDetail)
    try {
      await flushPromises()
      expect(wrapper.findAll('.toolbar-actions button').map(btn => btn.text())).toEqual(['报告', '恢复'])
      await wrapper.vm.handleArchive()
      expect(restoreTasks).toHaveBeenLastCalledWith(['partial-task'])
      expect(wrapper.get('.toolbar-actions').text()).toContain('归档')
    } finally {
      wrapper.unmount()
      vi.restoreAllMocks()
    }
  })

  test.each([Task, TaskDetail])('links the new record even when its start was not confirmed in %s', async component => {
    vi.spyOn(ElMessageBox, 'confirm').mockResolvedValueOnce('confirm')
    vi.spyOn(feedback, 'warning').mockImplementation(() => {})
    vi.spyOn(feedback, 'success').mockImplementation(() => {})
    retryTask.mockResolvedValueOnce({ code: 500, id: 'new-task' })
    const { wrapper } = mountStatusMapper(component)
    try {
      await flushPromises()
      push.mockClear()
      await wrapper.vm.handleRetry(wrapper.vm.tableData?.[0])
      expect(feedback.success).not.toHaveBeenCalled()
      expect(feedback.warning).toHaveBeenCalledWith(expect.stringContaining('启动结果未确认'))
      expect(push).toHaveBeenCalledWith({ path: '/task/detail', query: { id: 'new-task' } })
    } finally {
      wrapper.unmount()
      vi.restoreAllMocks()
    }
  })
})

describe('暂停和停止确认', () => {
  for (const [component, read] of [[Task, 'loadData'], [TaskDetail, 'loadDetail']]) {
    for (const [action, send] of [['handlePause', pauseTask], ['handleStop', stopTask]]) {
      test.each(['same', 'changed', 'cancel'])(component.__name + ' ' + action + ' %s', async scenario => {
        const row = { id: 'partial-task', taskId: 'run', name: 'fixture', archived: false, statusSource: 'recorded', status: 'STARTED' }
        function reply(data) {
          if (component === Task) getTaskList.mockResolvedValueOnce({ code: 0, list: [data], total: 1 })
          else getTaskDetail.mockResolvedValueOnce({ code: 0, data })
        }
        reply(row)
        const { wrapper } = mountStatusMapper(component)
        const gate = Promise.withResolvers()
        vi.spyOn(ElMessageBox, 'confirm').mockReturnValueOnce(gate.promise)
        const warning = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
        vi.spyOn(feedback, 'success').mockImplementation(() => {})
        send.mockClear().mockResolvedValue({ code: 0 })
        try {
          await flushPromises()
          const pending = wrapper.vm[action](wrapper.vm.tableData?.[0])
          reply({ ...row, progress: 15, status: scenario === 'changed' ? 'STOPPED' : 'STARTED' })
          await wrapper.vm[read]()
          if (scenario === 'cancel') gate.reject('cancel')
          else gate.resolve('confirm')
          await pending
          await flushPromises()
          expect(send).toHaveBeenCalledTimes(scenario === 'same' ? 1 : 0)
          if (scenario === 'same') expect(send).toHaveBeenCalledWith({ id: row.id })
          if (scenario === 'changed') expect(warning).toHaveBeenCalledWith(zhCN.task.interruptionSkipped)
        } finally { wrapper.unmount() }
      })
    }
  }
})

describe('等待确认期间的刷新与操作反馈', () => {
  for (const [component, load, read] of [[Task, getTaskList, 'loadData'], [TaskDetail, getTaskDetail, 'loadDetail']]) {
    for (const [action, send] of [['handlePause', pauseTask], ['handleStop', stopTask], ['handleRetry', retryTask]]) {
      test.each([
        [1, 'unchanged'], [6, 'refresh'], [35, 'refresh'], [6, 'changed'], [6, 'revoked'], [6, 'cancel']
      ])(component.__name + ' ' + action + ' %i 秒 %s', async (seconds, scenario) => {
        vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
        const user = reactive({ isAdmin: true, canAccess: () => true, loginRevision: 1 })
        useUserStore.mockReturnValueOnce(user)
        const retry = action === 'handleRetry'
        const record = { id: 'partial-task', taskId: 'first', name: 'fixture', archived: false,
          statusSource: 'recorded', status: retry ? 'PARTIAL' : 'STARTED' }
        const previous = load.getMockImplementation()
        load.mockClear().mockImplementation(async () => component === Task
          ? { code: 0, list: [{ ...record }], total: 1 }
          : { code: 0, data: { ...record } })
        const gate = Promise.withResolvers()
        const confirmation = vi.spyOn(ElMessageBox, 'confirm').mockReturnValueOnce(gate.promise)
        const warning = vi.spyOn(feedback, 'warning').mockImplementation(() => {})
        const success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
        send.mockClear().mockResolvedValue({ code: 0, id: 'synthetic' })
        const { wrapper } = mountStatusMapper(component)
        try {
          await flushPromises()
          const pending = wrapper.vm[action](wrapper.vm.tableData?.[0])
          expect(confirmation).toHaveBeenCalledOnce()
          if (scenario === 'changed') record.taskId = 'replaced'
          if (scenario === 'revoked') user.isAdmin = false
          await vi.advanceTimersByTimeAsync(seconds * 1000)
          await flushPromises()
          if (scenario === 'refresh' || scenario === 'changed') {
            // A terminal detail record has no timer. Exercise a manual read as well.
            if (load.mock.calls.length === 1) await wrapper.vm[read]()
            expect(load.mock.calls.length).toBeGreaterThan(1)
          }
          expect(send).not.toHaveBeenCalled()
          if (scenario === 'cancel') gate.reject('cancel')
          else gate.resolve('confirm')
          await pending
          await flushPromises()
          const stale = scenario === 'changed' || scenario === 'revoked' || (retry && scenario === 'refresh')
          if (stale || scenario === 'cancel') {
            expect(send).not.toHaveBeenCalled()
            expect(success).not.toHaveBeenCalled()
            if (stale) expect(warning).toHaveBeenCalledExactlyOnceWith(zhCN.task.interruptionSkipped)
            else expect(warning).not.toHaveBeenCalled()
          } else {
            expect(send).toHaveBeenCalledExactlyOnceWith({ id: record.id })
            expect(success).toHaveBeenCalledOnce()
          }
        } finally {
          wrapper.unmount()
          load.mockImplementation(previous)
          vi.restoreAllMocks()
          vi.useRealTimers()
        }
      })
    }
  }
})

test('挂起的列表读取会中止，超时后可以重试', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  let signal
  getTaskList.mockImplementationOnce((_, current) => new Promise((_, reject) => {
    signal = current
    current.addEventListener('abort', () => reject({ code: 'ERR_CANCELED' }), { once: true })
  }))
  const { wrapper } = mountStatusMapper(Task)
  try {
    await vi.advanceTimersByTimeAsync(15000)
    expect(signal.aborted).toBe(true)
    expect(wrapper.text()).toContain(zhCN.task.listLoadTimeout)
    await wrapper.vm.loadData()
    await flushPromises()
    expect(wrapper.text()).not.toContain(zhCN.task.listLoadTimeout)
    expect(wrapper.vm.tableData[0].name).toBe('completed partial task')
    expect(wrapper.get('.el-table').exists()).toBe(true)
  } finally {
    wrapper.unmount()
    vi.useRealTimers()
  }
})
