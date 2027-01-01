import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { reactive } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import ApiConfig from '@/views/space-engine/ApiConfig.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => owner }))

const existing = {
  platform: 'fofa', id: 'row-1', key: '****', secret: '****', status: 'enable', version: 'v1'
}
const added = { platform: 'hunter', id: 'row-2', key: '****', status: 'disable' }
const draft = 'local fixture'
const revisionA = '111111111111111111111111'
const revisionB = 'abcdefabcdefabcdefabcdef'
const revisionC = '333333333333333333333333'
const snapshot = revision => ({ code: 0, list: [{ ...existing, revision }] })
let page, read, write, unexpected, owner

beforeEach(() => {
  vi.clearAllMocks()
  owner = reactive({
    isAdmin: true, userId: 'fixture', loginRevision: 1, loginSessionId: 'first',
    isCurrentLogin: vi.fn(() => true)
  })
  for (const method of ['success', 'error', 'warning', 'announce']) vi.spyOn(feedback, method).mockImplementation(() => {})
  read = vi.fn().mockResolvedValue({ code: 0, list: [existing] })
  write = vi.fn().mockResolvedValue({ code: 0 })
  unexpected = false
  request.post.mockImplementation(async (path, data) => {
    if (path === '/onlineapi/config/list') return read()
    if (path === '/onlineapi/config/save') return write(data)
    unexpected = true
    throw new Error('Unexpected request')
  })
})
afterEach(() => {
  page?.unmount()
  page = null
  document.body.innerHTML = ''
  vi.restoreAllMocks()
  expect(unexpected).toBe(false)
})

async function open(locale = 'zh-CN') {
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(ApiConfig, { global: { plugins: [ElementPlus, i18n] } })
  await flushPromises()
  return page.vm
}

async function recheck() {
  await page.get('.card-recovery .read-failure button').trigger('click')
  await flushPromises()
}

test.each([
  ['zh-CN', /可选/, /查询不会使用邮箱.*请勿填写个人信息/],
  ['en-US', /optional/i, /queries do not use.*email.*do not enter personal information/i]
])('邮箱隐私提示与输入框关联且无需提交 · %s', async (locale, optional, privacy) => {
  await open(locale)
  const field = page.get('input[name="apisecret-fofa"]')
  const group = field.element.closest('.el-form-item')
  expect(group.textContent).toMatch(privacy)
  expect(group.textContent).toMatch(optional)
  expect(field.attributes('placeholder')).toMatch(optional)
  const hint = group.querySelector('[id="' + field.attributes('aria-describedby') + '"]')
  expect(hint?.textContent).toMatch(privacy)
  expect(request.post.mock.calls.map(([path]) => path)).toEqual(['/onlineapi/config/list'])
  expect(write).not.toHaveBeenCalled()
})

test.each([
  ['hunter', '', 'zh-CN'], ['quake', '', 'en-US'], ['fofa', '', 'zh-CN'],
  ['hunter', '   ', 'en-US'], ['fofa', '****', 'zh-CN'], ['quake', ' abcd****efgh ', 'en-US']
])('新增 %s 缺少密钥时明确提示 API Key 且不提交（%#）', async (platform, key, locale) => {
  read.mockResolvedValueOnce({ code: 0, list: [] })
  write.mockResolvedValueOnce({ code: 400, msg: draft })
  const vm = await open(locale)
  const input = page.get('input[name="apikey-' + platform + '"]')
  const card = page.findAll('.platform-card').find(item => item.element.contains(input.element))
  await input.setValue(key)
  await card.get('.el-switch').trigger('click')
  expect(vm.configs[platform].status).toBe('enable')
  const labels = locale === 'zh-CN' ? zh : en
  await card.findAll('button').find(button => button.text() === labels.common.save).trigger('click')
  await flushPromises()
  expect(write).not.toHaveBeenCalled()
  expect(feedback.warning).toHaveBeenCalledWith(expect.stringMatching(locale === 'zh-CN' ? /请.*API Key/ : /enter.*API Key/i), 'platform-' + platform)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(vm.busy(platform)).toBe(false)
})

