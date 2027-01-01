import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import MCPManagement from '@/views/settings/MCPManagement.vue'
import { policy as config, stubs as shell } from './mcpFixtures'
import MCPRecords from '@/views/settings/mcp/MCPRecords.vue'
import request from '@/api/request'
import { useUserStore } from '@/stores/user'
import { usePageRefresh } from '@/composables/usePageRefresh'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('vue-router', () => ({ onBeforeRouteLeave: vi.fn() }))
vi.mock('@/stores/user', () => ({ useUserStore: vi.fn() }))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))

const audit = { id: 'e', at: 1700000000, action: 'auth', outcome: 'denied', actor: '样例账号' }
const list = row => ({ code: 0, total: 1, list: [row] })
const views = [
  ['config', '/mcp/config/get', config, '.mcp-page .mcp-retry', '.access-card', '对外接入'],
  ['audit', '/mcp/audit/list', list(audit), '.mcp-audit .mcp-retry', '.mcp-audit .el-table', audit.actor]
]
let wrapper
beforeEach(() => {
  vi.resetAllMocks()
  useUserStore.mockReturnValue(reactive({ loginRevision: 1, userId: 'a', role: 'admin', canAccess: () => true }))
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  for (const [path] of request.post.mock.calls) expect(views.map(row => row[1])).toContain(path)
})
async function display(view, stubs = {}) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: {
    'zh-CN': { navigation: { mcpManagement: 'MCP 中心' } },
    'en-US': { navigation: { mcpManagement: 'MCP Center' } }
  } })
  const component = view === 'config' ? MCPManagement : MCPRecords
  const props = component === MCPRecords ? { tools: [] } : {}
  wrapper = mount(component, { props, global: { plugins: [i18n, ElementPlus], stubs: { ...shell, ...stubs } } })
  await flushPromises()
  return wrapper.vm
}

test.each(views)('%s 旧数据附内层拒绝时清空，手动重试恢复核实后的内容', async (view, path, data, button, area, name) => {
  request.post.mockResolvedValueOnce(data).mockResolvedValueOnce({ ...data, data: { ...data, code: 403 } })
    .mockResolvedValueOnce({ code: 0, data })
  const vm = await display(view)
  expect(wrapper.get(area).text()).toContain(name)
  if (view === 'config') await vm.refresh()
  else await wrapper.setProps({ refreshKey: 1 })
  await flushPromises()
  expect(wrapper.text()).not.toContain(name)
  expect(wrapper.get('.mcp-read-error').text()).toContain('权限')
  expect(wrapper.get(button).text()).toContain('重试')
  await wrapper.get(button).trigger('click')
  await flushPromises()
  expect(request.post).toHaveBeenCalledTimes(3)
  expect(request.post.mock.lastCall).toEqual([path, request.post.mock.calls[1][1]])
  expect(wrapper.find('.mcp-read-error').exists()).toBe(false)
  expect(wrapper.get(area).text()).toContain(name)
})

test.each(views)('%s 失败与不完整回执必须阻止继续使用旧记录', async (view, _path, data) => {
  request.post.mockResolvedValueOnce(data).mockRejectedValueOnce({ response: { status: 403 } })
    .mockResolvedValueOnce(view === 'config' ? { ...config, canConfigure: 'false' } : { code: 0, total: 1, list: [] })
  const vm = await display(view)
  if (view === 'config') await vm.refresh()
  else await wrapper.setProps({ refreshKey: 1 })
  await flushPromises()
  if (view === 'config') {
    expect(vm.state).toBeNull()
    expect(vm.canConfigure).toBe(false)
    await vm.refresh()
  } else {
    expect(vm.rows).toEqual([])
    expect(vm.total).toBe(0)
    await wrapper.setProps({ refreshKey: 2 })
  }
  await flushPromises()
  expect(vm.error).toBeTruthy()
})

