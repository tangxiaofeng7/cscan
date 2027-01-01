import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createPinia } from 'pinia'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import { sessionCache } from '@/utils/sessionPrivacy'
import OnlineSearch from '@/views/OnlineSearch.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

const receipt = {
  code: 0, taskId: 'A', status: 'completed', total: 250, imported: 249, repaired: 1,
  failed: 0, remaining: 0, skipped: 0, importType: 'all', platform: 'fixture'
}
const conflict = { ...receipt, repaired: 0, failed: 1, remaining: 1, errorMsg: 'private-provider-text' }
let page, i18n
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  localStorage.setItem('token', 'fixture')
  localStorage.setItem('userId', 'test')
  localStorage.setItem('cscan:login-session', 'login')
  for (const method of ['success', 'warning', 'error']) vi.spyOn(feedback, method).mockImplementation(() => {})
  request.post.mockReset()
})
afterEach(() => {
  page?.unmount()
  page = null
  vi.restoreAllMocks()
  vi.useRealTimers()
  localStorage.clear()
  sessionStorage.clear()
})

async function open(task, locale = 'zh-CN') {
  if (task) sessionCache('onlineImport').set(JSON.stringify(task))
  i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(OnlineSearch, { global: { plugins: [createPinia(), ElementPlus, i18n] } })
  await flushPromises()
  return page.vm
}

const resultDialog = '.el-drawer.open:has(.import-result)'

test.each([' ', '   ', '\t\r\n', '\u3000', ' \u00a0 '])('空白内容禁止向外部服务发送请求 %#', async query => {
  const vm = await open()
  vm.store.searchForm.query = query
  request.post.mockResolvedValueOnce({ code: 1 })
  await vm.handleSearch()
  expect(request.post).not.toHaveBeenCalled()
  expect(feedback.warning).toHaveBeenCalledWith(zh.onlineSearch.enterQuery)
  expect(feedback.success).not.toHaveBeenCalled()
})

async function openFixtureList() {
  const vm = await open()
  vm.store.searchForm.query = 'Fixture A'
  request.post.mockResolvedValueOnce({ code: 0, list: [{ title: 'A' }], total: 1 })
  await vm.handleSearch()
  await flushPromises()
  expect(request.post).toHaveBeenCalledOnce()
  expect(page.get('.result-card tbody').text()).toContain('A')
  request.post.mockClear()
  return vm
}

test.each(['zh-CN', 'en-US'])('不提供超限页长且拒绝历史超限值 %s', async locale => {
  const vm = await open(undefined, locale)
  const options = page.findAllComponents({ name: 'ElOption' }).map(option => option.props('value'))
  expect(options).toContain(100)
  expect(options).not.toContain(500)
  vm.store.searchForm.query = 'Fixture'
  vm.store.searchForm.size = 500
  request.post.mockResolvedValue({ code: 500 })
  await vm.handleSearch()
  expect(request.post).not.toHaveBeenCalled()
  expect(feedback.warning).toHaveBeenCalledWith(i18n.global.t('onlineSearch.pageSizeExceeded'))
  expect(vm.store.searchForm.size).toBe(500)
})

test.each([
  [2, 'query', 'Fixture B'], [2, 'size', 10], [2, 'source', 'fixture'], [1, 'size', 10]
])('条件改变后旧分页禁止外发，手动重置不查询 %#', async (index, field, value) => {
  const vm = await open()
  vm.store.searchForm.query = 'Fixture A'
  vm.store.total = 200
  vm.store.tableData = [{ title: 'old' }]
  vm.store.searchForm.page = index
  await flushPromises()
  expect(page.find('.result-card .el-pagination').exists()).toBe(true)
  request.post.mockResolvedValue({ code: 500 })
  vm.store.searchForm[field] = value
  await flushPromises()
  await vm.handleSearch()
  expect(request.post).not.toHaveBeenCalled()
  expect(page.find('.result-card .el-pagination').exists()).toBe(false)
  expect(page.get('.result-card').text()).not.toContain('old')
  await page.get('.reset-pagination').trigger('click')
  await flushPromises()
  expect(vm.store.searchForm.page).toBe(1)
  expect(vm.store.searchForm[field]).toBe(value)
  expect(vm.store.total).toBe(0)
  expect(vm.store.tableData).toEqual([])
  expect(request.post).not.toHaveBeenCalled()
})

