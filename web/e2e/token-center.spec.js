import { expect, test } from './fixtures/offline-page.js'
import { grant, policy, receipt as makeReceipt } from '../src/tests/mcpFixtures.js'

test.use({ serviceWorkers: 'block', reducedMotion: 'reduce' })

const groups = [
  { value: 'user', actions: ['read'], routes: [
    { method: 'POST', path: '/api/v1/user/profile/get', actions: ['read'] }
  ] },
  { value: 'organization', actions: ['read', 'create'], routes: [
    { method: 'POST', path: '/api/v1/organization/list', actions: ['read'] },
    { method: 'POST', path: '/api/v1/organization/save', actions: ['create'] }
  ] }
]
const org = { id: 'org-1', name: 'North', status: 'enable' }
const tools = ['list_projects', 'list_tasks', 'list_assets', 'get_asset_detail']
const surface = ['list_surface_services', 'list_surface_directories', 'list_surface_js',
  'list_surface_sensitive_info', 'list_surface_vulnerabilities']
const client = { ...grant, id: 'client-1', name: 'Reporting app', userId: 'account', revision: 1, owner: 'Taylor',
  mcpOrgIds: [org.id], organizations: [org] }
const config = { ...policy, config: { enabled: true, allowedTools: tools, revision: 1 }, grantableTools: tools }
function surfacePolicy(allowedTools) {
  return {
    ...config, detailTransport: false, tools: [...config.tools, ...surface],
    toolGroups: [...config.toolGroups, { id: 'surface', tools: surface }],
    config: { ...config.config, allowedTools }, grantableTools: allowedTools
  }
}
const button = (element, name) => element.getByRole('button', { name, exact: true })
const dialog = (page, name) => page.getByRole('dialog', { name, exact: true })

