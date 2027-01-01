import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, RouterLinkStub, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import TaskDetail from '@/views/TaskDetail.vue'
import { getTaskDetail } from '@/api/task'
import { coverageDetails, phaseRows, progressValue } from '@/utils/taskPresentation'
import { taskStatusRows, normalizeSummary } from '@/components/dashboard/summary'

vi.mock('vue-router', () => ({ useRoute: () => ({ query: { id: 'fixture' } }), useRouter: () => ({ push: vi.fn() }) }))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({ canAccess: () => true }) }))
vi.mock('@/api/request', () => ({ default: { post: vi.fn().mockResolvedValue({ code: 0, registrations: [] }) } }))
vi.mock('@/api/task', () => ({
  getTaskDetail: vi.fn(), getTaskLogs: vi.fn(), archiveTasks: vi.fn(), restoreTasks: vi.fn(), retryTask: vi.fn(),
  startTask: vi.fn(), pauseTask: vi.fn(), resumeTask: vi.fn(), stopTask: vi.fn()
}))

const config = { domainscan: { enable: true }, dirscan: { enable: true } }
const fixture = {
  id: 'fixture', taskId: 'example', status: 'FAILURE', statusSource: 'recorded',
  archived: false, progress: 100, subTaskCount: 6, subTaskDone: 0, currentPhase: '完成', config: JSON.stringify(config)
}
let wrapper, i18n
beforeEach(() => {
  vi.clearAllMocks()
  i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
})
async function show(data) {
  getTaskDetail.mockResolvedValueOnce({ code: 0, data: { ...fixture, ...data } })
  wrapper = mount(TaskDetail, { global: { plugins: [i18n, ElementPlus], stubs: { RouterLink: RouterLinkStub } } })
  await flushPromises()
}

test('失败记录先展示原因，区分早期失败、缺回执和失败回执', async () => {
  await show({ result: '示例记录失败' })
  const card = wrapper.get('.overview-card')
  expect(card.get('.failure-hint').text()).toContain('示例记录失败')
  expect(card.get('.el-progress').text()).toBe('0%')
  expect(card.text()).toContain('0/6')
  expect(wrapper.find('.workflow-node.is-success').exists()).toBe(false)
  expect(wrapper.findAll('.workflow-node.is-unknown')).toHaveLength(2)
  getTaskDetail.mockResolvedValueOnce({ code: 0, data: {
    ...fixture, subTaskDone: 6, result: 'Coverage:failure:dirscan',
    scanSummary: { phases: { a: { phase: 'domainscan', status: 'COMPLETE' }, b: { phase: 'dirscan', status: 'FAILED' } } }
  } })
  await wrapper.vm.loadDetail()
  await flushPromises()
  expect(card.text()).not.toContain('100%')
  expect(card.get('.failure-hint').text()).toContain(zh.task.workflowDirScan)
  expect(wrapper.get('.workflow-node.is-failed').text()).toContain(zh.task.workflowDirScan)
  expect(wrapper.get('.workflow-node.is-success').text()).toContain(zh.task.workflowSubdomainScan)
  i18n.global.locale.value = 'en-US'
  await flushPromises()
  expect(card.get('.failure-hint').text()).toContain(en.task.workflowDirScan)
})

test.each([
  [undefined, '未确认'], [false, zh.task.disabled], [true, zh.task.enabled], ['false', '未确认']
])('开关 %s 只按明确布尔值显示，预期 %s', async (enable, label) => {
  await show({ config: JSON.stringify({ portscan: { enable } }) })
  const module = wrapper.findAll('.module-card')[1]
  expect(module.get('.el-tag').text()).toBe(label)
  expect(module.text()).not.toMatch(/naabu|top100/)
  expect(wrapper.findAll('.workflow-node')).toHaveLength(enable === true ? 1 : 0)
})

