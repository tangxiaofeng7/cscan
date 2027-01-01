import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import { useUserStore } from '@/stores/user'
import { clearMCPJobs, rememberMCPJob } from '@/utils/mcpJobReferences'
import { jobTools, reconTools } from '@/views/settings/mcp/catalog'
import Panel from '@/views/profile/MCPTokenPanel.vue'
import Drawer from '@/views/profile/MCPGrantDrawer.vue'
import { grant, policy, orgs, page, receipt, stubs } from './mcpFixtures'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: vi.fn() }))
const calls = url => request.post.mock.calls.filter(([key]) => key === url).map(([, body]) => body)
const list = '/user/token/list'
const preview = '/user/token/preview'
const issue = '/user/token/issue'
const status = '/user/token/setStatus'
let wrapper, user

beforeEach(() => {
  user = reactive({ userId: 'a', role: 'superadmin', canAccess: () => true, isCurrentLogin: () => true })
  useUserStore.mockReturnValue(user)
  request.post.mockReset().mockImplementation(async (url, payload) => {
    if (url === '/mcp/config/get') return policy
    if (url === list) return page()
    if (url === '/organization/list') return page(orgs)
    if (url === preview) return { code: 0, organizations: orgs, mcpTools: payload.mcpTools, revision: 0 }
    if (url === issue) return receipt(payload)
    if (url === status) return { code: 0 }
    throw new Error('Unexpected request')
  })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  clearMCPJobs()
  vi.unstubAllGlobals()
  vi.useRealTimers()
  vi.restoreAllMocks()
})

async function open(locale = 'zh-CN') {
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  wrapper = mount(Panel, { props: { formatTime: String }, global: { plugins: [i18n, ElementPlus], stubs } })
  await flushPromises()
  return wrapper.vm
}
async function edit() {
  const panel = await open()
  await wrapper.get('header button').trigger('click')
  await flushPromises()
  const drawer = wrapper.getComponent(Drawer).vm
  drawer.name = '  ARTEX '
  drawer.orgIds = grant.mcpOrgIds
  drawer.tools = grant.mcpTools
  await flushPromises()
  expect(drawer.canSubmit).toBe(true)
  return { panel, drawer }
}

test('本人可按类别复制最近的已绑定编号，查看全部账号或切换身份时隐藏', async () => {
  const owner = { authenticated: true, id: user.userId }
  const id = '1b8b536c-a39d-4415-8af0-cd83b95d9951'
  const other = '54136913-4a5e-403f-8e3f-0db3eeeb121d'
  const path = '/fingerprint/batchValidate'
  const data = { code: 0, taskId: id, mcpBound: true, msg: 'private-data' }
  rememberMCPJob({ ...owner, path }, { ...data, taskId: other })
  rememberMCPJob({ ...owner, path }, data)
  rememberMCPJob({ ...owner, path: '/poc/batchValidate' }, { ...data, batchId: other })
  const tools = [...policy.tools, jobTools[0]]
  const enabled = { ...policy, config: { ...policy.config, allowedTools: tools }, tools, grantableTools: tools,
    toolGroups: [...policy.toolGroups, { id: 'jobs', tools: [jobTools[0]], personal: true }] }
  request.post.mockImplementation(async url => url === '/mcp/config/get' ? enabled : page())
  const writeText = vi.fn().mockResolvedValue(undefined)
  vi.stubGlobal('navigator', { clipboard: { writeText } })
  const panel = await open()
  const box = wrapper.get('.job-references')
  expect(box.text()).toContain('本人作业编号')
  expect(box.text()).toContain('taskId ' + id)
  expect(box.text()).not.toContain(other)
  expect(box.text()).not.toContain('private-data')
  await box.get('button').trigger('click')
  await flushPromises()
  expect(writeText).toHaveBeenCalledWith(id)
  expect(box.text()).toContain('已复制')
  panel.owners(true)
  await flushPromises()
  expect(wrapper.text()).not.toContain(id)
  await panel.owners(false)
  await flushPromises()
  expect(wrapper.text()).toContain(id)
  user.userId = 'different'
  await flushPromises()
  expect(wrapper.text()).not.toContain(id)
  expect(calls(issue)).toEqual([])
})