function importButtons() {
  return page.findAll('.query-actions button').filter(button =>
    [zh.onlineSearch.importCurrent, zh.onlineSearch.importAll].includes(button.text()))
}

async function expectImportBlocked(vm) {
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  vm.handleImport()
  vm.handleImportAll()
  await flushPromises()
  expect(request.post).not.toHaveBeenCalled()
  expect(confirm).not.toHaveBeenCalled()
  expect(importButtons().map(button => button.element.disabled)).toEqual([true, true])
}

test('过期列表禁止导入 · 仅有共享缓存行', async () => {
  const vm = await open()
  vm.store.searchForm.query = 'Fixture A'
  vm.store.tableData = [{ title: 'A' }]
  vm.store.total = 1
  await expectImportBlocked(vm)
})

test('阻止重复外发 · 等待期间的连续回车只提交一次', async () => {
  const vm = await openFixtureList()
  const pending = Promise.withResolvers()
  request.post.mockReturnValue(pending.promise)
  const input = page.get('.query-input input')
  for (let i = 0; i < 3; i++) await input.trigger('keyup', { key: 'Enter' })
  const attempts = request.post.mock.calls.length
  pending.resolve({ code: 0, list: [], total: 0 })
  await flushPromises()
  expect(attempts).toBe(1)
  expect(vm.loading).toBe(false)
})

test.each(['edited', 'restored', 'unmounted', 'newSession', 'oldError'])('阻止重复外发 · 过期回执不写共享状态 %s', async change => {
  const vm = await openFixtureList()
  const old = Promise.withResolvers()
  request.post.mockReturnValueOnce(old.promise)
  const first = vm.handleSearch()
  if (change === 'unmounted') {
    page.unmount()
    page = null
  } else if (change === 'newSession') {
    localStorage.setItem('cscan:login-session', 'another')
  } else {
    vm.store.searchForm.query = 'Fixture B'
    if (change === 'restored') vm.store.searchForm.query = 'Fixture A'
  }
  vm.store.tableData = [{ title: 'current' }]
  vm.store.total = 1
  old.resolve(change === 'oldError'
    ? { code: 500, msg: 'private-fixture' }
    : { code: 0, list: [{ title: 'expired' }], total: 7 })
  await first
  expect(vm.store.tableData).toEqual([{ title: 'current' }])
  expect(vm.store.total).toBe(1)
  expect(feedback.error).not.toHaveBeenCalled()
  expect(request.post).toHaveBeenCalledOnce()
})

test.each(['source', 'query', 'size', 'page', 'failure', 'rejection', 'late', 'pendingEdit'])('过期列表禁止导入 · 入口 %s', async change => {
  const vm = await openFixtureList()
  expect(importButtons().map(button => button.element.disabled)).toEqual([false, false])
  if (change === 'failure') {
    request.post.mockResolvedValueOnce({ code: 1 })
    await vm.handleSearch()
  } else if (change === 'rejection') {
    request.post.mockRejectedValueOnce(new Error('fixture'))
    await expect(vm.handleSearch()).rejects.toThrow('fixture')
  } else if (change === 'late' || change === 'pendingEdit') {
    const late = Promise.withResolvers()
    request.post.mockReturnValueOnce(late.promise)
    const previous = vm.handleSearch()
    vm.store.searchForm.query = 'Fixture B'
    if (change === 'late') {
      await vm.handleSearch()
      expect(vm.loading).toBe(true)
    }
    late.resolve({ code: 0, list: [{ title: 'expired' }], total: 1 })
    await previous
    expect(request.post).toHaveBeenCalledOnce()
    expect(vm.store.tableData[0]?.title).toBe('A')
  } else {
    vm.store.searchForm[change] = { source: 'fixture', query: 'Fixture B', size: 10, page: 2 }[change]
  }
  request.post.mockClear()
  await expectImportBlocked(vm)
})

