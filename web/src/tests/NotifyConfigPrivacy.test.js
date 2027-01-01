import { afterEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import NotifyConfig from '@/views/settings/NotifyConfig.vue'

vi.mock('@/stores/user', () => ({
  useUserStore: () => ({ token: 'fixture-private-auth', isCurrentLogin: () => true,
    canAccess: (path, adminOnly) => path === '/settings-notify' && adminOnly === true })
}))
vi.mock('@/router', () => ({ default: {} }))
vi.mock('@/i18n', () => ({ i18n: { global: { t: key => key } } }))
vi.mock('@/utils/feedback', async original => {
  const message = Object.assign(vi.fn(), { error: vi.fn(), success: vi.fn(), warning: vi.fn(), announce: vi.fn() })
  return { ...await original(), feedback: message }
})

const originalAdapter = request.defaults.adapter
let page
afterEach(() => {
  page?.unmount()
  request.defaults.adapter = originalAdapter
  vi.clearAllMocks()
  vi.restoreAllMocks()
})

test.each([
  ['详情', 'HTTP 错误'], ['抽屉', 'HTTP 错误'],
  ['详情', '业务拒绝'], ['抽屉', '业务拒绝'],
  ['详情', '成功'], ['抽屉', '成功']
])('通知%s测试%s时不泄露配置且只提示一次', async (source, outcome) => {
  const drawer = source === '抽屉'
  const row = { id: 'item', revision: 'opaque:old', provider: 'mock', name: 'channel', status: 'disable', config: '{}', messageTemplate: 'sample' }
  const provider = { id: 'mock', name: 'Mock', configFields: [{ name: 'secret', type: 'password', label: 'Secret' }] }
  const sent = vi.fn()
  // 在内存适配器终止所有请求，保留真实拦截器的错误处理与提示。
  request.defaults.adapter = async config => {
    if (config.url === '/notify/providers') return { config, data: { code: 0, list: [provider] } }
    if (config.url === '/notify/config/list') return { config, data: { code: 0, list: [row] } }
    if (config.url !== '/notify/config/test') throw new Error('Unexpected request')
    sent(config.headers.Authorization, JSON.parse(config.data))
    if (outcome === '成功') return { config, data: { code: 0, msg: 'fixture-private-success-response' } }
    const data = { code: 400, msg: 'fixture-private-response' }
    if (outcome === '业务拒绝') return { config, data: drawer ? { code: 0, data } : data }
    throw Object.assign(new Error('fixture-private-error'), { config, response: { config, status: 500, data } })
  }
  const errorHandler = vi.fn()
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  page = mount(NotifyConfig, { global: {
    plugins: [ElementPlus, i18n], config: { errorHandler },
    stubs: { ElDrawer: { props: ['modelValue'], template: '<div v-if="modelValue"><slot/><slot name="footer"/></div>' } }
  } })
  await flushPromises()
  const writes = vi.spyOn(Storage.prototype, 'setItem')
  await page.get('.notify-select').trigger('click')
  if (drawer) {
    await page.get('.notify-detail-actions button').trigger('click')
    await page.get('input[type="password"]').setValue('fixture-private-form')
  }
  const logs = ['log', 'info', 'warn', 'error', 'debug'].map(method => vi.spyOn(console, method).mockImplementation(() => {}))
  const button = page.findAll((drawer ? '.drawer-footer' : '.notify-detail-actions') + ' button')[1]
  await button.trigger('click')
  await flushPromises()
  expect(sent).toHaveBeenCalledExactlyOnceWith('Bearer fixture-private-auth', {
    id: row.id, revision: row.revision, provider: row.provider, messageTemplate: row.messageTemplate,
    ...(drawer ? { config: '{"secret":"fixture-private-form"}', clearSecrets: [] } : { config: '{}' })
  })
  expect(errorHandler).not.toHaveBeenCalled()
  expect(writes).not.toHaveBeenCalled()
  for (const log of logs) expect(log).not.toHaveBeenCalled()
  expect([feedback, feedback.error, feedback.success, feedback.warning].flatMap(fn => fn.mock.calls)).toHaveLength(1)
  if (outcome === '成功') {
    expect(feedback.success).toHaveBeenCalledExactlyOnceWith(zh.settings.testSuccess, 'channel-test')
    expect(feedback.success).not.toHaveBeenCalledWith('fixture-private-success-response')
  } else if (outcome === '业务拒绝') expect(feedback.error).toHaveBeenCalledWith(zh.settings.testFailed, 'channel-test')
  else expect(feedback.error).toHaveBeenCalledWith(zh.error.serviceUnavailable, 'channel-test')
  expect(button.classes()).not.toContain('is-loading')
})

test.each([
  ['19021'], ['310000'], ['93000'], ['-1'],
  ['invalid', '通知渠道回执无效'],
  ['private', '通知渠道拒绝请求（错误码 93000）private-fixture', zh.settings.testFailed],
  ['unreadable', '通知渠道回执读取失败', 'Could not read the channel response.', 'en-US'],
  ['nested', '通知渠道拒绝请求（错误码 310000）', 'Channel rejected the request (code 310000).', 'en-US'],
  ['missing', undefined, zh.settings.testFailed]
])('通知渠道仅显示核对过的回执错误 %s', async (value, reason, expected, locale = 'zh-CN') => {
  const row = { id: 'item', revision: 'old', provider: 'mock', name: 'channel', status: 'enable', config: '{}', messageTemplate: 'sample' }
  const msg = reason ?? `通知渠道拒绝请求（错误码 ${value}）`
  request.defaults.adapter = async config => {
    if (config.url === '/notify/providers') return { config, data: { code: 0, list: [{ id: 'mock', name: 'Mock' }] } }
    if (config.url === '/notify/config/list') return { config, data: { code: 0, list: [row] } }
    if (config.url !== '/notify/config/test') throw new Error('Unexpected request')
    const reply = value === 'missing' ? {} : { code: 500, msg }
    return { config, data: value === '19021' ? reply : { code: 0, data: reply } }
  }
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(NotifyConfig, { global: { plugins: [ElementPlus, i18n] } })
  await flushPromises()
  await page.vm.handleTestNotify(page.vm.notifyConfigList[0])
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(expected ?? msg, 'channel-test')
  expect(feedback.success).not.toHaveBeenCalled()
})

function channelOperation(action, id) {
  if (action === '保存') return 'channel-save'
  return (action === '状态' ? 'channel-status-' : 'channel-delete-') + id
}

test.each([
  ['保存', '/notify/config/save', 'saveFailed'],
  ['状态', '/notify/config/save', 'statusUpdateFailed'],
  ['删除', '/notify/config/delete', 'deleteFailed']
])('通知%s处理业务和 HTTP 拒绝时只提示一次，不转发原始响应', async (action, path, key) => {
  const row = { id: 'item', revision: 'opaque:old', provider: 'mock', name: 'channel', status: 'disable', config: '{}', messageTemplate: 'sample' }
  const errorHandler = vi.fn()
  const sent = vi.fn()
  let outcome
  request.defaults.adapter = async config => {
    if (config.url === '/notify/providers') return { config, data: { code: 0, list: [{ id: 'mock', name: 'Mock' }] } }
    if (config.url === '/notify/config/list') return { config, data: { code: 0, list: [row] } }
    if (config.url !== path) throw new Error('Unexpected request')
    sent(JSON.parse(config.data))
    const data = { code: outcome === 'forbidden' ? 403 : 400, msg: 'fixture-private-response' }
    if (outcome === 'known') data.msg = '请重新输入凭据'
    if (outcome === 'extra') data.msg = '请重新输入凭据 fixture-private-response'
    if (outcome === 'http') throw Object.assign(new Error('fixture-private-error'), { config, response: { config, status: 503, data } })
    return { config, data: outcome === 'nested' ? { code: 0, msg: 'fixture-outer-error', data } : data }
  }
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(NotifyConfig, { global: {
    plugins: [ElementPlus, i18n], config: { errorHandler },
    stubs: { ElDrawer: { props: ['modelValue'], template: '<div v-if="modelValue"><slot/><slot name="footer"/></div>' } }
  } })
  await flushPromises()
  const vm = page.vm
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  if (action === '保存') {
    vm.showNotifyDrawer(vm.notifyConfigList[0])
    await flushPromises()
  }
  const log = vi.spyOn(console, 'error').mockImplementation(() => {})
  const scenarios = ['business', 'nested', 'http']
  if (action === '保存') scenarios.push('known', 'extra')
  scenarios.push('forbidden')
  for (outcome of scenarios) {
    vi.clearAllMocks()
    if (outcome === 'known') i18n.global.locale.value = 'en-US'
    const item = vm.notifyConfigList[0]
    if (action === '保存') await vm.handleNotifySubmit()
    else if (action === '状态') await vm.handleNotifyStatusChange(item, 'enable')
    else await vm.handleDeleteNotify(item)
    await flushPromises()
    expect(sent).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ id: row.id, revision: row.revision }))
    expect(errorHandler).not.toHaveBeenCalled()
    expect(log).not.toHaveBeenCalled()
    const resultFeedback = [feedback, feedback.error, feedback.success, feedback.warning].flatMap(fn => fn.mock.calls)
    if (outcome === 'forbidden') {
      expect(resultFeedback).toHaveLength(0)
      expect(page.findAll('.el-alert')).toHaveLength(1)
      expect(page.get('.el-alert').text()).toContain(i18n.global.t('error.forbidden'))
      expect(page.text()).not.toContain('fixture-private')
      expect(vm.notifyConfigList).toEqual([])
      expect(vm.notifyDrawerVisible).toBe(false)
      expect(vm.notifySubmitting).toBe(false)
      continue
    }
    expect(resultFeedback).toHaveLength(1)
    const operation = channelOperation(action, item.id)
    if (outcome === 'http') expect(feedback.error).toHaveBeenCalledWith(zh.error.serviceUnavailable, operation)
    else if (outcome === 'known') expect(feedback.error).toHaveBeenCalledWith('Re-enter the credentials.', operation)
    else if (outcome === 'extra') expect(feedback.error).toHaveBeenCalledWith(en.common.saveFailed, operation)
    else expect(feedback.error).toHaveBeenCalledWith(zh.common[key], operation)
    expect(vm.notifyConfigList).toHaveLength(1)
    expect(item.status).toBe('disable')
    expect(item.saving).toBe(false)
    expect(vm.notifySubmitting).toBe(false)
    if (action === '保存') expect(vm.notifyDrawerVisible).toBe(true)
  }
})

