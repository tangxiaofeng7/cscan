import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import { reviewMCPGrant, mcpReceipt } from '@/views/profile/mcpGrant'
import { loadGrantOrganizations } from '@/composables/grantOrganizations'
import GrantOrganizationPicker from '@/components/common/GrantOrganizationPicker.vue'
import { grantReview, organizationGroups } from '@/views/profile/tokenAccess'
import { providerData, selection, publicEndpoint, toolStatus } from '@/views/settings/mcp/provider'
import { policy, receipt } from './mcpFixtures'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

const id = n => n.toString(16).padStart(24, '0')
const org = n => ({ id: id(n), name: 'Org ' + n, status: 'enable' })
const enabled = Array.from({ length: 100 }, (_, i) => org(i + 1))
const page = rows => ({ code: 0, total: rows.length, list: rows })
const catalog = organizationGroups([
  { value: 'user', actions: ['read'], routes: [{ method: 'POST', path: '/user', actions: ['read'] }] },
  { value: 'asset', actions: ['read', 'update'], routes: [
    { method: 'POST', path: '/list', actions: ['read'], orgBound: true },
    { method: 'POST', path: '/stat', actions: ['read'] },
    { method: 'POST', path: '/edit', actions: ['update'] }
  ] }
])
let wrapper
const plugins = () => [createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } }), ElementPlus]
beforeEach(() => { request.post.mockReset() })
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  vi.restoreAllMocks()
})

test('多页组织目录只提供启用项，后页的同名组织仍可按 ID 选择', async () => {
  const duplicate = { ...org(101), name: org(1).name }
  request.post.mockResolvedValueOnce({ ...page(enabled), total: 102 })
    .mockResolvedValueOnce({ ...page([duplicate, { ...org(102), status: 'disable' }]), total: 102 })
  const rows = await loadGrantOrganizations(() => true)
  expect(rows).toEqual([...enabled, duplicate])
  expect(request.post.mock.calls.map(([, payload]) => payload.page)).toEqual([1, 2])
  wrapper = mount(GrantOrganizationPicker, {
    props: { options: rows, modelValue: [] }, global: { plugins: plugins() }
  })
  await flushPromises()
  expect(wrapper.findAll('.org-grid code').map(x => x.text())).toEqual([id(1), id(101)])
  expect(wrapper.vm.canSelect).toBe(false)
  await wrapper.get('.org-filter input').setValue(id(101))
  await wrapper.get('.org-filter button').trigger('click')
  expect(wrapper.emitted('update:modelValue')).toEqual([[[id(101)]]])
  expect(request.post).toHaveBeenCalledTimes(2)
})

test.each([
  ['目录变化', { ...page([org(101), org(102)]), total: 102 }],
  ['跨页重复', { ...page([org(33)]), total: 101 }],
  ['缺失记录', { ...page([]), total: 101 }],
  ['内层拒绝', { code: 0, data: { ...page([org(101)]), total: 101, code: 403 } }]
])('组织分页遇到%s，不能使用部分结果', async (_, last) => {
  request.post.mockResolvedValueOnce({ ...page(enabled), total: 101 }).mockResolvedValueOnce(last)
  await expect(loadGrantOrganizations(() => true)).rejects.toBeDefined()
})

test('会话变化后丢弃在途的组织目录', async () => {
  request.post.mockResolvedValueOnce(page(enabled))
  expect(await loadGrantOrganizations(() => false)).toEqual([])
})

test('目录移除组织后原选择立即失效，超出上限不能批量勾选', async () => {
  wrapper = mount(GrantOrganizationPicker, {
    props: { limit: 2, options: enabled, modelValue: [id(1), id(2)] }, global: { plugins: plugins() }
  })
  await flushPromises()
  expect(wrapper.emitted('valid').at(-1)).toEqual([true])
  await wrapper.setProps({ options: enabled.slice(1) })
  expect(wrapper.emitted('valid').at(-1)).toEqual([false])
  expect(wrapper.get('.org-warning').text()).toContain('移除')
  expect(wrapper.get('.org-filter button').element.disabled).toBe(true)
  await wrapper.setProps({ modelValue: [id(2)] })
  expect(wrapper.emitted('valid').at(-1)).toEqual([true])
})

const preview = { code: 0, organizations: [org(2), org(1)], routes: ['POST /list'] }
const payload = { resourceMode: 'organizations', orgIds: [id(1), id(2)], scopes: ['asset:read'] }

