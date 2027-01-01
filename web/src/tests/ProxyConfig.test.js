import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { reactive } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import ProxyConfig from '@/views/settings/ProxyConfig.vue'
import ProxyRequestLogs from '@/views/settings/ProxyRequestLogs.vue'
import { SCAN_PHASES } from '@/views/settings/scanPhases'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('vue-router', () => ({ onBeforeRouteLeave: vi.fn(), onBeforeRouteUpdate: vi.fn() }))
// 观察未保存基线何时被重置；基线里含表单快照，输入过的密码不能在编辑器关闭后继续留在内存。
const { unsaved } = vi.hoisted(() => ({ unsaved: { markClean: vi.fn() } }))
vi.mock('@/composables/useUnsavedForm', async importOriginal => {
  const actual = await importOriginal()
  return {
    useUnsavedForm: options => {
      const form = actual.useUnsavedForm(options)
      const markClean = form.markClean
      form.markClean = (...args) => { unsaved.markClean(...args); return markClean(...args) }
      return form
    }
  }
})

const user = reactive({
  allowed: true,
  canAccess: (path, admin) => admin && user.allowed && path === '/proxy-pool'
})
const one = {
  id: 'a'.repeat(24), name: 'Office', protocol: 'https', host: 'local.invalid', port: 443,
  username: 'service', enabled: true, remark: '', hasPassword: true
}
const two = { ...one, id: 'b'.repeat(24), name: 'Branch', enabled: false, username: '', hasPassword: false }
const ALL = [...SCAN_PHASES]
const initial = { revision: 2, nodes: [one, two], scanRoute: { enabled: false, nodeIds: [] } }
const success = data => ({ code: 0, data })
const writes = () => request.post.mock.calls.filter(([url]) => url === '/proxy/config/save').map(([, data]) => data)
const poolRows = () => page.findAll('.pool .node-list > li')
const poolNodes = count => Array.from({ length: count }, (_, index) => ({
  ...two, id: (index + 1).toString(16).padStart(24, '0'), name: 'Office ' + (index + 1),
  host: 'office-' + (index + 1) + '.invalid', port: 8100 + index
}))
let page

function mountPage(locale = 'zh-CN') {
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(ProxyConfig, {
    global: {
      plugins: [i18n, ElementPlus],
      stubs: {
        ElDrawer: { template: '<div class="drawer"><slot/><slot name="footer"/></div>' }
      }
    }
  })
  return page.vm
}

async function show(data = initial, locale = 'zh-CN', statuses) {
  request.post.mockResolvedValueOnce(success(data))
  if (statuses) request.post.mockResolvedValueOnce(success(statuses))
  const vm = mountPage(locale)
  await flushPromises()
  return vm
}

beforeEach(() => {
  request.post.mockReset()
  user.allowed = true
  for (const type of ['success', 'warning', 'error', 'banner']) vi.spyOn(feedback, type).mockImplementation(() => {})
})
afterEach(() => {
  page?.unmount()
  page = null
})

test('添加代理只提交需要写入的字段，密码不回显、不持久化', async () => {
  const vm = await show()
  expect(request.post).toHaveBeenCalledWith('/proxy/config/get', {}, { silentError: true })
  expect(page.find('a[href="/settings-notify"]').exists()).toBe(false)
  expect(page.text()).not.toContain('HTTP 通知出口')
  const store = vi.spyOn(Storage.prototype, 'setItem')
  await page.get('.page-heading button').trigger('click')
  const id = vm.draft.id
  expect(id).toMatch(/^[a-f0-9]{24}$/)
  const node = { ...one, id, name: 'Lab', host: '2001:db8::1', protocol: 'socks5' }
  Object.assign(vm.draft, { name: ' Lab ', host: '[2001:db8::1]', protocol: 'socks5', username: 'service', port: 443 })
  await page.get('input[type=password]').setValue('secret-fixture')
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 3, nodes: [one, two, node] }))
  await page.get('.drawer button.el-button--primary').trigger('click')
  await flushPromises()
  const { hasPassword, ...publicFields } = node
  expect(writes()).toEqual([{ revision: 2, scanRoute: { enabled: false, nodeIds: [], phases: ALL }, nodes: [
    expect.objectContaining({ id: one.id }), expect.objectContaining({ id: two.id }),
    { ...publicFields, password: 'secret-fixture' }
  ] }])
  expect(writes()[0].nodes.every(row => !Object.hasOwn(row, 'hasPassword'))).toBe(true)
  expect(writes()[0].nodes[0]).not.toHaveProperty('password')
  expect(vm.draft).toBeNull()
  expect(page.text()).toContain('socks5://[2001:db8::1]:443')
  expect(page.html()).not.toContain('secret-fixture')
  expect(store).not.toHaveBeenCalled()
})

test('旧版通知绑定不会保护节点或写回配置，删除仍需确认', async () => {
  const vm = await show({ ...initial, notifyNodeId: one.id })
  expect(vm.config).not.toHaveProperty('notifyNodeId')
  expect(poolRows()[0].get('button.el-button--danger').element.disabled).toBe(false)
  const cancel = vm.remove(one)
  vm.access.prompt.value.finish(false)
  await cancel
  expect(writes()).toHaveLength(0)
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 3, nodes: [two] }))
  const deleted = vm.remove(one)
  vm.access.prompt.value.finish(true)
  await deleted
  expect(writes()).toHaveLength(1)
  expect(writes()[0]).not.toHaveProperty('notifyNodeId')
  expect(vm.config.nodes).toEqual([two])
})