test.each(views.slice(1))('%s 空页接受显式零条和空切片，非空页的空切片须重试', async (view, _path, _data, button, area) => {
  request.post.mockResolvedValueOnce({ code: 0, total: 0, list: null })
    .mockResolvedValueOnce({ code: 0, total: 1, list: null })
    .mockResolvedValueOnce({ code: 0, total: 0, list: [] })
  await display(view)
  expect(wrapper.find(area).exists()).toBe(true)
  await wrapper.setProps({ refreshKey: 1 })
  await flushPromises()
  expect(wrapper.find('.mcp-read-error').exists()).toBe(true)
  await wrapper.get(button).trigger('click')
  await flushPromises()
  expect(wrapper.find(area).exists()).toBe(true)
})

test('默认配置版本零、只读管理员、未开启明细均可显示', async () => {
  request.post.mockResolvedValueOnce({ ...config, canConfigure: false, detailTransport: false })
  const vm = await display('config')
  expect(vm.config.revision).toBe(0)
  expect(wrapper.text()).toContain('当前网络可读取已授权的攻击面原始记录、摘要、状态和统计')
  expect(wrapper.text()).toContain('7 / 9')
  expect(wrapper.text()).not.toMatch(/服务设置|mcp:read|服务发布|客户端授权|访问范围|草稿/i)
  expect(wrapper.find('.el-switch').exists()).toBe(false)
  expect(wrapper.findAll('details')).toHaveLength(4)
  expect(wrapper.get('.endpoint').text()).toContain(config.publicEndpoint)
})

test.each([['grant', '超出授权范围'], ['transport', '环境受限'], ['resource', '资源不可用或参数无效'], ['private-error', '']])(
  '仅展示允许的拒绝原因 %s', async (reason, label) => {
    request.post.mockResolvedValueOnce(list({ ...audit, reason }))
    await display('audit', { ElDatePicker: true })
    await wrapper.get('.el-table__body button').trigger('click')
    const detail = wrapper.get('dl').text()
    if (label) expect(detail).toContain(label)
    else expect(detail).not.toContain('拒绝原因')
    expect(detail).not.toContain('private-error')
  }
)

test('审计中的组织列表可为空，已删除账号由原始 ID 标识', async () => {
  request.post.mockResolvedValueOnce(list({ ...audit, actor: '', actorId: 'original', orgIds: null }))
  await display('audit')
  expect(wrapper.get('.el-table__body').text()).toContain('original')
})

test.each(views.flatMap(([view]) => [
  [view, 403, '无权查看此项管理数据', 'Access denied.'],
  [view, 401, '登录状态已变更', 'Your session has changed.'],
  [view, 500, '无法加载管理数据', 'Could not load data.']
]))('%s 读取 %i 后双向切换语言只更新提示，不重试或回显异常', async (view, status, zh, en) => {
  request.post.mockRejectedValueOnce({ response: { status }, message: 'synthetic-error-marker' })
  const vm = await display(view, { ElDatePicker: true })
  for (const [locale, text, other, retry] of [
    ['zh-CN', zh, en, '重试'], ['en-US', en, zh, 'Retry'], ['zh-CN', zh, en, '重试']
  ]) {
    vm.$i18n.locale = locale
    await flushPromises()
    const alert = wrapper.get('.mcp-read-error')
    expect(alert.text()).toContain(text)
    expect(alert.text()).not.toContain(other)
    expect(alert.get('.mcp-retry').text()).toBe(retry)
    expect(wrapper.text()).not.toContain('synthetic-error-marker')
  }
  expect(request.post).toHaveBeenCalledTimes(1)
})

test('审计表格与已打开的详情使用当前界面语言显示同一时间', async () => {
  request.post.mockResolvedValueOnce(list(audit))
  const vm = await display('audit', { ElDatePicker: true })
  await wrapper.get('.el-table__body button').trigger('click')
  for (const locale of ['zh-CN', 'en-US', 'zh-CN']) {
    vm.$i18n.locale = locale
    await flushPromises()
    const formatted = new Date(audit.at * 1000).toLocaleString(locale)
    expect(wrapper.get('.el-table__body').text()).toContain(formatted)
    expect(wrapper.get('dl').text()).toContain(formatted)
  }
  expect(request.post).toHaveBeenCalledTimes(1)
})