test('组织目录只保留可隔离的接口与动作，复核允许组织顺序不同', () => {
  expect(catalog).toHaveLength(1)
  expect(catalog[0].actions).toEqual(['read'])
  expect(catalog[0].routes).toHaveLength(1)
  expect(grantReview({ code: 0, data: preview }, payload, catalog)).toMatchObject({ payload, organizations: preview.organizations })
})

test.each([
  ['组织被替换', { organizations: [org(2), org(3)] }],
  ['重复组织', { organizations: [org(2), org(2)] }],
  ['停用组织', { organizations: [org(2), { ...org(1), status: 'disable' }] }],
  ['缺少组织', { organizations: [] }],
  ['跨范围接口', { routes: ['POST /list', 'POST /stat'] }],
  ['接口被替换', { routes: ['POST /stat'] }],
  ['接口重复', { routes: ['POST /list', 'POST /list'] }],
  ['内层拒绝', { data: { ...preview, code: 403 } }]
])('复核发现%s时拒绝进入签发步骤', (_, change) => {
  expect(() => grantReview({ ...preview, ...change }, payload, catalog)).toThrow()
})

const grant = { kind: 'mcp', name: 'ARTEX', orgIds: payload.orgIds, mcpTools: ['list_tasks', 'get_task'], expiresAt: 0 }
const reviewed = { code: 0, organizations: preview.organizations, mcpTools: [...grant.mcpTools].reverse(), revision: 0 }

test('MCP 仅核对组织与工具的集合，签发沿用策略版本零', () => {
  const result = reviewMCPGrant(reviewed, grant)
  expect(result.payload).toEqual({ ...grant, reviewedRevision: 0 })
  const response = receipt(result.payload)
  expect(mcpReceipt(response, result.payload)).toBe(response.token)
})

test.each([
  { revision: -1 }, { revision: undefined }, { code: 403 }, { data: { code: 409 } },
  { organizations: [org(2), org(3)] }, { organizations: [org(1), org(1)] },
  { organizations: [org(1), { ...org(2), status: 'disable' }] },
  { mcpTools: ['list_tasks', 'list_tasks'] }, { mcpTools: ['get_task', 'list_assets'] }
])('MCP 复核结果与申请不符时拒绝签发 %#', change => {
  expect(() => reviewMCPGrant({ ...reviewed, ...change }, grant)).toThrow()
})

test.each([
  { token: ' ' }, { kind: 'api' }, { data: { code: 403 } }, { prefix: 'invalid' }, { name: 'other' },
  { expiresAt: 1 }, { orgIds: [] }, { mcpTools: [] }, { id: '' }
])('用途、密钥或范围不一致时不展示秘密 %#', change => {
  expect(() => mcpReceipt({ ...receipt(grant), ...change }, grant)).toThrow()
})

test.each(['http://host/api/mcp', 'https://user@host/api/mcp', 'https://host/api/mcp?secret',
  '/api/mcp', 'https://host/api/mcp#fragment', 'https://host/other/../api/mcp', 'https://host/api/mcp/legacy'
])('拒绝不可信的对外地址 %s', raw => expect(publicEndpoint(raw)).toBe(''))

test('原始明细受网络限制，授权工具还受平台开关和依赖限制', () => {
  expect(selection(['get_asset_detail', 'list_tasks'])).toEqual(['list_tasks'])
  const summary = providerData({ ...policy, detailTransport: false })
  expect(summary.grantableTools).toEqual(policy.tools.slice(0, 7))
  expect(toolStatus(summary, policy.toolGroups[3])).toBe('limited')
  expect(providerData({ ...policy, config: { ...policy.config, enabled: false } }).grantableTools).toEqual([])
  expect(providerData(policy, true)).toMatchObject({ publicEndpoint: '', grantableTools: [], canConfigure: false })
})

test.each([
  { grantableTools: ['extra'] }, { tools: [] }, { toolGroups: [...policy.toolGroups, policy.toolGroups[0]] },
  { grantableTools: ['list_tasks', 'list_tasks'] }, { config: { enabled: true, allowedTools: ['get_asset_detail'], revision: 0 } }
])('拒绝不完整或互相矛盾的工具目录 %#', change => {
  expect(() => providerData({ ...policy, ...change })).toThrow()
})