test('一个接入方一次多组织授权，复核后保留绝对过期时间和零版本，关闭即销毁密钥', async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date(1700000000000))
  const { panel, drawer } = await edit()
  await drawer.submit()
  const expected = { kind: 'mcp', name: 'ARTEX', mcpTools: grant.mcpTools, orgIds: grant.mcpOrgIds,
    expiresType: 'custom', expiresAt: 1700000000 + 30 * 86400 }
  expect(calls(preview)).toEqual([expected])
  expect(wrapper.text()).toContain('上海')
  expect(wrapper.text()).toContain('list_tasks')
  vi.setSystemTime(new Date(1700000050000))
  await Promise.all([drawer.submit(), drawer.submit()])
  await flushPromises()
  expect(calls(issue)).toEqual([{ ...expected, reviewedRevision: 0 }])
  expect(calls(list)).toHaveLength(2)
  expect(panel.locked).toBe(true)
  const field = document.querySelector('.mcp-reveal input')
  expect(field.type).toBe('password')
  expect(field.value).toBe(receipt(expected).token)
  panel.forget()
  expect(panel.secret).toBe('')
  await flushPromises()
  expect(document.querySelector('.mcp-reveal input')).toBeNull()
  expect(panel.locked).toBe(false)
  expect(wrapper.text()).not.toContain('cscan_mcp_')
})

test.each(['permanent', 'custom'])('支持 %s 期限，非法时间不降级为永久', async duration => {
  const { drawer } = await edit()
  drawer.duration = duration
  if (duration === 'custom') {
    drawer.date = new Date(1)
    await drawer.submit()
    expect(calls(preview)).toEqual([])
    drawer.date = new Date(Date.now() + 60000)
  }
  await drawer.submit()
  expect(calls(preview)[0].expiresAt).toBe(duration === 'permanent' ? 0 : Math.floor(drawer.date.getTime() / 1000))
  expect(calls(preview)[0].expiresType).toBe(duration)
})

test('名称只接受有效 UTF-8 长度和非密钥内容', async () => {
  const { drawer } = await edit()
  drawer.name = '测'.repeat(86)
  await drawer.submit()
  expect(drawer.error).toContain('256')
  drawer.name = 'cscan_mcp_fixture'
  await drawer.submit()
  expect(calls(preview)).toEqual([])
  drawer.name = ' ' + '测'.repeat(85) + 'a '
  await drawer.submit()
  expect(calls(preview)).toHaveLength(1)
})

test.each([
  [{ code: 409 }, '变化'], [{ code: 0, token: 'invalid' }, '未确认签发结果'],
  [{ code: 0, data: { code: 403 }, token: 'invalid' }, '变化'],
  [{ code: 400, msg: '每个用户最多 10 个有效 Token' }, '上限']
])('策略冲突、无效回执和配额冲突要求重新核对，不复用秘密 %#', async (response, message) => {
  const { panel, drawer } = await edit()
  await drawer.submit()
  request.post.mockResolvedValueOnce(response)
  await drawer.submit()
  await flushPromises()
  expect(panel.notice).toContain(message)
  expect(panel.secret).toBe('')
  expect(panel.editing).toBe(false)
  expect(calls('/mcp/config/get')).toHaveLength(2)
  expect(calls(issue)).toHaveLength(1)
})

test('卸载后的签发回执不重新展示或再请求列表', async () => {
  const { drawer } = await edit()
  await drawer.submit()
  const gate = Promise.withResolvers()
  request.post.mockReturnValueOnce(gate.promise)
  const submit = drawer.submit()
  wrapper.unmount()
  wrapper = null
  gate.resolve(receipt(calls(issue)[0]))
  await submit
  expect(calls(list)).toHaveLength(1)
  expect(document.querySelector('.mcp-reveal')).toBeNull()
})