test('启用代理保留其他节点及原密码，不再切换通知出口', async () => {
  const vm = await show()
  vm.edit(two)
  vm.draft.enabled = true
  const updated = { ...initial, nodes: [one, { ...two, enabled: true }], revision: 3 }
  request.post.mockResolvedValueOnce(success(updated))
  await vm.submit()
  expect(writes()).toHaveLength(1)
  expect(writes()[0].nodes[0]).not.toHaveProperty('password')
  expect(vm.config.nodes).toEqual(updated.nodes)
})

test('旧接口返回 passwordReady 为 false 也能填密码，改地址仍须重填或清除', async () => {
  const vm = await show({ ...initial, passwordReady: false })
  await poolRows()[0].get('.actions button.el-button--primary').trigger('click')
  expect(page.get('input[type=password]').element.disabled).toBe(false)
  expect(page.get('.drawer [role=switch]').element.disabled).toBe(false)
  expect(page.text()).not.toContain('CSCAN_PROXY_KEY')
  vm.draft.host = 'new.invalid'
  expect(vm.problem).toBe('changed')
  await vm.submit()
  expect(writes()).toHaveLength(0)
  await page.get('input[type=password]').setValue('secret')
  expect(vm.problem).toBeUndefined()
  await page.get('.drawer input[type=checkbox]').setValue(true)
  expect(page.get('input[type=password]').element.disabled).toBe(true)
  expect(vm.draft.password).toBe('')
  request.post.mockResolvedValueOnce(success({
    ...initial, revision: 3, nodes: [{ ...one, host: 'new.invalid', hasPassword: false }, two]
  }))
  await vm.submit()
  expect(writes()[0].nodes[0].clearPassword).toBe(true)
  expect(writes()[0].nodes[0]).not.toHaveProperty('password')
})

test('校验名称、地址、端口和凭据，并保护未保存的编辑', async () => {
  const vm = await show()
  vm.edit(two)
  for (const [field, value, issue] of [
    ['name', ' OFFICE ', 'duplicate'], ['host', 'http://foo.invalid', 'badHost'],
    ['port', 65536, 'badPort'], ['username', 'a:b', 'badUsername'], ['password', 'secret', 'badPassword']
  ]) {
    vm.draft[field] = value
    expect(vm.problem).toBe(issue)
    await vm.submit()
    vm.draft[field] = two[field] ?? ''
  }
  Object.assign(vm.draft, { username: 'example', password: '字'.repeat(86) })
  expect(vm.problem).toBe('badPassword')
  const cancel = vm.closeEditor()
  vm.access.prompt.value.finish(false)
  await cancel
  expect(vm.draft).not.toBeNull()
  expect(writes()).toHaveLength(0)
})

test('冲突后重新加载最新代理池，拒绝访问时清除编辑内容', async () => {
  const vm = await show()
  vm.edit(two)
  vm.draft.name = 'Old'
  request.post.mockRejectedValueOnce({ response: { status: 409 } })
    .mockResolvedValueOnce(success({ ...initial, revision: 3, nodes: [one] }))
  await vm.submit()
  expect(vm.config.revision).toBe(3)
  expect(vm.draft).toBeNull()
  expect(feedback.warning).toHaveBeenCalledOnce()
  vm.edit(one)
  vm.draft.password = 'new secret'
  request.post.mockResolvedValueOnce({ code: 0, data: { code: 403 } })
  await vm.submit()
  expect(vm.config).toBeNull()
  expect(vm.draft).toBeNull()
  expect(feedback.success).not.toHaveBeenCalled()
})

test('权限变更时忽略在途保存回执，英文界面不显示通知代理入口', async () => {
  const vm = await show(initial, 'en-US')
  expect(page.text()).toContain('Proxy pool')
  expect(page.find('a[href="/settings-notify"]').exists()).toBe(false)
  expect(page.text()).not.toContain('HTTP notification')
  vm.edit(two)
  vm.draft.enabled = true
  const pending = Promise.withResolvers()
  request.post.mockReturnValueOnce(pending.promise)
  const saving = vm.submit()
  user.allowed = false
  pending.resolve(success({ ...initial, revision: 3, nodes: [one, { ...two, enabled: true }] }))
  await saving
  expect(vm.draft).toBeNull()
  expect(vm.config).toBeNull()
  expect(feedback.success).not.toHaveBeenCalled()
})

test('读取非法出口或保存返回旧版本时阻止误报成功', async () => {
  const vm = await show({ ...initial, scanRoute: { enabled: true, nodeIds: [two.id] } })
  expect(vm.failed).toBe(true)
  expect(page.get('.page-heading button').element.disabled).toBe(true)
  request.post.mockResolvedValueOnce(success(initial))
  await vm.load()
  vm.edit(one)
  vm.draft.name = 'New'
  request.post.mockResolvedValueOnce(success(initial))
  await vm.submit()
  expect(vm.draft.name).toBe('New')
  expect(feedback.success).not.toHaveBeenCalled()
})

test('超过 64 项仍可新增，错误提示不包含服务端返回的凭据', async () => {
  const nodes = poolNodes(65)
  const vm = await show({ ...initial, nodes })
  expect(page.get('.page-heading button').element.disabled).toBe(false)
  expect(page.get('.pool h2 span').text()).toBe('65')
  vm.edit()
  expect(vm.draft.id).toMatch(/^[a-f0-9]{24}$/)
  vm.closeDraft()
  vm.edit(nodes[0])
  vm.draft.name = 'Changed'
  request.post.mockResolvedValueOnce({ code: 400, msg: 'private-fixture' })
  await vm.submit()
  expect(feedback.error).toHaveBeenCalledOnce()
  expect(JSON.stringify(feedback.error.mock.calls)).not.toContain('private-fixture')
  expect(vm.draft.name).toBe('Changed')
})

