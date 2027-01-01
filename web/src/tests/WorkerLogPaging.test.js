import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import request from '@/api/request'
import WorkerLogDrawer from '@/components/logs/WorkerLogDrawer.vue'
import { decodePage, downloadText, exportMatches } from '@/components/logs/workerLogPage'
import { useUserStore } from '@/stores/user'
import zh from '@/i18n/locales/zh-CN.json'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

const row = (id, props = {}) => ({
  id, worker: 'node', level: 'INFO', ts: '2026-12-25T08:10:01.100+08:00', msg: id, ...props
})
const result = (list, nextBefore = '', partial = false) => ({
  code: 0, list, total: list.length, hasMore: !!nextBefore, nextBefore, partial
})
const exported = (...args) => {
  const { list, ...rest } = result(...args)
  return { ...rest, logs: list }
}

let drawer, user, createURL
beforeEach(() => {
  localStorage.clear()
  Object.assign(localStorage, { token: 'fixture', userId: 'fixture', role: 'admin' })
  request.post.mockReset()
  createURL = vi.fn(() => 'blob:worker-test')
  vi.spyOn(URL, 'createObjectURL').mockImplementation(createURL)
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
})

afterEach(() => {
  drawer?.unmount()
  drawer = null
  vi.useRealTimers()
  localStorage.clear()
})

async function open(response) {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const pinia = createPinia()
  user = useUserStore(pinia)
  user.setAdminFlag(true)
  user.setManagedPaths(['/worker-logs'])
  user.setMenuPaths(['/worker-logs'])
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  drawer = mount(WorkerLogDrawer, { props: { workers: [{ name: 'node' }] }, global: { plugins: [pinia, i18n, ElementPlus] } })
  request.post.mockResolvedValueOnce(response)
  await drawer.vm.open('node')
  await flushPromises()
}

test('翻页时冻结刷新，返回上一页沿用游标，最新页继续跟随大条目', async () => {
  await open(result([row('newest')], 'p2', true))
  request.post.mockResolvedValueOnce(result([row('live')], 'p2', true))
  await vi.advanceTimersByTimeAsync(3000)
  expect(drawer.get('.log-body').text()).toBe('live')
  const pages = [
    ['.older', 'p2', result([row('second')], 'p3')],
    ['.older', 'p3', result([row('third')])],
    ['.newer', 'p2', result([row('second')], 'p3')]
  ]
  for (const [selector, cursor, response] of pages) {
    request.post.mockResolvedValueOnce(response)
    await drawer.get(selector).trigger('click')
    await flushPromises()
    expect(request.post.mock.lastCall[1]).toMatchObject({ paged: true, before: cursor })
    expect(drawer.get('.log-body').text()).toBe(response.list[0].msg)
    expect(drawer.find('.log-refresh').exists()).toBe(false)
  }
  await vi.advanceTimersByTimeAsync(9000)
  expect(request.post).toHaveBeenCalledTimes(5)
  request.post.mockResolvedValueOnce(result([row('now')]))
  await drawer.get('.latest').trigger('click')
  await flushPromises()
  expect(request.post.mock.lastCall[1].before).toBe('')
  expect(drawer.find('.log-refresh').exists()).toBe(true)
})

test('输入防抖，搜索在空批次后续查；只展示当前查询并对异常加标识', async () => {
  await open(result([row('initial')], 'older'))
  const slow = Promise.withResolvers()
  request.post.mockReturnValueOnce(slow.promise)
  const input = drawer.get('.log-filters input')
  await input.setValue('n')
  await input.setValue('needle')
  await vi.advanceTimersByTimeAsync(349)
  expect(request.post).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(1)
  expect(request.post.mock.lastCall[1]).toMatchObject({ search: 'needle', before: '' })
  const { signal } = request.post.mock.lastCall[2]
  request.post.mockResolvedValueOnce(result([], 'deeper', true))
    .mockResolvedValueOnce(result([row('match', { incident: 'crash', level: 'ERROR', taskId: 'long-task-needle' })]))
  await drawer.get('.filter-crash').trigger('click')
  expect(signal.aborted).toBe(true)
  slow.resolve(result([row('late')]))
  await flushPromises()
  expect(request.post.mock.lastCall[1]).toMatchObject({ search: 'needle', incident: 'crash', before: 'deeper' })
  expect(drawer.get('.log-body').text()).toBe('match')
  expect(drawer.get('.log-incident').text()).toBe(zh.worker.logCrash)
  expect(drawer.get('.log-context').text()).toContain('long-task-needle')
})