for (const handler of ['handleImport', 'handleImportAll']) {
  test.each(['edit', 'replaced', 'mutated', 'session', 'unmount'])('过期列表禁止导入 · ' + handler + ' 确认期间 %s', async change => {
    const vm = await openFixtureList()
    const answer = Promise.withResolvers()
    const confirm = vi.spyOn(ElMessageBox, 'confirm').mockReturnValue(answer.promise)
    vm[handler]()
    expect(confirm).toHaveBeenCalledOnce()
    if (change === 'edit') {
      vm.store.searchForm.query = 'Fixture B'
      vm.store.searchForm.query = 'Fixture A'
    } else if (change === 'replaced') {
      request.post.mockResolvedValueOnce({ code: 0, list: [{ title: 'B' }], total: 1 })
      await vm.handleSearch()
      expect(request.post).toHaveBeenCalledOnce()
      request.post.mockClear()
    } else if (change === 'mutated') {
      vm.store.tableData[0].title = 'B'
    } else if (change === 'session') localStorage.setItem('cscan:login-session', 'next')
    else {
      page.unmount()
      page = null
    }
    answer.resolve('confirm')
    await flushPromises()
    expect(request.post).not.toHaveBeenCalled()
    expect(feedback.success).not.toHaveBeenCalled()
  })
}

test.each([0, 2])('结果列表不提供无效的行选择或全选框 · %i 行', async count => {
  const vm = await open()
  vm.store.tableData = Array.from({ length: count }, (_, i) => ({ title: 'Fixture ' + i }))
  await flushPromises()
  const table = page.get('.result-card .el-table')
  expect(table.get('thead').text()).toContain(zh.onlineSearch.pageTitle)
  expect(table.findAll('tbody tr')).toHaveLength(count)
  if (count) expect(table.get('tbody').text()).toContain('Fixture 0')
  expect(table.find('input[type="checkbox"], [role="checkbox"]').exists()).toBe(false)
  expect(request.post).not.toHaveBeenCalled()
})