test('重新排队不复用已暂停的阶段，保留派发时间且不显示为实际开始', async () => {
  await show({ status: 'PENDING', currentPhase: '已暂停', startTime: '2026-12-27 08:00:00', progress: 0 })
  expect(wrapper.get('.strategy-stats').text()).toContain(zh.task.pendingExec)
  expect(wrapper.get('.strategy-stats').text()).not.toContain(zh.task.paused)
  expect(wrapper.get('.time-cards').text()).toContain('派发时间')
  expect(wrapper.get('.time-cards').text()).not.toContain(zh.task.startTime)
  expect(wrapper.findAll('.workflow-node.is-pending')).toHaveLength(2)
})

test('阶段显示不通过全局完成标识推测，多个回执冲突时优先显示失败', () => {
  const summary = { phases: {
    a: { phase: 'dirscan', status: 'COMPLETE' }, b: { phase: 'dirscan', status: 'FAILED' }
  } }
  expect(phaseRows(config, 'PARTIAL', '完成', summary).map(r => r.status)).toEqual(['unknown', 'failed'])
  expect(phaseRows(config, 'SUCCESS', '完成', null).map(r => r.status)).toEqual(['unknown', 'unknown'])
  expect(progressValue({ ...fixture, subTaskDone: 2 })).toBe(33)
  expect(progressValue({ ...fixture, subTaskDone: 6 })).toBeNull()
})

test('节点交接冲突优先解释失败原因，保留阶段记录且不回显未知诊断', async () => {
  await show({ status: 'FAILURE', scanSummary: {
    outcome: 'FAILURE', complete: false, vulnerabilityConclusion: 'NOT_EVALUATED',
    warningCodes: ['private-raw', 'phase_lease_conflict'],
    phases: { a: { phase: 'domainscan', status: 'COMPLETE' } }
  } })
  const hint = wrapper.get('.failure-hint')
  expect(hint.text()).toContain('阶段回执租约冲突')
  expect(hint.text()).not.toContain('private-raw')
  expect(wrapper.get('.assessment-note').text()).not.toContain('未发现')
  i18n.global.locale.value = 'en-US'
  await flushPromises()
  expect(hint.text()).toContain('Stage receipt lease conflict')
  expect(hint.text()).not.toContain('private-raw')
})

test.each(['PARTIAL', 'SUCCESS', 'FAILURE'])('详情解释异常回执且不回显原始诊断 %s', async status => {
  await show({ status, subTaskDone: 6, scanSummary: {
    complete: true, vulnerabilityConclusion: 'NO_FINDINGS', warningCodes: ['timeout', 'private-raw'],
    phases: {
      p: { phase: 'poc', status: 'COMPLETE', coverage: { succeeded: 1 } },
      d: { phase: 'dirscan', status: 'COMPLETE', coverage: { timedOut: 1 }, reasonCodes: ['parse_error'] }
    }
  } })
  const hint = wrapper.get(status === 'FAILURE' ? '.failure-hint' : '.partial-hint')
  expect(hint.text()).toContain('超时')
  expect(hint.text()).toContain('解析失败')
  expect(hint.text()).not.toContain('private-raw')
  expect(wrapper.get('.assessment-note').text()).not.toContain('未发现')
  expect(wrapper.find('.workflow-node.is-success').exists()).toBe(false)
  i18n.global.locale.value = 'en-US'
  await flushPromises()
  expect(hint.text()).toContain('Timed out')
  expect(hint.text()).toContain('Parsing failed')
  expect(hint.text()).not.toContain('private-raw')
})

const partialPoc = {
  phase: 'poc', status: 'PARTIAL', subTaskId: 'a',
  coverage: { input: 6, attempted: 3, succeeded: 3, uncovered: 3, timedOut: 0, failed: 0 }
}