test.each([
  ['编辑', 'save', 'nested'], ['状态', 'save', 'http'], ['删除', 'delete', 'business'],
  ['详情测试', 'test', 'http'], ['抽屉测试', 'test', 'nested']
])('通知%s遇到 409 后停用旧版本，刷新后不沿用旧凭据或清除意图', async (action, endpoint, kind) => {
  const channel = { id: 'c', revision: 'old/opaque:1', provider: 'mock', name: 'channel', status: 'disable',
    config: '{}', configuredSecrets: ['secret'], messageTemplate: 'sample' }
  const other = { ...channel, id: 'other', name: 'other channel' }
  const writes = []
  const errorHandler = vi.fn()
  request.defaults.adapter = async config => {
    if (config.url === '/notify/providers') return { config, data: { code: 0, list: [{ id: 'mock', name: 'Mock' }] } }
    if (config.url === '/notify/config/list') return { config, data: { code: 0, list: [{ ...channel }, other] } }
    writes.push({ path: config.url, ...JSON.parse(config.data) })
    if (writes.at(-1).revision === 'new:2') return { config, data: { code: 0 } }
    const data = { code: 409, msg: 'fixture-private-response' }
    if (kind === 'http') throw Object.assign(new Error('fixture-private-error'), { config, response: { config, status: 409, data } })
    return { config, data: kind === 'nested' ? { code: 0, data } : data }
  }
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  page = mount(NotifyConfig, { global: {
    plugins: [ElementPlus, i18n], config: { errorHandler },
    stubs: { ElDrawer: { props: ['modelValue'], template: '<div v-if="modelValue"><slot/><slot name="footer"/></div>' } }
  } })
  await flushPromises()
  const vm = page.vm
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  const stale = vm.notifyConfigList[0]
  vm.selectNotifyConfig(stale)
  if (action === '编辑' || action === '抽屉测试') {
    vm.showNotifyDrawer(stale)
    await flushPromises()
    vm.notifyForm.configData.url = 'fixture-private-url'
    vm.setClearSecret('secret', true)
    if (action === '编辑') await vm.handleNotifySubmit()
    else await vm.handleTestNotifyForm()
  } else if (action === '删除') await vm.handleDeleteNotify(stale)
  else if (action === '状态') await vm.handleNotifyStatusChange(stale, 'enable')
  else await vm.handleTestNotify(stale)
  await flushPromises()
  expect(writes).toHaveLength(1)
  expect(writes[0]).toMatchObject({ path: '/notify/config/' + endpoint, id: 'c', revision: 'old/opaque:1' })
  expect(errorHandler).not.toHaveBeenCalled()
  expect(page.get('.notify-version').text()).toContain(zh.settings.notifyConflict)
  expect(page.text()).not.toContain('fixture-private')
  for (const message of [feedback, feedback.error, feedback.warning, feedback.success]) expect(message).not.toHaveBeenCalled()
  expect(vm.notifyDrawerVisible).toBe(false)
  expect(vm.notifyConfigList).toHaveLength(2)
  expect(page.findAll('.notify-detail-actions button').every(b => b.element.disabled)).toBe(true)
  vm.showNotifyDrawer(stale)
  await vm.handleNotifyStatusChange(stale, 'enable')
  await vm.handleDeleteNotify(stale)
  await vm.handleTestNotify(stale)
  await vm.handleTestNotifyForm()
  await vm.handleNotifySubmit()
  expect(writes).toHaveLength(1)
  expect(vm.notifyDrawerVisible).toBe(false)
  channel.revision = 'new:2'
  await page.get('.notify-version button').trigger('click')
  await flushPromises()
  expect(page.find('.notify-version').exists()).toBe(false)
  await vm.handleDeleteNotify(stale)
  expect(writes).toHaveLength(1)
  vm.showNotifyDrawer(vm.selectedNotify)
  expect(vm.notifyForm).toMatchObject({ revision: 'new:2', configData: {}, clearSecrets: [], configuredSecrets: ['secret'] })
  await flushPromises()
  vm.notifyForm.name = 'renamed'
  await vm.handleNotifySubmit()
  expect(writes).toHaveLength(2)
  expect(writes[1]).toMatchObject({ path: '/notify/config/save', revision: 'new:2', keepConfig: true, config: '{}', clearSecrets: [] })
  expect(feedback.success).toHaveBeenCalledOnce()
})

// 所有读取和写入都停在内存适配器。只改变回执顺序，不接入真实通知渠道。
async function openConcurrentChannels(locale = 'zh-CN') {
  const rows = ['first', 'other'].map(id => ({
    id, provider: id, name: id, revision: 'same:1', status: 'disable', config: '{}'
  }))
  const nextLists = []
  const nextWrites = []
  const writes = []
  request.defaults.adapter = async config => {
    if (config.url === '/notify/providers') {
      const list = ['first', 'other', 'new'].map(id => ({ id, name: id }))
      return { config, data: { code: 0, list } }
    }
    if (config.url === '/notify/config/list') {
      const current = rows.map(row => ({ ...row }))
      return { config, data: await (nextLists.shift() ?? { code: 0, list: current }) }
    }
    writes.push({ path: config.url, ...JSON.parse(config.data) })
    return { config, data: await (nextWrites.shift() ?? { code: 0 }) }
  }
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(NotifyConfig, { global: {
    plugins: [ElementPlus, i18n],
    stubs: { ElDrawer: { props: ['modelValue'], template: '<div v-if="modelValue"><slot/><slot name="footer"/></div>' } }
  } })
  await flushPromises()
  const vm = page.vm
  vi.spyOn(vm.access, 'confirm').mockResolvedValue(true)
  vm.selectNotifyConfig(vm.notifyConfigList[0])
  return { vm, rows, nextLists, nextWrites, writes }
}