test.each(['zh-CN', 'en-US'])('导入进度暂缺总数仅沿用本次估算 %s', async locale => {
  const running = { ...receipt, status: 'running', total: 1200, completed: 0 }
  const vm = await open(running, locale)
  const bar = page.get('.persistent-task-progress')
  for (const [completed, total, percent, denominator] of [
    [500, 0, 41, 1200], [1000, undefined, 83, 1200], [1000, 1250, 80, 1250]
  ]) {
    request.post.mockResolvedValueOnce({ ...running, total, completed })
    await vi.advanceTimersByTimeAsync(1500)
    expect(bar.get('[role="progressbar"]').attributes('aria-valuenow')).toBe(String(percent))
    expect(bar.text()).toContain(`${completed}/${denominator}`)
    expect(bar.text().includes('≈')).toBe(!total)
    expect(vm.persistentTask.total).toBe(total)
  }
  expect(request.post).toHaveBeenCalledTimes(3)
  expect(feedback.success).not.toHaveBeenCalled()
  request.post.mockResolvedValueOnce({ ...receipt, total: undefined, imported: 1250, repaired: 0 })
  await vi.advanceTimersByTimeAsync(1500)
  expect(vm.persistentTask.status).toBe('partial')
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each([0, -1, null, '1200', 400])('导入进度总数不可用时不显示虚构百分比 %#', async total => {
  const vm = await open({ ...receipt, status: 'running', completed: 0, total: 1200 })
  vm.persistentTask = { ...receipt, taskId: 'other', status: 'running', total, completed: 500 }
  await flushPromises()
  const bar = page.get('.persistent-task-progress')
  expect(bar.find('[role="progressbar"]').exists()).toBe(false)
  expect(bar.text()).toContain('500 条')
  expect(bar.text()).not.toMatch(/%|1200|\?/)
  expect(request.post).not.toHaveBeenCalled()
})

test.each(['all', 'current'])('英文导入进度与结果弹窗使用当前语言，切换后保留计数 %s', async importType => {
  const detail = {
    ...receipt, importType, imported: 247, skipped: 2, totalFetched: 250, totalPages: 3,
    startTime: '2026-01-01 10:00:00.000', endTime: '2026-01-01 10:01:02.000'
  }
  request.post.mockResolvedValueOnce(detail)
  const vm = await open(detail, 'en-US')
  await vm.showImportResultDialog()
  await flushPromises()
  const bar = page.get('.persistent-task-bar').text()
  const dialog = page.get(resultDialog).text()
  const mode = importType === 'all' ? en.onlineSearch.importAll : en.onlineSearch.importCurrent
  for (const text of [bar, dialog]) {
    expect(text).not.toMatch(/\p{Script=Han}|onlineSearch\.|task\.|common\./u)
    expect(text).toContain(mode)
    expect(text).toContain('247 added')
    expect(text).toContain('1 repaired')
  }
  expect(bar).toContain('2 skipped')
  expect(bar).toContain('View results')
  expect(dialog).toContain('1 min 2 s')
  expect(dialog).toContain(en.common.close)
  if (importType === 'all') {
    expect(dialog).toContain('3 pages')
    expect(dialog).toContain('may include empty pages')
  }
  i18n.global.locale.value = 'zh-CN'
  await flushPromises()
  expect(page.get('.persistent-task-bar').text()).toContain('跳过 2 条')
  expect(page.get(resultDialog).text()).toContain('1 分 2 秒')
  if (importType === 'all') expect(page.get(resultDialog).text()).toContain('可能含空页')
  expect(request.post).toHaveBeenCalledOnce()
})

test('英文导入失败回执与缓存中的中文诊断不混用语言', async () => {
  const failed = { ...receipt, status: 'failed', imported: 0, remaining: 250, errorMsg: '合成失败说明' }
  request.post.mockResolvedValue(failed)
  const vm = await open({ ...receipt, status: 'running', completed: 0 }, 'en-US')
  expect(page.get('.persistent-task-bar').text()).toContain(en.onlineSearch.importStatus.running)
  await vi.advanceTimersByTimeAsync(1500)
  await vm.showImportResultDialog()
  await flushPromises()
  for (const area of ['.persistent-task-bar', resultDialog]) {
    const text = page.get(area).text()
    expect(text).not.toMatch(/\p{Script=Han}|onlineSearch\./u)
    expect(text).toContain('250 incomplete')
    expect(text).toContain(en.onlineSearch.importStatus.failed)
  }
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(en.onlineSearch.importStatus.failed)
  expect(feedback.success).not.toHaveBeenCalled()
  i18n.global.locale.value = 'zh-CN'
  await flushPromises()
  expect(page.get(resultDialog).text()).toContain(failed.errorMsg)
})

test('英文导入提示与耗时单位随语言更新，无需提交请求', async () => {
  const vm = await open({ ...conflict, status: 'partial', errorMsg: zh.onlineSearch.importConflict }, 'en-US')
  expect(page.get('.persistent-task-bar').text()).toContain(en.onlineSearch.importConflict)
  for (const key of ['importSubmitted', 'importFailed', 'searchFailed']) {
    expect(vm.feedbackText('合成中文回执', 'onlineSearch.' + key)).toBe(en.onlineSearch[key])
  }
  for (const [end, duration] of [
    ['10:00:00.350', '350 ms'], ['10:00:05.000', '5 s'],
    ['10:00:03.100', '3 s 100 ms'], ['11:02:00.000', '1 h 2 min']
  ]) {
    expect(vm.formatDuration('2026-01-01 10:00:00.000', '2026-01-01 ' + end)).toBe(duration)
  }
  i18n.global.locale.value = 'zh-CN'
  await flushPromises()
  expect(page.get('.persistent-task-bar').text()).toContain(zh.onlineSearch.importConflict)
  expect(vm.feedbackText('合成中文回执', 'onlineSearch.importFailed')).toBe('合成中文回执')
  expect(request.post).not.toHaveBeenCalled()
})

test.each([
  { failed: 1 }, { failedPage: 2 }, { remaining: 3 }, { errorMsg: 'private-provider-text' },
  { total: 251 }, { completed: 249 }, { imported: -1 }, { skipped: '0' }, { repaired: null },
  { imported: undefined }, { total: undefined }, { estimated: true }
])('缓存回执不能把计数异常或明确错误显示为已完成 %#', async change => {
  await open({ ...receipt, ...change })
  const bar = page.get('.persistent-task-bar').text()
  expect(bar).not.toContain('已完成')
  expect(bar).not.toContain('private-provider-text')
  expect(bar).toContain('导入回执不一致')
})

test.each(['poll', 'detail'])('导入进度和明细不能把失败项显示为已完成 %s', async source => {
  request.post.mockResolvedValue(conflict)
  const vm = await open(source === 'poll' ? { ...receipt, status: 'running', completed: 0 } : receipt)
  if (source === 'poll') await vi.advanceTimersByTimeAsync(1500)
  await vm.showImportResultDialog()
  await flushPromises()
  const bar = page.get('.persistent-task-bar').text()
  expect(bar).toContain('资产导入部分完成')
  expect(bar).toContain('未完成 1 条')
  expect(bar).toContain('导入回执不一致')
  expect(bar).not.toContain('private-provider-text')
  expect(vm.importResultDialogVisible).toBe(true)
  expect(vm.importResult.status).toBe('partial')
  expect(vm.importResult.errorMsg).toContain('导入回执不一致')
  expect(JSON.parse(sessionCache('onlineImport').get()).status).toBe('partial')
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each(['dismiss', 'session', 'different', 'unmount', 'mismatch', 'error'])('丢弃不属于当前任务或会话的导入明细 %s', async action => {
  const vm = await open(receipt)
  const result = Promise.withResolvers()
  request.post.mockReturnValue(result.promise)
  const waiting = vm.showImportResultDialog()
  if (action === 'dismiss') vm.dismissPersistentTask()
  if (action === 'session') localStorage.setItem('cscan:login-session', 'next')
  if (action === 'different') vm.persistentTask = { ...receipt, taskId: 'B' }
  if (action === 'unmount') {
    page.unmount()
    page = null
  }
  if (action === 'error') result.reject(new Error('private-provider-text'))
  else result.resolve({ ...receipt, taskId: action === 'mismatch' ? 'B' : 'A' })
  await waiting
  expect(vm.importResultDialogVisible).toBe(false)
  expect(vm.importResult).toBeNull()
  if (['mismatch', 'error'].includes(action)) {
    expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.onlineSearch.importResultUnavailable)
  } else expect(feedback.error).not.toHaveBeenCalled()
})

test('旧版无 completed 计数的正确回执仍可展示，重试不能被更早请求覆盖', async () => {
  const vm = await open(receipt)
  expect(page.get('.persistent-task-bar').text()).toContain('资产导入已完成')
  const old = Promise.withResolvers()
  request.post.mockReturnValueOnce(old.promise).mockResolvedValueOnce(conflict)
  const previous = vm.showImportResultDialog()
  await vm.showImportResultDialog()
  old.resolve(receipt)
  await previous
  expect(vm.importResult.status).toBe('partial')
  request.post.mockResolvedValueOnce(receipt)
  await vm.showImportResultDialog()
  expect(vm.importResult.status).toBe('partial')
  expect(vm.persistentTask.status).toBe('partial')
})
