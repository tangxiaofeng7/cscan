import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import { createRequire } from 'node:module'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import NotifyConfig from '@/views/settings/NotifyConfig.vue'
import HighRiskFilter from '@/views/HighRiskFilter.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
// The Node entry point supplies the real async-validator constructor in Vitest.
const ElementPlus = createRequire(import.meta.url)('element-plus')
const user = reactive({
  isAdmin: true, library: true, assets: false, loginRevision: 0,
  canAccess: path => path === '/settings-notify' || (path === '/fingerprint' && user.library) ||
    (path === '/asset-management/space-search' && user.assets)
})
const libraryPath = '/fingerprint/list'
const getFilter = '/notify/highrisk/config/get'
const saveFilter = '/notify/highrisk/config/save'
const assetNames = '/asset/fingerprints/list'
const assetPorts = '/asset/ports/stats'
const providers = [
  ...[['webhook', 'url'], ['dingtalk', 'webhookUrl']].map(([id, name]) => ({
    id, name: id, configFields: [{ name, label: 'Webhook URL', type: 'text', required: true }]
  })),
  { id: 'smtp', name: 'SMTP', configFields: [{ name: 'useTLS', label: 'TLS', type: 'switch' }] }
]
let page, rows, library, config, suggestions
const calls = path => request.post.mock.calls.filter(([url]) => path === url).map(([, data]) => data)
beforeEach(() => {
  Object.assign(user, { isAdmin: true, library: true, assets: false, loginRevision: 0 })
  suggestions = {
    [assetNames]: () => ({ code: 0, list: ['Known', { name: 'Known' }] }),
    [assetPorts]: () => ({ code: 0, data: { code: 0, list: [{ port: 1234, count: 1, service: 'sample' }] } })
  }
  rows = []
  library = () => ({ list: [] })
  config = {
    enabled: true, newAssetNotify: false, fixedNotify: false,
    highRiskFingerprints: ['Custom'], highRiskPorts: [], highRiskPocSeverities: []
  }
  request.post.mockReset().mockImplementation(async (path, data) => {
    if (path === '/notify/providers') return { code: 0, list: providers }
    if (path === '/notify/config/list') return { code: 0, list: rows }
    if (path === getFilter) return { code: 0, config }
    if (path === libraryPath) return { code: 0, data: await library(data) }
    if (Object.hasOwn(suggestions, path)) return suggestions[path]()
    if (path === saveFilter) config = data
    return { code: 0 }
  })
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
})

afterEach(() => {
  page?.unmount()
  vi.restoreAllMocks()
})

async function open(component) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(component, { global: {
    plugins: [ElementPlus, i18n],
    stubs: { ElDrawer: { props: ['modelValue'], template: '<div v-if="modelValue"><slot/><slot name="footer"/></div>' } }
  } })
  await flushPromises()
  return page.vm
}

async function draft(provider = 'webhook') {
  const vm = await open(NotifyConfig)
  vm.showNotifyDrawer(vm.notifyConfigList[0])
  if (!rows.length) {
    vm.notifyForm.provider = provider
    vm.notifyForm.name = '  Team A  '
  }
  await flushPromises()
  return vm
}

test.each([
  ['空白名称', 'webhook', 'https://example.invalid/hook'],
  ['缺少协议', 'webhook', 'example.invalid/hook'],
  ['错误协议', 'webhook', 'ftp://example.invalid/x'],
  ['普通文字', 'webhook', '不是地址'],
  ['缺少主机', 'dingtalk', 'https:///path'],
  ['含空格', 'dingtalk', 'https://example.invalid/a b'],
  ['错误端口', 'webhook', 'http://example.invalid:99999']
])('通知草稿拒绝无效输入 %s', async (reason, provider, url) => {
  const vm = await draft(provider)
  const blank = reason === '空白名称'
  if (blank) await page.get('input[placeholder="' + zh.settings.enterConfigName + '"]').setValue('   ')
  await page.get('input[type="password"]').setValue(url)
  const actions = page.findAll('.drawer-footer button')
  for (const label of [zh.common.save, zh.settings.test]) {
    const button = actions.find(item => item.text() === label)
    expect(button.element.disabled).toBe(false)
    await button.trigger('click')
    await flushPromises()
    expect(calls('/notify/config/test')).toEqual([])
    expect(calls('/notify/config/save')).toEqual([])
    const errors = vm.notifyFormRef.fields.filter(field => field.validateState === 'error')
    expect(errors.map(field => field.validateMessage)).toEqual([blank ? zh.settings.enterConfigName : zh.settings.notifyInvalidWebhook])
    expect(vm.notifyDrawerVisible).toBe(true)
    expect(feedback.success).not.toHaveBeenCalled()
  }
})