async function open({ page, baseURL }, path, { role = 'admin', locale = 'zh-CN', provider = config } = {}) {
  const calls = []
  const paths = ['/settings-mcp']
  const isAdmin = role !== 'user'
  await page.addInitScript(state => Object.assign(localStorage, state), {
    token: 'fixture', userId: 'account', username: 'Taylor', locale, role, isAdmin: isAdmin ? '1' : '0'
  })
  const personal = [
    { id: 'api-1', name: 'Daily export', prefix: 'cscan_pat_abc', status: 'enable', scopes: ['user:read', 'organization:read'] },
    { id: 'api-2', name: 'Legacy', prefix: 'cscan_pat_old', status: 'enable', scopes: ['*'], expiresAt: 1 }
  ]
  const clients = [{ ...client }]
  const replies = {
    'role/menus/sync': { isAdmin, allPaths: ['/dashboard', ...paths], menuPaths: paths },
    'theme/config/get': { config: { theme: 'light' } },
    'user/profile/get': { id: 'account', username: 'Taylor', status: 'enable', role },
    'user/token/scopes': { groups },
    'user/token/create': { token: 'personal-receipt' },
    'organization/list': { list: [org], total: 1 },
    'mcp/config/get': { ...provider, canConfigure: role === 'superadmin' },
    'mcp/audit/list': { total: 1, list: [{ id: 'event', action: 'client.disable', outcome: 'success', at: 1720000000 }] }
  }
  await page.route('**/*', route => {
    const req = route.request()
    const url = new URL(req.url())
    if (url.origin !== new URL(baseURL).origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    const key = url.pathname.replace(/^\/api\/v1\//, '')
    const body = req.postData() ? req.postDataJSON() : {}
    calls.push({ key, body })
    if (key === 'user/token/create') personal.unshift({ id: 'api-3', status: 'enable', ...body })
    if (key === 'user/token/preview') replies[key] = { organizations: [org], mcpTools: body.mcpTools, revision: 1 }
    if (key === 'user/token/issue') {
      clients.unshift({ ...client, ...body, id: 'issued', mcpOrgIds: body.orgIds })
      replies[key] = makeReceipt(body)
    }
    if (key === 'user/token/setStatus') clients.find(row => row.id === body.id).status = body.status
    if (key === 'mcp/config/save') replies[key] = { ...provider, config: { ...body, revision: 2 }, grantableTools: body.allowedTools }
    if (key === 'user/token/list') replies[key] = body.kind === 'mcp'
      ? { total: clients.length, list: clients, used: 1 + clients.filter(row => row.status === 'enable').length, limit: 10 }
      : { list: [...personal, { ...client, scopes: ['mcp:read'] }], used: personal.length, limit: 10 }
    return route.fulfill({ json: { code: 0, done: true, ...replies[key] } })
  })
  await page.goto(path)
  return key => calls.filter(call => call.key === key).map(call => call.body)
}

test('账号菜单直达 API Token，刷新保留页签，列表和默认签发仅使用个人权限', async ({ page, baseURL }) => {
  const calls = await open({ page, baseURL }, '/profile')
  await page.locator('.user-info').click()
  await page.getByRole('menuitem', { name: 'API Token', exact: true }).click()
  await expect(page).toHaveURL(/\/profile\?tab=token$/)
  const panel = page.locator('.token-table')
  await expect(panel).toContainText('Daily export')
  await page.reload()
  await expect(page.locator('#tab-token')).toHaveAttribute('aria-selected', 'true')
  await expect(panel.locator('tbody tr')).toHaveCount(2)
  await expect(panel).not.toContainText(client.name)
  await expect(panel).toContainText('已过期')
  await panel.getByPlaceholder('搜索名称或前缀').fill('ABC')
  await expect(panel.locator('tbody tr')).toHaveCount(1)
  await panel.locator('summary').click()
  await expect(panel.locator('details li')).toHaveText(['查看用户资料', '查看组织'])
  await expect(panel).not.toContainText('cscan_pat_')
  await expect(page.locator('.token-intro')).toContainText('2 / 10')
  await button(page, '使用说明').click()
  const guide = dialog(page, '如何使用 API Token')
  await expect(guide).toContainText('Authorization: Bearer <API_TOKEN>')
  await expect(guide.locator('input[type=checkbox]')).toHaveCount(0)
  await guide.locator('.scope-row summary').first().click()
  await expect(guide.locator('.scope-route:visible')).toHaveText(/POST \/api\/v1\/user\/profile\/get/)
  await page.keyboard.press('Escape')
  await expect(guide).toBeHidden()
  await button(page, '新建 Token').click()
  const form = dialog(page, '新建 Token')
  await form.getByPlaceholder('如：ci-deploy').fill('Monthly')
  await expect(form.getByRole('radio', { name: '仅查看' })).toBeChecked()
  await expect(form.getByRole('radio', { name: '30 天' })).toBeChecked()
  await button(form, '创建令牌').click()
  const receipt = dialog(page, 'Token 已创建')
  await expect(receipt.locator('input[readonly]')).toHaveValue('personal-receipt')
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', { value: {
      writeText: async text => { window.copiedFullCredential = text === 'personal-receipt' }
    } })
  })
  await button(receipt, '复制').click()
  expect(await page.evaluate(() => window.copiedFullCredential)).toBe(true)
  await expect(receipt.locator('input[readonly]')).toHaveAttribute('type', 'password')
  await button(receipt, '已妥善保存').click()
  await expect(page.locator('.token-reveal')).toHaveCount(0)
  await expect(panel).toContainText('Monthly')
  expect(calls('user/token/list').every(body => body.kind === 'api')).toBe(true)
  expect(calls('user/token/create')).toEqual([{ kind: 'api', name: 'Monthly', expiresType: 'custom', expiresAt: expect.any(Number),
    scopes: ['user:read', 'organization:read'] }])
  expect(calls('organization/list')).toHaveLength(0)
  expect(calls('mcp/clients')).toHaveLength(0)
  await page.locator('#tab-info').click()
  await expect(page).toHaveURL(/\/profile$/)
})

