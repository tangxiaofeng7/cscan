import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import SubfinderConfig from '@/views/settings/SubfinderConfig.vue'
import request from '@/api/request'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => owner }))

const path = '/settings-subfinder'
const catalog = ['first', 'second', 'saved'].map(provider => ({ provider, name: provider, description: 'catalog description' }))
const states = catalog.map(({ provider }) => ({
  provider, status: 'disable', keys: provider === 'saved' ? ['****'] : [], revision: 'original-' + provider
}))
const draft = 'synthetic draft'
let owner, page, write

beforeEach(() => {
  owner = reactive({
    isAdmin: true, userId: 'fixture', loginRevision: 1, loginSessionId: 'one', token: 'session', role: 'admin',
    menuPaths: [path], managedPaths: [path],
    canAccess: (menu, adminOnly) => owner.menuPaths.includes(menu) && (!adminOnly || owner.isAdmin),
    isCurrentLogin: vi.fn(() => true)
  })
  for (const method of ['success', 'warning', 'error']) vi.spyOn(feedback, method).mockImplementation(() => {})
  write = vi.fn().mockImplementation(async ({ provider }) => ({ code: 0, revision: 'updated-' + provider }))
  request.post.mockReset().mockImplementation(async (path, data, options) => {
    if (path === '/subfinder/provider/info') return { code: 0, list: catalog }
    if (path === '/subfinder/provider/list') return { code: 0, list: states }
    if (path === '/subfinder/provider/save') return write(data, options)
    throw new Error('Unexpected request')
  })
})

afterEach(() => {
  page?.unmount()
  page = undefined
  document.body.innerHTML = ''
  vi.restoreAllMocks()
})

async function open() {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  page = mount(SubfinderConfig, { global: { plugins: [ElementPlus, i18n] } })
  await flushPromises()
  expect(page.vm.ready).toBe(true)
  return page.vm
}

function controls(index) {
  const row = page.findAll('.el-table__row')[index]
  return {
    input: row.get('input[type="password"]'),
    toggle: row.get('.el-switch'),
    save: row.findAll('button').find(button => [zh.common.save, zh.feedback.saved].includes(button.text()))
  }
}

test.each(['', '  ', '****', ' abcd****efgh '])('预置数据源没有实际密钥时不可启用或提交掩码（%#）', async value => {
  const vm = await open()
  const row = vm.subfinderProviders[0]
  row.enabled = true
  row.keyInput = value
  await vm.saveSubfinderProvider(row)
  expect(write).not.toHaveBeenCalled()
  expect(feedback.warning).toHaveBeenCalledWith(expect.stringMatching(/请输入.*API Key/), 'provider-' + row.provider)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(row.keyInput).toBe(value)
})