const createdChannel = {
  id: 'created-id', revision: 'created:1', provider: 'new', name: 'Shared name', status: 'enable', config: '{}'
}
const creationReceipt = { code: 0, id: createdChannel.id, revision: createdChannel.revision }

async function openChannelCreation() {
  const state = await openConcurrentChannels()
  state.vm.showNotifyDrawer()
  Object.assign(state.vm.notifyForm, { provider: 'new', name: '  Shared name  ' })
  await flushPromises()
  return state
}

test('通知新建后按回执编号和版本选择渠道，不误选并发新增的首行', async () => {
  const { vm, rows, nextLists, nextWrites, writes } = await openChannelCreation()
  const peer = { ...rows[1], id: 'concurrent-id', name: createdChannel.name }
  nextWrites.push({ code: 0, data: creationReceipt })
  nextLists.push({ code: 0, list: [peer, createdChannel, rows[0]] })
  await vm.handleNotifySubmit()
  await flushPromises()
  expect(writes).toHaveLength(1)
  expect(writes[0]).toMatchObject({ path: '/notify/config/save', provider: 'new', name: createdChannel.name })
  expect(writes[0]).not.toHaveProperty('revision')
  expect(vm.selectedNotify).toMatchObject(createdChannel)
  expect(page.findAll('.notify-select').map(button => button.attributes('aria-pressed'))).toEqual(['false', 'true', 'false'])
  expect(feedback.success).toHaveBeenCalledOnce()
})

test.each([
  ['旧版成功', { code: 0 }, createdChannel],
  ['缺编号', { code: 0, revision: createdChannel.revision }, createdChannel],
  ['缺版本', { code: 0, id: createdChannel.id }, createdChannel],
  ['仅外层携带编号和版本', { ...creationReceipt, data: { code: 0 } }, createdChannel],
  ['编号变化', creationReceipt, { ...createdChannel, id: 'another-id' }],
  ['版本变化', creationReceipt, { ...createdChannel, revision: 'changed:2' }],
  ['名称变化', creationReceipt, { ...createdChannel, name: 'another' }],
  ['类型变化', creationReceipt, { ...createdChannel, provider: 'other' }]
])('通知新建回读%s时不猜测渠道，不显示旧详情或重复写入', async (_, receipt, row) => {
  const { vm, rows, nextLists, nextWrites, writes } = await openChannelCreation()
  nextWrites.push(receipt)
  nextLists.push({ code: 0, list: [row, rows[0]] })
  await vm.handleNotifySubmit()
  await flushPromises()
  expect(vm.notifyDrawerVisible).toBe(false)
  expect(vm.selectedNotifyId).toBe('')
  expect(vm.selectedNotify).toBeUndefined()
  expect(page.find('.notify-detail-actions').exists()).toBe(false)
  expect(writes).toHaveLength(1)
  expect(feedback.success).toHaveBeenCalledOnce()
})

test('通知新建回读不覆盖等待期间用户明确选择的其他渠道', async () => {
  const { vm, rows, nextLists, nextWrites, writes } = await openChannelCreation()
  const gate = Promise.withResolvers()
  nextWrites.push(creationReceipt)
  nextLists.push(gate.promise)
  const pending = vm.handleNotifySubmit()
  await flushPromises()
  expect(writes).toHaveLength(1)
  vm.selectNotifyConfig(vm.notifyConfigList[1])
  gate.resolve({ code: 0, list: [createdChannel, ...rows] })
  await pending
  expect(vm.selectedNotify.id).toBe('other')
})

test('通知渠道消失后重新出现同编号记录，未重选前不显示详情', async () => {
  const { vm, rows, nextLists, writes } = await openConcurrentChannels()
  nextLists.push({ code: 0, list: [rows[1]] })
  await vm.loadNotifyConfigList()
  expect(vm.selectedNotify).toBeUndefined()
  rows[0].revision = 'new:2'
  await vm.loadNotifyConfigList()
  await flushPromises()
  expect(vm.selectedNotifyId).toBe('')
  expect(page.find('.notify-detail-actions').exists()).toBe(false)
  expect(writes).toEqual([])
})

test('通知删除确认绑定原渠道，不能改指同名记录', async () => {
  const { vm, rows, writes } = await openConcurrentChannels()
  vm.access.confirm.mockRestore()
  rows[0].name = rows[1].name = 'Shared <b>label</b>'
  rows[0].id = 'original-id'
  rows[0].webUrl = 'https://fixture-private.invalid'
  rows[0].config = JSON.stringify({ secret: 'fixture-private-config' })
  await vm.loadNotifyConfigList()
  const [row, peer] = vm.notifyConfigList
  vm.selectNotifyConfig(row)
  const pending = vm.handleDeleteNotify(row)
  await flushPromises()
  const prompt = vm.access.prompt.value
  vm.notifyConfigList.pop()
  row.id = peer.id
  for (const locale of ['zh-CN', 'en-US']) {
    vm.$i18n.locale = locale
    await flushPromises()
    const dialog = document.querySelector('.admin-prompt')
    expect.soft(dialog.textContent).toContain(rows[0].name)
    expect.soft(dialog.textContent).toContain(rows[0].id)
    expect.soft(dialog.textContent).toContain(rows[0].provider)
    expect.soft(dialog.textContent).not.toContain(peer.id)
    expect.soft(dialog.textContent).not.toContain('fixture-private')
    expect(dialog.querySelector('b')).toBeNull()
  }
  prompt.finish(true)
  await pending
  expect(writes).toEqual([])
  expect(vm.busyVersions.size).toBe(0)
})

test.each(['revision', 'provider', 'name', 'status', '选择其他行', '重复编号'])(
  '通知删除确认期间 %s 变化时旧确认失效', async field => {
    const { vm, writes } = await openConcurrentChannels()
    const gate = Promise.withResolvers()
    vm.access.confirm.mockReturnValueOnce(gate.promise)
    const row = vm.selectedNotify
    const pending = vm.handleDeleteNotify(row)
    if (field === '选择其他行') vm.selectNotifyConfig(vm.notifyConfigList[1])
    else if (field === '重复编号') vm.notifyConfigList[1].id = row.id
    else row[field] = field === 'status' ? 'enable' : 'changed'
    gate.resolve(true)
    await pending
    expect(writes).toEqual([])
    expect(vm.busyVersions.size).toBe(0)
    expect(feedback.success).not.toHaveBeenCalled()
  })

test('通知列表编号重复时不开放删除确认', async () => {
  const { vm, writes } = await openConcurrentChannels()
  const row = vm.selectedNotify
  vm.notifyConfigList[1].id = row.id
  await vm.handleDeleteNotify(row)
  expect(vm.access.confirm).not.toHaveBeenCalled()
  expect(writes).toEqual([])
})