test.each(['fofa', 'hunter', 'quake'])('连接测试 %s 未获保存确认前不得覆盖凭据', async platform => {
  read.mockResolvedValueOnce({ code: 0, list: [{ ...existing, platform }] })
  const vm = await open()
  const gate = Promise.withResolvers()
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockReturnValueOnce(gate.promise)
  const input = page.get('input[name="apikey-' + platform + '"]')
  await input.setValue(draft)
  const card = page.findAll('.platform-card').find(item => item.element.contains(input.element))
  await card.findAll('button').find(button => button.text() === zh.spaceEngine.testConnection).trigger('click')
  await flushPromises()
  expect(write).not.toHaveBeenCalled()
  expect(confirm).toHaveBeenCalledOnce()
  const [message, , options] = confirm.mock.calls[0]
  expect(message).toMatch(/覆盖.*失败.*不会.*恢复/)
  expect(options.confirmButtonText).toMatch(/保存/)
  expect(message).not.toContain(draft)
  expect(input.element.disabled).toBe(true)
  gate.reject('cancel')
  await flushPromises()
  expect(write).not.toHaveBeenCalled()
  expect(input.element.value).toBe(draft)
  expect(vm.busy(platform)).toBe(false)
  expect(feedback.error).not.toHaveBeenCalled()
})

test.each(['isAdmin', 'loginRevision', 'unmount'])('保存确认迟到时重新核对配置权限 %s', async reason => {
  const vm = await open()
  const gate = Promise.withResolvers()
  vi.spyOn(ElMessageBox, 'confirm').mockReturnValueOnce(gate.promise)
  vm.configs.fofa.key = draft
  const pending = vm.handleTest('fofa')
  if (reason === 'unmount') {
    page.unmount()
    page = null
  } else if (reason === 'isAdmin') owner.isAdmin = false
  else owner.loginRevision++
  gate.resolve('confirm')
  await pending
  expect(write).not.toHaveBeenCalled()
})

test.each([false, true])('只读配置不会保存或测试连接，包括打开后撤销管理员权限（初始管理员 %s）', async initiallyAdmin => {
  owner.isAdmin = initiallyAdmin
  const vm = await open()
  expect(vm.ready).toBe(true)
  expect(read).toHaveBeenCalledOnce()
  expect(vm.configs.fofa.id).toBe(existing.id)
  owner.isAdmin = false
  await flushPromises()
  expect(page.text()).toContain(zh.common.adminReadOnly)
  expect(page.get('input[name="apikey-fofa"]').element.disabled).toBe(true)
  expect(page.get('.platform-card .el-switch input').element.disabled).toBe(true)
  expect(page.get('.platform-form button').element.disabled).toBe(true)
  vm.configs.fofa.key = draft
  expect(await vm.handleSave('fofa')).toBe(false)
  await vm.handleTest('fofa')
  expect(request.post.mock.calls.map(([path]) => path)).toEqual(['/onlineapi/config/list'])
  expect(write).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
})