test('扫描出口：列表为空禁止启用，勾选与启用按载荷提交并回显所选代理', async () => {
  const vm = await show()
  await vm.switchScan('pool')
  expect(writes()).toHaveLength(0)
  expect(feedback.warning).toHaveBeenCalledOnce()
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 3, scanRoute: { enabled: false, nodeIds: [one.id] } }))
  const pick = vm.changeScanNodes([one.id])
  vm.access.prompt.value.finish(true)
  await pick
  expect(writes()[0]).toEqual({ revision: 2, scanRoute: { enabled: false, nodeIds: [one.id], phases: ALL },
    nodes: [expect.objectContaining({ id: one.id }), expect.objectContaining({ id: two.id })] })
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 4, scanRoute: { enabled: true, nodeIds: [one.id] } }))
  const enable = vm.switchScan('pool')
  vm.access.prompt.value.finish(true)
  await enable
  expect(writes()[1].scanRoute).toEqual({ enabled: true, nodeIds: [one.id], phases: ALL })
  expect(vm.config.scanRoute).toEqual({ enabled: true, nodeIds: [one.id], phases: ALL })
  expect(page.get('.scan-route').text()).toContain('代理池')
  expect(page.get('.scan-route').text()).toContain('Office')
  await page.get('.scan-route input[type=checkbox]').trigger('click')
  expect(feedback.warning).toHaveBeenCalledTimes(2)
  expect(vm.access.prompt.value).toBeNull()
  expect(vm.config.scanRoute.nodeIds).toEqual([one.id])
  expect(writes()).toHaveLength(2)
})

test('扫描出口按关键词、协议和状态跨页全选，只增减筛选范围内可选的代理', async () => {
  const nodes = poolNodes(16).map(node => ({ ...node, enabled: true, remark: 'East' }))
  nodes[11].remark = 'West'
  nodes[12].protocol = 'http'
  nodes[13].enabled = false
  Object.assign(nodes[14], { username: 'team', hasPassword: true })
  const matches = [...nodes.slice(0, 11), nodes[14]].map(node => node.id)
  const outside = nodes[11].id
  const data = { ...initial, passwordReady: false, nodes, scanRoute: { enabled: true, nodeIds: [outside, matches[0]] } }
  const vm = await show(data, 'zh-CN', { list: [{ ...reachable, nodeId: nodes[15].id }] })
  vm.protocol = 'https'
  vm.state = 'unchecked'
  await page.get('.pool-search input').setValue(' east ')
  await page.get('.pool .btn-next').trigger('click')
  expect(poolRows()).toHaveLength(3)
  const checkbox = () => page.get('.scan-route input[type=checkbox]')
  expect(checkbox().element.indeterminate).toBe(true)
  expect(page.get('.scan-route').text()).toContain('1/12')
  expect(writes()).toHaveLength(0)

  const all = { enabled: true, nodeIds: [outside, ...matches], phases: ALL }
  request.post.mockResolvedValueOnce(success({ ...data, revision: 3, scanRoute: all }))
  await checkbox().trigger('click')
  expect(vm.access.prompt.value.content().message).toContain('共选中 13 个代理')
  expect(writes()).toHaveLength(0)
  vm.access.prompt.value.finish(true)
  await flushPromises()
  expect(writes()).toHaveLength(1)
  expect(writes()[0].scanRoute).toEqual(all)
  expect(writes()[0].nodes.map(node => node.id)).toEqual(nodes.map(node => node.id))
  expect(checkbox().element.checked).toBe(true)
  expect(checkbox().element.indeterminate).toBe(false)
  expect(vm.page).toBe(2)

  const remaining = { enabled: true, nodeIds: [outside], phases: ALL }
  request.post.mockResolvedValueOnce(success({ ...data, revision: 4, scanRoute: remaining }))
  await checkbox().trigger('click')
  vm.access.prompt.value.finish(true)
  await flushPromises()
  expect(writes()).toHaveLength(2)
  expect(writes()[1].scanRoute).toEqual(remaining)
  expect(checkbox().element.checked).toBe(false)
  expect(checkbox().element.indeterminate).toBe(false)
})

test('扫描出口无可选项时禁用全选，取消确认或保存失败不改变选择', async () => {
  const scanRoute = { enabled: false, nodeIds: [two.id], phases: ALL }
  const vm = await show({ ...initial, scanRoute }, 'en-US', { list: [] })
  const checkbox = () => page.get('.scan-route input[type=checkbox]')
  const search = page.get('.pool-search input')
  await search.setValue('missing')
  expect(checkbox().element.disabled).toBe(true)
  await search.setValue('Branch')
  expect(checkbox().element.disabled).toBe(true)
  await search.setValue('')
  expect(page.get('.scan-route').text()).toContain('Select all')
  expect(checkbox().element.disabled).toBe(false)
  await checkbox().trigger('click')
  expect(checkbox().element.disabled).toBe(true)
  expect(vm.access.prompt.value.content().message).toContain('disabled (1 in total)')
  vm.access.prompt.value.finish(false)
  await flushPromises()
  expect(writes()).toHaveLength(0)
  expect(checkbox().element.checked).toBe(false)

  request.post.mockResolvedValueOnce({ code: 400 })
  await checkbox().trigger('click')
  vm.access.prompt.value.finish(true)
  await flushPromises()
  expect(writes()).toHaveLength(1)
  expect(writes()[0].scanRoute).toEqual({ enabled: false, nodeIds: [one.id], phases: ALL })
  expect(vm.config.scanRoute).toEqual(scanRoute)
  expect(checkbox().element.checked).toBe(false)
})

