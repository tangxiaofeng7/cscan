import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import { getRegistrationConfig, saveRegistrationConfig } from '@/api/auth'
import RegistrationConfig from '@/views/settings/RegistrationConfig.vue'

vi.mock('@/api/auth', () => ({ getRegistrationConfig: vi.fn(), saveRegistrationConfig: vi.fn() }))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
const user = reactive({
  userId: 'local', role: 'admin', loginRevision: 1, allowed: true,
  canAccess: (path, adminOnly) => path === '/registration-config' && user.allowed && (!adminOnly || user.admin),
  isCurrentLogin: () => true
})
const original = '1'.repeat(24)
const replacement = '2'.repeat(24)
const later = '3'.repeat(24)
const initial = { code: 0, configured: true, revision: original, config: { enabled: true, requireApproval: true } }
const saved = { ...initial, revision: replacement, config: { enabled: true, requireApproval: false } }
const other = { ...initial, revision: later, config: { enabled: false, requireApproval: true } }
let wrapper

async function show(response = initial, locale = 'zh-CN') {
  getRegistrationConfig.mockResolvedValueOnce(response)
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  wrapper = mount(RegistrationConfig, { global: { plugins: [i18n, ElementPlus] } })
  await flushPromises()
  return wrapper.vm
}
beforeEach(() => {
  getRegistrationConfig.mockReset()
  saveRegistrationConfig.mockReset()
  user.loginRevision = 1
  user.allowed = true
  user.admin = true
  for (const type of ['success', 'warning', 'error', 'announce']) vi.spyOn(feedback, type).mockImplementation(() => {})
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
})