test.each([
  ['zh-CN', '原值读取授权', '当前可用范围取决于凭据状态', '提取原文和请求响应'],
  ['en-US', 'Raw data grant', 'Current access depends on credential status', 'extracted values, requests and responses']
])('%s 按凭据快照提示原值授权，恢复前再次提示，区分当前可用范围', async (locale, badge, limits, warning) => {
  const paused = { ...grant, id: 'paused', status: 'disable', mcpTools: ['list_surface_sensitive_info'] }
  // The stored grant includes a tool that is no longer in the current policy.
  request.post.mockResolvedValueOnce(page([paused, grant]))
  await open(locale)
  const [record, ordinary] = wrapper.findAll('.grant')
  expect(record.get('.grant-head').text()).toContain(badge)
  expect(record.get('details').text()).toContain(limits)
  expect(record.get('details').text()).toContain(warning)
  expect(ordinary.text()).not.toContain(badge)
  expect(ordinary.text()).not.toContain(warning)
  await record.get('button').trigger('click')
  await flushPromises()
  const dialog = document.querySelector('.el-dialog')
  expect(dialog.textContent).toContain(warning)
  expect(calls(status)).toEqual([])
  dialog.querySelector('.el-dialog__footer button:last-child').click()
  await flushPromises()
  expect(calls(status)).toEqual([{ kind: 'mcp', id: paused.id, revision: paused.revision, status: 'enable' }])
})

test('原值和两类本人授权同时可见，停用无需额外确认', async () => {
  const mixed = { ...grant, mcpTools: ['list_surface_js', jobTools[0], reconTools[0]] }
  request.post.mockResolvedValueOnce(page([mixed]))
  await open()
  const header = wrapper.get('.grant-head')
  for (const label of ['原值读取授权', '本人作业', '本人检索与规划']) expect(header.text()).toContain(label)
  await header.get('button').trigger('click')
  await flushPromises()
  const dialog = document.querySelector('.el-dialog')
  expect(dialog.textContent).toContain('停用后')
  expect(dialog.textContent).not.toContain('提取原文和请求响应')
  dialog.querySelector('.el-dialog__footer button:last-child').click()
  await flushPromises()
  expect(calls(status)).toEqual([{ kind: 'mcp', id: grant.id, revision: grant.revision, status: 'disable' }])
})

test('只允许超级管理员紧急停用他人凭据，版本冲突时重新读取相同视图', async () => {
  const panel = await open()
  const other = { ...grant, userId: 'other', owner: 'Other', canEdit: false }
  request.post.mockResolvedValueOnce(page([other]))
  panel.owners(true)
  await flushPromises()
  expect(wrapper.text()).toContain('Other')
  expect(panel.canToggle({ ...other, status: 'disable' })).toBe(false)
  await wrapper.get('.grant button').trigger('click')
  request.post.mockResolvedValueOnce({ code: 409 }).mockResolvedValueOnce(page([{ ...other, status: 'disable' }]))
  await Promise.all([panel.changeStatus(), panel.changeStatus()])
  expect(calls(status)).toEqual([{ kind: 'mcp', id: grant.id, revision: 0, status: 'disable' }])
  expect(calls(list).at(-1).allOwners).toBe(true)
  expect(panel.notice).toContain('变更')
  expect(wrapper.find('.grant button').exists()).toBe(false)
})

