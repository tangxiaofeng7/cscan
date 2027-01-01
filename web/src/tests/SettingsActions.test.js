import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { flushPromises, mount } from '@vue/test-utils'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import MCPManagement from '@/views/settings/MCPManagement.vue'
import { policy as enabled, stubs as mcpStubs } from './mcpFixtures'
import ThemeSwitcher from '@/components/ThemeSwitcher.vue'
import Worker from '@/views/Worker.vue'
import BrandingConfig from '@/views/settings/BrandingConfig.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('vue-router', () => ({ onBeforeRouteLeave: vi.fn(), onBeforeRouteUpdate: vi.fn() }))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({
  token: 'fixture', userId: 'admin', role: 'admin', isAdmin: true, canAccess: () => true, isCurrentLogin: () => true
}) }))

let wrapper
const policy = { ...enabled, grantableTools: [], config: { enabled: false, allowedTools: [], revision: 1 } }

beforeEach(() => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  vi.spyOn(feedback, 'error').mockImplementation(() => {})
  vi.spyOn(feedback, 'banner').mockImplementation(() => {})
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
  vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  request.post.mockReset().mockResolvedValue({ code: 0, list: [], total: 0 })
})

afterEach(() => {
  wrapper?.unmount()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  localStorage.clear()
})

async function display(component, stubs = {}) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  wrapper = mount(component, { global: { plugins: [i18n, createPinia(), ElementPlus], stubs } })
  await flushPromises()
  return wrapper.vm
}

test('普通管理员只看到可用范围，迟到的选择事件不会留下草稿', async () => {
  request.post.mockResolvedValueOnce({ ...policy, canConfigure: false })
  const view = await display(MCPManagement, mcpStubs)
  expect(wrapper.text()).not.toContain('服务设置')
  expect(wrapper.findAll('.el-checkbox input')).toHaveLength(0)
  view.setTools(['list_assets'])
  expect(view.draft.allowedTools).toEqual([])
  expect(view.dirty).toBe(false)
})

test('MCP 配置保存失败时保留草稿，只提示一次保存问题', async () => {
  request.post.mockResolvedValueOnce(policy)
  const view = await display(MCPManagement, mcpStubs)
  view.setTools(['list_assets'])
  request.post.mockRejectedValueOnce(new Error('private-diagnostic'))
  await view.save()
  expect(request.post).toHaveBeenLastCalledWith('/mcp/config/save', expect.any(Object), { silentError: true })
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(expect.stringContaining('保存'), 'mcp-policy')
  expect(view.dirty).toBe(true)
  expect(view.saving).toBe(false)
  request.post.mockRejectedValueOnce({ sessionExpiredHandled: true })
  await view.save()
  expect(feedback.error).toHaveBeenCalledTimes(1)
})

test('策略保存中途权限撤回时，不重复提交或恢复服务配置', async () => {
  const response = Promise.withResolvers()
  request.post.mockResolvedValueOnce(policy).mockReturnValueOnce(response.promise)
  const view = await display(MCPManagement, mcpStubs)
  view.setTools(['list_assets', 'get_asset_detail'])
  const saving = view.save()
  await flushPromises()
  await view.save()
  wrapper.unmount()
  wrapper = null
  response.resolve(enabled)
  await saving
  expect(request.post).toHaveBeenCalledTimes(2)
  expect(feedback.banner).not.toHaveBeenCalled()
})

test.each([false, true])('主题关闭动画期间重复点击只保存一次，全站模式 %s', async shared => {
  const view = await display(ThemeSwitcher, {
    ApplicationSettings: true, AppDrawer: { template: '<div><slot name="footer"/></div>' }
  })
  view.show()
  await view.finish(shared)
  await view.finish(shared)
  expect(feedback.success).toHaveBeenCalledTimes(shared ? 0 : 1)
  expect(feedback.banner).toHaveBeenCalledTimes(shared ? 1 : 0)
  expect(request.post.mock.calls.filter(([url]) => url === '/theme/config/save')).toHaveLength(shared ? 1 : 0)
})