test('审计表格的客户端和账号可聚焦读取全名或回退标识，缺失项跳过焦点', async () => {
  const longName = '客户端'.repeat(20)
  const longActor = 'Account'.repeat(16)
  const rows = [
    { ...audit, clientName: longName, actor: longActor, actorId: 'first', tokenId: 'second' },
    { ...audit, id: 'e2', actor: '', actorId: 'original', tokenId: 'archived' },
    { ...audit, id: 'e3', actor: '' }
  ]
  request.post.mockResolvedValueOnce({ code: 0, total: rows.length, list: rows })
  const vm = await display('audit', { ElDatePicker: true })
  const expected = [longName, longActor, 'archived', 'original']
  for (const locale of ['zh-CN', 'en-US']) {
    vm.$i18n.locale = locale
    await flushPromises()
    const cells = wrapper.findAll('.el-table__body .list-description[tabindex="0"]')
    expect(cells.map(cell => cell.text())).toEqual(expected)
    const tips = wrapper.findAllComponents({ name: 'ElTooltip' }).filter(tip => tip.props('popperClass') === 'full-text-tip')
    expect(tips.map(tip => tip.props('content'))).toEqual(expected)
    for (const tip of tips) expect(tip.props('trigger')).toEqual(expect.arrayContaining(['focus', 'hover']))
  }
  expect(request.post).toHaveBeenCalledTimes(1)
})

test('后发查询先返回时，旧失败不会覆盖新记录', async () => {
  const old = Promise.withResolvers()
  request.post.mockReturnValueOnce(old.promise).mockResolvedValueOnce(list(audit))
  const vm = await display('audit')
  vm.query.outcome = 'denied'
  vm.search()
  await flushPromises()
  old.resolve({ code: 403 })
  await flushPromises()
  expect(vm.error).toBe('')
  expect(wrapper.text()).toContain(audit.actor)
})

test('审计翻页失败不留下旧详情，重试使用失败的页码与已提交筛选', async () => {
  request.post.mockResolvedValueOnce(list(audit)).mockResolvedValueOnce({ code: 500 })
    .mockResolvedValueOnce({ code: 0, total: 11, list: [{ ...audit, actor: '末页账号' }] })
  const vm = await display('audit')
  vm.detail = vm.rows[0]
  await vm.load(2)
  expect(vm.detail).toBeNull()
  vm.query.outcome = 'error'
  await wrapper.get('.mcp-retry').trigger('click')
  await flushPromises()
  expect(request.post.mock.lastCall[1]).toEqual({ page: 2, pageSize: 10 })
  expect(wrapper.text()).toContain('末页账号')
})

test('首页只获取服务配置，打开记录抽屉后全局刷新保留已应用的筛选', async () => {
  request.post.mockImplementation(async path => path === '/mcp/config/get' ? config : list(audit))
  const vm = await display('config')
  expect(request.post.mock.calls).toEqual([['/mcp/config/get', {}]])
  vm.audit = true
  await flushPromises()
  const child = wrapper.getComponent(MCPRecords).vm
  child.query.outcome = 'denied'
  child.search()
  await flushPromises()
  child.query.outcome = 'error'
  request.post.mockClear()
  await usePageRefresh.mock.lastCall[0]()
  expect(request.post.mock.calls).toEqual([['/mcp/config/get', {}], ['/mcp/audit/list', { page: 1, pageSize: 10, outcome: 'denied' }]])
  expect(vm.audit).toBe(true)
})

test('刷新期间撤销旧详情，会话切换丢弃迟到的成功响应', async () => {
  const delayed = Promise.withResolvers()
  request.post.mockResolvedValueOnce(config).mockResolvedValueOnce(list(audit)).mockReturnValueOnce(delayed.promise)
  const vm = await display('config')
  vm.audit = true
  await flushPromises()
  const child = wrapper.getComponent(MCPRecords).vm
  child.detail = child.rows[0]
  const refreshing = vm.refresh()
  await flushPromises()
  expect(child.detail).toBeNull()
  expect(child.rows).toEqual([])
  useUserStore().loginRevision++
  delayed.resolve(config)
  await refreshing
  await flushPromises()
  expect(vm.state).toBeNull()
  expect(vm.canConfigure).toBe(false)
  expect(wrapper.find('.mcp-audit').exists()).toBe(false)
  expect(request.post).toHaveBeenCalledTimes(3)
})

