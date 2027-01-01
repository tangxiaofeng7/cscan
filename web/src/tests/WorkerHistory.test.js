import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus, { ElDrawer, ElPopconfirm, ElSelect } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { useUserStore } from '@/stores/user'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import Worker from '@/views/Worker.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

let page, user
beforeEach(async () => {
  localStorage.clear()
  Object.assign(localStorage, { token: 'fixture', userId: 'fixture', role: 'admin' })
  const pinia = createPinia()
  user = useUserStore(pinia)
  user.setAdminFlag(true)
  user.setManagedPaths(['/worker', '/worker-logs'])
  user.setMenuPaths(['/worker', '/worker-logs'])
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  vi.spyOn(feedback, 'error').mockImplementation(() => {})
  request.post.mockReset().mockResolvedValueOnce({
    code: 0, list: [{ name: 'fixture', status: 'offline', concurrency: 1, cpuLoad: 0, memUsed: 0 }]
  })
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(Worker, { global: { plugins: [i18n, pinia, ElementPlus] } })
  await flushPromises()
})

afterEach(() => {
  page?.unmount()
  vi.unstubAllGlobals()
  localStorage.clear()
})

const showLogs = () => page.get('.worker-table button[aria-haspopup="dialog"]').trigger('click')

async function changeSelect(selector, value) {
  const select = page.findAllComponents(ElSelect).find(el => el.classes().includes(selector))
  select.vm.$emit('update:modelValue', value)
  select.vm.$emit('change', value)
  await flushPromises()
}

test('状态列表的自动刷新开关有随语言切换的可访问名称', async () => {
  const name = () => page.get('.table-toolbar input[role="switch"]').attributes('aria-label')
  expect(name()).toBe(zh.worker.autoRefresh)
  page.vm.$i18n.locale = 'en-US'
  await flushPromises()
  expect(name()).toBe(en.worker.autoRefresh)
})

test('无效或缺失的采样不显示百分比，真实的零值仍显示', async () => {
  const row = page.vm.tableData[0]
  const progress = () => page.findAll('.el-progress').map(item => item.text())
  expect(progress()).toEqual(['0%', '0%'])
  for (const value of [null, undefined, NaN, -1, 101, '0']) {
    Object.assign(row, { cpuLoad: value, memUsed: value })
    await flushPromises()
    expect(progress()).toEqual([])
    expect(page.text()).not.toContain('NaN')
  }
  Object.assign(row, { cpuLoad: 100, memUsed: 42.1 })
  await flushPromises()
  expect(progress()).toEqual(['100%', '42%'])
})

test.each([
  [2, '2 个任务正在运行', '2 tasks are running'],
  [1, '1 个任务正在运行', '1 task is running'],
  [0, '0 个任务正在运行', '0 tasks are running'],
  [undefined, '运行中的任务数未知', 'running tasks is unknown']
])('重启确认提示当前任务数和中断风险 · %s', async (runningCount, chinese, english) => {
  // F10-086 only checks the prompt. Never confirm or submit a command.
  Object.assign(page.vm.tableData[0], { status: 'running', runningCount, taskCount: 37 })
  await flushPromises()
  const title = () => page.getComponent(ElPopconfirm).props('title')
  expect(title()).toContain(chinese)
  expect(title()).toContain('重启可能中断')
  expect(title()).not.toContain('37')
  page.vm.$i18n.locale = 'en-US'
  await flushPromises()
  expect(title()).toContain(english)
  expect(title()).toContain('Restarting may interrupt')
  expect(request.post).toHaveBeenCalledTimes(1)
  expect(request.post).toHaveBeenCalledWith('/worker/list')
})

test('离线节点无法打开设置，也不会接受过期确认', async () => {
  const button = page.get('.concurrency-cell button')
  expect(button.element.disabled).toBe(true)
  await button.trigger('click')
  page.vm.openConcurrencyDialog(page.vm.tableData[0])
  expect(page.vm.concurrencyDialogVisible).toBe(false)
  await page.vm.restartWorker('fixture')
  expect(request.post.mock.calls.map(([path]) => path)).toEqual(['/worker/list'])
})

test.each(['离线', '移除', '读取失败'])('设置弹窗打开后节点%s，旧操作不得提交', async reason => {
  const row = page.vm.tableData[0]
  row.status = 'running'
  await flushPromises()
  await page.get('.concurrency-cell button').trigger('click')
  expect(page.vm.concurrencyDialogVisible).toBe(true)
  request.post.mockResolvedValueOnce(reason === '读取失败' ? { code: 503 } : {
    code: 0, list: reason === '离线' ? [{ ...row, status: 'offline' }] : []
  })
  await page.vm.loadData()
  await flushPromises()
  await page.vm.submitConcurrency()
  await page.vm.restartWorker('fixture')
  expect(request.post.mock.calls.map(([path]) => path)).toEqual(['/worker/list', '/worker/list'])
  expect(page.vm.concurrencyDialogVisible).toBe(false)
})