test('通知渠道编号重复或无效时禁用状态、编辑和测试，其他渠道仍可用', async () => {
  const { vm, rows, writes } = await openConcurrentChannels()
  const [first, other] = rows
  const warnings = vi.spyOn(console, 'warn').mockImplementation(() => {})
  rows.splice(0, 2, { ...first, id: 7 }, first, { ...first, revision: 'other:2' }, { ...first, id: ' ' }, other)
  await vm.loadNotifyConfigList()
  await flushPromises()
  expect.soft(page.findAll('.notify-item .el-switch input').map(input => input.element.disabled))
    .toEqual([true, true, true, true, false])
  expect.soft(warnings.mock.calls.some(([text]) => String(text).includes('Duplicate keys'))).toBe(false)
  for (const row of vm.notifyConfigList.slice(0, 4)) {
    expect.soft(vm.available(row)).toBe(false)
    vm.showNotifyDrawer(row)
    expect.soft(vm.notifyDrawerVisible).toBe(false)
    vm.closeEditor()
    await vm.handleTestNotify(row)
    await vm.handleNotifyStatusChange(row, 'enable')
  }
  expect(writes).toEqual([])
  vm.showNotifyDrawer(vm.notifyConfigList.at(-1))
  expect(vm.notifyForm.id).toBe('other')
})

test('通知编辑回读出现重复编号时清空草稿凭据和清除标记', async () => {
  const { vm, rows, writes } = await openConcurrentChannels()
  vm.showNotifyDrawer(vm.selectedNotify)
  await flushPromises()
  const draft = vm.notifyForm
  draft.configData.secret = 'synthetic-draft'
  vm.setClearSecret('token', true)
  rows.push({ ...rows[0], name: 'second channel', revision: 'other:2' })
  await vm.loadNotifyConfigList()
  expect(vm.notifyDrawerVisible).toBe(false)
  expect(vm.selectedNotify).toBeUndefined()
  expect(draft.configData).toEqual({})
  expect(draft.clearSecrets).toEqual([])
  await vm.handleNotifySubmit()
  expect(writes).toEqual([])
})

test('通知状态回执只标记提交时的渠道编号和名称', async () => {
  const { vm, rows, nextLists, nextWrites, writes } = await openConcurrentChannels()
  const gate = Promise.withResolvers()
  nextWrites.push(gate.promise)
  const row = vm.selectedNotify
  const pending = vm.handleNotifyStatusChange(row, 'enable')
  await flushPromises()
  expect(writes).toMatchObject([{ path: '/notify/config/save', id: 'first', name: 'first', revision: 'same:1' }])
  row.id = 'replacement-id'
  row.name = 'replacement name'
  nextLists.push({ code: 0, list: [
    { ...rows[0], status: 'enable', revision: 'updated:2' },
    { ...rows[1], id: row.id, name: row.name, status: 'enable' }
  ] })
  gate.resolve({ code: 0 })
  await pending
  expect(vm.actions.has('first')).toBe(true)
  expect(vm.actions.has('replacement-id')).toBe(false)
  expect(feedback.announce).toHaveBeenCalledExactlyOnceWith('first已保存')
  expect(vm.busyVersions.size).toBe(0)
})

test('通知状态回读编号重复时不显示成功标记', async () => {
  const { vm, rows, nextLists, writes } = await openConcurrentChannels()
  nextLists.push({ code: 0, list: [{ ...rows[0], status: 'enable' }, { ...rows[0], revision: 'other:2' }] })
  await vm.handleNotifyStatusChange(vm.selectedNotify, 'enable')
  expect(writes).toHaveLength(1)
  expect(vm.actions.has('first')).toBe(false)
  expect(feedback.announce).not.toHaveBeenCalled()
  expect(vm.busyVersions.size).toBe(0)
})

test.each(['状态', '详情测试'])('通知%s冲突只锁定提交时的渠道和版本', async action => {
  const { vm, nextWrites, writes } = await openConcurrentChannels()
  const gate = Promise.withResolvers()
  nextWrites.push(gate.promise)
  const row = vm.selectedNotify
  const pending = action === '状态' ? vm.handleNotifyStatusChange(row, 'enable') : vm.handleTestNotify(row)
  await flushPromises()
  row.id = 'replacement-id'
  row.revision = 'replacement-version'
  gate.resolve({ code: 409 })
  await pending
  await vm.loadNotifyConfigList()
  expect(writes).toHaveLength(1)
  expect(vm.available(vm.notifyConfigList[0])).toBe(false)
  expect(vm.notifyConfigList[0].conflict).toBe(true)
  expect(vm.available(vm.notifyConfigList[1])).toBe(true)
  expect(vm.busyVersions.size).toBe(0)
})

test.each([
  ['zh-CN', '无法读取此渠道的凭据'], ['en-US', 'The server cannot read this channel’s credentials']
])('通知凭据不可用时只能原样停用、删除或刷新，恢复后才能编辑 · %s', async (locale, notice) => {
  const { vm, rows, writes } = await openConcurrentChannels(locale)
  const original = { name: 'team', messageTemplate: 'sample', webUrl: 'https://example.invalid' }
  Object.assign(rows[0], original, { status: 'enable', credentialsUnavailable: true, configuredSecrets: [] })
  await vm.loadNotifyConfigList()
  const row = vm.selectedNotify
  expect(page.get('.notify-detail').text()).toContain(notice)
  const buttons = () => page.findAll('.notify-detail-actions button').map(button => button.element.disabled)
  const toggle = () => page.get('.notify-item .el-switch input')
  expect(buttons()).toEqual([true, true, false])
  expect(toggle().element.disabled).toBe(false)
  vm.showNotifyDrawer(row)
  expect(vm.notifyDrawerVisible).toBe(false)
  await vm.handleTestNotify(row)
  await vm.handleNotifyStatusChange(row, 'enable')
  await vm.handleNotifyStatusChange(row, 'unexpected')
  expect(writes).toHaveLength(0)
  rows[0].status = 'disable'
  rows[0].revision = 'disabled:2'
  await vm.handleNotifyStatusChange(row, 'disable')
  expect(writes).toEqual([{
    ...original, path: '/notify/config/save', id: 'first', revision: 'same:1', provider: 'first',
    status: 'disable', config: '{}', keepConfig: true
  }])
  expect(toggle().element.disabled).toBe(true)
  await vm.handleNotifyStatusChange(vm.selectedNotify, 'disable')
  await vm.handleNotifyStatusChange(vm.selectedNotify, 'enable')
  vm.showNotifyDrawer()
  Object.assign(vm.notifyForm, { name: 'duplicate', provider: 'first' })
  await flushPromises()
  expect(vm.canSubmit).toBe(false)
  await vm.handleNotifySubmit()
  await vm.handleTestNotifyForm()
  expect(writes).toHaveLength(1)
  vm.closeEditor()
  vm.showNotifyDrawer(vm.notifyConfigList[1])
  expect(vm.canSubmit).toBe(true)
  vm.closeEditor()
  delete rows[0].credentialsUnavailable
  await page.get('.notify-credentials button').trigger('click')
  await flushPromises()
  expect(page.find('.notify-credentials').exists()).toBe(false)
  expect(buttons()).toEqual([false, false, false])
  vm.showNotifyDrawer(vm.selectedNotify)
  expect(vm.canSubmit).toBe(true)
})

test.each([[null], ['false'], [0], [[]], [{}]])('通知凭据不可用标记类型异常时不保留配置或开放操作 · %#', async marker => {
  const { vm, rows, writes } = await openConcurrentChannels()
  Object.assign(rows[0], {
    credentialsUnavailable: marker, config: '{"channel":"private-fixture"}', configuredSecrets: ['private-fixture']
  })
  await vm.loadNotifyConfigList()
  expect(JSON.stringify(vm.selectedNotify)).not.toContain('private-fixture')
  expect(page.get('.notify-item .el-switch input').element.disabled).toBe(true)
  vm.showNotifyDrawer(vm.selectedNotify)
  expect(vm.notifyDrawerVisible).toBe(false)
  await vm.handleTestNotify(vm.selectedNotify)
  await vm.handleNotifyStatusChange(vm.selectedNotify, 'enable')
  expect(writes).toHaveLength(0)
})