test('通知草稿只修剪名称，保留地址中的编码与参数', async () => {
  const vm = await draft()
  const url = 'https://example.invalid/hook/a%20b?arg=a%2Bb'
  await page.get('input[type="password"]').setValue(url)
  await vm.handleNotifySubmit()
  expect(calls('/notify/config/save')).toMatchObject([{ name: 'Team A', config: JSON.stringify({ url }) }])
})

test('通知编辑拒绝无效替换地址，留空可继续保留原凭据', async () => {
  rows.push({ id: 'one', name: 'A', provider: 'webhook', revision: 'v1', config: '{}', status: 'disable', configuredSecrets: ['url'] })
  const vm = await draft()
  const input = page.get('input[type="password"]')
  await input.setValue('invalid')
  await vm.handleNotifySubmit()
  expect(calls('/notify/config/save')).toEqual([])
  await input.setValue('')
  await vm.handleNotifySubmit()
  expect(calls('/notify/config/save')).toMatchObject([{ id: 'one', clearSecrets: [] }])
})

test.each([
  ['zh-CN', /启动阶段失败.*手动停止.*可能.*收不到.*结束通知/, /核对任务状态/],
  ['en-US', /may not receive a completion notice.*fails to start.*stopped manually/i, /check the task status/i]
])('任务结束通知范围说明 · %s 在设置页标明两种可能无通知的情况', async (locale, exceptions, guidance) => {
  const vm = await open(NotifyConfig)
  vm.$i18n.locale = locale
  await flushPromises()
  const description = page.get('.page-heading p').text()
  expect(description).toMatch(exceptions)
  expect(description).toMatch(guidance)
  expect(calls('/notify/config/save')).toEqual([])
  expect(calls('/notify/config/test')).toEqual([])
})

test('通知邮件表单说明隐式 TLS 和不支持的 STARTTLS', async () => {
  const vm = await draft('smtp')
  expect(page.text()).toMatch(/隐式 TLS.*465.*不支持 STARTTLS.*587/)
  vm.$i18n.locale = 'en-US'
  await flushPromises()
  expect(page.text()).toMatch(/implicit TLS.*465.*STARTTLS.*587.*unsupported/i)
})

test('通知过滤器说明已修复数量的统计范围并保留关闭状态', async () => {
  const vm = await open(HighRiskFilter)
  expect(page.text()).toMatch(/当前任务.*不含历史任务/)
  vm.$i18n.locale = 'en-US'
  await flushPromises()
  expect(page.text()).toMatch(/current task.*excludes.*earlier tasks/i)
  await vm.saveConfig()
  expect(calls('/notify/highrisk/config/save')).toMatchObject([{ fixedNotify: false }])
})

const initialRevision = 'a'.repeat(24)
const savedRevision = 'b'.repeat(24)
const laterRevision = 'c'.repeat(24)
const filterReply = revision => ({ code: 0, revision, config: { ...config } })

async function openFilter(reply) {
  user.library = false
  request.post.mockResolvedValueOnce(reply)
  return open(HighRiskFilter)
}

test.each(['absent', 'legacy', initialRevision])('通知过滤版本 %s 仅在回读确认后提示成功，下一次用新版本', async revision => {
  const vm = await openFilter({ code: 0, data: filterReply(revision) })
  const readback = Promise.withResolvers()
  request.post.mockResolvedValueOnce(filterReply(savedRevision)).mockReturnValueOnce(readback.promise)
  const pending = vm.saveConfig()
  await flushPromises()
  expect(calls(saveFilter)).toEqual([{ ...config, newRiskNotify: true, revision }])
  expect(vm.filterSaved).toBe(false)
  await vm.saveConfig()
  expect(calls(saveFilter)).toHaveLength(1)
  readback.resolve({ code: 0, data: filterReply(savedRevision) })
  await pending
  expect(page.get('.inline-feedback').text()).toBe(zh.feedback.filter)
  request.post.mockResolvedValueOnce({ code: 500 })
  await vm.saveConfig()
  expect(calls(saveFilter)[1].revision).toBe(savedRevision)
})

test('通知过滤版本兼容旧服务，不附带未返回的版本', async () => {
  const vm = await openFilter({ code: 0, data: { config } })
  await vm.saveConfig()
  expect(calls(saveFilter)[0]).not.toHaveProperty('revision')
  expect(vm.filterSaved).toBe(true)
})