test('长时间找不到匹配项时停止续查，明确范围未查完，并可手动继续', async () => {
  request.post.mockResolvedValueOnce(result([], 'a', true)).mockResolvedValueOnce(result([], 'b', true))
  await open(result([], 'c', true))
  expect(drawer.get('.empty').text()).toContain(zh.worker.logNoMatchYet)
  expect(drawer.find('.log-refresh').exists()).toBe(false)
  request.post.mockResolvedValueOnce(result([row('visible')]))
  await drawer.get('.empty button').trigger('click')
  await flushPromises()
  expect(request.post.mock.lastCall[1].before).toBe('c')
  expect(drawer.get('.log-body').text()).toBe('visible')
})

test('时间筛选转换本机时区，拒绝倒置区间，固定终点的历史页不刷新', async () => {
  await open(result([row('recent')], 'before'))
  await drawer.get('.range-toggle').trigger('click')
  const [start, end] = drawer.findAll('.range-form input')
  await start.setValue('2026-12-24T10:10')
  await end.setValue('2026-12-23T10:10')
  expect(drawer.get('.range-form [role="alert"]').text()).toBe(zh.worker.logInvalidRange)
  await drawer.get('.range-form').trigger('submit')
  expect(request.post).toHaveBeenCalledOnce()
  await end.setValue('2026-12-26T10:10')
  request.post.mockResolvedValueOnce(result([row('old')]))
  await drawer.get('.range-form').trigger('submit')
  await flushPromises()
  expect(request.post.mock.lastCall[1]).toMatchObject({
    before: '', startTime: new Date('2026-12-24T10:10').toISOString(), endTime: new Date('2026-12-26T10:10').toISOString()
  })
  await vi.advanceTimersByTimeAsync(6000)
  expect(request.post).toHaveBeenCalledTimes(2)
  expect(drawer.find('.log-refresh').exists()).toBe(false)
})

test('JSON 导出共用筛选与脱敏字段，跨批按时间正序下载', async () => {
  const filters = { paged: true, worker: 'node', search: 'match', level: 'INFO' }
  request.post.mockResolvedValueOnce(exported([row('match-3', { secret: 'private' })], 'older', true))
    .mockResolvedValueOnce(exported([row('match-1'), row('match-2')]))
  const summary = await exportMatches(filters, new AbortController().signal)
  expect(summary).toEqual({ count: 3, truncated: false })
  expect(request.post.mock.lastCall[0]).toBe('/worker/logs/export')
  expect(request.post.mock.lastCall[1]).toMatchObject({ ...filters, format: 'json', before: 'older' })
  const file = await createURL.mock.calls[0][0].text()
  expect(file).not.toContain('private')
  expect(JSON.parse(file)[0].ts).toBe('2026-12-25T08:10:01.100+08:00')
  expect(JSON.parse(file).map(item => item.id)).toEqual(['match-1', 'match-2', 'match-3'])
})

test('分页显示按本地时区，文本下载保留异常标记和原始精度', async () => {
  const entry = row('masked', { ts: '2026-12-25T08:10:01.100-09:00', incident: 'gap' })
  const { lines } = decodePage(result([entry]), { worker: 'node', limit: 500 })
  const local = new Date(entry.ts)
  expect(lines[0].time).toContain(local.toTimeString().slice(0, 8) + '.100')
  expect(new Date(lines[0].time.replace(' ', 'T')).toISOString()).toEqual(local.toISOString())
  downloadText('node', lines)
  expect(await createURL.mock.calls[0][0].text()).toContain('[node] [gap] masked')
})

test('撤销权限会中断下载，不允许迟到的结果再生成文件', async () => {
  await open(result([row('current')]))
  const slow = Promise.withResolvers()
  request.post.mockReturnValueOnce(slow.promise)
  drawer.findComponent({ name: 'ElDropdown' }).vm.$emit('command', 'json')
  await flushPromises()
  const [path, , { signal }] = request.post.mock.lastCall
  expect(path).toBe('/worker/logs/export')
  user.setMenuPaths([])
  expect(signal.aborted).toBe(true)
  slow.resolve(exported([row('late')]))
  await flushPromises()
  expect(createURL).not.toHaveBeenCalled()
})

test('游标未前进、条数不符、跨节点回包和旧版不完整导出均不可用', () => {
  const q = { worker: 'node', limit: 500, before: 'a' }
  expect(() => decodePage(result([], 'a', true), q)).toThrow()
  expect(() => decodePage({ ...result([]), total: 5 }, q)).toThrow()
  expect(() => decodePage(result([row('bad', { worker: 'other' })]), q)).toThrow()
  expect(() => decodePage({ code: 0, logs: [] }, { ...q, before: '' }, true)).toThrow()
})