test('通知凭据不可用时停用、删除仍须核验版本并防止重复提交', async () => {
  const { vm, rows, writes, nextWrites } = await openConcurrentChannels()
  Object.assign(rows[0], { credentialsUnavailable: true, revision: '', status: 'enable' })
  await vm.loadNotifyConfigList()
  await vm.handleNotifyStatusChange(vm.selectedNotify, 'disable')
  await vm.handleDeleteNotify(vm.selectedNotify)
  expect(vm.access.confirm).not.toHaveBeenCalled()
  expect(writes).toHaveLength(0)
  rows[0].revision = 'old'
  await vm.loadNotifyConfigList()
  nextWrites.push({ code: 0, data: { code: 409 } })
  await vm.handleNotifyStatusChange(vm.selectedNotify, 'disable')
  await vm.loadNotifyConfigList()
  await vm.handleDeleteNotify(vm.selectedNotify)
  expect(writes).toHaveLength(1)
  rows[0].revision = 'current'
  await vm.loadNotifyConfigList()
  const current = vm.selectedNotify
  rows.shift()
  await vm.handleDeleteNotify(current)
  expect(writes[1]).toEqual({ path: '/notify/config/delete', id: 'first', revision: 'current' })
  expect(vm.selectedNotify).toBeUndefined()
})

test('通知同版凭据不可用时立即销毁旧草稿，恢复后迟到的校验不能提交', async () => {
  const { vm, rows, writes } = await openConcurrentChannels()
  vm.showNotifyDrawer(vm.selectedNotify)
  const draft = vm.notifyForm
  draft.configData.secret = 'private-draft'
  draft.clearSecrets.push('token')
  await flushPromises()
  const validation = Promise.withResolvers()
  vi.spyOn(vm.notifyFormRef, 'validate').mockReturnValue(validation.promise)
  const pending = vm.handleNotifySubmit()
  rows[0].credentialsUnavailable = true
  await vm.loadNotifyConfigList()
  expect(vm.notifyDrawerVisible).toBe(false)
  expect(draft.configData).toEqual({})
  expect(draft.clearSecrets).toEqual([])
  await vm.handleNotifySubmit()
  await vm.handleTestNotifyForm()
  rows[0].credentialsUnavailable = false
  await vm.loadNotifyConfigList()
  vm.showNotifyDrawer(vm.selectedNotify)
  await flushPromises()
  expect(vm.canSubmit).toBe(true)
  expect(vm.notifyForm.configData).toEqual({})
  expect(vm.notifyForm.clearSecrets).toEqual([])
  validation.resolve(true)
  await pending
  expect(writes).toHaveLength(0)
})

test.each(['编辑', '新建'])('通知%s时先收到凭据不可用的列表，不等字段定义返回就清除草稿', async action => {
  const { vm, rows, writes } = await openConcurrentChannels()
  vm.showNotifyDrawer(action === '编辑' ? vm.selectedNotify : null)
  const draft = vm.notifyForm
  draft.provider = 'first'
  draft.configData.secret = 'private-draft'
  rows[0].credentialsUnavailable = true
  const definitions = Promise.withResolvers()
  const fallback = request.defaults.adapter
  request.defaults.adapter = async config => config.url === '/notify/providers'
    ? { config, data: await definitions.promise } : fallback(config)
  const reload = vm.reload()
  await flushPromises()
  expect.soft(vm.notifyDrawerVisible).toBe(false)
  expect.soft(draft.configData).toEqual({})
  definitions.resolve({ code: 0, list: [{ id: 'first', name: 'First' }] })
  await reload
  await vm.handleNotifySubmit()
  expect(writes).toHaveLength(0)
})

test('通知旧列表或其他渠道的凭据不可用不影响当前可编辑草稿', async () => {
  const { vm, rows, nextLists, writes } = await openConcurrentChannels()
  vm.showNotifyDrawer(vm.selectedNotify)
  const draft = vm.notifyForm
  draft.configData.secret = 'private-draft'
  const old = Promise.withResolvers()
  nextLists.push(old.promise)
  const pending = vm.loadNotifyConfigList()
  await flushPromises()
  rows[1].credentialsUnavailable = true
  await vm.loadNotifyConfigList()
  old.resolve({ code: 0, list: [{ ...rows[0], credentialsUnavailable: true }] })
  await pending
  expect(vm.canSubmit).toBe(true)
  expect(vm.notifyForm).toBe(draft)
  expect(draft.configData.secret).toBe('private-draft')
  expect(writes).toHaveLength(0)
})

const storageRefusal = { code: 503, reason: 'CREDENTIAL_STORAGE_UNAVAILABLE', msg: 'private-response' }
const refused = { code: 0, msg: 'success', data: storageRefusal }

test.each([
  ['zh-CN', '未保存', '未发送测试通知'], ['en-US', 'Changes were not saved', 'No test notification was sent']
])('通知凭据存储拒绝只显示本地提示，保留草稿且不自动重试 · %s', async (locale, save, send) => {
  const { vm, nextWrites, writes } = await openConcurrentChannels(locale)
  const row = vm.selectedNotify
  const log = vi.spyOn(console, 'error').mockImplementation(() => {})
  const expectRefusal = (operation, expected) => {
    expect(feedback.error).toHaveBeenCalledExactlyOnceWith(expect.stringContaining(expected), operation)
    expect(feedback.error.mock.calls[0][0]).not.toContain('private-')
    expect(feedback.success).not.toHaveBeenCalled()
    expect(page.text()).not.toContain('private-')
    expect(log).not.toHaveBeenCalled()
    feedback.error.mockClear()
  }
  nextWrites.push(refused, refused, refused, refused)
  await vm.handleNotifyStatusChange(row, 'enable')
  expectRefusal('channel-status-first', save)
  expect(row.status).toBe('disable')
  await vm.handleTestNotify(row)
  expectRefusal('channel-test', send)
  vm.showNotifyDrawer(row)
  vm.notifyForm.configData.secret = 'private-input'
  await flushPromises()
  await vm.handleTestNotifyForm()
  expectRefusal('channel-test', send)
  await vm.handleNotifySubmit()
  expectRefusal('channel-save', save)
  expect(vm.notifyForm.configData.secret).toBe('private-input')
  expect(vm.canSubmit).toBe(true)
  expect(writes).toHaveLength(4)
  await vm.handleNotifySubmit()
  expect(writes).toHaveLength(5)
  expect(vm.notifyDrawerVisible).toBe(false)
  expect(feedback.success).toHaveBeenCalledOnce()
})

test('通知凭据存储拒绝不匹配异常回执、删除或普通 HTTP 故障', async () => {
  const { vm, writes, nextWrites } = await openConcurrentChannels()
  nextWrites.push(refused)
  await vm.handleDeleteNotify(vm.selectedNotify)
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.common.deleteFailed, 'channel-delete-first')
  vm.showNotifyDrawer(vm.selectedNotify)
  await flushPromises()
  const malformed = [
    storageRefusal, { ...refused, code: '0' }, { ...refused, revision: 'other' },
    ...[{ reason: 'UNKNOWN' }, { code: '503' }, { code: 500 }, { msg: {} }, { revision: '' }, { data: {} }]
      .map(patch => ({ ...refused, data: { ...storageRefusal, ...patch } }))
  ]
  for (const response of malformed) {
    feedback.error.mockClear()
    nextWrites.push(response)
    await vm.handleNotifySubmit()
    expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.common.saveFailed, 'channel-save')
  }
  feedback.error.mockClear()
  const fallback = request.defaults.adapter
  request.defaults.adapter = async config => {
    if (config.url !== '/notify/config/save') return fallback(config)
    throw Object.assign(new Error('private-error'), { config, response: { config, status: 503, data: refused } })
  }
  await vm.handleNotifySubmit()
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.error.serviceUnavailable, 'channel-save')
  expect(writes).toHaveLength(1 + malformed.length)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(vm.canSubmit).toBe(true)
})