test('通知过滤版本未启用时，显式空业务回执也不能确认保存', async () => {
  const vm = await openFilter({ code: 0, config })
  request.post.mockResolvedValueOnce({ code: 0, data: null })
  await vm.saveConfig()
  expect(vm.filterSaved).toBe(false)
  expect(calls(getFilter)).toHaveLength(1)
  expect(page.find('.inline-feedback[role=alert]').exists()).toBe(true)
})

test.each([null, '', 'A'.repeat(24), initialRevision + '\n', 123])('通知过滤版本无效时禁用写入 %#', async revision => {
  const vm = await openFilter(filterReply(revision))
  await vm.saveConfig()
  expect(vm.failed).toBe(true)
  expect(calls(saveFilter)).toEqual([])
})

test.each([
  ['显式空回执', () => ({ ...filterReply(savedRevision), data: null })],
  ['内层配置为空', () => ({ code: 0, data: { ...filterReply(savedRevision), config: null } })],
  ['内层缺少业务码', () => ({ code: 0, data: { revision: savedRevision, config } })],
  ['内层版本缺失', () => ({ ...filterReply(savedRevision), data: { code: 0, config } })],
  ['空版本', () => filterReply(null)],
  ['旧版本', () => filterReply(initialRevision)],
  ['旧记录标记', () => filterReply('legacy')]
])('通知过滤版本回执异常时保留草稿，不误报成功 · %s', async (_, reply) => {
  const vm = await openFilter(filterReply(initialRevision))
  vm.filterConfig.newAssetNotify = true
  request.post.mockResolvedValueOnce(reply())
  await vm.saveConfig()
  expect(vm.filterSaved).toBe(false)
  expect(vm.filterConfig.newAssetNotify).toBe(true)
  expect(calls(getFilter)).toHaveLength(1)
  expect(page.find('.inline-feedback[role=alert]').exists()).toBe(true)
})

test.each(['outer', 'inner', 'http'])('通知过滤版本冲突保留草稿，重新读取前阻止重复提交 · %s', async kind => {
  const vm = await openFilter(filterReply(initialRevision))
  vm.filterConfig.newAssetNotify = true
  const conflict = { code: 409, msg: 'private-response' }
  if (kind === 'http') request.post.mockRejectedValueOnce({ response: { status: 409, data: conflict } })
  else request.post.mockResolvedValueOnce(kind === 'inner' ? { code: 0, data: conflict } : conflict)
  await vm.saveConfig()
  await vm.saveConfig()
  expect(calls(saveFilter)).toHaveLength(1)
  expect(vm.filterConfig.newAssetNotify).toBe(true)
  expect(vm.filterSaved).toBe(false)
  expect(page.get('.inline-feedback[role=alert]').text()).toContain('冲突')
  expect(page.text()).not.toContain('private-response')
  request.post.mockResolvedValueOnce(filterReply(laterRevision))
  await page.get('.page-heading .el-button').trigger('click')
  await flushPromises()
  expect(vm.filterConfig.newAssetNotify).toBe(false)
  request.post.mockResolvedValueOnce({ code: 500 })
  await vm.saveConfig()
  expect(calls(saveFilter)[1].revision).toBe(laterRevision)
})

test('通知过滤版本回读发现更新，即使内容相同也不误报成功', async () => {
  const vm = await openFilter(filterReply(initialRevision))
  request.post.mockResolvedValueOnce({ code: 0, data: filterReply(savedRevision) })
    .mockResolvedValueOnce(filterReply(laterRevision))
  await vm.saveConfig()
  expect(vm.filterSaved).toBe(false)
  expect(page.get('.inline-feedback[role=alert]').text()).toBe(zh.feedback.statusChanged)
  request.post.mockResolvedValueOnce({ code: 500 })
  await vm.saveConfig()
  expect(calls(saveFilter)[1].revision).toBe(laterRevision)
})

test('通知过滤版本回读丢失时禁止降级为无条件保存', async () => {
  const vm = await openFilter(filterReply(initialRevision))
  request.post.mockResolvedValueOnce(filterReply(savedRevision))
    .mockResolvedValueOnce({ code: 0, config })
  await vm.saveConfig()
  expect(vm.filterSaved).toBe(false)
  expect(vm.failed).toBe(true)
  await vm.saveConfig()
  expect(calls(saveFilter)).toHaveLength(1)
})