test('节点名称只读，不提供后端拒绝的运行时重命名', async () => {
  const cell = page.get('.worker-table tbody tr td:first-child')
  expect(cell.text()).toBe('fixture')
  expect(cell.find('button, [role="button"], .edit-icon, [contenteditable]').exists()).toBe(false)
  const name = cell.get('.worker-name')
  expect(name.attributes('title')).not.toBe(zh.worker.clickToEditName)
  await name.trigger('click')
  await flushPromises()
  const drawers = page.findAllComponents(ElDrawer)
  expect(drawers.length).toBeGreaterThan(0)
  expect(drawers.some(drawer => drawer.props('modelValue'))).toBe(false)
})

test.each(['network', 'business', 'malformed'])('节点日志读取失败和空记录分开，允许原地重试 %s', async mode => {
  if (mode === 'network') request.post.mockRejectedValueOnce(new Error('private'))
  if (mode === 'business') request.post.mockResolvedValueOnce({ code: 500, msg: 'private' })
  if (mode === 'malformed') request.post.mockResolvedValueOnce({ code: 0, list: [{ msg: {} }] })
  await showLogs()
  await flushPromises()
  const panel = page.get('.log-panel-card')
  expect(panel.text()).toContain(zh.readState.failed)
  expect(panel.text()).not.toContain(zh.container.noLogs)
  expect(panel.text()).not.toContain('private')
  expect(feedback.error).not.toHaveBeenCalled()
  request.post.mockResolvedValueOnce({ code: 0, list: [] })
  await panel.get('.read-failure button').trigger('click')
  await flushPromises()
  expect(panel.text()).toContain(zh.container.noLogs)
  expect(panel.find('.read-failure').exists()).toBe(false)
})

test('按级别请求日志，迟到的失败不覆盖另一节点的结果', async () => {
  page.vm.tableData.push({ name: 'next', status: 'offline' })
  const slow = Promise.withResolvers()
  request.post.mockReturnValueOnce(slow.promise)
  await showLogs()
  await flushPromises()
  request.post.mockResolvedValueOnce({ code: 0, list: [] })
  await changeSelect('worker-select', 'next')
  request.post.mockResolvedValueOnce({ code: 0, list: [{ level: 'ERROR', msg: 'current' }] })
  await changeSelect('log-level-select', 'ERROR')
  slow.reject(new Error('late'))
  await flushPromises()
  expect(request.post).toHaveBeenLastCalledWith('/worker/logs/history',
    expect.objectContaining({ worker: 'next', level: 'ERROR', paged: true }),
    { silentError: true, signal: expect.objectContaining({ aborted: false }) })
  expect(request.post.mock.calls[1][2].signal.aborted).toBe(true)
  expect(page.get('.wlog-body').text()).toBe('current')
  expect(page.find('.read-failure').exists()).toBe(false)
})

test('撤销日志权限时清空抽屉，较晚返回的数据不会在恢复权限后显示', async () => {
  const slow = Promise.withResolvers()
  request.post.mockReturnValueOnce(slow.promise)
  await showLogs()
  await flushPromises()
  expect(page.find('.worker-log-container').exists()).toBe(true)
  user.setMenuPaths(['/worker'])
  await flushPromises()
  expect(page.find('.log-panel-card, .worker-table button[aria-haspopup="dialog"]').exists()).toBe(false)
  user.setMenuPaths(['/worker', '/worker-logs'])
  slow.resolve({ code: 0, list: [{ level: 'INFO', msg: 'old session' }] })
  await flushPromises()
  expect(page.text()).not.toContain('old session')
  expect(request.post).toHaveBeenCalledTimes(2)
})

test('节点历史接口拒绝访问后显示权限提示并关闭入口，节点列表仍可用', async () => {
  request.post.mockResolvedValueOnce({ code: 403 })
  await showLogs()
  await flushPromises()
  expect(page.get('[role="alert"]').text()).toContain(zh.auth.accessChanged)
  expect(page.find('.log-panel-card, .worker-table button[aria-haspopup="dialog"]').exists()).toBe(false)
  expect(page.get('.worker-name').text()).toBe('fixture')
})

test('用户已经开始选择节点时，抽屉动画结束不能把焦点拉回标题', async () => {
  request.post.mockResolvedValueOnce({ code: 0, list: [] })
  await showLogs()
  await flushPromises()
  const input = page.get('.worker-select input').element
  const focus = vi.spyOn(page.get('.log-panel-title').element, 'focus')
  const active = vi.spyOn(document, 'activeElement', 'get').mockReturnValue(input)
  try {
    page.findAllComponents(ElDrawer).find(drawer => drawer.props('modelValue')).vm.$emit('opened')
    expect(focus).not.toHaveBeenCalled()
  } finally {
    active.mockRestore()
    focus.mockRestore()
  }
})
