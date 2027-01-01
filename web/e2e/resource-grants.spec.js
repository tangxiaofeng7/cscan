import { expect, test } from '@playwright/test'
import { policy, receipt, grant } from '../src/tests/mcpFixtures.js'

test.use({ serviceWorkers: 'block', reducedMotion: 'reduce' })
const button = (within, name) => within.getByRole('button', { name, exact: true })
const dialog = (page, name) => page.getByRole('dialog', { name, exact: true })
const orgs = ['华东研发', '华东运营', '华南研发', '已停用组织'].map((name, i) => ({
  name, id: String(i + 1).repeat(24), status: i === 3 ? 'disable' : 'enable'
}))
const orgIds = orgs.slice(0, 2).map(org => org.id)
const orgNames = Object.fromEntries(orgs.map(row => [row.id, row.name]))
const groups = ['user', 'organization', 'task', 'asset'].map(value => ({
  value, actions: ['read'], routes: [{ method: 'POST', path: '/api/v1/' + value + '/list', actions: ['read'], orgBound: value !== 'user' }]
}))

async function open({ page, baseURL }, path, locale = 'zh-CN') {
  const user = { username: 'Taylor', role: 'superadmin', id: 'account', status: 'enable' }
  const paths = ['/dashboard', '/settings-mcp', '/organization', '/task']
  await page.addInitScript(state => Object.assign(localStorage, state), {
    token: 'fixture', userId: user.id, username: user.username, locale, role: user.role, isAdmin: '1'
  })
  const calls = []
  const personal = []
  const credentials = []
  function respond(key, body) {
    switch (key) {
      case 'role/menus/sync': return { isAdmin: true, allPaths: paths, menuPaths: paths }
      case 'theme/config/get': return { config: { theme: locale === 'zh-CN' ? 'light' : 'dark' } }
      case 'user/profile/get': return user
      case 'user/token/scopes': return { groups, orgLimit: 100 }
      case 'organization/list': return { list: orgs, total: orgs.length }
      case 'user/token/list': return body.kind === 'mcp'
        ? { list: credentials, total: credentials.length, used: credentials.length, limit: 10 }
        : { list: personal, used: personal.length, limit: 10, orgNames }
      case 'user/token/preview': return body.kind === 'mcp' ? {
        organizations: orgs.filter(org => body.orgIds.includes(org.id)), revision: 0, mcpTools: body.mcpTools
      } : {
        organizations: orgs.filter(org => body.orgIds?.includes(org.id)),
        routes: groups.filter(group => body.scopes.includes(group.value + ':read')).map(g => 'POST ' + g.routes[0].path)
      }
      case 'user/token/issue':
        if (body.kind === 'mcp') {
          credentials.push({ ...grant, ...body, mcpOrgIds: body.orgIds, userId: user.id, organizations: orgs.slice(0, 2) })
          return receipt(body)
        }
        personal.push({ ...body, status: 'enable', id: 'first', prefix: 'cscan_pat_sample', routes: respond('user/token/preview', body).routes })
        return { token: 'api-receipt', orgIds: body.orgIds }
      case 'mcp/config/get': return policy
      case 'mcp/audit/list': return { total: 1, list: [
        { id: 'entry', action: 'get_task', outcome: 'denied', at: 1750000000, orgIds, reason: 'grant', clientName: 'ARTEX' }
      ] }
      default: return {}
    }
  }
  await page.route('**/*', route => {
    const req = route.request()
    const url = new URL(req.url())
    if (url.origin !== new URL(baseURL).origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    const key = url.pathname.slice('/api/v1/'.length)
    const body = req.postData() ? req.postDataJSON() : {}
    calls.push({ key, body })
    return route.fulfill({ json: { code: 0, done: true, ...respond(key, body) } })
  })
  await page.goto(path)
  return key => calls.filter(call => call.key === key).map(call => call.body)
}

async function selectEast(form) {
  await expect(form.locator('.org-grid label')).toHaveCount(3)
  await expect(form.locator('.org-grid')).not.toContainText('已停用组织')
  await form.locator('.org-filter input').fill('华东')
  await button(form, '全选匹配项').click()
  await expect(form.locator('.org-tags .el-tag')).toHaveCount(2)
  await expect(form.locator('.org-tags')).not.toContainText('华南研发')
}

test('个人令牌先选多个组织和用途，再按后端复核结果签发', async ({ page, baseURL }) => {
  const calls = await open({ page, baseURL }, '/profile?tab=token')
  await button(page, '新建 Token').click()
  const form = dialog(page, '新建 Token')
  await form.getByPlaceholder('如：ci-deploy').fill('华东任务周报')
  await expect(button(form, '下一步')).toBeDisabled()
  await selectEast(form)
  await button(form, '下一步').click()
  await expect(form.locator('.scope-row')).toHaveCount(3)
  await expect(form.locator('.scope-matrix')).not.toContainText(/CRUD|只读|·[增删改读]|cscan/i)
  await form.getByText('任务查询', { exact: true }).click()
  await button(form, '预览授权').click()
  const review = form.locator('.grant-review')
  await expect(review).toContainText('华东研发')
  await expect(review).toContainText('华东运营')
  await expect(review).toContainText('查看任务')
  await expect(review).not.toContainText(/·[增删改读]|task:read|cscan/i)
  await expect(review.locator('.route-preview code')).toHaveText(['POST /api/v1/task/list'])
  expect(calls('user/token/issue')).toEqual([])
  await button(form, '上一步').click()
  await button(form, '预览授权').click()
  await button(form, '创建令牌').click()
  const receipt = dialog(page, 'Token 已创建')
  await expect(receipt.locator('input[readonly]')).toHaveValue('api-receipt')
  await expect(receipt.locator('input[readonly]')).toHaveAttribute('type', 'password')
  await button(receipt, '显示完整凭据').click()
  await expect(receipt.locator('input[readonly]')).toHaveAttribute('type', 'text')
  await button(receipt, '隐藏完整凭据').click()
  await expect(receipt.locator('input[readonly]')).toHaveAttribute('type', 'password')
  await button(receipt, '已妥善保存').click()
  const row = page.locator('.token-table tbody tr')
  await row.locator('summary').first().click()
  await expect(row.locator('details').first()).toContainText('华东运营')
  await expect(row).toContainText('查看任务')
  await expect(row).not.toContainText('cscan')
  expect(calls('user/token/issue')).toEqual([{
    name: '华东任务周报', kind: 'api', resourceMode: 'organizations', orgIds, scopes: ['task:read'],
    expiresType: 'custom', expiresAt: expect.any(Number), reviewedRoutes: ['POST /api/v1/task/list']
  }])
  expect(calls('user/token/issue')[0]).toEqual({ ...calls('user/token/preview')[1], reviewedRoutes: ['POST /api/v1/task/list'] })
  expect(calls('user/token/create')).toEqual([])
})

test('复核后接口变化会停止签发并刷新组织与权限，保留已选组织', async ({ page, baseURL }) => {
  await page.setViewportSize({ width: 375, height: 812 })
  const calls = await open({ page, baseURL }, '/profile?tab=token')
  await page.route('**/api/v1/user/token/issue', route => route.fulfill({ json: { code: 409, msg: '更新后重试' } }))
  await button(page, '新建 Token').click()
  const form = dialog(page, '新建 Token')
  await form.getByPlaceholder('如：ci-deploy').fill('组织任务周报')
  await selectEast(form)
  await button(form, '下一步').click()
  await form.getByText('组织与任务', { exact: true }).click()
  await button(form, '预览授权').click()
  const review = form.locator('.grant-review')
  await expect(review.locator('.route-preview code')).toHaveText(['POST /api/v1/organization/list', 'POST /api/v1/task/list'])
  expect(await review.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
  await button(form, '创建令牌').click()
  await expect(form.locator('.token-error')).toContainText('未签发令牌')
  await expect(form.locator('.org-tags .el-tag')).toHaveCount(2)
  await expect(page.locator('.token-reveal')).toHaveCount(0)
  expect(calls('user/token/scopes')).toHaveLength(2)
  expect(calls('organization/list')).toHaveLength(2)
})

test('切换到账号范围会清除组织并在复核页说明权限边界', async ({ page, baseURL }) => {
  const calls = await open({ page, baseURL }, '/profile?tab=token')
  await button(page, '新建 Token').click()
  const form = dialog(page, '新建 Token')
  await form.getByPlaceholder('如：ci-deploy').fill('系统报告')
  await selectEast(form)
  await form.getByText('账号范围', { exact: true }).click()
  await expect(form.locator('.org-picker')).toHaveCount(0)
  await button(form, '下一步').click()
  await button(form, '预览授权').click()
  await expect(form.locator('.grant-review')).toContainText('账号范围不限制组织')
  expect(calls('user/token/preview')[0]).toMatchObject({ resourceMode: 'account' })
  expect(calls('user/token/preview')[0]).not.toHaveProperty('orgIds')
  expect(calls('user/token/issue')).toHaveLength(0)
})

test('MCP 从统一地址进入个人中心多选组织、复核并签发，按需加载调用记录', async ({ page, baseURL }) => {
  const calls = await open({ page, baseURL }, '/settings-mcp')
  await expect(page.locator('.endpoint')).toContainText(policy.publicEndpoint)
  await expect(page.locator('.capability')).toHaveCount(4)
  await page.locator('.capability summary').first().click()
  await expect(page.locator('.expanded:visible')).toContainText('list_projects_data')
  expect(calls('mcp/audit/list')).toHaveLength(0)
  await button(page, '调用记录').click()
  await button(page.locator('.mcp-audit'), '详情').click()
  const record = dialog(page, '调用详情')
  await expect(record).toContainText('超出授权范围')
  for (const id of orgIds) await expect(record).toContainText(id)
  await button(record, '关闭').last().click()
  await button(dialog(page, '调用记录'), '关闭').last().click()
  await page.locator('.profile-link').click()
  await expect(page).toHaveURL(/\/profile\?tab=token&kind=mcp$/)
  await page.reload()
  await button(page, '新建 MCP 凭据').click()
  const form = dialog(page, '新建 MCP 凭据')
  await form.getByPlaceholder('例如 ARTEX 资产同步').fill('ARTEX')
  await selectEast(form)
  await expect(form.getByText('get_asset_detail', { exact: true }).locator('..').locator('..').locator('input')).toBeDisabled()
  for (const tool of ['list_projects_data', 'list_tasks', 'list_assets']) await form.getByText(tool, { exact: true }).click()
  await button(form, '预览授权').click()
  const review = dialog(page, '确认 MCP 授权')
  await expect(review).toContainText('华东研发')
  await expect(review).toContainText('华东运营')
  await expect(review).not.toContainText(/华南研发|mcp:read|cscan_/)
  await button(review, '上一步').click()
  await expect(form.locator('.org-tags .el-tag')).toHaveCount(2)
  await button(form, '预览授权').click()
  await button(review, '签发密钥').click()
  const done = dialog(page, 'MCP 凭据已签发')
  await expect(done.locator('input[readonly]')).toHaveAttribute('type', 'password')
  await button(done, '已妥善保存').click()
  await expect(page.locator('.grant')).toContainText('华东研发')
  await expect(page.locator('.grant')).toContainText('华东运营')
  expect(calls('user/token/issue')).toEqual([{ ...calls('user/token/preview')[1], reviewedRevision: 0 }])
  expect(calls('user/token/issue')[0]).toMatchObject({ kind: 'mcp', orgIds, mcpTools: ['list_projects_data', 'list_tasks', 'list_assets'] })
  for (const key of ['mcp/services', 'mcp/clients', 'mcp/scope/list', 'user/token/scopes']) expect(calls(key)).toEqual([])
  await page.locator('.token-purpose').getByText('API Token', { exact: true }).click()
  await expect(page.locator('.token-toolbar')).toBeVisible()
  await expect.poll(() => calls('user/token/list').at(-1).kind).toBe('api')
  await expect(page.locator('.token-table')).not.toContainText('ARTEX')
})

test('窄屏英文下多选组织并核对授权工具', async ({ page, baseURL }) => {
  await page.setViewportSize({ width: 375, height: 812 })
  await open({ page, baseURL }, '/profile?tab=token&kind=mcp', 'en-US')
  await button(page, 'New MCP credential').click()
  const form = dialog(page, 'New MCP credential')
  await form.getByPlaceholder('For example, ARTEX asset sync').fill('Reports')
  await form.locator('.org-grid label').first().click()
  await form.locator('.org-grid label').nth(1).click()
  await form.getByText('list_tasks', { exact: true }).click()
  await form.locator('.el-drawer__footer .el-button--primary').click()
  const review = dialog(page, 'Review MCP access')
  await expect(review).toContainText('华东研发')
  await expect(review).toContainText('华东运营')
  await expect(review).toContainText('list_tasks')
  expect(await review.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
})