test('通知过滤版本在独立刷新后忽略迟到的保存回执', async () => {
  const vm = await openFilter(filterReply(initialRevision))
  const pending = Promise.withResolvers()
  request.post.mockReturnValueOnce(pending.promise)
  const saving = vm.saveConfig()
  request.post.mockResolvedValueOnce(filterReply(laterRevision))
  await vm.loadFilterConfig()
  pending.resolve(filterReply(savedRevision))
  await saving
  expect(calls(getFilter)).toHaveLength(2)
  expect(vm.filterSaved).toBe(false)
  request.post.mockResolvedValueOnce({ code: 500 })
  await vm.saveConfig()
  expect(calls(saveFilter)[1].revision).toBe(laterRevision)
})

test('通知过滤版本回读期间会话变更，旧响应不能覆盖草稿或确认保存', async () => {
  const vm = await openFilter(filterReply(initialRevision))
  vm.filterConfig.newAssetNotify = true
  const pending = Promise.withResolvers()
  request.post.mockResolvedValueOnce(filterReply(savedRevision)).mockReturnValueOnce(pending.promise)
  const saving = vm.saveConfig()
  await flushPromises()
  expect(calls(getFilter)).toHaveLength(2)
  user.loginRevision++
  pending.resolve(filterReply(savedRevision))
  await saving
  expect(vm.filterSaved).toBe(false)
  expect(vm.filterConfig.newAssetNotify).toBe(true)
  await vm.saveConfig()
  expect(calls(saveFilter)).toHaveLength(1)
})

test('通知候选可选择首百条以外的库记录，迟到的搜索不能覆盖新结果', async () => {
  const names = [...Array.from({ length: 100 }, (_, i) => 'Item ' + i), 'Other library item']
  const slow = Promise.withResolvers()
  library = ({ keyword = '' }) => keyword === 'late' ? slow.promise : {
    code: 0, list: names.filter(name => name.includes(keyword)).slice(0, 100).map(name => ({ name }))
  }
  const vm = await open(HighRiskFilter)
  const select = page.findAllComponents(ElementPlus.ElSelect)[0]
  expect(select.props('remote')).toBe(true)
  expect(select.props('allowCreate')).toBe(true)
  const search = select.props('remoteMethod')
  const pending = search('late')
  await select.get('input.el-select__input').setValue('  Other  ')
  await vi.waitFor(() => expect(calls(libraryPath).at(-1)).toMatchObject({ page: 1, keyword: 'Other' }), { timeout: 2000 })
  slow.resolve({ code: 0, list: [{ name: 'late' }] })
  await pending
  await flushPromises()
  const option = page.findAllComponents({ name: 'ElOption' }).find(item => item.props('value') === names[100])
  expect(option).toBeDefined()
  await option.trigger('click')
  await flushPromises()
  await vm.saveConfig()
  expect(calls('/notify/highrisk/config/save')).toMatchObject([{ highRiskFingerprints: ['Custom', names[100]] }])
})

test('通知候选撤销访问权限后丢弃迟到响应并停止查询', async () => {
  const slow = Promise.withResolvers()
  library = () => slow.promise
  const vm = await open(HighRiskFilter)
  const select = page.findAllComponents(ElementPlus.ElSelect)[0]
  const search = select.props('remoteMethod')
  expect(search).toBeTypeOf('function')
  user.library = false
  slow.resolve({ code: 0, list: [{ name: 'old' }] })
  await flushPromises()
  await search('new')
  expect(vm.customFingerprints).toEqual([])
  expect(calls(libraryPath)).toHaveLength(1)
})

test.each(['assets', 'isAdmin', 'loginRevision'])('通知资产候选在 %s 变化时清空，恢复权限后丢弃旧响应', async change => {
  user.assets = true
  config.highRiskPorts = [1234]
  const vm = await open(HighRiskFilter)
  expect(vm.matchingFingerprints).toEqual(['Known'])
  expect(vm.existingPorts.map(item => item.value)).toEqual([1234])
  const stale = Promise.withResolvers()
  suggestions[assetNames] = suggestions[assetPorts] = () => stale.promise
  const reads = [vm.loadExistingFingerprints(), vm.loadExistingPorts()]
  expect(vm.portLoading).toBe(true)
  if (change === 'loginRevision') user.loginRevision++
  else user[change] = false
  expect.soft(vm.existingFingerprints).toEqual([])
  expect.soft(vm.portRecords).toEqual([])
  expect.soft(vm.portLoading).toBe(false)
  if (change !== 'loginRevision') {
    vm.loadExistingFingerprints()
    vm.loadExistingPorts()
    user[change] = true
  }
  stale.resolve({ code: 0, list: [{ name: 'old', port: 2345, count: 1 }] })
  await Promise.all(reads)
  expect(vm.matchingFingerprints).toEqual([])
  expect(vm.existingPorts).toEqual([])
  expect(vm.filterConfig.highRiskFingerprints).toEqual(['Custom'])
  expect(vm.filterConfig.highRiskPorts).toEqual([1234])
  expect(calls(assetNames)).toEqual([{ limit: 500 }, { limit: 500 }])
  expect(calls(assetPorts)).toEqual([{}, {}])
})