test('保护已选出口，带密码的已启用代理可以选择，停用的代理仍不可选', async () => {
  const three = { ...one, id: 'c'.repeat(24), name: 'Camp', username: '', hasPassword: false }
  const vm = await show({ ...initial, nodes: [one, two, three], scanRoute: { enabled: true, nodeIds: [three.id] } })
  await vm.remove(three)
  expect(writes()).toHaveLength(0)
  expect(poolRows()[2].get('button.el-button--danger').element.disabled).toBe(true)
  expect(poolRows()[2].text()).toContain('扫描出口')
  vm.edit(three)
  await flushPromises()
  expect(page.get('.drawer [role=switch]').element.disabled).toBe(true)
  expect(page.get('.drawer').text()).toContain('扫描出口')
  vm.draft.enabled = false
  expect(vm.problem).toBe('scanProtected')
  await vm.submit()
  expect(writes()).toHaveLength(0)
  const selectable = await show({ ...initial, passwordReady: false })
  const scanRoute = { enabled: false, nodeIds: [one.id], phases: ALL }
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 3, scanRoute }))
  const pick = selectable.changeScanNodes([two.id, one.id])
  selectable.access.prompt.value.finish(true)
  await pick
  expect(writes()[0].scanRoute).toEqual(scanRoute)
  expect(selectable.config.scanRoute).toEqual(scanRoute)
})

test('响应中扫描出口非法时读取失败，回执不一致时不误报成功', async () => {
  const broken = await show({ ...initial, scanRoute: { enabled: true, nodeIds: [] } })
  expect(broken.failed).toBe(true)
  const stale = await show({ ...initial, scanRoute: { enabled: false, nodeIds: ['f'.repeat(24)] } })
  expect(stale.failed).toBe(true)
  const vm = await show()
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 3, scanRoute: { enabled: true, nodeIds: [one.id] } }))
  const pick = vm.changeScanNodes([one.id])
  vm.access.prompt.value.finish(true)
  await pick
  expect(feedback.banner).not.toHaveBeenCalled()
  expect(vm.config.revision).toBe(2)
  expect(vm.config.scanRoute).toEqual({ enabled: false, nodeIds: [], phases: ALL })
  const three = { ...one, id: 'c'.repeat(24), name: 'Camp', username: '', hasPassword: false }
  const extended = { ...initial, nodes: [one, two, three] }
  const second = await show(extended)
  request.post.mockResolvedValueOnce(success({ ...extended, revision: 3, scanRoute: { enabled: false, nodeIds: [one.id, three.id] } }))
  const reordered = second.changeScanNodes([three.id, one.id])
  second.access.prompt.value.finish(true)
  await reordered
  expect(feedback.banner).toHaveBeenCalledOnce()
  expect(second.config.scanRoute).toEqual({ enabled: false, nodeIds: [one.id, three.id], phases: ALL })
})

test('扫描出口停用时删除代理会同步移出列表', async () => {
  const vm = await show({ ...initial, scanRoute: { enabled: false, nodeIds: [two.id] } })
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 3, nodes: [one], scanRoute: { enabled: false, nodeIds: [] } }))
  const deleted = vm.remove(two)
  vm.access.prompt.value.finish(true)
  await deleted
  expect(writes()[0].scanRoute).toEqual({ enabled: false, nodeIds: [], phases: ALL })
  expect(vm.config.scanRoute.nodeIds).toEqual([])
  expect(vm.config.nodes).toEqual([one])
})

test('关闭编辑器或保存成功后重置未保存基线，输入过的密码不留在内存', async () => {
  const vm = await show()
  vm.edit(two)
  vm.draft.password = 'secret-fixture'
  const marks = unsaved.markClean.mock.calls.length
  const discard = vm.closeEditor()
  vm.access.prompt.value.finish(true)
  await discard
  expect(vm.draft).toBeNull()
  expect(unsaved.markClean.mock.calls.length).toBe(marks + 1)

  vm.edit(two)
  vm.draft.enabled = true
  vm.draft.password = 'secret-fixture'
  vm.draft.username = 'service'
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 3, nodes: [one, { ...two, enabled: true, username: 'service', hasPassword: true }] }))
  await vm.submit()
  expect(feedback.success).toHaveBeenCalledOnce()
  expect(unsaved.markClean.mock.calls.length).toBe(marks + 3)
})

test('权限被撤销时关闭变更历史抽屉', async () => {
  const vm = await show()
  vm.history = true
  request.post.mockResolvedValueOnce(success({ total: 0, list: [] }))
  await flushPromises()
  expect(page.find('.proxy-history').exists()).toBe(true)
  user.allowed = false
  await flushPromises()
  expect(vm.history).toBe(false)
  expect(page.find('.proxy-history').exists()).toBe(false)
})

test('启用扫描出口时确认框列明会被移除的不可用代理', async () => {
  const vm = await show({ ...initial, scanRoute: { enabled: false, nodeIds: [one.id, two.id] } })
  const enabling = vm.switchScan('pool')
  expect(vm.access.prompt.value.content().message).toContain('1')
  vm.access.prompt.value.finish(true)
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 3, scanRoute: { enabled: true, nodeIds: [one.id] } }))
  await enabling
  expect(writes()[0].scanRoute).toEqual({ enabled: true, nodeIds: [one.id], phases: ALL })
})

