import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { useUserStore } from '@/stores/user'
import { feedback } from '@/utils/feedback'
import request from '@/api/request'
import zh from '@/i18n/locales/zh-CN.json'
import Center from '@/views/settings/MCPManagement.vue'
import { platformTools } from '@/views/settings/mcp/catalog'
import Panel from '@/views/profile/MCPTokenPanel.vue'
import Drawer from '@/views/profile/MCPGrantDrawer.vue'
import { grant, policy, orgs, page, receipt, stubs } from './mcpFixtures'

vi.mock('vue-router', () => ({ onBeforeRouteLeave: vi.fn() }))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/composables/usePageRefresh', () => ({ usePageRefresh: vi.fn() }))

const path = '/settings-mcp'
const calls = url => request.post.mock.calls.filter(([key]) => key === url)
let user, wrapper, pinia

beforeEach(() => {
  localStorage.clear()
  Object.assign(localStorage, { token: 'session', role: 'superadmin', userId: 'a' })
  pinia = createPinia()
  setActivePinia(pinia)
  user = useUserStore()
  user.setManagedPaths([path])
  user.setMenuPaths([path])
  user.setAdminFlag(true)
  request.post.mockReset().mockImplementation(async (url, data) => {
    if (url === '/mcp/config/get') return policy
    if (url === '/user/token/list') return page()
    if (url === '/organization/list') return page(orgs)
    if (url === '/user/token/preview') return { code: 0, revision: 0, organizations: orgs, mcpTools: data.mcpTools }
    if (url === '/user/token/issue') return receipt(data)
    if (url === '/mcp/audit/list') return page([])
    throw new Error('Unexpected request')
  })
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  vi.restoreAllMocks()
  vi.unstubAllEnvs()
  localStorage.clear()
})

async function open(component) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  const props = component === Panel ? { formatTime: String } : {}
  wrapper = mount(component, { props, global: { plugins: [pinia, i18n, ElementPlus], stubs } })
  await flushPromises()
  return wrapper.vm
}

test.each(['组织读取', '授权复核', '密钥签发', '已展示密钥'])('撤回并马上恢复菜单权限，旧%s与凭据列表均失效', async step => {
  const panel = await open(Panel)
  expect(panel.rows).toHaveLength(1)
  const gate = Promise.withResolvers()
  if (step === '组织读取') request.post.mockReturnValueOnce(gate.promise)
  panel.editing = true
  await flushPromises()
  const drawer = wrapper.getComponent(Drawer).vm
  let response = page(orgs)
  let submit
  if (step !== '组织读取') {
    drawer.name = 'Reports'
    drawer.orgIds = grant.mcpOrgIds
    drawer.tools = grant.mcpTools
    await flushPromises()
    if (step === '授权复核') {
      request.post.mockReturnValueOnce(gate.promise)
      response = { code: 0, revision: 0, organizations: orgs, mcpTools: grant.mcpTools }
    }
    submit = drawer.submit()
    await flushPromises()
    if (step !== '授权复核') {
      response = receipt(drawer.review.payload)
      if (step === '密钥签发') request.post.mockReturnValueOnce(gate.promise)
      submit = drawer.submit()
      await flushPromises()
      if (step === '已展示密钥') expect(document.querySelector('.mcp-reveal input')?.value).toBe(response.token)
      expect(panel.locked).toBe(true)
    }
  }
  const count = request.post.mock.calls.length
  user.setMenuPaths([])
  expect(panel.secret).toBe('')
  expect(panel.editing).toBe(false)
  expect(panel.rows).toEqual([])
  user.setMenuPaths([path])
  gate.resolve(response)
  await submit
  await flushPromises()
  expect(request.post.mock.calls).toHaveLength(count)
  expect(document.querySelector('.mcp-reveal input')).toBeNull()
  expect(wrapper.findComponent(Drawer).exists()).toBe(false)
  expect(panel.canIssue).toBe(false)
})

test('服务设置全选只更新草稿，确认保存后重新打开回显全部工具', async () => {
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  vi.spyOn(feedback, 'banner').mockImplementation(() => {})
  request.post.mockResolvedValueOnce({ ...policy, config: { ...policy.config, allowedTools: [] }, grantableTools: [] })
  const center = await open(Center)
  center.settings = true
  await flushPromises()
  await wrapper.get('.select-all input').setValue(true)
  expect(center.draft.allowedTools).toEqual(policy.tools)
  expect(center.config.allowedTools).toEqual([])
  expect(calls('/mcp/config/save')).toHaveLength(0)
  request.post.mockResolvedValueOnce({ ...policy, config: { ...policy.config, revision: 1 } })
  await center.save()
  expect(confirm).toHaveBeenCalledOnce()
  expect(calls('/mcp/config/save')[0][1]).toEqual(policy.config)
  expect(center.settings).toBe(false)
  center.settings = true
  await flushPromises()
  expect(wrapper.get('.select-all input').element.checked).toBe(true)
  expect(wrapper.findAll('.tool-picker input:checked')).toHaveLength(policy.tools.length)
  expect(center.dirty).toBe(false)
})