test('从 MCP 中心进入个人中心，复核、签发与停用一枚独立凭据', async ({ page, baseURL }) => {
  const calls = await open({ page, baseURL }, '/profile')
  await page.locator('.aside .el-menu--vertical > .el-menu-item').filter({ hasText: 'MCP 中心' }).click()
  await expect(page).toHaveURL(/\/settings-mcp$/)
  await expect(page.locator('.endpoint')).toContainText(config.publicEndpoint)
  await expect(button(page, '服务设置')).toHaveCount(0)
  await expect(page.locator('.mcp-page [role=tab]')).toHaveCount(0)
  await button(page, '接入说明').click()
  const guide = dialog(page, '外部接入说明')
  await expect(guide).toContainText('Streamable HTTP · POST')
  await expect(guide).toContainText('X-API-Key')
  for (const tool of ['list_projects_data', 'list_tasks', 'list_assets', 'get_project']) {
    await expect(guide).toContainText(tool)
  }
  await button(guide, '关闭').last().click()
  await page.locator('.profile-link').click()
  await expect(page).toHaveURL(/\/profile\?tab=token&kind=mcp$/)
  await expect(page.locator('.mcp-tokens')).not.toContainText(/cscan_mcp_|cscan_pat_/)
  await button(page, '新建 MCP 凭据').click()
  const form = dialog(page, '新建 MCP 凭据')
  await form.getByPlaceholder('例如 ARTEX 资产同步').fill('Reports')
  await form.locator('.org-grid label').click()
  await expect(button(form, '预览授权')).toBeDisabled()
  await form.getByText('list_tasks', { exact: true }).click()
  await button(form, '预览授权').click()
  const review = dialog(page, '确认 MCP 授权')
  await expect(review).toContainText(org.name)
  await button(review, '签发密钥').click()
  const receipt = dialog(page, 'MCP 凭据已签发')
  const input = receipt.locator('input[readonly]')
  const expected = makeReceipt({}).token
  await expect(input).toHaveValue(expected)
  await expect(input).toHaveAttribute('type', 'password')
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', { value: {
      writeText: async () => { throw new DOMException('Denied', 'NotAllowedError') }
    } })
  })
  await button(receipt, '复制').click()
  await expect(input).toHaveAttribute('type', 'text')
  await expect.poll(() => input.evaluate(el => el.value.slice(el.selectionStart, el.selectionEnd))).toBe(expected)
  await button(receipt, '已妥善保存').click()
  await expect(page.locator('.mcp-reveal')).toHaveCount(0)
  expect(calls('user/token/create')).toHaveLength(0)
  expect(calls('user/token/issue')).toEqual([{ ...calls('user/token/preview')[0], reviewedRevision: 1 }])
  expect(calls('user/token/preview')).toEqual([{ kind: 'mcp', name: 'Reports', orgIds: [org.id], mcpTools: ['list_tasks'],
    expiresType: 'custom', expiresAt: expect.any(Number) }])
  const row = page.locator('.grant').filter({ hasText: 'Reports' })
  await expect(page.locator('.mcp-tokens header')).toContainText('3 / 10')
  await row.locator('summary').press('Enter')
  await expect(row.locator('details')).toContainText('list_tasks')
  await button(row, '停用凭据').click()
  await button(dialog(page, '停用凭据'), '停用凭据').click()
  await expect(row).toContainText('已停用')
  await expect(page.locator('.mcp-tokens header')).toContainText('2 / 10')
  expect(calls('user/token/setStatus')).toEqual([{ kind: 'mcp', id: 'issued', revision: 1, status: 'disable' }])
  await button(row, '启用凭据').click()
  await button(dialog(page, '启用凭据'), '启用凭据').click()
  await expect(row).toContainText('已启用')
  for (const endpoint of ['mcp/client/create', 'mcp/clients', 'mcp/services', 'mcp/scope/list']) expect(calls(endpoint)).toEqual([])
})

test('攻击面工具仅开放一项时，英文接入说明仅列出这一项', async ({ page, baseURL }) => {
  const provider = surfacePolicy(['list_surface_sensitive_info'])
  await open({ page, baseURL }, '/settings-mcp', { provider, locale: 'en-US' })
  await button(page, 'Connection guide').click()
  const guide = dialog(page, 'External connection guide')
  await expect(guide.locator('li code')).toHaveText(['list_surface_sensitive_info'])
  await expect(guide).toContainText('Sensitive information')
  await expect(guide).toContainText('original addresses, paths, extracted values')
  await expect(guide).not.toContainText('list_surface_js')
})