test.each(['新建', '调整字段'])('通知%s后保存的标题跟随任务终态', async action => {
  const { vm, writes } = await openConcurrentChannels()
  vm.showNotifyDrawer(action === '新建' ? undefined : vm.notifyConfigList[0])
  if (action === '新建') {
    vm.notifyForm.name = '新的本地渠道'
    vm.notifyForm.provider = 'new'
  }
  vm.notifyForm.fields.status = false
  await flushPromises()
  await vm.handleNotifySubmit()
  await flushPromises()
  expect(writes).toHaveLength(1)
  const { messageTemplate } = writes[0]
  expect(messageTemplate.split('\n')[0]).toBe('{{statusEmoji}} {{statusTitle}}')
  expect(messageTemplate).not.toContain('{{status}}')
  expect(messageTemplate).toContain('{{taskName}}')
})

test.each(['保存', '状态', '删除'])('通知%s不能把空的内层回执当成成功', async action => {
  const { vm, nextWrites, writes } = await openConcurrentChannels()
  const item = vm.notifyConfigList[0]
  if (action === '保存') {
    vm.showNotifyDrawer(item)
    await flushPromises()
    vm.notifyForm.name = '尚未确认'
  }
  for (const data of [{}, null, [], 'private-result']) {
    vi.clearAllMocks()
    nextWrites.push({ code: 0, data, msg: 'private-reply' })
    const before = writes.length
    if (action === '保存') await vm.handleNotifySubmit()
    else if (action === '状态') await vm.handleNotifyStatusChange(item, 'enable')
    else await vm.handleDeleteNotify(item)
    await flushPromises()
    expect(writes).toHaveLength(before + 1)
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.error).toHaveBeenCalledExactlyOnceWith('未收到有效的渠道操作回执，请刷新后核对。', channelOperation(action, item.id))
    expect(vm.notifyConfigList[0].status).toBe('disable')
    expect(vm.notifyConfigList).toHaveLength(2)
    if (action === '保存') {
      expect(vm.notifyDrawerVisible).toBe(true)
      expect(vm.notifyForm.name).toBe('尚未确认')
    }
  }
})

test.each(['状态', '删除', '详情测试'])('通知%s在途时重读同版本不能重复提交或提前解锁', async action => {
  const { vm, nextWrites, writes } = await openConcurrentChannels()
  const pending = Promise.withResolvers()
  nextWrites.push(pending.promise)
  const first = vm.selectedNotify
  const request = action === '状态' ? vm.handleNotifyStatusChange(first, 'enable')
    : action === '删除' ? vm.handleDeleteNotify(first) : vm.handleTestNotify(first)
  await flushPromises()
  expect(writes).toHaveLength(1)
  await vm.reload()
  expect(vm.available(vm.notifyConfigList[1])).toBe(true)
  expect(page.findAll('.notify-detail-actions button').every(button => button.element.disabled)).toBe(true)
  await vm.handleTestNotify(vm.selectedNotify)
  await vm.handleNotifyStatusChange(vm.selectedNotify, 'enable')
  await vm.handleDeleteNotify(vm.selectedNotify)
  expect(writes).toHaveLength(1)
  pending.resolve({ code: 400 })
  await request
  expect(vm.available(vm.selectedNotify)).toBe(true)
  expect(vm.selectedNotify).toMatchObject({ saving: false, testing: false })
})

test.each(['冲突前发出的迟到回读', '冲突后的手动刷新'])('通知%s不能解除同版本冲突，其他渠道仍可用', async order => {
  const { vm, rows, nextLists, nextWrites, writes } = await openConcurrentChannels()
  const write = Promise.withResolvers()
  const list = Promise.withResolvers()
  nextWrites.push(write.promise)
  const update = vm.handleNotifyStatusChange(vm.selectedNotify, 'enable')
  await flushPromises()
  nextLists.push(list.promise)
  let read
  if (order === '冲突前发出的迟到回读') read = vm.loadNotifyConfigList()
  write.resolve({ code: 409 })
  await update
  if (!read) read = vm.loadNotifyConfigList()
  list.resolve({ code: 0, list: rows })
  await read
  expect(page.get('.notify-version').text()).toContain(zh.settings.notifyConflict)
  expect(vm.available(vm.selectedNotify)).toBe(false)
  await vm.handleDeleteNotify(vm.selectedNotify)
  expect(writes).toHaveLength(1)
  await vm.handleTestNotify(vm.notifyConfigList[1])
  expect(writes[1]).toMatchObject({ id: 'other', revision: 'same:1' })
  nextLists.push({ code: 500 })
  await vm.loadNotifyConfigList()
  await vm.loadNotifyConfigList()
  expect(vm.available(vm.notifyConfigList[0])).toBe(false)
  rows[0].revision = 'new:2'
  await vm.loadNotifyConfigList()
  expect(vm.available(vm.notifyConfigList[0])).toBe(true)
  expect(page.find('.notify-version').exists()).toBe(false)
})

test('选择已存在的通知类型会提前提示，切回新类型或编辑不误报', async () => {
  const { vm, writes } = await openConcurrentChannels()
  vm.showNotifyDrawer()
  vm.notifyForm.provider = 'first'
  vm.handleProviderChange()
  await flushPromises()
  expect(page.text()).toContain('该类型的通知渠道已存在')
  vm.notifyForm.provider = 'new'
  vm.handleProviderChange()
  await flushPromises()
  expect(page.text()).not.toContain('该类型的通知渠道已存在')
  vm.closeEditor()
  vm.showNotifyDrawer(vm.notifyConfigList[0])
  await flushPromises()
  expect(page.text()).not.toContain('该类型的通知渠道已存在')
  expect(writes).toHaveLength(0)
})

test('新建通知冲突不被冲突前已发出的列表请求解除', async () => {
  const { vm, rows, nextLists, nextWrites } = await openConcurrentChannels()
  vm.showNotifyDrawer()
  await flushPromises()
  Object.assign(vm.notifyForm, { provider: 'new', name: 'new' })
  const write = Promise.withResolvers()
  nextWrites.push(write.promise)
  const submit = vm.handleNotifySubmit()
  await flushPromises()
  const list = Promise.withResolvers()
  nextLists.push(list.promise)
  const read = vm.loadNotifyConfigList()
  write.resolve({ code: 409 })
  await submit
  expect(page.get('.notify-version').text()).toContain('该类型的通知渠道已存在')
  expect(feedback.success).not.toHaveBeenCalled()
  list.resolve({ code: 0, list: rows })
  await read
  vm.showNotifyDrawer()
  expect(vm.notifyDrawerVisible).toBe(false)
  expect(vm.available(vm.notifyConfigList[1])).toBe(true)
  await vm.loadNotifyConfigList()
  vm.showNotifyDrawer()
  expect(vm.notifyDrawerVisible).toBe(true)
})

test('新建不可覆盖缺版本的同类渠道，其他渠道仍可操作或新建', async () => {
  const { vm, rows, writes } = await openConcurrentChannels()
  delete rows[0].revision
  await vm.loadNotifyConfigList()
  expect(vm.available(vm.notifyConfigList[1])).toBe(true)
  vm.showNotifyDrawer()
  await flushPromises()
  Object.assign(vm.notifyForm, { provider: 'first', name: 'duplicate' })
  await vm.handleTestNotifyForm()
  await vm.handleNotifySubmit()
  expect(writes).toHaveLength(0)
  expect(vm.canSubmit).toBe(false)
  Object.assign(vm.notifyForm, { provider: 'new', name: 'new' })
  expect(vm.canSubmit).toBe(true)
  await vm.handleNotifySubmit()
  expect(writes).toHaveLength(1)
  expect(writes[0]).toMatchObject({ path: '/notify/config/save', provider: 'new' })
  expect(writes[0]).not.toHaveProperty('revision')
})