test('预置数据源可以停用，已有密钥可只改状态，两者均不回写占位符', async () => {
  const vm = await open()
  const [empty, , saved] = vm.subfinderProviders
  saved.enabled = true
  await Promise.all([vm.saveSubfinderProvider(empty), vm.saveSubfinderProvider(saved)])
  expect(write.mock.calls.map(([data]) => data)).toEqual([
    { provider: 'first', status: 'disable', keys: [], revision: 'original-first' },
    { provider: 'saved', status: 'enable', keys: [], revision: 'original-saved' }
  ])
  expect(controls(0).save.text()).toBe(zh.feedback.saved)
  expect(controls(2).save.text()).toBe(zh.feedback.saved)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('数据源保存去除密钥首尾空白，连续提交只写一次且只锁当前行', async () => {
  const vm = await open()
  const gate = Promise.withResolvers()
  write.mockReturnValue(gate.promise)
  const first = controls(0)
  await first.input.setValue('  ' + draft + '  ')
  const row = vm.subfinderProviders[0]
  const pending = [vm.saveSubfinderProvider(row), vm.saveSubfinderProvider(row)]
  await flushPromises()
  try {
    expect(write).toHaveBeenCalledOnce()
    expect(write.mock.calls[0][0].keys).toEqual([draft])
    expect(first.input.element.disabled).toBe(true)
    expect(first.toggle.get('input').element.disabled).toBe(true)
    expect(first.save.element.disabled).toBe(true)
    expect(controls(1).input.element.disabled).toBe(false)
  } finally {
    gate.resolve({ code: 0, revision: 'updated-first' })
    await Promise.all(pending)
  }
  expect(first.input.element.disabled).toBe(false)
  expect(first.save.text()).toBe(zh.feedback.saved)
  expect(controls(1).save.text()).toBe(zh.common.save)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('保存一行不清空其他行的密钥草稿和开关，成功后仅显示当前行掩码', async () => {
  const vm = await open()
  const first = controls(0)
  const second = controls(1)
  await first.input.setValue(draft)
  await second.input.setValue('another draft')
  await second.toggle.trigger('click')
  expect(vm.subfinderProviders[1].enabled).toBe(true)
  await first.save.trigger('click')
  await flushPromises()
  expect(controls(1).input.element.value).toBe('another draft')
  expect(controls(1).toggle.get('input').element.checked).toBe(true)
  expect(controls(0).input.element.value).toBe('')
  expect(controls(0).input.attributes('placeholder')).toMatch(/\*{4}/)
  expect(write).toHaveBeenCalledOnce()
  expect(write.mock.calls[0][0]).toMatchObject({ provider: 'first', keys: [draft] })
  expect(page.text()).not.toContain(draft)
})

test.each([
  ['业务拒绝', { code: 400, msg: draft }], ['内层拒绝', { code: 0, data: { code: 500, msg: draft } }],
  ['回执缺失', undefined], ['内层缺失业务码', { code: 0, data: {} }], ['网络异常', new Error(draft)]
])('数据源保存%s时不回显错误原文、不清空草稿、不报告成功', async (_, result) => {
  const vm = await open()
  const row = vm.subfinderProviders[0]
  row.keyInput = draft
  if (result instanceof Error) write.mockRejectedValueOnce(result)
  else write.mockResolvedValueOnce(result)
  await vm.saveSubfinderProvider(row)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).toHaveBeenCalledOnce()
  const reason = result?.data?.code === 500 ? zh.error.serviceUnavailable : zh.common.saveFailed
  expect(feedback.error).toHaveBeenCalledWith(reason, 'provider-first')
  expect(vm.actions.has(row.provider)).toBe(false)
  expect(write.mock.calls[0][1]).toMatchObject({ silentError: true })
  expect(controls(0).input.element.value).toBe(draft)
  expect(controls(0).input.element.disabled).toBe(false)
  expect(page.text()).not.toContain(draft)
})

test.each(['userId', 'token', 'role', 'loginSessionId', 'loginRevision', 'isAdmin', 'menu', 'another-tab', 'unmount'])(
  '数据源草稿在 %s 变化或离开页面后清空并忽略迟到回执', async reason => {
    const vm = await open()
    const [first, second] = vm.subfinderProviders
    first.keyInput = second.keyInput = draft
    const gate = Promise.withResolvers()
    write.mockReturnValueOnce(gate.promise)
    const pending = vm.saveSubfinderProvider(first)
    if (reason === 'unmount') {
      page.unmount()
      page = undefined
    } else if (reason === 'another-tab') owner.isCurrentLogin.mockReturnValue(false)
    else if (reason === 'isAdmin') owner.isAdmin = false
    else if (reason === 'menu') {
      owner.menuPaths = []
      owner.menuPaths = [path]
    } else owner[reason] = reason === 'loginRevision' ? 2 : 'two'
    gate.resolve({ code: 0, revision: 'updated-first' })
    await pending
    expect(first.keyInput).toBe('')
    expect(second.keyInput).toBe('')
    await vm.saveSubfinderProvider(second)
    expect(write).toHaveBeenCalledOnce()
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.error).not.toHaveBeenCalled()
  }
)

test('数据源旧掩码不保留首尾字符，新建不带版本或目录备注，后续只使用本行新版本', async () => {
  request.post.mockResolvedValueOnce({ code: 0, list: catalog })
    .mockResolvedValueOnce({ code: 0, list: [{ ...states[2], keys: ['abcd****wxyz'] }] })
  const vm = await open()
  const [first, , saved] = vm.subfinderProviders
  expect(saved.maskedKey).toBe('****')
  expect(page.html()).not.toMatch(/abcd|wxyz/)
  expect(controls(2).input.attributes('placeholder')).toBe('****')
  first.keyInput = draft
  write.mockResolvedValueOnce({ code: 0, data: { code: 0, revision: 'fresh' } })
  await vm.saveSubfinderProvider(first)
  expect(write.mock.calls[0][0]).toEqual({ provider: 'first', keys: [draft], status: 'disable' })
  expect(first).toMatchObject({ revision: 'fresh', configured: true, maskedKey: '****', keyInput: '' })
  expect(saved.revision).toBe('original-saved')
  first.enabled = true
  await vm.saveSubfinderProvider(first)
  expect(write.mock.calls[1][0]).toEqual({ provider: 'first', keys: [], revision: 'fresh', status: 'enable' })
  expect(first.revision).toBe('updated-first')
  expect(saved.revision).toBe('original-saved')
})

test.each([
  { code: 0 }, { code: 0, revision: ' ' }, { code: 0, revision: 'original-first' },
  { code: 0, revision: 'new', provider: 'second' }, { code: 0, data: { code: 0, revision: null } }
])('数据源保存回执无法核对新版本时清空本行，重新读取前禁止写入 %#', async receipt => {
  const vm = await open()
  const [first, other] = vm.subfinderProviders
  first.keyInput = draft
  other.keyInput = 'other'
  write.mockResolvedValueOnce(receipt)
  await vm.saveSubfinderProvider(first)
  expect(first.keyInput).toBe('')
  expect(other.keyInput).toBe('other')
  expect(page.get('[role="alert"]').text()).toBe(zh.settings.providerUnconfirmed)
  expect(vm.actions.has(first.provider)).toBe(false)
  await vm.saveSubfinderProvider(first)
  expect(write).toHaveBeenCalledOnce()
})

test.each(['业务', 'HTTP'])('数据源%s冲突只重新核对本行，未确认的新版本和其他草稿均不得自动提交', async source => {
  const vm = await open()
  const [first, other] = vm.subfinderProviders
  first.keyInput = draft
  other.keyInput = 'other'
  other.enabled = true
  if (source === '业务') write.mockResolvedValueOnce({ code: 0, data: { code: 409, msg: draft } })
  else write.mockRejectedValueOnce({ response: { status: 409, data: { msg: draft } } })
  await vm.saveSubfinderProvider(first)
  expect(page.get('[role="alert"]').text()).toBe(zh.settings.providerConflict)
  expect(first.keyInput).toBe('')
  expect(page.text()).not.toContain(draft)
  await vm.refreshRow(first)
  expect(vm.actions.has(first.provider)).toBe(false)
  await vm.saveSubfinderProvider(first)
  expect(write).toHaveBeenCalledOnce()
  const current = states.map(row => ({ ...row, revision: 'latest-' + row.provider, keys: ['****'] }))
  request.post.mockResolvedValueOnce({ code: 0, list: current })
  const button = page.get('.el-table__row').findAll('button').find(node => node.text() === zh.common.refresh)
  await button.trigger('click')
  await flushPromises()
  expect(request.post).toHaveBeenLastCalledWith('/subfinder/provider/list', {}, { silentError: true })
  expect(write).toHaveBeenCalledOnce()
  expect(first).toMatchObject({ keyInput: '', revision: 'latest-first', maskedKey: '****', enabled: false })
  expect(other).toMatchObject({ keyInput: 'other', revision: 'original-second', enabled: true })
  expect(page.find('[role="alert"]').exists()).toBe(false)
  first.enabled = true
  await vm.saveSubfinderProvider(first)
  expect(write.mock.calls[1][0]).toEqual({ provider: 'first', keys: [], revision: 'latest-first', status: 'enable' })
})

test.each(['保存在途', '重新读取'])('数据源%s时权限被拒，全部草稿失效并丢弃并发成功回执', async stage => {
  const vm = await open()
  const [first, other] = vm.subfinderProviders
  first.keyInput = other.keyInput = draft
  const gate = Promise.withResolvers()
  write.mockReturnValueOnce(gate.promise)
  const late = vm.saveSubfinderProvider(other)
  if (stage === '保存在途') write.mockResolvedValueOnce({ code: 0, data: { code: 403, msg: draft } })
  else write.mockResolvedValueOnce({ code: 409 })
  await vm.saveSubfinderProvider(first)
  if (stage === '重新读取') {
    request.post.mockRejectedValueOnce({ response: { status: 403 }, message: draft })
    await vm.refreshRow(first)
  }
  gate.resolve({ code: 0, revision: 'late' })
  await late
  expect(vm.subfinderProviders).toEqual([])
  expect(first.keyInput).toBe('')
  expect(other.keyInput).toBe('')
  expect(vm.actions.has(other.provider)).toBe(false)
  expect(page.find('input[type="password"]').exists()).toBe(false)
  expect(page.text()).not.toContain(draft)
  expect(page.text()).toContain(zh.auth.accessChanged)
  await vm.saveSubfinderProvider(other)
  expect(write).toHaveBeenCalledTimes(2)
})

test('数据源目录读取期间切换登录，不读取下一会话的密钥状态', async () => {
  const gate = Promise.withResolvers()
  request.post.mockReturnValueOnce(gate.promise)
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  page = mount(SubfinderConfig, { global: { plugins: [ElementPlus, i18n] } })
  owner.isCurrentLogin.mockReturnValue(false)
  gate.resolve({ code: 0, list: catalog })
  await flushPromises()
  expect(request.post.mock.calls).toEqual([['/subfinder/provider/info', {}, { silentError: true }]])
  expect(page.vm.subfinderProviders).toEqual([])
  expect(page.text()).toContain(zh.auth.pageCleared)
})