test('普通网络可复制攻击面接入说明，按组织单独签发敏感信息只读工具', async ({ page, baseURL }) => {
  const provider = surfacePolicy([...config.tools, ...surface])
  const calls = await open({ page, baseURL }, '/settings-mcp', { provider })
  await button(page, '接入说明').click()
  const guide = dialog(page, '外部接入说明')
  await expect(guide).toContainText('攻击面管理')
  await expect(guide.locator('li code')).toHaveText(surface)
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', { value: {
      writeText: async text => { window.copiedGuide = text }
    } })
  })
  await button(guide, '复制接入说明').click()
  const text = await page.evaluate(() => window.copiedGuide)
  for (const key of [...surface, 'projectId', 'taskId', 'assetId', 'recordId', 'pageIndex', 'pageSize', '提取原文', '按原值返回']) {
    expect(text).toContain(key)
  }
  expect(text).not.toContain('cscan_mcp_')
  await button(guide, '关闭').last().click()
  await page.locator('.profile-link').click()
  await button(page, '新建 MCP 凭据').click()
  const form = dialog(page, '新建 MCP 凭据')
  await form.getByPlaceholder('例如 ARTEX 资产同步').fill('Surface')
  await form.locator('.org-grid label').click()
  await form.locator('.picker-search input').fill('攻击面管理')
  await expect(form.locator('.tool-picker code')).toHaveText(surface)
  await form.locator('.picker-actions .select-all').click()
  await expect(form.locator('.tool-picker input:checked')).toHaveCount(surface.length)
  await button(form, '清空匹配项').click()
  await expect(form.locator('.tool-picker input:checked')).toHaveCount(0)
  await form.getByText('list_surface_sensitive_info', { exact: true }).click()
  await button(form, '预览授权').click()
  const review = dialog(page, '确认 MCP 授权')
  await expect(review).toContainText(org.name)
  await expect(review).toContainText('已授权组织的业务原值')
  await button(review, '签发密钥').click()
  await expect(dialog(page, 'MCP 凭据已签发')).toBeVisible()
  const selection = { orgIds: [org.id], mcpTools: ['list_surface_sensitive_info'] }
  expect(calls('user/token/preview')).toMatchObject([selection])
  expect(calls('user/token/issue')).toEqual([{ ...calls('user/token/preview')[0], reviewedRevision: 1 }])
  await button(dialog(page, 'MCP 凭据已签发'), '已妥善保存').click()
  const row = page.locator('.grant').filter({ hasText: 'Surface' })
  await expect(row.locator('.grant-head')).toContainText('原值读取授权')
  await row.locator('summary').click()
  await expect(row.locator('details')).toContainText('已授权组织的业务原值')
  await button(row, '停用凭据').click()
  await button(dialog(page, '停用凭据'), '停用凭据').click()
  await expect(row).toContainText('已停用')
  await button(row, '启用凭据').click()
  const resume = dialog(page, '启用凭据')
  await expect(resume).toContainText('提取原文和请求响应')
  await button(resume, '取消').click()
  await expect(resume).not.toBeVisible()
  await expect(row).toContainText('已停用')
  expect(calls('user/token/setStatus')).toEqual([{ kind: 'mcp', id: 'issued', revision: 1, status: 'disable' }])
})

test('服务设置全选和按组选择，搜索只清空匹配项，保留其余授权', async ({ page, baseURL }) => {
  const provider = surfacePolicy(tools)
  const calls = await open({ page, baseURL }, '/settings-mcp', { role: 'superadmin', provider })
  await button(page, '服务设置').click()
  const settings = dialog(page, '服务设置')
  const all = settings.locator('.picker-actions .select-all')
  const checked = settings.locator('.tool-picker input:checked')
  await expect(checked).toHaveCount(tools.length)
  await all.click()
  await expect(checked).toHaveCount(provider.tools.length)
  await all.click()
  await expect(checked).toHaveCount(0)
  await settings.locator('.group-heading').getByText('资产明细', { exact: true }).click()
  await expect(checked).toHaveCount(2)
  await all.click()
  await settings.locator('.picker-search input').fill('list_tasks')
  await all.click()
  await settings.locator('.picker-search input').fill('')
  await expect(checked).toHaveCount(provider.tools.length - 1)
  await button(settings, '保存设置').click()
  await expect(page.locator('.el-message-box')).toContainText('已授权组织的业务原值')
  await button(page.locator('.el-message-box'), '确认保存').click()
  await expect(settings).toBeHidden()
  expect(calls('mcp/config/save')[0].allowedTools).toEqual(provider.tools.filter(tool => tool !== 'list_tasks'))
})