test.each(['network', 'denied', 'nested', 'malformed', 'invalidRow', 'empty'])('通知资产候选读取 %s 后不保留原值或输出原始错误', async kind => {
  user.assets = true
  const vm = await open(HighRiskFilter)
  const log = vi.spyOn(console, 'error').mockImplementation(() => {})
  const stale = [{ name: 'old', port: 2345, count: 1 }]
  suggestions[assetNames] = suggestions[assetPorts] = () => {
    if (kind === 'network') throw Object.assign(new Error('fixture'), { config: { headers: { Authorization: 'synthetic' } } })
    if (kind === 'denied') return { code: 403, list: stale }
    if (kind === 'nested') return { code: 0, data: { code: 403, list: stale } }
    if (kind === 'invalidRow') return { code: 0, list: [...stale, {}] }
    return { code: 0, list: kind === 'empty' ? [] : null }
  }
  await Promise.all([vm.loadExistingFingerprints(), vm.loadExistingPorts()])
  expect(log.mock.calls.length).toBe(0)
  expect(vm.existingFingerprints).toEqual([])
  expect(vm.portRecords).toEqual([])
  expect(vm.portLoading).toBe(false)
  expect(vm.ready).toBe(true)
  expect(vm.filterConfig.highRiskFingerprints).toEqual(['Custom'])
})

test.each(['revoke', 'restore', 'session', 'failure', 'empty', 'replace'])('通知已选端口在 %s 后只保留端口号，清除旧服务和计数标签', async change => {
  user.assets = true
  config.highRiskPorts = [1234]
  const vm = await open(HighRiskFilter)
  const selected = () => page.findAll('.el-select')[1].find('.el-tag').text()
  expect(selected()).toContain('sample')
  if (change === 'session') user.loginRevision++
  else if (change === 'revoke' || change === 'restore') {
    user.assets = false
    if (change === 'restore') user.assets = true
  } else {
    suggestions[assetPorts] = () => ({
      code: change === 'failure' ? 403 : 0,
      list: change === 'replace' ? [{ port: 5678, service: 'other', count: 2 }] : []
    })
    await vm.loadExistingPorts()
  }
  await flushPromises()
  expect(vm.filterConfig.highRiskPorts).toEqual([1234])
  expect(selected()).toBe('1234')
})

test('通知资产候选新一轮读取失败后迟到的旧成功不能重新填充', async () => {
  user.assets = true
  const pending = Promise.withResolvers()
  suggestions[assetNames] = suggestions[assetPorts] = () => pending.promise
  const vm = await open(HighRiskFilter)
  suggestions[assetNames] = suggestions[assetPorts] = () => ({ code: 500 })
  await Promise.all([vm.loadExistingFingerprints(), vm.loadExistingPorts()])
  pending.resolve({ code: 0, list: [{ name: 'old', port: 2345, count: 1 }] })
  await flushPromises()
  expect(vm.existingFingerprints).toEqual([])
  expect(vm.portRecords).toEqual([])
  expect(vm.portLoading).toBe(false)
})

test.each([
  ['zh-CN', 'http', zh.error.forbidden], ['en-US', 'http', en.error.forbidden],
  ['zh-CN', 'nested', zh.error.forbidden], ['en-US', 'business', en.error.forbidden],
  ['zh-CN', 'network', zh.feedback.connectionFailed]
])('通知过滤保存失败使用本地提示并保留草稿 · %s %s', async (locale, kind, expected) => {
  const vm = await open(HighRiskFilter)
  vm.$i18n.locale = locale
  vm.filterConfig.newAssetNotify = true
  const denied = { code: 403, msg: 'private-response' }
  if (kind === 'http') request.post.mockRejectedValueOnce({ response: { status: 403, data: denied } })
  else if (kind === 'network') request.post.mockRejectedValueOnce(new Error('private-response'))
  else request.post.mockResolvedValueOnce(kind === 'nested' ? { code: 0, data: denied } : denied)
  await vm.saveConfig()
  await flushPromises()
  expect(page.get('.inline-feedback[role=alert]').text()).toBe(expected)
  expect(page.text()).not.toContain('private-response')
  expect(vm.filterConfig.newAssetNotify).toBe(true)
  expect(vm.filterSaved).toBe(false)
  expect(calls(getFilter)).toHaveLength(1)
  expect(calls(saveFilter)).toHaveLength(1)
})
