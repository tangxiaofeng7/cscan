import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { h } from 'vue'
import { createPinia } from 'pinia'
import { useUserStore } from '@/stores/user'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import { getLogDates, getLogFiles, getLogHistory } from '@/api/container'
import WorkerLogs from '@/views/WorkerLogs.vue'
import { providePageRefresh } from '@/composables/usePageRefresh'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/api/container', () => ({
  getLogDates: vi.fn(), getLogFiles: vi.fn(), getLogHistory: vi.fn()
}))

const dates = ['2026-12-20', '2026-12-19']
const files = [{ name: 'sample' }]
const lines = ['[INFO] ALPHA', '[DEBUG] OTHER', '[ERROR] BETA']
const calls = { dates: getLogDates, files: getLogFiles, history: getLogHistory }
const valid = { dates: { dates }, files: { files }, history: { lines, total: 3 } }
const empty = { dates: { dates: [] }, files: { files: [] }, history: { lines: [], total: 0 } }
let page, createURL, click, refreshPage, pinia, user

function grantAccess() {
  user.setManagedPaths(['/worker-logs'])
  user.setMenuPaths(['/worker-logs'])
  user.setAdminFlag(true)
}

beforeEach(() => {
  request.post.mockReset()
  localStorage.clear()
  Object.assign(localStorage, { token: 'fixture', userId: 'fixture', role: 'admin' })
  pinia = createPinia()
  user = useUserStore(pinia)
  grantAccess()
  for (const [stage, call] of Object.entries(calls)) {
    call.mockReset().mockResolvedValue({ code: 0, ...valid[stage] })
  }
  createURL = vi.fn(() => 'blob:local-fixture')
  vi.stubGlobal('URL', class extends URL {
    static createObjectURL = createURL
    static revokeObjectURL = vi.fn()
  })
  click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
})
afterEach(() => {
  page?.unmount()
  page = null
  vi.useRealTimers()
  localStorage.clear()
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

async function open(locale = 'zh-CN') {
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount({
    setup() {
      refreshPage = providePageRefresh()
      return () => h(WorkerLogs)
    }
  }, { global: { plugins: [pinia, i18n, ElementPlus] } })
  await flushPromises()
  return page.getComponent(WorkerLogs).vm
}

async function retry() {
  await page.get('.log-actions .el-button--primary').trigger('click')
  await flushPromises()
}

function useArchiveClock(instant = '2026-12-20T04:00:00Z') {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date(instant))
}

test.each([{ size: 105 }, { modTime: '2026-12-20T12:00:04+08:00' }])('今天只轮询目录，选中文件的 %j 改变后才重读正文', async change => {
  useArchiveClock()
  const file = { name: 'sample', date: dates[0], size: 100, modTime: '2026-12-20T12:00:00+08:00' }
  getLogFiles.mockResolvedValueOnce({ code: 0, files: [file] })
    .mockResolvedValueOnce({ code: 0, files: [{ name: 'another' }, file] })
    .mockResolvedValue({ code: 0, files: [{ ...file, ...change }] })
  const vm = await open()
  vm.searchKeyword = 'alpha'
  vm.levelFilter = 'INFO'
  const original = vm.historyLines
  await vi.advanceTimersByTimeAsync(3000)
  expect(getLogFiles).toHaveBeenCalledTimes(2)
  expect(vm.historyFiles.map(item => item.name)).toEqual(['another', 'sample'])
  expect(getLogHistory).toHaveBeenCalledOnce()
  expect(vm.historyLines).toBe(original)

  getLogHistory.mockResolvedValueOnce({ code: 0, lines: [...lines, lines[0]], total: 4 })
  await vi.advanceTimersByTimeAsync(3000)
  expect(getLogHistory).toHaveBeenCalledTimes(2)
  expect(getLogHistory.mock.lastCall[0]).toEqual({ date: dates[0], name: 'sample', tail: 500 })
  expect(vm.searchKeyword).toBe('alpha')
  expect(vm.levelFilter).toBe('INFO')
  expect(page.findAll('.log-ln').map(row => row.text())).toEqual(['1', '4'])
  await vi.advanceTimersByTimeAsync(3000)
  expect(getLogDates).toHaveBeenCalledOnce()
  expect(getLogFiles).toHaveBeenCalledTimes(4)
  expect(getLogHistory).toHaveBeenCalledTimes(2)
})

test('上海跨日时新归档正文无效则保留原快照，恢复后只切换到同名容器', async () => {
  useArchiveClock('2026-12-20T15:59:58Z')
  const vm = await open()
  const tomorrow = '2026-12-21'
  const nextFiles = [{ name: 'another', date: tomorrow }, { name: 'sample', date: tomorrow }]
  getLogDates.mockResolvedValue({ code: 0, dates: [tomorrow, ...dates] })
  getLogFiles.mockResolvedValue({ code: 0, files: nextFiles })
  getLogHistory.mockResolvedValueOnce({ code: 0, lines: [null], total: 1 })
    .mockResolvedValueOnce({ code: 0, lines: ['[INFO] NEW'], total: 1 })
  await vi.advanceTimersByTimeAsync(3000)
  expect(getLogFiles.mock.lastCall[0]).toBe(tomorrow)
  expect(getLogHistory.mock.lastCall[0]).toMatchObject({ date: tomorrow, name: 'sample' })
  expect(vm.historyDate).toBe(dates[0])
  expect(vm.historyFiles).toEqual(files)
  expect(vm.loadedHistory).toMatchObject({ date: dates[0], name: 'sample' })
  expect(page.get('.log-box').text()).toContain('ALPHA')
  expect(page.find('.log-refresh .stale').exists()).toBe(true)
  expect(vm.canExport).toBe(false)
  await vi.advanceTimersByTimeAsync(5999)
  expect(getLogHistory).toHaveBeenCalledTimes(2)
  await vi.advanceTimersByTimeAsync(1)
  expect(getLogHistory).toHaveBeenCalledTimes(3)
  expect(getLogHistory.mock.lastCall[0]).toMatchObject({ date: tomorrow, name: 'sample' })
  expect(vm.historyDate).toBe(tomorrow)
  expect(vm.historyFiles).toEqual(nextFiles)
  expect(vm.loadedHistory).toMatchObject({ date: tomorrow, name: 'sample' })
  expect(page.get('.log-body').text()).toBe('NEW')
  expect(page.find('.log-refresh .stale').exists()).toBe(false)
  expect(vm.canExport).toBe(true)
})

test('轮询请求未完成时撤销权限，终止请求并拒绝迟到的日志', async () => {
  useArchiveClock()
  const vm = await open()
  const pending = Promise.withResolvers()
  getLogHistory.mockReturnValueOnce(pending.promise)
  await vi.advanceTimersByTimeAsync(3000)
  const signal = getLogHistory.mock.lastCall[1]
  expect(signal.aborted).toBe(false)
  user.setMenuPaths([])
  expect(signal.aborted).toBe(true)
  expectCleared(vm)
  pending.resolve({ code: 0, lines: ['[INFO] LATE'], total: 1 })
  grantAccess()
  await vi.advanceTimersByTimeAsync(12000)
  expectCleared(vm)
  expect(page.get('[role="alert"]').text()).toContain(zh.auth.accessChanged)
  expect(getLogFiles).toHaveBeenCalledTimes(2)
  expect(getLogHistory).toHaveBeenCalledTimes(2)
})

test('侧栏只筛选容器，点击后才切换归档，再次点击不重读', async () => {
  const directory = Array.from({ length: 9 }, (_, i) => ({ name: 'app-' + i }))
  directory.push({ name: 'cscan_worker_probe' })
  getLogFiles.mockResolvedValueOnce({ code: 0, files: directory })
  const vm = await open()
  expect(page.find('.worker-hint').exists()).toBe(false)
  await page.get('.source-sidebar input').setValue('WORKER')
  const match = page.get('.container-list button')
  expect(match.text()).toBe('cscan_worker_probe')
  expect(page.findAll('.container-list button')).toHaveLength(1)
  expect(vm.historyContainer).toBe('app-0')
  await match.trigger('click')
  await flushPromises()
  expect(match.attributes('aria-pressed')).toBe('true')
  expect(page.get('.worker-hint').text()).toContain('DEBUG')
  expect(page.get('.output-heading').text()).toContain('cscan_worker_probe')
  await match.trigger('click')
  expect(getLogHistory).toHaveBeenCalledTimes(2)
  expect(getLogHistory).toHaveBeenLastCalledWith({ date: dates[0], name: 'cscan_worker_probe', tail: 500 })
  expect(request.post).not.toHaveBeenCalled()
})

test('自定义容器中的任务输出可显示匹配的隐藏 DEBUG 行，不改变日志级别或读取节点', async () => {
  const archive = ['[DEBUG] [Task:work] start', '[DEBUG] [Task:other] start', '[INFO] server ready']
  getLogHistory.mockResolvedValueOnce({ code: 0, lines: archive, total: archive.length })
  const vm = await open()
  expect(page.get('.show-debug').text()).toContain('2')
  await page.get('.log-filters input').setValue('work')
  expect(page.get('.show-debug').text()).toContain('1')
  await page.get('.show-debug').trigger('click')
  expect(page.get('.log-body').text()).toContain('[Task:work]')
  expect(page.get('.log-level').text()).toBe('DEBUG')
  expect(vm.searchKeyword).toBe('work')
  expect(vm.levelFilter).toBe('all_debug')
  expect(page.find('.show-debug').exists()).toBe(false)
  expect(getLogHistory).toHaveBeenCalledOnce()
  expect(request.post).not.toHaveBeenCalled()
})

test('只有一个同名节点也不自动关联，节点目录失败可以重试，拒绝授权后撤销容器导出', async () => {
  const vm = await open()
  request.post.mockResolvedValueOnce({ code: 500 })
    .mockResolvedValueOnce({ code: 0, list: [{ name: 'sample' }] })
    .mockResolvedValueOnce({ code: 403 })
  await page.get('.open-worker-logs').trigger('click')
  await flushPromises()
  await page.get('.log-panel-card .read-failure button').trigger('click')
  await flushPromises()
  expect(request.post.mock.calls.map(([url]) => url)).toEqual(['/worker/list', '/worker/list'])
  expect(page.find('.worker-log-container').exists()).toBe(false)
  expect(vm.canExport).toBe(true)
  const select = page.findAllComponents({ name: 'ElSelect' }).find(el => el.classes().includes('worker-select'))
  select.vm.$emit('update:modelValue', 'sample')
  select.vm.$emit('change', 'sample')
  await flushPromises()
  expect(request.post).toHaveBeenLastCalledWith('/worker/logs/history', expect.objectContaining({ worker: 'sample', paged: true }),
    { silentError: true, signal: expect.objectContaining({ aborted: true }) })
  expect(page.get('[role="alert"]').text()).toContain(zh.auth.accessChanged)
  expectCleared(vm)
})

test('日期按实际日期降序显示并选中最新一天，不改写接口数组', async () => {
  const unsorted = ['2026-01-10', '2025-12-31', '2026-02-01', '2026-01-01']
  getLogDates.mockResolvedValueOnce({ code: 0, dates: Object.freeze(unsorted) })
  const vm = await open()
  expect(vm.logDates).toEqual(['2026-02-01', '2026-01-10', '2026-01-01', '2025-12-31'])
  expect(vm.historyDate).toBe('2026-02-01')
  expect(getLogFiles).toHaveBeenCalledWith('2026-02-01')
  expect(getLogHistory).toHaveBeenCalledWith(expect.objectContaining({ date: '2026-02-01' }))
})

test('切换到历史日期后停止轮询，切换语言不发请求，手动刷新保留所选日期', async () => {
  useArchiveClock()
  const vm = await open()
  expect(page.find('.log-refresh').exists()).toBe(true)
  vm.historyDate = dates[1]
  await vm.loadHistoryFiles()
  await vi.advanceTimersByTimeAsync(12000)
  expect(page.find('.log-refresh').exists()).toBe(false)
  expect(page.get('.page-heading p').text()).toContain('不会自动更新')
  expect(getLogFiles).toHaveBeenCalledTimes(2)
  expect(getLogHistory).toHaveBeenCalledTimes(2)
  vm.$i18n.locale = 'en-US'
  await flushPromises()
  expect(page.get('.page-heading p').text()).toContain('Refresh page')
  expect(getLogDates).toHaveBeenCalledTimes(1)
  await refreshPage()
  await flushPromises()
  expect(getLogDates).toHaveBeenCalledTimes(2)
  expect(vm.historyDate).toBe(dates[1])
  expect(getLogHistory).toHaveBeenLastCalledWith(expect.objectContaining({ date: dates[1] }))
})

test('日志筛选器切换语言时更新行数、级别和读屏标签，保留选中值且不重新读取', async () => {
  const vm = await open()
  vm.levelFilter = 'ERROR'
  await flushPromises()
  for (const [locale, unit, error, dict] of [
    ['zh-CN', '行', 'ERROR 及以上', zh],
    ['en-US', 'lines', 'ERROR and above', en]
  ]) {
    vm.$i18n.locale = locale
    await flushPromises()
    const options = page.findAllComponents({ name: 'ElOption' })
    const label = value => options.find(option => option.props('value') === value).props('label')
    for (const count of [200, 500, 1000, 5000]) expect(label(count)).toBe(`${count} ${unit}`)
    expect(label('ERROR')).toBe(error)
    expect(label('all_debug')).toBe(dict.container.allWithDebug)
    const selected = aria => page.get(`input[aria-label="${aria}"]`).element.closest('.el-select')
      .querySelector('.el-select__selected-item:not(.el-select__input-wrapper)').textContent
    expect(selected(dict.container.selectDate)).toBe(dates[0])
    expect(selected(dict.container.selectContainer)).toBe(files[0].name)
    expect(page.get('.el-input input').attributes('aria-label')).toBe(dict.container.searchLogs)
    expect(selected(dict.container.lineCount)).toBe(`500 ${unit}`)
    expect(selected(dict.container.levelFilter)).toBe(error)
  }
  for (const call of Object.values(calls)) expect(call).toHaveBeenCalledTimes(1)
})

function assertBlocked(vm, stage) {
  expect(page.get('.viewer .read-failure').attributes('data-stage')).toBe(stage)
  expect(page.find('.viewer .empty, .viewer .log-line').exists()).toBe(false)
  expect(page.get('.line-count').text()).toContain('—')
  expect(vm.historyLines).toEqual([])
  expect(vm.loadedHistory).toBeNull()
  expect(vm.canExport).toBe(false)
  expect(page.get('.log-actions .el-dropdown button').element.disabled).toBe(true)
  vm.exportLogs('json')
  vm.exportLogs('txt')
  expect(createURL).not.toHaveBeenCalled()
  expect(click).not.toHaveBeenCalled()
}

function expectCleared(vm) {
  expect(vm.historyLines).toEqual([])
  expect(vm.loadedHistory).toBeNull()
  expect(vm.historyTotal).toBe(0)
  expect(vm.historyTruncated).toBe(false)
  expect(vm.logDates).toEqual([])
  expect(vm.historyFiles).toEqual([])
  expect(vm.historyDate).toBe('')
  expect(vm.historyContainer).toBe('')
  expect(vm.searchKeyword).toBe('')
  expect(vm.levelFilter).toBe('all')
  expect(vm.historyTail).toBe(500)
  expect(vm.historyLoading).toBe(false)
  expect(vm.canExport).toBe(false)
  vm.exportLogs('json')
  vm.exportLogs('txt')
  expect(createURL).not.toHaveBeenCalled()
  expect(click).not.toHaveBeenCalled()
}

test.each(['menu', 'managed', 'admin', 'login', 'user', 'role'])('%s 失效后同步清空，恢复权限也不重用旧页面', async reason => {
  const vm = await open()
  vm.searchKeyword = 'beta'
  vm.levelFilter = 'ERROR'
  vm.historyTail = 200
  await vm.loadHistoryLogs()
  expect(vm.canExport).toBe(true)
  if (reason === 'menu') user.setMenuPaths([])
  if (reason === 'managed') user.setManagedPaths([])
  if (reason === 'admin') user.setAdminFlag(false)
  if (reason === 'login') user.loginRevision++
  if (reason === 'user') user.userId = 'next'
  if (reason === 'role') user.role = 'viewer'
  expectCleared(vm)
  grantAccess()
  await refreshPage()
  await vm.retryHistory()
  await flushPromises()
  expect(page.find('.log-filters, .log-actions, .viewer').exists()).toBe(false)
  expect(page.get('[role="alert"]').text()).toContain(zh.auth.accessChanged)
  expect(getLogDates).toHaveBeenCalledOnce()
  expectCleared(vm)
  page.unmount()
  expect((await open()).canExport).toBe(true)
})

test('没有当前登录的管理员授权，不能开始读取', async () => {
  user.setAdminFlag(false)
  const vm = await open()
  await refreshPage()
  expectCleared(vm)
  for (const call of Object.values(calls)) expect(call).not.toHaveBeenCalled()
})

test.each(['json', 'txt', 'refresh'])('跨标签页切换早于 storage 事件，%s 操作仍校验归属', async action => {
  const vm = await open()
  expect(vm.canExport).toBe(true)
  localStorage.setItem('cscan:login-session', 'replacement')
  if (action === 'refresh') await refreshPage()
  else vm.exportLogs(action)
  expectCleared(vm)
  expect(localStorage.getItem('cscan:login-session')).toBe('replacement')
  for (const call of Object.values(calls)) expect(call).toHaveBeenCalledOnce()
})

test.each(Object.keys(calls))('%s 延迟回执遇到未通知的会话变化，清空并中断后续读取', async stage => {
  const gate = Promise.withResolvers()
  calls[stage].mockReturnValueOnce(gate.promise)
  const vm = await open()
  expect(vm.historyLoading).toBe(true)
  localStorage.setItem('cscan:login-session', 'replacement')
  gate.resolve({ code: 0, ...valid[stage] })
  await flushPromises()
  expectCleared(vm)
  if (stage === 'dates') expect(getLogFiles).not.toHaveBeenCalled()
  if (stage !== 'history') expect(getLogHistory).not.toHaveBeenCalled()
})

test.each(['revoke', 'unmount'])('%s 后迟到的读取和旧回调都不能恢复日志', async action => {
  const vm = await open()
  const gate = Promise.withResolvers()
  getLogHistory.mockReturnValueOnce(gate.promise)
  vm.searchKeyword = 'needle'
  const reading = vm.loadHistoryLogs()
  if (action === 'revoke') {
    user.setMenuPaths([])
    grantAccess()
  } else {
    page.unmount()
    page = null
  }
  gate.resolve({ code: 0, ...valid.history })
  await reading
  await vm.retryHistory()
  expectCleared(vm)
  expect(getLogDates).toHaveBeenCalledOnce()
})

test.each([
  ['dates', { code: 401 }],
  ['files', { code: 0, data: { code: 403 } }],
  ['history', { response: { status: 403 } }]
])('%s 收到授权拒绝时清理目录及筛选，不能按一般故障重试', async (stage, error) => {
  const vm = await open('en-US')
  vm.searchKeyword = 'needle'
  if (error.response) calls[stage].mockRejectedValueOnce(error)
  else calls[stage].mockResolvedValueOnce(error)
  await refreshPage()
  await flushPromises()
  expectCleared(vm)
  expect(page.get('[role="alert"]').text()).toContain(en.auth.accessChanged)
  await refreshPage()
  expect(getLogDates).toHaveBeenCalledTimes(2)
})

test.each([
  ['dates', { partial: true }], ['dates', { total: 3 }], ['dates', { hasMore: true }],
  ['files', { partial: true }], ['files', { total: 2 }], ['files', { hasMore: true }],
  ['history', { partial: true }], ['history', { total: 4 }], ['history', { returned: 1 }],
  ['history', { truncated: true }]
])('%s 外层 %j 与正文不一致，禁止导出，修正后原阶段可重试', async (stage, meta) => {
  calls[stage].mockResolvedValueOnce({ code: 0, ...meta, data: { code: 0, ...valid[stage] } })
  const vm = await open()
  assertBlocked(vm, stage)
  await retry()
  expect(vm.canExport).toBe(true)
})

test('中英文显示总数、已载入和可见行数，搜索和切换语言不重读', async () => {
  getLogHistory.mockResolvedValueOnce({ code: 0, lines, total: 12, returned: 3, truncated: true })
  const vm = await open()
  const meta = () => page.get('.history-info').text()
  const count = () => page.get('.line-count').text()
  expect(meta()).toContain('共 12 行，已载入最近 3 行')
  expect(count()).toBe('可见 2 行')
  vm.searchKeyword = 'beta'
  await flushPromises()
  expect(count()).toBe('可见 1 行')
  vm.$i18n.locale = 'en-US'
  await flushPromises()
  expect(meta()).toContain('12 lines total, last 3 lines loaded')
  expect(count()).toBe('Visible: 1')
  vm.searchKeyword = 'absent'
  await flushPromises()
  expect(count()).toBe('Visible: 0')
  expect(page.get('.empty').text()).toContain('No matches')
  for (const call of Object.values(calls)) expect(call).toHaveBeenCalledOnce()
})

test.each([[1, '1 line total'], [7, '7 lines total, last 1 line loaded']])('英文总数 %i 区分载入单行', async (total, expected) => {
  getLogHistory.mockResolvedValueOnce({ code: 0, lines: [lines[0]], total })
  await open('en-US')
  expect(page.findAll('.history-meta').at(-1).text()).toBe(expected)
})

test.each(Object.keys(calls))('%s 缺字段、内外层错误、请求中断均禁止导出，重试从失败阶段继续', async stage => {
  const call = calls[stage]
  call.mockResolvedValueOnce({ code: 0 })
  const vm = await open()
  assertBlocked(vm, stage)
  expect(page.get('.viewer .read-failure').text()).toContain('日志加载失败')
  for (const response of [
    { code: 500, ...valid[stage] },
    { code: 0, data: { code: 500, ...valid[stage] } },
    { code: 0, partial: true, ...empty[stage] },
    { code: 0, [stage === 'history' ? 'lines' : stage]: null, total: 0 }
  ]) {
    call.mockResolvedValueOnce(response)
    await retry()
    assertBlocked(vm, stage)
  }
  call.mockRejectedValueOnce(new Error('fixture error'))
  await retry()
  assertBlocked(vm, stage)
  if (stage === 'dates') expect(getLogFiles).not.toHaveBeenCalled()
  if (stage !== 'history') expect(getLogHistory).not.toHaveBeenCalled()
  call.mockResolvedValueOnce({ code: 0, data: { code: 0, ...valid[stage] } })
  await retry()
  expect(vm.canExport).toBe(true)
  expect(page.find('.viewer .read-failure').exists()).toBe(false)
  expect(getLogDates).toHaveBeenCalledTimes(stage === 'dates' ? 7 : 1)
  expect(getLogFiles).toHaveBeenCalledTimes(stage === 'files' ? 7 : 1)
  expect(getLogHistory).toHaveBeenCalledTimes(stage === 'history' ? 7 : 1)
})

test.each(Object.keys(calls))('%s 合法空数组显示暂无日志，全局刷新可重读', async stage => {
  calls[stage].mockResolvedValueOnce({ code: 0, ...empty[stage] })
  const vm = await open()
  expect(page.get('.viewer .empty').text()).toContain(zh.container.noLogs)
  expect(vm.historyError).toBe(false)
  expect(vm.canExport).toBe(false)
  expect(page.get('.line-count').text()).toContain('0')
  expect(page.find('.log-actions .el-button--primary').exists()).toBe(false)
  await refreshPage()
  expect(vm.canExport).toBe(true)
})

test('全局刷新重读日期、文件和日志，保留仍可用的选项，被清理时回到最新记录', async () => {
  const vm = await open()
  vm.historyDate = dates[1]
  getLogFiles.mockResolvedValue({ code: 0, files: [...files, { name: 'other' }] })
  await vm.loadHistoryFiles()
  vm.historyContainer = 'other'
  vm.historyTail = 200
  vm.searchKeyword = 'fresh'
  getLogHistory.mockResolvedValueOnce({ code: 0, lines: ['[INFO] FRESH'], total: 1 })
  await refreshPage()
  expect(getLogDates).toHaveBeenCalledTimes(2)
  expect(getLogFiles).toHaveBeenLastCalledWith(dates[1])
  expect(getLogHistory).toHaveBeenLastCalledWith({ date: dates[1], name: 'other', tail: 200 })
  expect(vm.searchKeyword).toBe('fresh')
  expect(page.get('.log-line').text()).toContain('FRESH')
  getLogDates.mockResolvedValueOnce({ code: 0, dates: [dates[0]] })
  await refreshPage()
  expect(getLogHistory).toHaveBeenLastCalledWith({ date: dates[0], name: 'sample', tail: 200 })
})

test('非法日期、文件名、归属日期、返回行数不一致时拒绝继续', async () => {
  getLogDates.mockResolvedValueOnce({ code: 0, dates: ['2026-02-30'] })
  const vm = await open('en-US')
  assertBlocked(vm, 'dates')
  expect(page.get('.read-failure').text()).toContain('available dates')
  for (const item of [{}, { name: ' ' }, { name: 'sample', date: dates[1] }]) {
    getLogFiles.mockResolvedValueOnce({ code: 0, files: [item] })
    await retry()
    assertBlocked(vm, 'files')
  }
  for (const malformed of [
    { lines }, { lines: [null], total: 1 }, { lines: [], total: 1 }, { lines, total: '3' },
    { lines, total: 1 }, { lines, total: 3, returned: 1 }, { lines, total: 3, truncated: true }
  ]) {
    getLogHistory.mockResolvedValueOnce({ code: 0, ...malformed })
    await retry()
    assertBlocked(vm, 'history')
  }
  getLogHistory.mockResolvedValueOnce({ code: 0, lines, total: 12, returned: 3, truncated: true })
  await retry()
  expect(vm.historyTotal).toBe(12)
  expect(vm.historyTruncated).toBe(true)
  expect(vm.canExport).toBe(true)
})

test('W01 旧版三段响应默认隐藏调试行，筛选后 JSON 仅包含匹配行', async () => {
  const vm = await open()
  expect(page.findAll('.log-line')).toHaveLength(2)
  vm.searchKeyword = 'beta'
  await flushPromises()
  expect(vm.filteredLines).toHaveLength(1)
  vm.exportLogs('json')
  expect(click).toHaveBeenCalledOnce()
  const body = JSON.parse(await createURL.mock.calls[0][0].text())
  expect(body).toHaveLength(1)
  expect(body[0].raw).toContain('BETA')
})

test('查询日志默认折叠，展开、检索和原文能查看隐藏行，导出遵从当前视图', async () => {
  const rows = ['[INFO] [HTTP] 200 - POST /api/v1/worker/logs/history',
    '[INFO] [HTTP] 503 - GET /api/v1/container/logs/files', '[WARN] retry']
  getLogHistory.mockResolvedValueOnce({ code: 0, lines: rows, total: rows.length })
  const vm = await open()
  expect(page.get('.toggle-log-reads').text()).toContain('1')
  expect(page.findAll('.log-ln').map(n => n.text())).toEqual(['2', '3'])
  vm.exportLogs('txt')
  expect(await createURL.mock.calls[0][0].text()).not.toContain('worker/logs')
  await page.get('.toggle-log-reads').trigger('click')
  expect(page.findAll('.log-line')).toHaveLength(3)
  await page.get('.toggle-log-reads').trigger('click')
  await page.get('.log-filters input').setValue('worker/logs')
  expect(page.get('.log-body mark').text()).toBe('worker/logs')
  await page.get('.log-filters input').setValue('')
  await page.get('.log-tools button:last-child').trigger('click')
  vm.exportLogs('txt')
  expect(await createURL.mock.calls[1][0].text()).toBe(rows.join('\n'))
  expect(getLogHistory).toHaveBeenCalledOnce()
})

test('只有调试日志时可直接显示，切换原文不发请求，TXT 保留输出流', async () => {
  const source = '2026-12-20T13:40:00.012Z [stderr] [DEBUG] 记录'
  getLogHistory.mockResolvedValueOnce({ code: 0, lines: [source], total: 8 })
  const vm = await open()
  const show = page.get('.empty button')
  expect(show.text()).toBe(zh.container.allWithDebug)
  await show.trigger('click')
  expect(page.get('.log-ln').text()).toBe('8')
  expect(page.get('.log-body').text()).toBe('记录')
  await page.get('.log-tools button:last-child').trigger('click')
  expect(page.get('.log-body').text()).toBe(source)
  vm.exportLogs('txt')
  expect(await createURL.mock.calls[0][0].text()).toBe(source)
  expect(getLogHistory).toHaveBeenCalledOnce()
})

test('仅原始字段命中时显示匹配位置并完整导出，清除空结果保留日期与文件', async () => {
  const source = '10:01:02\tinfo\tready\tcaller=task.go:40'
  getLogHistory.mockResolvedValueOnce({ code: 0, lines: [source], total: 1 })
  const vm = await open()
  const search = page.get('.log-filters input')
  await search.setValue('TASK.GO')
  expect(page.get('.log-body mark').text()).toBe('task.go')
  vm.exportLogs('txt')
  expect(await createURL.mock.calls[0][0].text()).toBe(source)
  await search.setValue('missing')
  await page.get('.empty button').trigger('click')
  expect(page.get('.log-body').text()).toBe('ready')
  expect(vm.loadedHistory).toMatchObject({ date: dates[0], name: files[0].name })
  expect(getLogHistory).toHaveBeenCalledOnce()
})

test('日期切换时文件读取乱序，旧请求不能恢复过期数据，重读失败立即撤销导出', async () => {
  const gate = Promise.withResolvers()
  getLogFiles.mockReturnValueOnce(gate.promise)
  const vm = await open()
  vm.historyDate = dates[1]
  await vm.loadHistoryFiles()
  gate.resolve({ code: 0, files: [{ name: 'late' }] })
  await flushPromises()
  expect(vm.loadedHistory).toMatchObject({ date: dates[1], name: 'sample' })
  expect(getLogHistory).toHaveBeenCalledOnce()
  const pending = Promise.withResolvers()
  getLogHistory.mockReturnValueOnce(pending.promise)
  const reading = vm.retryHistory()
  expect(vm.canExport).toBe(false)
  expect(vm.loadedHistory).toBeNull()
  pending.resolve({ code: 0, data: { code: 500, lines, total: 3 } })
  await reading
  await flushPromises()
  assertBlocked(vm, 'history')
})

test.each([
  ['files', 'zh-CN', '重新加载日期目录'],
  ['history', 'en-US', 'Reload log dates']
])('%s 过期后保留原刷新步骤，独立操作从日期重新加载并打开最新记录', async (stage, locale, label) => {
  calls[stage].mockResolvedValueOnce({ code: 500 }).mockResolvedValueOnce({ code: 500 })
  const vm = await open(locale)
  assertBlocked(vm, stage)
  await retry()
  expect(getLogDates).toHaveBeenCalledOnce()
  expect(calls[stage]).toHaveBeenCalledTimes(2)
  const gate = Promise.withResolvers()
  getLogDates.mockReturnValueOnce(gate.promise)
  const button = page.get('.viewer .read-failure .reload-log-dates')
  expect(button.text()).toBe(label)
  await button.trigger('click')
  await vm.reloadLogDates()
  expect(getLogDates).toHaveBeenCalledTimes(2)
  expect(vm.historyDate).toBe('')
  expect(vm.historyFiles).toEqual([])
  expect(vm.historyContainer).toBe('')
  expect(vm.canExport).toBe(false)
  const latest = '2026-12-21'
  getLogFiles.mockResolvedValueOnce({ code: 0, files: [{ name: 'recent', date: latest }] })
  getLogHistory.mockResolvedValueOnce({ code: 0, lines: ['[INFO] NEW'], total: 1 })
  gate.resolve({ code: 0, dates: [latest, dates[1]] })
  await flushPromises()
  expect(getLogFiles).toHaveBeenLastCalledWith(latest)
  expect(vm.loadedHistory).toMatchObject({ date: latest, name: 'recent' })
  expect(page.get('.log-line').text()).toContain('NEW')
  expect(page.find('.reload-log-dates').exists()).toBe(false)
  expect(vm.canExport).toBe(true)
})

test('重载目录失败时仅保留原日期重试，最终空目录不再使用过期文件', async () => {
  getLogHistory.mockResolvedValueOnce({ code: 500 })
  const vm = await open()
  getLogDates.mockRejectedValueOnce(new Error('offline'))
  await page.get('.reload-log-dates').trigger('click')
  await flushPromises()
  assertBlocked(vm, 'dates')
  expect(page.find('.reload-log-dates').exists()).toBe(false)
  getLogDates.mockResolvedValueOnce({ code: 0, dates: [] })
  await retry()
  expect(page.find('.viewer .empty').exists()).toBe(true)
  expect(vm.canExport).toBe(false)
  expect(getLogFiles).toHaveBeenCalledOnce()
  expect(getLogHistory).toHaveBeenCalledOnce()
})

test('ERROR 及以上覆盖不同来源的严重日志，并保留原级别', async () => {
  const sample = [
    '[ERROR] basic', '[INFO] normal', '[PANIC] failed',
    '2026-12-27 10:20:30\tsevere\tdatabase offline',
    '10:20:31\talert\tprocess unavailable',
    JSON.stringify({ s: 'F', msg: 'failure' }),
    '2026/12/27 10:20:32 [crit] 12#4: critical',
    '[WARN] warning'
  ]
  getLogHistory.mockResolvedValueOnce({ code: 0, lines: sample, total: sample.length })
  const vm = await open()
  vm.levelFilter = 'ERROR'
  await flushPromises()
  expect(vm.filteredLines.map(l => l.level)).toEqual(['ERROR', 'PANIC', 'SEVERE', 'ALERT', 'FATAL', 'CRIT'])
  expect(page.findAll('.log-error')).toHaveLength(6)
  vm.exportLogs('json')
  const exported = JSON.parse(await createURL.mock.calls[0][0].text())
  expect(exported.map(l => l.level)).toEqual(vm.filteredLines.map(l => l.level))
  vm.levelFilter = 'WARN'
  expect(vm.filteredLines.map(l => l.level)).toEqual(['WARN'])
})

test('Mongo 日志预览缩略，但 199 至 201 字符和多字节正文的下载均完整', async () => {
  const attrs = [199, 200, 201].map(n => 'a'.repeat(n - 1) + '末')
  attrs.push('🧪'.repeat(200) + '末')
  const sample = attrs.map(attr => '2026-12-27T08:09:10+08:00 [stdout] ' + JSON.stringify({ s: 'I', msg: 'event', attr }))
  getLogHistory.mockResolvedValueOnce({ code: 0, lines: sample, total: sample.length })
  const vm = await open()
  expect(page.findAll('.log-body').map(node => node.text())).toEqual([
    'event ' + attrs[0], 'event ' + attrs[1], 'event ' + 'a'.repeat(200) + '…', 'event ' + '🧪'.repeat(200) + '…'
  ])
  vm.searchKeyword = '末'
  vm.exportLogs('txt')
  vm.exportLogs('json')
  const txt = await createURL.mock.calls[0][0].text()
  const json = JSON.parse(await createURL.mock.calls[1][0].text())
  expect(json.map(line => line.body)).toEqual(attrs.map(attr => 'event ' + attr))
  for (const attr of attrs) expect(txt).toContain('event ' + attr)
  expect(txt).not.toContain('…')
  for (const line of json) {
    expect(line).not.toHaveProperty('preview')
    expect(line).not.toHaveProperty('source')
    expect(line).not.toHaveProperty('number')
  }
})