test('重启确认按节点禁止重复发送，失败后可重新确认', async () => {
  request.post.mockResolvedValueOnce({ code: 0, list: [{ name: 'fixture', status: 'running' }] })
  const view = await display(Worker)
  const gate = Promise.withResolvers()
  request.post.mockClear().mockReturnValueOnce(gate.promise)
  const first = view.restartWorker('fixture')
  const second = view.restartWorker('fixture')
  expect(request.post).toHaveBeenCalledTimes(1)
  gate.reject({ response: { status: 503 } })
  await Promise.all([first, second])
  request.post.mockResolvedValueOnce({ code: 503 })
  await view.restartWorker('fixture')
  expect(request.post).toHaveBeenCalledTimes(2)
})

test.each(['restart', 'concurrency'])('节点操作 %s 失败仅显示一条本地化提示', async operation => {
  const row = { name: 'local', status: 'running', concurrency: 1 }
  request.post.mockResolvedValueOnce({ code: 0, list: [row] })
  const view = await display(Worker)
  request.post.mockRejectedValueOnce({ response: { status: 503 } })
  if (operation === 'restart') await view.restartWorker(row.name)
  if (operation === 'concurrency') {
    view.openConcurrencyDialog(row)
    await view.submitConcurrency()
  }
  expect(request.post).toHaveBeenLastCalledWith('/worker/' + operation, expect.any(Object), { silentError: true })
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.error.serviceUnavailable)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('跨日节点日志保留日期和时区', async () => {
  request.post.mockResolvedValueOnce({ code: 0, list: [{ name: 'fixture', status: 'offline' }] })
  await display(Worker)
  request.post.mockResolvedValueOnce({ code: 0, list: [
    { ts: '2026-12-25T08:10:01.100+08:00', msg: 'first' },
    { ts: '2026-12-26 08:10:01', msg: 'second' }
  ] })
  await wrapper.get('.worker-table button[aria-haspopup="dialog"]').trigger('click')
  await flushPromises()
  expect(wrapper.findAll('.log-time').map(row => row.attributes('title'))).toEqual([
    '2026-12-25 08:10:01.100+08:00', '2026-12-26 08:10:01'
  ])
})

test('节点并发数编辑入口是包含节点名称的原生按钮', async () => {
  request.post.mockResolvedValueOnce({ code: 0, list: [
    { name: 'fixture', status: 'running', concurrency: 1, cpuLoad: 0, memUsed: 0 }
  ] })
  await display(Worker)
  const button = wrapper.get('.worker-table .concurrency-cell button')
  expect(button.attributes('aria-label')).toContain('fixture')
  expect(button.element.disabled).toBe(false)
  expect(button.element.tabIndex).toBe(0)
})

test('品牌编辑阻止非图片和解码失败的文件，晚到的解码不能提交', async () => {
  request.post.mockResolvedValueOnce({ code: 0, config: { logoData: '', title: 'fixture' } })
  const view = await display(BrandingConfig)
  const gate = Promise.withResolvers()
  const decode = vi.fn().mockRejectedValueOnce(new Error('decode')).mockReturnValueOnce(gate.promise).mockResolvedValueOnce()
  vi.stubGlobal('Image', class { decode = decode })
  const release = vi.spyOn(URL, 'revokeObjectURL')
  const image = new File(['fixture'], 'sample.png', { type: 'image/png' })
  expect(await view.handleBrandingLogoBeforeUpload(new File(['text'], 'false.png', { type: 'text/plain' }))).toBe(false)
  expect(await view.handleBrandingLogoBeforeUpload(image)).toBe(false)
  const late = view.handleBrandingLogoBeforeUpload(image)
  expect(view.logoReading).toBe(true)
  expect(await view.handleBrandingLogoBeforeUpload(image)).toBe(true)
  gate.resolve()
  expect(await late).toBe(false)
  expect(release).toHaveBeenCalledTimes(3)
  expect(feedback.error).toHaveBeenCalledTimes(2)
  expect(view.brandingForm.logoData).toBe('')
})

test('品牌保存参数错误给出可操作的本地化原因，不显示内部诊断', async () => {
  request.post.mockResolvedValueOnce({ code: 0, config: { logoData: '', title: 'fixture' } })
  const view = await display(BrandingConfig)
  view.brandingForm.title = 'draft'
  request.post.mockRejectedValueOnce({ response: { status: 400, data: { msg: 'private' } } })
  await view.handleBrandingSave()
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(expect.stringMatching(/标题.*32.*图片/), 'branding')
  expect(feedback.error.mock.calls[0][0]).not.toContain('private')
  expect(view.brandingForm.title).toBe('draft')
  expect(view.locked).toBe(false)
})