test('扫描出口按阶段选择经代理：旧响应回显全部阶段，提交携带阶段列表，全部取消被拦截', async () => {
  const vm = await show({ ...initial, scanRoute: { enabled: true, nodeIds: [one.id] } })
  const phaseBoxes = () => page.findAll('.scan-phases .el-checkbox-group input[type=checkbox]')
  const at = key => SCAN_PHASES.indexOf(key)
  expect(phaseBoxes().map(box => box.element.checked)).toEqual(ALL.map(() => true))
  expect(page.get('.scan-phases').text()).toContain('JS扫描')
  const narrowed = ALL.filter(key => key !== 'fingerprint')
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 3, scanRoute: { enabled: true, nodeIds: [one.id], phases: narrowed } }))
  await phaseBoxes()[at('fingerprint')].setChecked(false)
  await flushPromises()
  expect(writes()[0].scanRoute).toEqual({ enabled: true, nodeIds: [one.id], phases: narrowed })
  expect(vm.config.scanRoute.phases).toEqual(narrowed)
  expect(phaseBoxes()[at('fingerprint')].element.checked).toBe(false)
  expect(feedback.banner).toHaveBeenCalledOnce()

  // 全部取消后出口不再承担任何阶段，保存前拦截。
  await vm.changeScanPhases([])
  expect(feedback.warning).toHaveBeenCalledOnce()
  expect(writes()).toHaveLength(1)
  expect(vm.config.scanRoute.phases).toEqual(narrowed)

  // 顶部的“经代理的扫描阶段”一键恢复全部阶段。
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 4, scanRoute: { enabled: true, nodeIds: [one.id], phases: ALL } }))
  await page.get('.scan-phases > .el-checkbox input[type=checkbox]').setChecked(true)
  await flushPromises()
  expect(writes()[1].scanRoute).toEqual({ enabled: true, nodeIds: [one.id], phases: ALL })
  expect(vm.config.scanRoute.phases).toEqual(ALL)

  // 其余保存沿用了当前阶段选择。
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 5, scanRoute: { enabled: false, nodeIds: [one.id], phases: ALL } }))
  const disabling = vm.switchScan('direct')
  vm.access.prompt.value.finish(true)
  await disabling
  expect(writes()[2].scanRoute).toEqual({ enabled: false, nodeIds: [one.id], phases: ALL })
})

test('响应中的阶段列表非法时读取失败，回执阶段不一致时不误报成功', async () => {
  for (const phases of [['bogus'], [], ['poc', 'poc'], 'poc']) {
    const broken = await show({ ...initial, scanRoute: { enabled: true, nodeIds: [one.id], phases } })
    expect(broken.failed).toBe(true)
  }
  const vm = await show({ ...initial, scanRoute: { enabled: true, nodeIds: [one.id], phases: ['fingerprint', 'poc'] } })
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 3, scanRoute: { enabled: true, nodeIds: [one.id], phases: ['fingerprint'] } }))
  await vm.changeScanPhases(['poc'])
  expect(feedback.banner).not.toHaveBeenCalled()
  expect(vm.config.scanRoute.phases).toEqual(['fingerprint', 'poc'])
})

test('密码不能包含逗号：URL 不转义逗号，nuclei 会按逗号拆分代理列表', async () => {
  const vm = await show()
  vm.edit(two)
  Object.assign(vm.draft, { username: 'service', password: 'a,b' })
  expect(vm.problem).toBe('badPassword')
  await vm.submit()
  expect(writes()).toHaveLength(0)
})

test('搜索在全部节点中匹配名称、地址、协议和备注，忽略大小写与首尾空格，不匹配用户名', async () => {
  const branch = { ...two, host: 'east.invalid', protocol: 'socks5', port: 1080, remark: '月度复核 QA' }
  await show({ ...initial, nodes: [one, branch] }, 'zh-CN', { list: [] })
  const search = page.get('.pool-search input')
  for (const query of ['  bRANC  ', 'EAST.invalid:1080', '1080', 'SOCKS5', '复核 qa']) {
    await search.setValue(query)
    expect(poolRows()).toHaveLength(1)
    expect(poolRows()[0].text()).toContain(branch.name)
  }
  await search.setValue(one.username)
  expect(poolRows()).toHaveLength(0)
  await search.setValue('  ')
  expect(poolRows()).toHaveLength(2)
  expect(request.post).toHaveBeenCalledTimes(2)
})

test('搜索重置页码，改变每页条数后可浏览全部匹配结果', async () => {
  const nodes = poolNodes(21)
  const vm = await show({ ...initial, nodes }, 'zh-CN', { list: [] })
  expect(poolRows()).toHaveLength(10)
  await page.get('.pool .btn-next').trigger('click')
  expect(vm.page).toBe(2)
  expect(poolRows()[0].text()).toContain(nodes[10].name)
  const search = page.get('.pool-search input')
  await search.setValue('Office 1')
  expect(vm.page).toBe(1)
  expect(poolRows()).toHaveLength(10)
  await page.get('.pool .btn-next').trigger('click')
  expect(poolRows()).toHaveLength(1)
  expect(poolRows()[0].text()).toContain('Office 19')
  await search.setValue('')
  expect(vm.page).toBe(1)
  vm.pageSize = 20
  await flushPromises()
  expect(poolRows()).toHaveLength(20)
  vm.pageSize = 50
  await flushPromises()
  expect(poolRows()).toHaveLength(21)
  expect(writes()).toHaveLength(0)
})

test('删除筛选结果最后一页的唯一节点会回到上一页，并保留未匹配的节点', async () => {
  const nodes = [...poolNodes(11), two]
  const vm = await show({ ...initial, nodes }, 'zh-CN', { list: [] })
  await page.get('.pool-search input').setValue('office')
  await page.get('.pool .btn-next').trigger('click')
  expect(poolRows()).toHaveLength(1)
  const remaining = nodes.filter(node => node.id !== nodes[10].id)
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 3, nodes: remaining }))
  await poolRows()[0].get('button.el-button--danger').trigger('click')
  vm.access.prompt.value.finish(true)
  await flushPromises()
  expect(vm.page).toBe(1)
  expect(poolRows()).toHaveLength(10)
  expect(vm.config.nodes).toEqual(remaining)
  expect(writes()[0].nodes.map(node => node.id)).toEqual(remaining.map(node => node.id))
})