test.each(['PARTIAL', 'SUCCESS'])('进度达到 100%% 时按阶段回执解释覆盖缺口，原状态 %s', async status => {
  await show({ status, subTaskDone: 6, scanSummary: {
    outcome: 'PARTIAL', vulnerabilities: 8, vulnerabilityConclusion: 'FINDINGS',
    warningCodes: ['coverage_incomplete'],
    phases: {
      a: partialPoc, b: { phase: 'domainscan', status: 'SKIPPED_NOT_APPLICABLE' },
      c: { phase: 'complete', status: 'COMPLETE', coverage: { input: 1, succeeded: 1 } }
    }
  } })
  const hint = wrapper.get('.partial-hint')
  expect(hint.text()).toContain('漏洞扫描已覆盖 3/6 个资产，3 个未覆盖')
  expect(hint.text()).toContain('100% 表示所有子任务均已结束')
  expect(hint.text()).not.toMatch(/HTTP|子域名|检查范围不完整|部分检查未完成/)
  expect(wrapper.get('.assessment-note').text()).toBe('有风险记录')
  expect(wrapper.get('.el-progress').text()).toBe('100%')
  i18n.global.locale.value = 'en-US'
  await flushPromises()
  expect(hint.text()).toContain('Vulnerability Scan covered 3/6 assets')
  expect(hint.text()).toContain('3 not covered')
  expect(hint.text()).toContain('100%')
  expect(getTaskDetail).toHaveBeenCalledOnce()
})

test('有覆盖明细时仍保留其他异常原因，部分进度不声称全部结束', async () => {
  await show({ status: 'PARTIAL', subTaskDone: 4, scanSummary: {
    warningCodes: ['parse_error', 'private-raw'],
    phases: { a: partialPoc, b: { phase: 'dirscan', status: 'FAILED', coverage: { timedOut: 1 } } }
  } })
  const message = wrapper.get('.partial-hint').text()
  expect(message).toContain('3/6')
  expect(message).toContain('解析失败')
  expect(message).toContain('超时')
  expect(message).not.toMatch(/100%|private-raw/)
})

test('同阶段不同子任务合并成功和部分完成的回执，按阶段分别展示', () => {
  const details = coverageDetails({ phases: {
    a: partialPoc,
    b: { phase: 'pocscan', status: 'COMPLETE', subTaskId: 'b', coverage: { input: 2, succeeded: 2 } },
    c: { phase: 'port_identify', status: 'UNCOVERED', coverage: { input: 2, succeeded: 0, uncovered: 2 } },
    d: { ...partialPoc, phase: 'private-raw' }
  } }, i18n.global.t)
  expect(details).toHaveLength(2)
  expect(details.join(' ')).toContain('漏洞扫描已覆盖 5/8 个资产，3 个未覆盖')
  expect(details.join(' ')).toContain('端口识别')
  expect(details.join(' ')).toContain('0/2')
})

test('重复或无法区分的回执、缺失及矛盾的计数不生成覆盖比例', () => {
  const format = phases => coverageDetails({ phases }, i18n.global.t)
  expect(format({ a: partialPoc, b: { ...partialPoc, phase: 'pocscan' } })).toEqual([])
  expect(format({ a: partialPoc, b: { ...partialPoc, subTaskId: undefined } })).toEqual([])
  for (const patch of [{ input: 0 }, { succeeded: undefined }, { attempted: 2 }, { uncovered: -1 },
    { uncovered: 4 }, { uncovered: '3' }, { uncovered: undefined }, { failed: 1 }, { input: 6.5 }]) {
    expect(format({ a: { ...partialPoc, coverage: { ...partialPoc.coverage, ...patch } } })).toEqual([])
  }
})

test('工作台任务分组含暂停、停止、撤销及未知状态，统计不可用时不显示零', () => {
  const sample = {
    taskTotal: 45, taskPending: 1, taskRunning: 2, taskSuccess: 3, taskLegacyCompleted: 0, taskCompleted: 3,
    taskPartial: 4, taskFailed: 5, taskPaused: 6, taskStopped: 7, taskRevoked: 8, taskUnverified: 9
  }
  const rows = taskStatusRows(sample)
  expect(rows.reduce((n, row) => n + row.value, 0)).toBe(sample.taskTotal)
  expect(rows.map(row => row.status)).toEqual(expect.arrayContaining(['PAUSED', 'STOPPED', 'REVOKED', 'UNVERIFIED']))
  const unavailable = normalizeSummary({ ...sample, unavailable: ['tasks'] })
  expect(taskStatusRows(unavailable).every(row => row.value === null)).toBe(true)
})