test('通知渠道列表只保留普通字段，切换状态不回送配置或旧凭据', async () => {
  const { vm, rows, writes } = await openConcurrentChannels()
  rows[0].config = JSON.stringify({ channel: 'sample', secret: 'synthetic-secret', headers: 'synthetic-header' })
  rows[0].configuredSecrets = ['token']
  await vm.loadNotifyConfigList()
  const row = vm.notifyConfigList[0]
  expect(JSON.parse(row.config)).toEqual({ channel: 'sample' })
  expect(row.configuredSecrets.sort()).toEqual(['headers', 'secret', 'token'])
  await vm.handleNotifyStatusChange(row, 'enable')
  expect(writes).toHaveLength(1)
  expect(writes[0]).toMatchObject({ keepConfig: true, config: '{}', revision: row.revision })
  vm.showNotifyDrawer(vm.notifyConfigList[0])
  expect(vm.notifyForm.configData).toEqual({ channel: 'sample' })
  expect(vm.notifyForm.configuredSecrets.sort()).toEqual(['headers', 'secret', 'token'])
})

test.each(['malformed', '[]', 'null'])('通知渠道收到无法安全解析的配置时不保留畸形原文或启用编辑 %#', async input => {
  const { vm, rows, writes } = await openConcurrentChannels()
  rows[0].config = input
  await vm.loadNotifyConfigList()
  const row = vm.notifyConfigList[0]
  expect(row.config).toBeUndefined()
  vm.showNotifyDrawer(row)
  await flushPromises()
  expect(vm.notifyDrawerVisible).toBe(false)
  expect(feedback.error).toHaveBeenCalledWith(zh.common.loadFailed)
  await vm.handleNotifySubmit()
  expect(writes).toHaveLength(0)
})

const customProviders = ['first', 'other', 'new'].map(id => ({
  id, name: id, configFields: [
    { name: 'customPin', type: 'password', label: 'Pin', placeholder: 'Custom PIN' },
    { name: 'privateKey', type: 'text', label: 'Key', placeholder: 'Private key' },
    { name: 'channel', type: 'text', label: 'Channel', placeholder: 'Channel' }
  ]
}))

test.each(['列表先到', '提供方先到'])('通知%s时自定义凭据不进入列表、编辑基线或后续回送', async order => {
  const { vm, rows, nextLists, writes } = await openConcurrentChannels()
  rows[0].config = JSON.stringify({ channel: 'sample', customPin: 'synthetic-pin', privateKey: 'synthetic-key', unknown: 'synthetic-extra' })
  rows[0].configuredSecrets = ['privateKey', 'unknown']
  const gate = Promise.withResolvers()
  const original = request.defaults.adapter
  request.defaults.adapter = async config => {
    if (config.url !== '/notify/providers') return original(config)
    if (order === '列表先到') await gate.promise
    return { config, data: { code: 0, list: customProviders } }
  }
  if (order === '提供方先到') nextLists.push(gate.promise)
  const reading = vm.reload()
  await flushPromises()
  expect.soft(JSON.stringify(vm.notifyConfigList).includes('synthetic-')).toBe(false)
  gate.resolve({ code: 0, list: rows })
  await reading
  const row = vm.notifyConfigList[0]
  expect.soft(JSON.stringify(row).includes('synthetic-')).toBe(false)
  expect.soft([...row.configuredSecrets].sort()).toEqual(['customPin', 'privateKey', 'unknown'])
  vm.showNotifyDrawer(row)
  await flushPromises()
  expect.soft(JSON.stringify(vm.notifyForm).includes('synthetic-')).toBe(false)
  expect.soft(page.findAll('input[type="password"]')).toHaveLength(2)
  vm.notifyForm.name = 'renamed'
  await vm.handleNotifySubmit()
  expect(writes).toHaveLength(1)
  expect(writes[0].keepConfig).toBe(true)
  expect(Object.keys(JSON.parse(writes[0].config))).toEqual(['channel'])
  expect(JSON.parse(writes[0].config).channel).toBe('sample')
})

test.each(['清除再撤销', '切换渠道'])('通知凭据%s后输入框恢复遮蔽', async change => {
  const { vm, rows, writes } = await openConcurrentChannels()
  rows[0].configuredSecrets = ['customPin']
  const original = request.defaults.adapter
  request.defaults.adapter = async config => config.url === '/notify/providers'
    ? { config, data: { code: 0, list: customProviders } } : original(config)
  await vm.reload()
  if (change === '切换渠道') {
    vm.showNotifyDrawer()
    vm.notifyForm.provider = 'first'
    vm.handleProviderChange()
  } else vm.showNotifyDrawer(vm.notifyConfigList[0])
  await flushPromises()
  const input = () => page.get('input[autocomplete="new-password"]')
  await input().setValue('synthetic-replacement')
  await page.get('.el-input__password').trigger('click')
  expect(input().attributes('type')).toBe('text')
  if (change === '切换渠道') {
    vm.notifyForm.provider = 'new'
    vm.handleProviderChange()
  } else {
    vm.setClearSecret('customPin', true)
    await flushPromises()
    expect(input().element.disabled).toBe(true)
    vm.setClearSecret('customPin', false)
  }
  await flushPromises()
  expect(input().element.value).toBe('')
  expect(input().attributes('type')).toBe('password')
  expect(writes).toHaveLength(0)
})

test.each(['改名', '凭据修改后还原', '勾选清除', '重复确认'])('通知保存校验等待时%s，旧校验不能提交未核验输入', async change => {
  const { vm, rows, writes } = await openConcurrentChannels()
  rows[0].configuredSecrets = ['secret']
  await vm.loadNotifyConfigList()
  vm.showNotifyDrawer(vm.notifyConfigList[0])
  await flushPromises()
  const gate = Promise.withResolvers()
  const validate = vi.spyOn(vm.notifyFormRef, 'validate').mockReturnValue(gate.promise)
  const first = vm.handleNotifySubmit()
  if (change === '改名') vm.notifyForm.name = 'changed'
  if (change === '凭据修改后还原') {
    vm.notifyForm.configData.secret = 'synthetic-input'
    delete vm.notifyForm.configData.secret
  }
  if (change === '勾选清除') vm.setClearSecret('secret', true)
  const second = change === '重复确认' ? vm.handleNotifySubmit() : null
  gate.resolve(true)
  await Promise.all([first, second])
  expect(validate).toHaveBeenCalledTimes(1)
  if (change !== '重复确认') {
    expect(writes).toHaveLength(0)
    validate.mockRestore()
    await vm.handleNotifySubmit()
  }
  expect(writes).toHaveLength(1)
  expect(writes[0].clearSecrets).toEqual(change === '勾选清除' ? ['secret'] : [])
})

test('通知保存期间禁用表单，失败后原草稿可重新编辑', async () => {
  const { vm, nextWrites, writes } = await openConcurrentChannels()
  vm.showNotifyDrawer(vm.notifyConfigList[0])
  await flushPromises()
  const gate = Promise.withResolvers()
  nextWrites.push(gate.promise)
  const saving = vm.handleNotifySubmit()
  await flushPromises()
  const input = page.get('input[placeholder="' + zh.settings.enterConfigName + '"]')
  expect.soft(input.element.disabled).toBe(true)
  gate.resolve({ code: 400 })
  await saving
  await flushPromises()
  expect(input.element.disabled).toBe(false)
  expect(vm.notifyDrawerVisible).toBe(true)
  expect(writes).toHaveLength(1)
})

async function openCustomDraft(create = false) {
  const state = await openConcurrentChannels()
  const { vm, rows } = state
  const providers = structuredClone(customProviders)
  const original = request.defaults.adapter
  rows[0].configuredSecrets = ['privateKey']
  request.defaults.adapter = async config => config.url === '/notify/providers'
    ? { config, data: { code: 0, list: structuredClone(providers) } } : original(config)
  await vm.reload()
  vm.showNotifyDrawer(create ? null : vm.selectedNotify)
  if (create) {
    Object.assign(vm.notifyForm, { name: 'draft', provider: 'first' })
    vm.handleProviderChange()
  } else vm.setClearSecret('privateKey', true)
  await flushPromises()
  await page.get('input[placeholder="Custom PIN"]').setValue('synthetic-pin')
  return { ...state, providers, draft: vm.notifyForm }
}