test('保存期间刷新读到较新的配置，旧保存回执不能覆盖或报成功', async () => {
  const vm = await show()
  const pending = Promise.withResolvers()
  saveRegistrationConfig.mockReturnValueOnce(pending.promise)
  const saving = vm.handleSave('requireApproval', false)
  getRegistrationConfig.mockResolvedValueOnce(other)
  await vm.loadConfig()
  pending.resolve(saved)
  await saving
  expect(vm.config).toEqual(other.config)
  expect(getRegistrationConfig).toHaveBeenCalledTimes(2)
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each([
  ['内层失败', { ...saved, data: { code: 500 } }],
  ['回执沿用旧版本', { ...saved, revision: original }],
  ['版本不完整', { ...saved, revision: '123' }],
  ['缺少版本', { code: 0, config: saved.config }],
  ['未实际配置', { ...saved, configured: false }],
  ['开关与提交值不符', { ...saved, config: initial.config }]
])('%s时不采用保存回执，回读一次且不重发', async (_, receipt) => {
  const vm = await show()
  saveRegistrationConfig.mockResolvedValueOnce(receipt)
  getRegistrationConfig.mockResolvedValueOnce(other)
  await vm.handleSave('requireApproval', false)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(getRegistrationConfig).toHaveBeenCalledTimes(2)
  expect(saveRegistrationConfig).toHaveBeenCalledOnce()
  expect(vm.config).toEqual(other.config)
})

test.each([
  ['顶层拒绝', () => ({ code: 403 })],
  ['内层拒绝', () => ({ ...saved, data: { code: 403 } })],
  ['HTTP 拒绝', () => Promise.reject({ response: { status: 403 } })]
])('保存%s后清除开关，不自动重新读取或继续保存', async (_, reply) => {
  const vm = await show()
  saveRegistrationConfig.mockImplementationOnce(reply)
  getRegistrationConfig.mockResolvedValueOnce(initial)
  await vm.handleSave('requireApproval', false)
  await flushPromises()
  expect(getRegistrationConfig).toHaveBeenCalledOnce()
  expect(vm.config).toBeNull()
  expect(wrapper.find('[role=switch]').exists()).toBe(false)
  expect(wrapper.get('.el-alert').text()).toContain('权限')
  await vm.handleSave('enabled', false)
  expect(saveRegistrationConfig).toHaveBeenCalledOnce()
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each([null, '', 123, ' ', 'a'.repeat(23), 'A'.repeat(24), 'b'.repeat(24) + '\n'])(
  '读取到明确无效的版本 %j 时不允许保存，重试成功才能编辑', async revision => {
    const vm = await show({ ...initial, revision })
    expect(wrapper.find('[role=switch]').exists()).toBe(false)
    await vm.handleSave('enabled', false)
    expect(saveRegistrationConfig).not.toHaveBeenCalled()
    getRegistrationConfig.mockResolvedValueOnce(initial)
    await wrapper.get('.read-failure button').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[role=switch]')).toHaveLength(2)
  }
)

test.each([original, 'legacy', 'absent'])('携带读取版本 %s，锁定到独立回读相符，下一次提交使用新版本', async revision => {
  const absent = revision === 'absent'
  const before = absent ? { ...other, revision, configured: false } : { ...initial, revision }
  const result = absent ? { ...initial, revision: replacement } : saved
  const vm = await show(before)
  if (absent) expect(wrapper.text()).toContain('尚未保存')
  const pending = Promise.withResolvers()
  saveRegistrationConfig.mockResolvedValueOnce(result)
  getRegistrationConfig.mockReturnValueOnce(pending.promise)
  const saving = absent ? vm.handleSave('enabled', true) : vm.handleSave('requireApproval', false)
  await flushPromises()
  expect(saveRegistrationConfig).toHaveBeenCalledWith({ ...result.config, revision })
  expect(getRegistrationConfig).toHaveBeenCalledTimes(2)
  expect(vm.saving).toBe(true)
  expect(vm.actions.has(absent ? 'enabled' : 'requireApproval')).toBe(false)
  expect(feedback.success).not.toHaveBeenCalled()
  await vm.handleSave('enabled', false)
  expect(saveRegistrationConfig).toHaveBeenCalledOnce()
  pending.resolve(result)
  await saving
  expect(vm.actions.has(absent ? 'enabled' : 'requireApproval')).toBe(true)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(vm.config).toEqual(result.config)
  expect(vm.saving).toBe(false)
  const latest = { ...result, revision: later, config: { ...result.config, enabled: false } }
  saveRegistrationConfig.mockResolvedValueOnce(latest)
  getRegistrationConfig.mockResolvedValueOnce(latest)
  await vm.handleSave('enabled', false)
  expect(saveRegistrationConfig).toHaveBeenLastCalledWith({ ...latest.config, revision: replacement })
  expect(feedback.announce).toHaveBeenCalledTimes(2)
  expect(vm.actions.has('enabled')).toBe(true)
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each([
  ['业务冲突', () => ({ code: 409 }), 'zh-CN', '已变更'],
  ['内层冲突', () => ({ ...saved, data: { code: 409 } }), 'zh-CN', '已变更'],
  ['HTTP 冲突', () => Promise.reject({ response: { status: 409 } }), 'en-US', 'changed']
])('%s展示冲突提示，刷新为最新设置且不重发', async (_, reply, locale, expected) => {
  const vm = await show(initial, locale)
  getRegistrationConfig.mockResolvedValueOnce(other)
  saveRegistrationConfig.mockImplementationOnce(reply)
  await vm.handleSave('requireApproval', false)
  expect(feedback.warning).toHaveBeenCalledWith(expect.stringContaining(expected), 'registration-requireApproval')
  expect(feedback.success).not.toHaveBeenCalled()
  expect(getRegistrationConfig).toHaveBeenCalledTimes(2)
  expect(saveRegistrationConfig).toHaveBeenCalledOnce()
  expect(vm.config).toEqual(other.config)
})

test.each([
  ['读取业务失败', { code: 500 }],
  ['版本丢失', { code: 0, config: saved.config }],
  ['相同版本内容不同', { ...saved, config: initial.config }],
  ['相同版本更新时间不同', { ...saved, config: { ...saved.config, updateTime: '时间不同' } }]
])('保存后回读%s时不显示成功，禁用旧配置直到重新读取', async (_, response) => {
  const vm = await show()
  saveRegistrationConfig.mockResolvedValueOnce(saved)
  getRegistrationConfig.mockResolvedValueOnce(response)
  await vm.handleSave('requireApproval', false)
  await flushPromises()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(vm.config).toBeNull()
  expect(wrapper.find('.read-failure').exists()).toBe(true)
  await vm.handleSave('enabled', false)
  expect(saveRegistrationConfig).toHaveBeenCalledOnce()
})

test('即使两次内容相同，版本已变化也不误报本次成功', async () => {
  const vm = await show()
  saveRegistrationConfig.mockResolvedValueOnce(saved)
  getRegistrationConfig.mockResolvedValueOnce({ ...saved, revision: later })
  await vm.handleSave('requireApproval', false)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.warning).toHaveBeenCalled()
  expect(vm.config).toEqual(saved.config)
})

test.each(['permission', 'session', 'unmount'])('回读期间 %s 变化，旧回执不能提示保存成功或恢复写入口', async action => {
  const vm = await show()
  const pending = Promise.withResolvers()
  saveRegistrationConfig.mockResolvedValueOnce(saved)
  getRegistrationConfig.mockReturnValueOnce(pending.promise)
  const saving = vm.handleSave('requireApproval', false)
  await flushPromises()
  if (action === 'unmount') {
    wrapper.unmount()
    wrapper = null
  } else if (action === 'permission') user.allowed = false
  else ++user.loginRevision
  pending.resolve(saved)
  await saving
  expect(feedback.success).not.toHaveBeenCalled()
  if (wrapper) {
    expect(vm.config).toBeNull()
    expect(wrapper.find('[role=switch]').exists()).toBe(false)
    await vm.handleSave('enabled', false)
    expect(saveRegistrationConfig).toHaveBeenCalledOnce()
  }
})

test('旧服务缺少版本字段时仍发送原有布尔字段，回执必须与提交一致', async () => {
  const vm = await show({ code: 0, config: initial.config })
  saveRegistrationConfig.mockResolvedValueOnce({ code: 0, config: saved.config })
  await vm.handleSave('requireApproval', false)
  expect(saveRegistrationConfig).toHaveBeenCalledWith(saved.config)
  expect(vm.actions.has('requireApproval')).toBe(true)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(vm.config).toEqual(saved.config)
  expect(getRegistrationConfig).toHaveBeenCalledOnce()
})

test('配置开关只提交一次，回读拒绝后移除编辑与重试入口', async () => {
  const vm = await show()
  const pending = Promise.withResolvers()
  saveRegistrationConfig.mockReturnValueOnce(pending.promise)
  getRegistrationConfig.mockResolvedValueOnce({ ...saved, data: { code: 403 } })
  await wrapper.findAll('.el-switch__core')[1].trigger('click')
  await flushPromises()
  expect(wrapper.findAll('[role=switch]').map(node => node.attributes('aria-disabled'))).toEqual(['true', 'true'])
  expect(saveRegistrationConfig).toHaveBeenCalledWith({ ...saved.config, revision: original })
  pending.resolve(saved)
  await flushPromises()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(vm.config).toBeNull()
  expect(wrapper.find('[role=switch], .read-failure button').exists()).toBe(false)
  expect(wrapper.get('.el-alert').text()).toContain('权限')
  expect(saveRegistrationConfig).toHaveBeenCalledOnce()
  expect(getRegistrationConfig).toHaveBeenCalledTimes(2)
})

test('回读未结束时发起新读取，旧请求迟到的拒绝不清空已核对的新配置', async () => {
  const vm = await show()
  const pending = Promise.withResolvers()
  saveRegistrationConfig.mockResolvedValueOnce(saved)
  getRegistrationConfig.mockReturnValueOnce(pending.promise).mockResolvedValueOnce(other)
  const saving = vm.handleSave('requireApproval', false)
  await flushPromises()
  await vm.loadConfig()
  pending.reject({ response: { status: 403 } })
  await saving
  expect(vm.config).toEqual(other.config)
  expect(vm.ready).toBe(true)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(getRegistrationConfig).toHaveBeenCalledTimes(3)
})

test.each([
  { ...initial, configured: false },
  { ...initial, revision: 'absent' },
  { ...other, revision: 'legacy', configured: false },
  { ...other, revision: 'absent', configured: false, config: { enabled: false, requireApproval: false } }
])('版本与配置是否存在或默认值不符时拒绝编辑 %#', async response => {
  const vm = await show(response)
  expect(wrapper.find('.read-failure').exists()).toBe(true)
  expect(vm.config).toBeNull()
  await vm.handleSave('enabled', true)
  expect(saveRegistrationConfig).not.toHaveBeenCalled()
})

test.each(['进入前', '编辑期间', '开始保存后'])('只撤回管理员标记，%s均禁止沿用原授权', async phase => {
  const gate = Promise.withResolvers()
  if (phase === '进入前') user.admin = false
  const vm = await show()
  const saving = phase === '开始保存后'
  if (saving) saveRegistrationConfig.mockReturnValueOnce(gate.promise)
  if (!saving) user.admin = false
  const pending = vm.handleSave('enabled', false)
  if (saving) {
    user.admin = false
    user.admin = true
    gate.resolve(other)
  }
  await pending
  await flushPromises()
  expect.soft(saveRegistrationConfig).toHaveBeenCalledTimes(saving ? 1 : 0)
  expect.soft(getRegistrationConfig).toHaveBeenCalledTimes(phase === '进入前' ? 0 : 1)
  expect(vm.config).toBeNull()
  expect(wrapper.find('[role=switch], .read-failure').exists()).toBe(false)
  expect(feedback.success).not.toHaveBeenCalled()
})