test('筛选后行内修改备注只更新目标节点，保留其他页、原凭据和配置', async () => {
  const nodes = [...poolNodes(12), { ...one, remark: '原备注' }]
  const config = { ...initial, nodes, scanRoute: { enabled: false, nodeIds: [one.id] } }
  const vm = await show(config, 'zh-CN', { list: [] })
  await page.get('.pool-search input').setValue('原备注')
  await poolRows()[0].get('.remark-action').trigger('click')
  expect(page.find('.drawer').exists()).toBe(false)
  const input = page.get('.remark-editor textarea')
  expect(input.element.value).toBe('原备注')
  await input.setValue('  已复核  ')
  const updated = nodes.map(node => node.id === one.id ? { ...node, remark: '已复核' } : node)
  request.post.mockResolvedValueOnce(success({ ...config, revision: 3, nodes: updated }))
  await page.get('.remark-editor button.el-button--primary').trigger('click')
  await flushPromises()
  expect(writes()).toEqual([{
    revision: config.revision, scanRoute: { ...config.scanRoute, phases: ALL },
    nodes: updated.map(({ hasPassword, ...fields }) => fields)
  }])
  expect(vm.config.nodes).toEqual(updated)
  expect(page.find('.remark-editor').exists()).toBe(false)
  await page.get('.pool-search input').setValue('已复核')
  expect(poolRows()).toHaveLength(1)
  expect(poolRows()[0].text()).toContain('已复核')
})

test('备注保存失败保留草稿，取消时确认放弃，清空原备注可以保存', async () => {
  const original = { ...one, remark: '保留原值' }
  const vm = await show({ ...initial, nodes: [original, two] }, 'zh-CN', { list: [] })
  await poolRows()[0].get('.remark-action').trigger('click')
  await page.get('.remark-editor textarea').setValue('临时修改')
  request.post.mockRejectedValueOnce({ response: { status: 503 } })
  await vm.submit()
  expect(page.get('.remark-editor textarea').element.value).toBe('临时修改')
  expect(vm.config.nodes[0].remark).toBe(original.remark)
  expect(feedback.success).not.toHaveBeenCalled()
  const cancel = page.findAll('.remark-editor button').find(button => button.text().replace(/\s/g, '') === '取消')
  await cancel.trigger('click')
  vm.access.prompt.value.finish(false)
  await flushPromises()
  expect(vm.draft.remark).toBe('临时修改')
  await cancel.trigger('click')
  vm.access.prompt.value.finish(true)
  await flushPromises()
  expect(page.find('.remark-editor').exists()).toBe(false)
  expect(writes()).toHaveLength(1)
  await poolRows()[0].get('.remark-action').trigger('click')
  expect(page.get('.remark-editor textarea').element.value).toBe(original.remark)
  await page.get('.remark-editor textarea').setValue('')
  request.post.mockResolvedValueOnce(success({ ...initial, revision: 3 }))
  await vm.submit()
  expect(writes()[1].nodes[0].remark).toBe('')
  expect(vm.config.nodes[0].remark).toBe('')
  expect(vm.draft).toBeNull()
})

const checkedAt = '2026-01-02T03:04:05Z'
const reachable = { nodeId: one.id, ok: true, latencyMs: 42, exitIp: '203.0.113.7', region: 'us', checkedAt }
const unreachable = { nodeId: two.id, ok: false, latencyMs: 0, error: '代理不可达：connection refused', checkedAt }
const checkCall = nodeIds => ['/proxy/status/check', { nodeIds }, { silentError: true, timeout: 90000 }]

test('检测：读入最近结果，全部与单个节点的检测并入状态列，失败原因保留', async () => {
  const vm = await show(initial, 'zh-CN', { list: [unreachable] })
  expect(request.post).toHaveBeenNthCalledWith(2, '/proxy/status/get', {}, { silentError: true })
  let rows = poolRows()
  expect(rows[0].text()).toContain('未检测')
  expect(rows[1].text()).toContain('不可用')
  expect(rows[1].text()).toContain('2026-01-02 11:04:05')
  expect(page.get('.pool').text()).not.toContain('检测结果暂时无法读取')

  request.post.mockResolvedValueOnce(success({ list: [reachable, unreachable] }))
  await vm.checkNodes()
  expect(request.post).toHaveBeenLastCalledWith(...checkCall([one.id, two.id]))
  rows = poolRows()
  expect(rows[0].text()).toContain('可用')
  expect(rows[0].text()).toContain('42 ms · 203.0.113.7 (us)')
  expect(rows[1].text()).toContain('不可用')
  expect(vm.status.statuses.value[two.id].error).toBe('代理不可达：connection refused')

  request.post.mockResolvedValueOnce(success({ list: [reachable] }))
  const pending = vm.checkNodes(one.id)
  // 同一时间只接受一次检测。
  await vm.checkNodes(one.id)
  await pending
  expect(request.post).toHaveBeenLastCalledWith(...checkCall([one.id]))
  expect(request.post.mock.calls.filter(([url]) => url === '/proxy/status/check')).toHaveLength(2)
})