test.each([
  ['编辑', '改为明文'], ['新建', '移除字段'], ['新建', '移除提供方'], ['编辑', '修改必填规则']
])('通知%s时提供方%s，不等渠道回读即清理草稿和旧校验', async (action, change) => {
  const { vm, rows, providers, draft, nextLists, writes } = await openCustomDraft(action === '新建')
  const validation = Promise.withResolvers()
  vi.spyOn(vm.notifyFormRef, 'validate').mockReturnValue(validation.promise)
  const saving = vm.handleNotifySubmit()
  const fields = providers[0].configFields
  if (change === '改为明文') fields[0].type = 'text'
  if (change === '移除字段') fields.shift()
  if (change === '移除提供方') providers.shift()
  if (change === '修改必填规则') fields[0].required = true
  const gate = Promise.withResolvers()
  nextLists.push(gate.promise)
  const reading = vm.reload()
  await flushPromises()
  expect.soft(page.findAll('input[type="text"]').some(input => input.element.value === 'synthetic-pin')).toBe(false)
  expect.soft(vm.notifyDrawerVisible).toBe(false)
  expect.soft(draft.configData).toEqual({})
  expect.soft(draft.clearSecrets).toEqual([])
  gate.resolve({ code: 0, list: rows })
  await reading
  validation.resolve(true)
  await saving
  await vm.handleTestNotifyForm()
  await vm.handleNotifySubmit()
  expect(writes).toHaveLength(0)
  expect(feedback.warning).toHaveBeenCalledExactlyOnceWith(zh.settings.notifyConflict)
})

test.each(['提供方', '凭据标记', '配置损坏'])('通知同版本回读发生%s变化时旧草稿不能再提交', async change => {
  const { vm, rows, draft, writes } = await openCustomDraft()
  if (change === '提供方') rows[0].provider = 'other'
  if (change === '凭据标记') rows[0].configuredSecrets = ['channel']
  if (change === '配置损坏') rows[0].config = 'null'
  await vm.loadNotifyConfigList()
  expect.soft(vm.notifyDrawerVisible).toBe(false)
  expect.soft(draft.configData).toEqual({})
  expect.soft(draft.clearSecrets).toEqual([])
  await vm.handleTestNotifyForm()
  await vm.handleNotifySubmit()
  expect(writes).toHaveLength(0)
})

test('通知仅调整标签、字段顺序或其他提供方时保持同一草稿', async () => {
  const { vm, draft, providers, writes } = await openCustomDraft()
  providers[0].configFields[0].label = 'PIN code'
  providers[0].configFields.reverse()
  providers[1].configFields = []
  providers.reverse()
  await vm.reload()
  await flushPromises()
  expect(vm.notifyForm).toBe(draft)
  expect(draft.clearSecrets).toEqual(['privateKey'])
  expect(page.get('input[placeholder="Custom PIN"]').attributes('type')).toBe('password')
  expect(page.get('input[placeholder="Custom PIN"]').element.value).toBe('synthetic-pin')
  expect(feedback.warning).not.toHaveBeenCalled()
  expect(writes).toHaveLength(0)
})

test('通知提供方读取失败后重试不恢复旧输入，不把旧版密码作为普通配置', async () => {
  const { vm, draft, rows, providers, writes } = await openCustomDraft()
  const original = request.defaults.adapter
  request.defaults.adapter = async config => config.url === '/notify/providers'
    ? { config, data: { code: 503 } } : original(config)
  await vm.reload()
  expect.soft(vm.notifyDrawerVisible).toBe(false)
  expect.soft(draft.configData).toEqual({})
  providers[0].configFields[0].type = 'text'
  rows[0].config = JSON.stringify({ customPin: 'synthetic-legacy' })
  request.defaults.adapter = original
  await vm.reload()
  expect.soft(JSON.stringify(vm.selectedNotify).includes('synthetic-')).toBe(false)
  vm.showNotifyDrawer(vm.selectedNotify)
  await flushPromises()
  expect(JSON.stringify(vm.notifyForm).includes('synthetic-')).toBe(false)
  expect(writes).toHaveLength(0)
})

test('通知缺少提供方定义时剔除旧配置并禁用此渠道编辑，其他渠道正常', async () => {
  const { vm, providers, rows, writes } = await openCustomDraft()
  providers.shift()
  rows[0].config = JSON.stringify({ customPin: 'synthetic-legacy' })
  await vm.reload()
  expect.soft(vm.selectedNotify.config).toBeUndefined()
  expect.soft(page.get('.notify-detail-actions button').element.disabled).toBe(true)
  vm.showNotifyDrawer(vm.selectedNotify)
  expect.soft(vm.notifyDrawerVisible).toBe(false)
  vm.showNotifyDrawer(vm.notifyConfigList[1])
  expect(vm.notifyForm.provider).toBe('other')
  expect(writes).toHaveLength(0)
})

test.each([0, 400, 403, 409, 503])('通知测试中禁用表单，关闭后只处理撤权和冲突，回执 %i', async code => {
  const { vm, nextWrites, writes } = await openCustomDraft()
  const gate = Promise.withResolvers()
  nextWrites.push(gate.promise)
  const pending = vm.handleTestNotifyForm()
  await flushPromises()
  expect.soft(page.get('input[placeholder="Custom PIN"]').element.disabled).toBe(true)
  expect.soft(page.get('input[placeholder="' + zh.settings.enterConfigName + '"]').element.disabled).toBe(true)
  vm.closeEditor()
  if (code === 503) gate.reject(Object.assign(new Error('fixture'), { response: { status: code } }))
  else gate.resolve({ code })
  await pending
  await flushPromises()
  expect(writes).toHaveLength(1)
  expect(vm.notifyTesting).toBe(false)
  expect(vm.denied).toBe(code === 403)
  if (code === 409) expect(vm.selectedNotify.conflict).toBe(true)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
})

test('通知同一渠道失去凭据标记后，旧值不能进入基线或随改名回送', async () => {
  const { vm, rows, writes } = await openCustomDraft()
  vm.closeEditor()
  rows[0].configuredSecrets = []
  rows[0].config = JSON.stringify({ channel: 'ok', privateKey: 'synthetic-legacy' })
  await vm.loadNotifyConfigList()
  expect.soft(JSON.parse(vm.selectedNotify.config)).toEqual({ channel: 'ok' })
  vm.showNotifyDrawer(vm.selectedNotify)
  await flushPromises()
  expect.soft(JSON.stringify(vm.notifyForm).includes('synthetic-')).toBe(false)
  vm.notifyForm.name = 'renamed'
  await vm.handleNotifySubmit()
  expect(writes[0]).toMatchObject({ keepConfig: true, config: '{"channel":"ok"}' })
})

test.each(['保存', '测试'])('通知新建%s期间渠道选择和凭据均锁定，失败后恢复', async action => {
  const { vm, nextWrites, writes } = await openCustomDraft(true)
  const gate = Promise.withResolvers()
  nextWrites.push(gate.promise)
  const pending = action === '测试' ? vm.handleTestNotifyForm() : vm.handleNotifySubmit()
  await flushPromises()
  const input = page.get('input[placeholder="Custom PIN"]')
  const selector = page.get('.el-select__wrapper')
  expect.soft(input.element.disabled).toBe(true)
  expect.soft(selector.classes()).toContain('is-disabled')
  gate.resolve({ code: 400 })
  await pending
  await flushPromises()
  expect(input.element.disabled).toBe(false)
  expect(selector.classes()).not.toContain('is-disabled')
  expect(input.element.value).toBe('synthetic-pin')
  expect(writes).toHaveLength(1)
})