test('局部更新不回写脱敏值，等待写入及回读时只锁当前卡片', async () => {
  const vm = await open()
  const save = Promise.withResolvers()
  const refresh = Promise.withResolvers()
  write.mockReturnValueOnce(save.promise)
  read.mockReturnValueOnce(refresh.promise)
  vm.configs.fofa.status = 'disable'
  const pending = vm.handleSave('fofa')
  await flushPromises()
  expect(page.get('input[name="apikey-fofa"]').element.disabled).toBe(true)
  const other = page.get('input[name="apikey-hunter"]')
  expect(other.element.disabled).toBe(false)
  await other.setValue(draft)
  await vm.handleSave('fofa')
  save.resolve({ code: 0 })
  await flushPromises()
  expect(vm.busy('fofa')).toBe(true)
  await vm.handleSave('fofa')
  expect(write).toHaveBeenCalledOnce()
  expect(Object.keys(write.mock.calls[0][0]).sort()).toEqual(['id', 'platform', 'status', 'version'])
  expect(feedback.success).not.toHaveBeenCalled()
  refresh.resolve({ code: 0, list: [{ ...existing, status: 'disable', version: 'v4' }] })
  expect(await pending).toBe(true)
  expect(vm.busy('fofa')).toBe(false)
  expect(vm.configs.fofa.version).toBe('v4')
  expect(vm.configs.hunter.key === draft).toBe(true)
  expect(vm.actions.has('fofa')).toBe(true)
  expect(vm.actions.has('hunter')).toBe(false)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('新增只回填已确认的当前卡片，其他卡片未保存的版本保留', async () => {
  const vm = await open()
  vm.configs.fofa.version = 'v5'
  vm.configs.hunter.key = draft
  read.mockResolvedValueOnce({ code: 0, list: [existing, added] })
  expect(await vm.handleSave('hunter')).toBe(true)
  expect(vm.configs.hunter.id).toBe(added.id)
  expect(vm.configs.hunter.key === added.key).toBe(true)
  expect(vm.configs.fofa.version).toBe('v5')
  expect(vm.actions.has('hunter')).toBe(true)
  expect(vm.actions.has('fofa')).toBe(false)
})

test('明确的业务拒绝保留草稿并允许修改，不用失败回执覆盖输入', async () => {
  const vm = await open()
  vm.configs.hunter.key = draft
  write.mockResolvedValueOnce({ code: 400, msg: draft })
  expect(await vm.handleSave('hunter')).toBe(false)
  expect(vm.busy('hunter')).toBe(false)
  expect(vm.configs.hunter.key === draft).toBe(true)
  expect(read).toHaveBeenCalledOnce()
  expect(feedback.error).toHaveBeenCalledWith(zh.spaceEngine.saveFailed, 'platform-hunter')
  expect(feedback.success).not.toHaveBeenCalled()
})

const storageRefusal = { code: 503, reason: 'CREDENTIAL_STORAGE_UNAVAILABLE', msg: 'private response fixture' }

test.each([
  ['zh-CN', '无法保护或读取凭据，未保存。请联系管理员核对服务端加密密钥。'],
  ['en-US', 'The server could not protect or read the credentials. Your changes were not saved. Ask an administrator to check the server encryption key.']
])('凭据保护失败只提示本地文案，保留输入且不自动重试 · %s', async (locale, message) => {
  read.mockResolvedValueOnce(snapshot(revisionA))
  const vm = await open(locale)
  const log = vi.spyOn(console, 'error').mockImplementation(() => {})
  const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
  const key = page.get('input[name="apikey-fofa"]')
  const secret = page.get('input[name="apisecret-fofa"]')
  expect(key.element.value).toBe('****')
  expect(secret.element.value).toBe('****')
  await key.setValue(draft)
  write.mockResolvedValueOnce(storageRefusal)
  expect(await vm.handleSave('fofa')).toBe(false)
  await flushPromises()
  expect(vm.configs.fofa.revision).toBe(revisionA)
  expect(key.element.value === draft).toBe(true)
  expect(secret.element.value).toBe('****')
  expect(key.element.disabled).toBe(false)
  expect(page.find('.card-recovery').exists()).toBe(false)
  expect(Object.hasOwn(write.mock.calls[0][0], 'secret')).toBe(false)
  expect(write).toHaveBeenCalledOnce()
  expect(read).toHaveBeenCalledOnce()
  expect(feedback.error).toHaveBeenCalledOnce()
  expect(feedback.error).toHaveBeenCalledWith(message, 'platform-fofa')
  expect(feedback.announce).not.toHaveBeenCalled()
  expect(page.text()).not.toContain(storageRefusal.msg)
  expect(log).not.toHaveBeenCalled()
  expect(warn).not.toHaveBeenCalled()
})

test.each([
  ['未知原因', { ...storageRefusal, reason: 'UNKNOWN' }],
  ['其他错误码', { ...storageRefusal, code: 500 }],
  ['字符串错误码', { ...storageRefusal, code: '503' }],
  ['附带版本', { ...storageRefusal, revision: revisionA }],
  ['空版本', { ...storageRefusal, revision: '' }],
  ['内层成功', { ...storageRefusal, data: { code: 0 } }],
  ['内层失败', { code: 0, data: storageRefusal }],
  ['异常消息', { ...storageRefusal, msg: { code: 0 } }]
])('凭据拒绝回执不确切时仍须核实保存结果 · %s', async (_, response) => {
  const vm = await open()
  vm.configs.hunter.key = draft
  write.mockResolvedValueOnce(response)
  expect(await vm.handleSave('hunter')).toBe(false)
  expect(vm.busy('hunter')).toBe(true)
  expect(vm.configs.hunter.key === draft).toBe(true)
  expect(feedback.error).toHaveBeenCalledWith(zh.spaceEngine.saveFailed, 'platform-hunter')
  expect(page.text()).not.toContain(storageRefusal.msg)
  await vm.handleSave('hunter')
  expect(write).toHaveBeenCalledOnce()
})

test('HTTP 拒绝即使带相同凭据错误正文也不能确认未写入', async () => {
  const vm = await open()
  vm.configs.hunter.key = draft
  write.mockRejectedValueOnce({ response: { status: 503, data: storageRefusal } })
  expect(await vm.handleSave('hunter')).toBe(false)
  const { validateStatus } = request.post.mock.calls.at(-1)[2]
  expect(validateStatus(200)).toBe(true)
  for (const status of [201, 202, 204, 403, 409, 503]) expect(validateStatus(status)).toBe(false)
  expect(vm.busy('hunter')).toBe(true)
  expect(feedback.error).not.toHaveBeenCalled()
  expect(page.text()).not.toContain(storageRefusal.msg)
})

test.each([
  ['无响应', undefined], ['缺少业务码', {}], ['写入异常', { code: 500 }],
  ['内层失败', { code: 0, data: { code: 500 } }]
])('%s 时保留卡片输入并阻止重复写入，手动重新加载只接受明确记录', async (_, response) => {
  const vm = await open()
  vm.configs.hunter.key = draft
  write.mockResolvedValueOnce(response)
  expect(await vm.handleSave('hunter')).toBe(false)
  expect(vm.busy('hunter')).toBe(true)
  expect(vm.busy('fofa')).toBe(false)
  await vm.handleSave('hunter')
  expect(write).toHaveBeenCalledOnce()
  await page.get('.platform-card .read-failure button').trigger('click')
  await flushPromises()
  expect(vm.configs.hunter.key === draft).toBe(true)
  expect(vm.busy('hunter')).toBe(true)
  read.mockResolvedValueOnce({ code: 0, list: [existing, added] })
  await page.get('.platform-card .read-failure button').trigger('click')
  await flushPromises()
  expect(vm.busy('hunter')).toBe(false)
  expect(vm.configs.hunter.id).toBe(added.id)
  expect(write).toHaveBeenCalledOnce()
  expect(feedback.success).not.toHaveBeenCalled()
})

test('回读版本不符时不宣告成功，旧回执、缺项和另一条记录不能解除保护', async () => {
  const vm = await open()
  vm.configs.fofa.version = 'v5'
  expect(await vm.handleSave('fofa')).toBe(false)
  expect(vm.busy('fofa')).toBe(true)
  for (const response of [
    { code: 0, data: { code: 500, list: [existing] } },
    { code: 0, list: [] },
    { code: 0, list: [{ ...existing, id: 'different' }] },
    { code: 0, list: [{ ...existing, key: undefined }] }
  ]) {
    read.mockResolvedValueOnce(response)
    expect(await vm.refreshPlatform('fofa')).toBe(false)
    expect(vm.configs.fofa.version).toBe('v5')
    expect(vm.busy('fofa')).toBe(true)
  }
  expect(await vm.refreshPlatform('fofa')).toBe(true)
  expect(vm.configs.fofa.version).toBe('v4')
  expect(vm.busy('fofa')).toBe(false)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('W02 节点管理中英文键一致，健康状态和调度模式均有翻译', () => {
  const required = [
    'healthy', 'warning', 'overloaded', 'throttled',
    'modeAggressive', 'modeNormal', 'modeConservative', 'modeCritical'
  ]
  expect(Object.keys(zh.worker).sort()).toEqual(Object.keys(en.worker).sort())
  for (const worker of [zh.worker, en.worker]) {
    expect(Object.keys(worker)).toEqual(expect.arrayContaining(required))
    for (const [key, label] of Object.entries(worker)) {
      expect(label.trim()).not.toBe('')
      expect(label).not.toBe('worker.' + key)
    }
  }
})

test('自动回读缺项不能立即解锁，用户确认第二次完整缺项后可保留单张草稿继续编辑', async () => {
  const vm = await open()
  vm.configs.hunter.key = draft
  vm.configs.fofa.version = 'v5'
  expect(await vm.handleSave('hunter')).toBe(false)
  expect(page.find('.recovery-actions').exists()).toBe(false)
  vm.recoverDraft('hunter', 'edit')
  expect(vm.busy('hunter')).toBe(true)
  await recheck()
  expect(page.get('.recovery-actions').text()).toContain('保留草稿并编辑')
  expect(vm.busy('hunter')).toBe(true)
  await page.get('.recovery-actions button').trigger('click')
  expect(vm.busy('hunter')).toBe(false)
  expect(vm.configs.hunter.key === draft).toBe(true)
  expect(vm.configs.fofa.version).toBe('v5')
  expect(page.get('input[name="apikey-hunter"]').element.disabled).toBe(false)
  expect(page.find('.card-recovery').exists()).toBe(false)
  expect(write).toHaveBeenCalledOnce()
  expect(feedback.success).not.toHaveBeenCalled()
})

test('写入结果不明时必须连续两次读取完整列表，异常、残缺和重叠请求不能凑足两次', async () => {
  const vm = await open('en-US')
  vm.configs.hunter.key = draft
  vm.configs.fofa.version = 'v5'
  write.mockRejectedValueOnce(new Error(draft))
  await vm.handleSave('hunter')
  const missing = { code: 0, list: [] }
  for (const invalid of [
    { code: 0, data: { code: 500, list: [] } }, { code: 0, list: null }, { code: 0, list: [], total: 1 },
    { ...missing, hasMore: true }, { ...missing, partial: true }, { code: 0, list: [null] }
  ]) {
    read.mockResolvedValueOnce(missing).mockResolvedValueOnce(invalid)
    await recheck()
    expect(page.find('.recovery-actions').exists()).toBe(false)
    await recheck()
    expect(page.find('.recovery-actions').exists()).toBe(false)
  }
  const gate = Promise.withResolvers()
  const previous = read.mock.calls.length
  read.mockReturnValueOnce(gate.promise)
  const pending = vm.refreshPlatform('hunter')
  await recheck()
  expect(read.mock.calls.length).toBe(previous + 1)
  gate.resolve(missing)
  await pending
  expect(vm.canRecover('hunter')).toBeFalsy()
  expect(vm.configs.hunter.key === draft).toBe(true)
  read.mockResolvedValueOnce(missing)
  await recheck()
  expect(page.get('.recovery-actions').text()).toContain('Discard draft')
  expect(page.text().includes(draft)).toBe(false)
  await page.findAll('.recovery-actions button')[1].trigger('click')
  expect(vm.busy('hunter')).toBe(false)
  expect(vm.configs.hunter.key).toBe('')
  expect(vm.configs.hunter.status).toBe('disable')
  expect(vm.configs.fofa.version).toBe('v5')
  expect(write).toHaveBeenCalledOnce()
  expect(feedback.success).not.toHaveBeenCalled()
})

test('原记录消失后恢复编辑会清除旧标识和脱敏占位符，保留手动修改', async () => {
  const vm = await open()
  vm.configs.fofa.secret = draft
  vm.configs.fofa.version = 'v5'
  read.mockResolvedValue({ code: 0, list: [] })
  await vm.handleSave('fofa')
  await recheck()
  await page.get('.recovery-actions button').trigger('click')
  expect(vm.configs.fofa.id).toBe('')
  expect(vm.configs.fofa.key).toBe('')
  expect(vm.configs.fofa.secret === draft).toBe(true)
  expect(vm.configs.fofa.version).toBe('v5')
  expect(write).toHaveBeenCalledOnce()
})

test('记录重新出现后撤销恢复选项，用户不能再通过旧动作清空已确认数据', async () => {
  const vm = await open()
  vm.configs.hunter.key = draft
  await vm.handleSave('hunter')
  await recheck()
  expect(vm.canRecover('hunter')).toBe(true)
  const gate = Promise.withResolvers()
  read.mockReturnValueOnce(gate.promise)
  const pending = vm.refreshPlatform('hunter')
  vm.recoverDraft('hunter', 'discard')
  expect(vm.configs.hunter.key === draft).toBe(true)
  gate.resolve({ code: 0, list: [added] })
  await pending
  vm.recoverDraft('hunter', 'discard')
  expect(vm.configs.hunter.id).toBe(added.id)
  expect(page.find('.card-recovery').exists()).toBe(false)
  expect(write).toHaveBeenCalledOnce()
})

test('读取夹带明文或业务错误带配置时不回显、不记录、不覆盖输入', async () => {
  const vm = await open()
  const log = vi.spyOn(console, 'error').mockImplementation(() => {})
  const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
  const marker = 'synthetic response only'
  vm.configs.hunter.key = draft
  write.mockResolvedValueOnce({ code: 500, msg: marker })
  await vm.handleSave('hunter')
  read.mockResolvedValueOnce({ code: 0, list: [{ ...added, key: marker }] })
  await recheck()
  expect(vm.configs.hunter.key === draft).toBe(true)
  expect(vm.busy('hunter')).toBe(true)
  expect(page.text().includes(marker)).toBe(false)
  expect(feedback.error).toHaveBeenCalledWith(zh.spaceEngine.saveFailed, 'platform-hunter')
  expect(log).not.toHaveBeenCalled()
  expect(warn).not.toHaveBeenCalled()
})

test.each(['userId', 'loginRevision', 'loginSessionId'])('变更 %s 时清空旧草稿并丢弃迟到写入回执', async field => {
  const vm = await open()
  const gate = Promise.withResolvers()
  vm.configs.hunter.key = draft
  write.mockReturnValueOnce(gate.promise)
  const pending = vm.handleSave('hunter')
  owner[field] = field === 'loginRevision' ? 2 : 'second'
  gate.resolve({ code: 0 })
  await pending
  expect(vm.configs.hunter.key).toBe('')
  expect(page.find('.platform-cards').exists()).toBe(false)
  expect(read).toHaveBeenCalledOnce()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
})

test.each(['unmount', 'another-tab'])('%s 后旧回读不能恢复卡片，也不触发任何提交', async reason => {
  const vm = await open()
  vm.configs.hunter.key = draft
  const gate = Promise.withResolvers()
  read.mockReturnValueOnce(gate.promise)
  const pending = vm.handleSave('hunter')
  await flushPromises()
  if (reason === 'unmount') {
    page.unmount()
    page = null
  } else {
    owner.isCurrentLogin.mockReturnValue(false)
  }
  gate.resolve({ code: 0, list: [added] })
  expect(await pending).toBe(false)
  expect(vm.configs.hunter.id).toBe('')
  expect(vm.configs.hunter.key).toBe('')
  expect(vm.ready).toBe(false)
  await vm.handleSave('hunter')
  expect(write).toHaveBeenCalledOnce()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
})

test('历史记录只改凭证也提交原版本，回读与写入完全匹配才采用新版本', async () => {
  read.mockResolvedValueOnce(snapshot('initial'))
  const vm = await open()
  vm.configs.fofa.key = draft
  write.mockResolvedValueOnce({ code: 0, revision: revisionA })
  read.mockResolvedValueOnce(snapshot(revisionA))
  expect(await vm.handleSave('fofa')).toBe(true)
  expect(write.mock.calls[0][0].revision).toBe('initial')
  expect(vm.configs.fofa.revision).toBe(revisionA)
  expect(vm.configs.fofa.key === existing.key).toBe(true)
  vm.configs.fofa.secret = draft
  write.mockResolvedValueOnce({ code: 0, revision: revisionB })
  read.mockResolvedValueOnce(snapshot(revisionB))
  expect(await vm.handleSave('fofa')).toBe(true)
  expect(write.mock.calls[1][0].revision).toBe(revisionA)
  expect(vm.configs.fofa.revision).toBe(revisionB)
  expect(feedback.announce).toHaveBeenCalledTimes(2)
})

test.each([revisionA, revisionC, undefined])('只改凭证时回读版本 %s 与写入不符，保留输入且禁止重复写', async stale => {
  read.mockResolvedValueOnce(snapshot(revisionA))
  const vm = await open()
  vm.configs.fofa.key = draft
  write.mockResolvedValueOnce({ code: 0, revision: revisionB })
  read.mockResolvedValueOnce(snapshot(stale))
  expect(await vm.handleSave('fofa')).toBe(false)
  expect(vm.busy('fofa')).toBe(true)
  expect(vm.configs.fofa.key === draft).toBe(true)
  expect(vm.configs.fofa.revision).toBe(revisionA)
  await vm.handleSave('fofa')
  expect(write).toHaveBeenCalledOnce()
  expect(feedback.success).not.toHaveBeenCalled()
})

test('写入冲突保留草稿并阻止重发，主动核实最新版本后下一次保存才使用新版本', async () => {
  read.mockResolvedValueOnce(snapshot(revisionA))
  const vm = await open()
  vm.configs.fofa.secret = draft
  write.mockResolvedValueOnce({ code: 409, msg: draft })
  expect(await vm.handleSave('fofa')).toBe(false)
  expect(page.get('.card-recovery').text()).toContain('其他操作更新')
  expect(page.text().includes(draft)).toBe(false)
  expect(read).toHaveBeenCalledOnce()
  await vm.handleSave('fofa')
  expect(write).toHaveBeenCalledOnce()
  for (const stale of [snapshot(revisionA), snapshot(undefined)]) {
    read.mockResolvedValueOnce(stale)
    await recheck()
    expect(vm.busy('fofa')).toBe(true)
    expect(vm.configs.fofa.secret === draft).toBe(true)
  }
  read.mockResolvedValueOnce(snapshot(revisionB))
  await recheck()
  expect(vm.busy('fofa')).toBe(false)
  expect(vm.configs.fofa.revision).toBe(revisionB)
  expect(write).toHaveBeenCalledOnce()
  expect(feedback.success).not.toHaveBeenCalled()
  write.mockResolvedValueOnce({ code: 0, revision: revisionC })
  read.mockResolvedValueOnce(snapshot(revisionC))
  expect(await vm.handleSave('fofa')).toBe(true)
  expect(write.mock.calls[1][0].revision).toBe(revisionB)
})

test.each([undefined, 'initial', revisionA, 'ABCDEFABCDEFABCDEFABCDEF', 'broken', null])(
  '版本化编辑缺失、无效或重复的成功版本 %s 均不能宣告成功', async revision => {
    read.mockResolvedValueOnce(snapshot(revisionA))
    const vm = await open()
    vm.configs.fofa.key = draft
    write.mockResolvedValueOnce({ code: 0, revision })
    expect(await vm.handleSave('fofa')).toBe(false)
    expect(vm.busy('fofa')).toBe(true)
    expect(vm.configs.fofa.key === draft).toBe(true)
    await vm.handleSave('fofa')
    expect(write).toHaveBeenCalledOnce()
    expect(feedback.success).not.toHaveBeenCalled()
  }
)

test('列表含非法版本时拒绝编辑，修复版本后可重新读取', async () => {
  read.mockResolvedValueOnce(snapshot('bad revision'))
  const vm = await open()
  expect(vm.failed).toBe(true)
  await vm.handleSave('fofa')
  expect(write).not.toHaveBeenCalled()
  read.mockResolvedValueOnce(snapshot('initial'))
  await vm.loadConfigs()
  expect(vm.ready).toBe(true)
  expect(vm.configs.fofa.revision).toBe('initial')
})

test.each([revisionA, undefined])('新增不传版本，回读带版本时按成功版本 %s 核实', async revision => {
  const vm = await open()
  vm.configs.hunter.key = draft
  write.mockResolvedValueOnce({ code: 0, revision })
  read.mockResolvedValueOnce({ code: 0, list: [{ ...added, revision: revisionA }] })
  const saved = await vm.handleSave('hunter')
  expect(Object.hasOwn(write.mock.calls[0][0], 'revision')).toBe(false)
  expect(saved).toBe(revision === revisionA)
  if (saved) {
    expect(vm.configs.hunter.revision).toBe(revisionA)
    expect(vm.actions.has('hunter')).toBe(true)
  } else {
    expect(vm.busy('hunter')).toBe(true)
    expect(vm.configs.hunter.key === draft).toBe(true)
    expect(vm.actions.has('hunter')).toBe(false)
    expect(feedback.success).not.toHaveBeenCalled()
  }
})

test('冲突后重新核实原记录缺失，恢复为新草稿须清除原版本和记录标识', async () => {
  read.mockResolvedValueOnce(snapshot(revisionA))
  const vm = await open()
  vm.configs.fofa.key = draft
  write.mockResolvedValueOnce({ code: 409 })
  await vm.handleSave('fofa')
  read.mockResolvedValue({ code: 0, list: [] })
  await recheck()
  await recheck()
  vm.recoverDraft('fofa', 'edit')
  expect(vm.configs.fofa.revision).toBeUndefined()
  expect(vm.configs.fofa.id).toBe('')
  expect(vm.configs.fofa.key === draft).toBe(true)
  expect(write).toHaveBeenCalledOnce()
})