test('检测结果分国内与海外两条链路展示，单条链路不可达不影响节点可用', async () => {
  const domestic = { ok: true, latencyMs: 42, exitIp: '183.129.105.30', region: 'cn' }
  const vm = await show(initial, 'zh-CN', { list: [
    { ...reachable, domestic, overseas: { ok: true, latencyMs: 120, exitIp: '203.0.113.7', region: 'us' } },
    { nodeId: two.id, ok: true, latencyMs: 42, exitIp: '183.129.105.30', region: 'cn', checkedAt,
      domestic, overseas: { ok: false, latencyMs: 0, error: '探测超时' } }
  ] })
  let rows = poolRows()
  expect(rows[0].text()).toContain('可用')
  expect(rows[0].text()).toContain('国内 42 ms · 183.129.105.30 (cn)')
  expect(rows[0].text()).toContain('海外 120 ms · 203.0.113.7 (us)')
  // 海外目标不可达时节点仍可用，链路一行写明不可达，原因放在 title。
  expect(rows[1].text()).toContain('可用')
  expect(rows[1].text()).toContain('国内 42 ms · 183.129.105.30 (cn)')
  expect(rows[1].text()).toContain('海外 不可达')
  expect(rows[1].find('p[title="探测超时"]').exists()).toBe(true)

  // 链路缺失、类型不对或与汇总结果矛盾的回执不能被当成可用。
  const stale = { ok: false, latencyMs: 0, error: '探测超时' }
  for (const status of [
    { ...reachable, exitIp: '198.51.100.1', domestic },
    { ...reachable, exitIp: '198.51.100.1', domestic: { ok: true, latencyMs: 'fast' }, overseas: { ok: true, latencyMs: 120 } },
    { ...reachable, exitIp: '198.51.100.1', domestic: stale, overseas: stale }
  ]) {
    request.post.mockResolvedValueOnce(success({ list: [status] }))
    await vm.checkNodes(one.id)
    expect(vm.status.statuses.value[one.id].exitIp).toBe('203.0.113.7')
    expect(feedback.error).toHaveBeenLastCalledWith('检测没有完成，请稍后重试。')
  }
})

test('检测：请求失败或结果非法时不把节点标成可用', async () => {
  request.post.mockResolvedValueOnce(success(initial)).mockRejectedValueOnce({ code: 503, msg: 'unavailable' })
  const vm = mountPage()
  await flushPromises()
  expect(page.get('.pool').text()).toContain('检测结果暂时无法读取')
  expect(vm.status.failed.value).toBe(503)
  request.post.mockResolvedValueOnce(success({ list: [{ ...reachable, latencyMs: undefined }] }))
  await vm.checkNodes(one.id)
  expect(vm.status.statuses.value).toEqual({})
  expect(feedback.error).toHaveBeenLastCalledWith('检测没有完成，请稍后重试。')

  request.post.mockRejectedValueOnce({ response: { status: 503, data: { code: 503 } } })
  await vm.checkNodes(one.id)
  expect(feedback.error).toHaveBeenLastCalledWith('检测没有完成，请稍后重试。')
  expect(poolRows()[0].text()).toContain('未检测')
  expect(vm.status.checking.value).toBe(false)
})

test('权限被撤销时清空检测结果并丢弃在途回执', async () => {
  const vm = await show(initial, 'zh-CN', { list: [reachable] })
  expect(vm.status.statuses.value[one.id]).toEqual(reachable)
  const pending = Promise.withResolvers()
  request.post.mockReturnValueOnce(pending.promise)
  const checking = vm.checkNodes(one.id)
  user.allowed = false
  await flushPromises()
  expect(vm.status.statuses.value).toEqual({})
  pending.resolve(success({ list: [reachable] }))
  await checking
  expect(vm.status.statuses.value).toEqual({})
  await vm.checkNodes(one.id)
  expect(request.post.mock.calls.filter(([url]) => url === '/proxy/status/check')).toHaveLength(1)
})


async function openSection(vm, section, data) {
  request.post.mockResolvedValueOnce(success(data))
  vm.tab = section
  await flushPromises()
}

const adminLog = { at: checkedAt, operation: 'import', status: 200, actor: 'Taylor', ip: '127.0.0.1', durationMs: 3 }
const checkLog = { at: checkedAt, nodeName: one.name, nodeId: one.id, ok: true, latencyMs: 42, exitIp: reachable.exitIp }
const trafficLog = {
  at: checkedAt, nodeName: one.name, nodeId: one.id, taskId: '018d9213-cd9f-7e0a-8dc2-59f17f9b2d7a-13',
  method: 'POST', status: 202, durationMs: 38
}

test('扫描流量可按任务、节点、方法、响应和时间筛选，撤销授权后关闭', async () => {
  const vm = await show(initial, 'en-US', { list: [] })
  await openSection(vm, 'requests', { items: [adminLog] })
  const log = page.getComponent(ProxyRequestLogs).vm
  const denied = { ...trafficLog, taskId: '', method: 'GET', nodeName: two.name, nodeId: two.id, status: 403 }
  const unanswered = { ...denied, status: 0, at: new Date().toISOString() }
  request.post.mockResolvedValueOnce(success({
    items: [unanswered, denied, trafficLog], platforms: [{ id: 'c'.repeat(24), name: 'Legacy', nodeIds: [one.id] }]
  }))
  log.kind = 'traffic'
  await flushPromises()
  expect(request.post).toHaveBeenLastCalledWith('/proxy/pool/request-logs', { kind: 'traffic' }, { silentError: true })
  expect(page.text()).toContain('Scan traffic')
  expect(log.visible).toEqual([unanswered, denied, trafficLog])
  for (const query of ['018d9213', 'office', 'post', '202']) {
    log.keyword = query
    expect(log.filtered).toEqual([trafficLog])
  }
  log.keyword = 'no response'
  expect(log.filtered).toEqual([unanswered])
  log.keyword = ''
  log.outcome = 'ok'
  expect(log.filtered).toEqual([trafficLog])
  log.outcome = 'error'
  expect(log.filtered).toEqual([denied])
  log.outcome = 'unanswered'
  expect(log.filtered).toEqual([unanswered])
  log.outcome = ''
  expect(page.find('[aria-label="Current platform"]').exists()).toBe(false)
  log.hours = 1
  expect(log.filtered).toEqual([unanswered])
  user.allowed = false
  await flushPromises()
  expect(page.find('.request-journal').exists()).toBe(false)
  expect(page.text()).not.toContain(trafficLog.taskId)
})