test('超级管理员关闭资产列表时同步取消依赖，确认后按新策略显示', async ({ page, baseURL }) => {
  const calls = await open({ page, baseURL }, '/settings-mcp', { role: 'superadmin' })
  await button(page, '服务设置').click()
  const group = page.locator('.tool-picker')
  const item = name => group.locator('label').filter({ hasText: name })
  const detail = item('get_asset_detail').locator('input')
  await expect(detail).toBeChecked()
  await item('list_assets').locator('code').click()
  await expect(detail).not.toBeChecked()
  await expect(detail).toBeDisabled()
  await button(dialog(page, '服务设置'), '取消').click()
  await button(page.locator('.el-message-box'), '取消').click()
  await expect(detail).not.toBeChecked()
  expect(calls('mcp/clients')).toHaveLength(0)
  await button(page, '保存设置').click()
  await button(page.locator('.el-message-box'), '确认保存').click()
  await expect(dialog(page, '服务设置')).toBeHidden()
  await expect(page.locator('.capability-card')).toContainText('2 / 9')
  expect(calls('mcp/config/save')).toEqual([{ enabled: true, revision: 1, allowedTools: ['list_projects', 'list_tasks'] }])
})

for (const role of ['user', 'custom-admin']) {
  test(`${role} 即使收到菜单路径也无法进入 MCP 中心`, async ({ page, baseURL }) => {
    const calls = await open({ page, baseURL }, '/settings-mcp', { role })
    await expect(page.locator('.profile-tabs')).toBeVisible()
    await expect(page.locator('.aside')).not.toContainText('MCP 中心')
    expect(calls('mcp/config/get')).toHaveLength(0)
  })
}

for (const width of [360, 768, 1024, 1280, 1440]) {
  test(`English token and MCP controls fit at ${width}px`, async ({ page, baseURL }) => {
    await page.setViewportSize({ width, height: 880 })
    await open({ page, baseURL }, '/profile?tab=token', { locale: 'en-US' })
    const fits = async selector => {
      await expect(selector).toBeVisible()
      await expect.poll(() => selector.evaluate(node => Math.max(node.scrollWidth - node.clientWidth,
        document.documentElement.scrollWidth - innerWidth))).toBeLessThanOrEqual(1)
    }
    await expect(page.locator('.token-table')).toContainText('Daily export')
    await fits(page.locator('.token-table'))
    await button(page, 'New Token').click()
    const form = dialog(page, 'New Token')
    await form.getByText('Custom permissions', { exact: true }).click()
    await expect(form.locator('.scope-matrix')).toContainText('Create and save organizations')
    await fits(form.locator('.scope-matrix'))
    await form.locator('.scope-matrix input').first().fill('/organization/list')
    await expect(form.locator('.scope-row')).toHaveCount(1)
    await expect(form.locator('.scope-route')).toBeVisible()
    await expect(form.locator('.scope-row-actions input')).toHaveCount(1)
    await form.locator('.scope-matrix-toolbar label').click()
    await expect(form.locator('.scope-summary')).toContainText('1 / 3')
    await fits(form.locator('.scope-matrix'))
    await page.goto('/settings-mcp')
    await expect(page.locator('.mcp-page h1')).toHaveText('MCP Center')
    await fits(page.locator('.access-card'))
    await fits(page.locator('.capability-card'))
    await button(page, 'Activity log').click()
    await expect(page.locator('.mcp-audit .el-table__row')).toContainText('Disable credential')
    await fits(page.locator('.mcp-audit .el-table .el-scrollbar__wrap'))
    await button(dialog(page, 'Activity log'), 'Close').last().click()
    await page.locator('.profile-link').click()
    await expect(page.locator('.mcp-tokens')).toContainText('Reporting app')
    await fits(page.locator('.mcp-tokens'))
    await fits(page.locator('.token-purpose'))
    await button(page, 'New MCP credential').click()
    const editor = dialog(page, 'New MCP credential')
    await fits(editor.locator('form'))
    await fits(editor.locator('.picker-toolbar'))
    await fits(editor.locator('.tool-groups'))
    await button(editor, 'Cancel').click()
  })
}