test('普通管理员仅加载本人列表，历史凭据展示旧地址和失效组织', async () => {
  user.role = 'admin'
  request.post.mockResolvedValueOnce(page([{ ...grant, legacy: true, serviceId: 'old', serviceActive: false,
    organizations: [orgs[0], { ...orgs[1], status: 'disable' }] }]))
  const panel = await open()
  panel.owners(true)
  expect(calls(list)).toEqual([{ kind: 'mcp', page: 1, pageSize: 10, keyword: '', allOwners: false }])
  expect(wrapper.text()).toContain('/api/mcp/old')
  expect(wrapper.text()).toContain('原服务已暂停')
  expect(wrapper.text()).toContain('不可用')
  expect(wrapper.text()).not.toContain('全部持有人')
})

test.each([{ mcpTools: undefined }, { mcpTools: ['list_surface_js'] }])('授权快照无法核实时允许停用，不能恢复或显示未经核实的工具 %#', async ({ mcpTools }) => {
  const damaged = { ...grant, unverified: true, mcpTools }
  request.post.mockResolvedValueOnce(page([damaged]))
  const panel = await open()
  expect(panel.failure).toBe('')
  expect(wrapper.get('.grant').text()).toContain('需更换')
  expect(wrapper.get('.grant').text()).toContain('访问已阻止')
  expect(wrapper.get('.grant').text()).not.toContain('原值读取授权')
  expect(wrapper.find('details').exists()).toBe(false)
  expect(panel.canToggle(panel.rows[0])).toBe(true)
  request.post.mockResolvedValueOnce(page([{ ...damaged, status: 'disable' }]))
  await panel.reload()
  expect(panel.canToggle(panel.rows[0])).toBe(false)
  expect(wrapper.find('.grant button').exists()).toBe(false)
})

test('本人到期释放配额，其他持有人的密钥到期不改变用量，无轮询', async () => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
  vi.setSystemTime(new Date(1700000000000))
  const panel = await open()
  request.post.mockResolvedValueOnce({ ...page([
    { ...grant, expiresAt: 1700000001, canEdit: false, id: 'foreign', userId: 'other' },
    { ...grant, expiresAt: 1700000002 }
  ]), used: 10 })
  panel.owners(true)
  await flushPromises()
  expect(panel.quotaFull).toBe(true)
  expect(panel.canIssue).toBe(false)
  vi.advanceTimersByTime(1001)
  expect(panel.usedCount).toBe(10)
  vi.advanceTimersByTime(1000)
  expect(panel.usedCount).toBe(9)
  expect(panel.canIssue).toBe(true)
  expect(panel.canToggle(panel.rows[1])).toBe(false)
  expect(calls(list)).toHaveLength(2)
})

test('未提交关键词不进入分页与重试，过时响应不会覆写新结果', async () => {
  const panel = await open()
  const slow = Promise.withResolvers()
  request.post.mockReturnValueOnce(slow.promise)
  panel.query = 'old'
  const pending = panel.search()
  panel.query = 'new'
  await panel.search()
  slow.resolve({ code: 403 })
  await pending
  expect(panel.failure).toBe('')
  panel.query = 'draft'
  request.post.mockRejectedValueOnce({ response: { status: 503 } })
  await panel.loadPage(2)
  expect(panel.rows).toEqual([])
  expect(panel.canIssue).toBe(false)
  request.post.mockResolvedValueOnce({ ...page(), total: 11 })
  await panel.reload()
  expect(calls(list).at(-1)).toMatchObject({ page: 2, keyword: 'new' })
  expect(panel.rows).toHaveLength(1)
})

test.each([
  { ...page(), data: { code: 403 } }, { ...page(), total: 2 }, { ...page(), used: -1 },
  page([{ ...grant, userId: 'other' }]), page([{ ...grant, revision: null }]),
  page([{ ...grant, organizations: [] }]), page([{ ...grant, mcpTools: null }])
])('不完整列表及非本人数据不显示或授权 %#', async response => {
  request.post.mockResolvedValueOnce(response)
  const panel = await open()
  expect(panel.failure).toBeTruthy()
  expect(panel.rows).toEqual([])
  expect(panel.canIssue).toBe(false)
})