test('扫描流量拒绝敏感字段和错误数据，过期请求不能覆盖其他日志', async () => {
  const vm = await show(initial, 'zh-CN', { list: [] })
  await openSection(vm, 'requests', { items: [] })
  const log = page.getComponent(ProxyRequestLogs).vm
  request.post.mockResolvedValueOnce(success({ items: [trafficLog] }))
  log.kind = 'traffic'
  await flushPromises()
  expect(log.rows).toEqual([trafficLog])
  for (const invalid of [
    { taskId: 'https://fixture-private' }, { method: 'fixture-private' }, { url: 'fixture-private' },
    { status: 42 }, { durationMs: -1 }, { nodeId: 'fixture-private' }
  ]) {
    request.post.mockResolvedValueOnce(success({ items: [{ ...trafficLog, ...invalid }] }))
    await log.load()
    expect(log.failed).toBe(true)
    expect(log.rows).toEqual([])
    expect(page.html()).not.toContain('fixture-private')
  }
  const pending = Promise.withResolvers()
  request.post.mockReturnValueOnce(pending.promise)
  const read = log.load()
  request.post.mockResolvedValueOnce(success({ items: [adminLog] }))
  log.kind = 'admin'
  await flushPromises()
  pending.resolve(success({ items: [trafficLog] }))
  await read
  expect(log.rows).toEqual([adminLog])
  expect(log.failed).toBe(false)
})

test('切换日志忽略过时的响应，隐藏历史接口名，按权限清空日志', async () => {
  const vm = await show(initial, 'zh-CN', { list: [] })
  const pending = Promise.withResolvers()
  request.post.mockReturnValueOnce(pending.promise)
  vm.tab = 'requests'
  await flushPromises()
  const log = page.getComponent(ProxyRequestLogs).vm
  request.post.mockResolvedValueOnce(success({ items: [checkLog] }))
  log.kind = 'checks'
  await flushPromises()
  expect(request.post).toHaveBeenLastCalledWith('/proxy/pool/request-logs', { kind: 'checks' }, { silentError: true })
  pending.resolve(success({ items: [adminLog] }))
  await flushPromises()
  expect(log.rows).toEqual([checkLog])
  request.post.mockResolvedValueOnce(success({ items: [{ ...adminLog, operation: 'retired-operation' }] }))
  log.kind = 'admin'
  await flushPromises()
  expect(log.actionLabel(log.rows[0].operation)).toBe('历史操作')
  expect(page.html()).not.toContain('retired-operation')
  user.allowed = false
  await flushPromises()
  expect(page.find('.request-journal').exists()).toBe(false)
})

test('检测日志按时间、节点、出口和结果筛选，筛选后回到第一页', async () => {
  const vm = await show(initial, 'en-US', { list: [] })
  await openSection(vm, 'requests', { items: [] })
  const log = page.getComponent(ProxyRequestLogs).vm
  const now = new Date().toISOString()
  const recent = { at: now, nodeName: two.name, nodeId: two.id, ok: false, latencyMs: 0, error: 'Offline' }
  const older = { ...checkLog, at: new Date(Date.now() - 25 * 3600000).toISOString() }
  request.post.mockResolvedValueOnce(success({
    items: [recent, ...Array(15).fill(older)]
  }))
  log.kind = 'checks'
  await flushPromises()
  expect(log.visible).toHaveLength(15)
  expect(page.find('[aria-label="Current platform"]').exists()).toBe(false)
  log.page = 2
  expect(log.visible).toHaveLength(1)
  log.keyword = 'BRANCH'
  await flushPromises()
  expect(log.page).toBe(1)
  expect(log.visible).toEqual([recent])
  log.keyword = '203.0.113'
  expect(log.filtered).toHaveLength(15)
  log.keyword = ''
  log.hours = 24
  expect(log.filtered).toEqual([recent])
  log.outcome = 'ok'
  expect(log.filtered).toHaveLength(0)
  log.hours = 0
  log.outcome = 'error'
  expect(log.filtered).toEqual([recent])
})

test('检测日志按链路显示国内与海外出口，链路不完整的记录整体拒收', async () => {
  const vm = await show(initial, 'zh-CN', { list: [] })
  await openSection(vm, 'requests', { items: [] })
  const log = page.getComponent(ProxyRequestLogs).vm
  const linked = { ...checkLog, region: 'us',
    domestic: { ok: true, latencyMs: 42, exitIp: '183.129.105.30', region: 'cn' },
    overseas: { ok: true, latencyMs: 120, exitIp: '203.0.113.7', region: 'us' } }
  request.post.mockResolvedValueOnce(success({ items: [linked] }))
  log.kind = 'checks'
  await flushPromises()
  expect(page.html()).toContain('国内 183.129.105.30')
  expect(page.html()).toContain('海外 203.0.113.7')
  log.keyword = '183.129'
  expect(log.filtered).toEqual([linked])

  request.post.mockResolvedValueOnce(success({ items: [{ ...checkLog, domestic: linked.domestic }] }))
  await log.load()
  expect(log.rows).toEqual([])
})