test.each(views.slice(1))('%s 全局刷新等待当前列表完成并合并重复点击', async (_view, path, data) => {
  const gate = Promise.withResolvers()
  request.post.mockResolvedValueOnce(config).mockResolvedValueOnce(data)
    .mockResolvedValueOnce(config).mockReturnValueOnce(gate.promise)
  const vm = await display('config')
  vm.audit = true
  await flushPromises()
  const refresh = usePageRefresh.mock.lastCall[0]
  const done = vi.fn()
  const reading = refresh().then(done)
  await flushPromises()
  expect(request.post.mock.lastCall[0]).toBe(path)
  expect(done).not.toHaveBeenCalled()
  await refresh()
  expect(request.post).toHaveBeenCalledTimes(4)
  gate.resolve(data)
  await reading
  expect(done).toHaveBeenCalledOnce()
  expect(vm.busy).toBe(false)
})

test('配置暂时失败后恢复审计页已应用的日期、筛选和页码，不恢复未提交的输入', async () => {
  const second = { code: 0, total: 11, list: [audit] }
  request.post.mockResolvedValueOnce(config).mockResolvedValueOnce(list(audit))
    .mockResolvedValueOnce(list(audit)).mockResolvedValueOnce(second)
    .mockResolvedValueOnce({ code: 500 }).mockRejectedValueOnce(new Error('offline'))
    .mockResolvedValueOnce(config).mockResolvedValueOnce(second)
  // 只验证已应用的筛选与恢复结果。保留真实日期输入，不渲染未展开的日历网格和时间滚轮。
  const vm = await display('config', { BasicDateTable: true, PanelTimePick: true })
  const displayedDates = () => wrapper.findAll('.mcp-audit .el-range-input').map(input => input.element.value)
  vm.audit = true
  await flushPromises()
  const child = wrapper.getComponent(MCPRecords).vm
  child.query = { outcome: 'denied' }
  child.dates = [new Date(1700000000000), new Date(1700000600000)]
  await flushPromises()
  const applied = displayedDates()
  expect(applied).toHaveLength(2)
  expect(applied[0]).toBeTruthy()
  expect(applied[1]).toBeTruthy()
  expect(applied[0]).not.toBe(applied[1])
  child.search()
  await flushPromises()
  await child.load(2)
  child.query.outcome = 'error'
  child.dates = null
  const refresh = usePageRefresh.mock.lastCall[0]
  await refresh()
  await flushPromises()
  expect(wrapper.find('.mcp-audit').exists()).toBe(false)
  await refresh()
  await refresh()
  expect(request.post.mock.lastCall).toEqual(['/mcp/audit/list', {
    outcome: 'denied', start: 1700000000, end: 1700000600, page: 2, pageSize: 10
  }])
  const restored = wrapper.getComponent(MCPRecords).vm
  expect(restored.query.outcome).toBe('denied')
  expect(restored.dates.map(d => d.getTime())).toEqual([1700000000000, 1700000600000])
  expect(restored.rows).toEqual([audit])
  await flushPromises()
  expect(displayedDates()).toEqual(applied)
})

test.each(['账号切换', '权限失效'])('配置失败后遇到%s不保留上次的搜索条件', async reason => {
  request.post.mockResolvedValueOnce(config).mockResolvedValueOnce(list(audit))
    .mockResolvedValueOnce(list(audit)).mockResolvedValueOnce({ code: reason === '账号切换' ? 500 : 403 })
    .mockResolvedValueOnce(config).mockResolvedValueOnce(list(audit))
  const vm = await display('config')
  vm.audit = true
  await flushPromises()
  const child = wrapper.getComponent(MCPRecords).vm
  child.query.outcome = 'denied'
  child.search()
  await flushPromises()
  await vm.refresh()
  if (reason === '账号切换') useUserStore().loginRevision++
  await vm.refresh()
  vm.audit = true
  await flushPromises()
  expect(request.post.mock.lastCall).toEqual(['/mcp/audit/list', { page: 1, pageSize: 10 }])
})