test('凭据全选限定在可授权范围，选择组织和工具后仍需单独确认平台级授权', async () => {
  const tools = [...policy.tools, ...platformTools]
  const available = [policy.tools[0], ...platformTools.slice(0, 2)]
  const config = { ...policy, tools, config: { ...policy.config, allowedTools: tools }, grantableTools: available,
    toolGroups: [...policy.toolGroups, { id: 'platform', platform: true, tools: platformTools }] }
  request.post.mockResolvedValueOnce(page()).mockResolvedValueOnce(config)
  const panel = await open(Panel)
  panel.editing = true
  await flushPromises()
  const drawer = wrapper.getComponent(Drawer).vm
  drawer.name = 'Reports'
  await wrapper.get('.org-filter button').trigger('click')
  await wrapper.get('.select-all input').setValue(true)
  expect(drawer.orgIds).toEqual(grant.mcpOrgIds)
  expect(drawer.tools).toEqual(available)
  expect(drawer.canSubmit).toBe(false)
  await wrapper.get('.platform-confirm input').setValue(true)
  expect(drawer.canSubmit).toBe(true)
  await wrapper.get('.tool-picker input[value="get_platform_health"]').setValue(false)
  expect(drawer.canSubmit).toBe(false)
  await wrapper.get('.select-all input').setValue(true)
  expect(drawer.canSubmit).toBe(false)
  await wrapper.get('.platform-confirm input').setValue(true)
  request.post.mockResolvedValueOnce({ code: 0, revision: 1, organizations: orgs, platformSummary: true, mcpTools: available })
  await drawer.submit()
  expect(drawer.review.payload).toMatchObject({ mcpTools: available, orgIds: grant.mcpOrgIds, platformSummary: true })
  expect(calls('/user/token/issue')).toHaveLength(0)
})

test('发布服务设置期间切换账号，迟到的成功回执不能刷新、恢复配置或通知', async () => {
  vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  const banner = vi.spyOn(feedback, 'banner').mockImplementation(() => {})
  const vm = await open(Center)
  const gate = Promise.withResolvers()
  request.post.mockReturnValueOnce(gate.promise)
  vm.draft.enabled = false
  const pending = vm.save()
  await flushPromises()
  expect(calls('/mcp/config/save')).toHaveLength(1)
  expect(vm.saving).toBe(true)

  user.userId = 'b'
  gate.resolve({ ...policy, config: { ...policy.config, enabled: false, revision: 1 } })
  await pending
  await flushPromises()
  expect(vm.state).toBeNull()
  expect(vm.draft).toBeNull()
  expect(vm.endpoint).toBe('')
  expect(request.post.mock.calls.map(([url]) => url)).toEqual(['/mcp/config/get', '/mcp/config/save'])
  expect(banner).not.toHaveBeenCalled()
})

test('本机只读构建没有可复制地址、写入设置或签发入口，仅按需获取记录', async () => {
  vi.stubEnv('VITE_LOCAL_CONSOLE', '1')
  const vm = await open(Center)
  expect(vm.endpoint).toBe('')
  expect(vm.canCopy).toBe(false)
  expect(vm.canConfigure).toBe(false)
  expect(wrapper.text()).toContain('仅供查看')
  expect(wrapper.find('.profile-link').exists()).toBe(false)
  expect(calls('/mcp/audit/list')).toHaveLength(0)
  vm.audit = true
  await flushPromises()
  expect(request.post.mock.calls.map(([url]) => url)).toEqual(['/mcp/config/get', '/mcp/audit/list'])
})

test.each(['', 'https://user:pass@example.test/api/mcp'])('未配置有效公网地址时，禁止复制和自动拼接 %s', async publicEndpoint => {
  request.post.mockResolvedValueOnce({ ...policy, publicEndpoint })
  const vm = await open(Center)
  expect(vm.canCopy).toBe(false)
  expect(wrapper.get('.endpoint button').element.disabled).toBe(true)
  expect(wrapper.text()).toContain('未配置对外地址')
  expect(wrapper.text()).not.toMatch(/localhost|user:pass/)
})
