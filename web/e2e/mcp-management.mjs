import assert from 'node:assert/strict'
import { expect } from '@playwright/test'
import { grantFromPage } from './mcp-client.mjs'
import { artexDiscovery } from './mcp-artex.mjs'

export async function verifyManagement({ page, web, samples, requestMCP, clientForKey, container, source, token }) {
  assert.match(web, /^http:\/\/127\.0\.0\.1:\d+$/)
  assert.equal(new URL(page.url()).origin, web)
  const [first, second] = samples
  const name = 'ARTEX 项目助手'
  const button = (within, name) => within.getByRole('button', { name, exact: true })
  const dialog = name => page.getByRole('dialog', { name, exact: true })
  const panel = page.locator('.mcp-page')
  const assetFilter = { asset_type: 'asset', filter: { project: [second.id] } }
  const scopedReads = {
    get_task: { id: second.taskId },
    count_assets: assetFilter,
    get_asset_detail: { asset_type: 'asset', id: second.assetIds[1] }
  }
  function checkDenied(request, calls) {
    for (const [tool, args] of Object.entries(calls)) {
      const result = request('tools/call', { name: tool, arguments: args })
      assert.equal(result.isError, true, tool)
      assert.equal(result.structuredContent, undefined, tool)
    }
  }
  async function observe(path, action) {
    const [response] = await Promise.all([
      page.waitForResponse(r => r.url() === web + '/api/v1/' + path && r.request().method() === 'POST'),
      action()
    ])
    assert.ok(response.ok(), path)
    const data = await response.json()
    assert.equal(data.code, 0, path)
    return { body: response.request().postDataJSON(), data }
  }
  const tools = ['count_assets', 'get_task', 'list_projects']
  const { key, tokenRow, endpoint } = await grantFromPage(page, web, [first], { title: name, tools })
  assert.equal(endpoint, new URL(source).pathname)
  const verifyRevoked = artexDiscovery(container, token, source, key, tools)
  const scoped = clientForKey(key)
  assert.deepEqual(scoped('tools/list', {}).tools.map(tool => tool.name).sort(), tools)
  const read = (name, args) => scoped('tools/call', { name, arguments: args }).structuredContent
  const projects = read('list_projects', {}).list[0].children
  assert.deepEqual(projects.map(item => item.value), [first.id])
  assert.equal(read('get_task', { id: first.taskId }).project, first.id)
  assert.equal(read('count_assets', { asset_type: 'asset', filter: { project: [first.id] } }).total, 2)
  checkDenied(scoped, scopedReads)
  checkDenied(scoped, { list_tasks: {} })
  await button(tokenRow, '停用凭据').click()
  const disabled = await observe('user/token/setStatus', () => button(dialog('停用凭据'), '停用凭据').click())
  assert.equal(disabled.body.kind, 'mcp')
  assert.equal(disabled.body.status, 'disable')
  await expect(tokenRow).toContainText('已停用')
  const discovery = verifyRevoked()
  scoped('tools/list', {}, 401)
  assert.equal(requestMCP('tools/list', {}).tools.length, 9)
  await page.goto(web + '/settings-mcp')
  const audit = await observe('mcp/audit/list', () => button(panel, '调用记录').click())
  const records = audit.data.list.filter(row => row.tokenId === disabled.body.id)
  assert.ok(!/cscan_(?:pat|mcp)_/.test(JSON.stringify(records)))
  for (const event of ['client.disable:success', 'get_task:denied', 'count_assets:denied', 'get_asset_detail:denied',
    'list_tasks:denied', 'get_task:success', 'count_assets:success']) {
    assert.ok(records.some(row => row.action + ':' + row.outcome === event), event)
  }
  assert.equal(records.find(row => row.action === 'list_tasks')?.reason, 'grant')
  const auditDrawer = dialog('调用记录')
  await expect(auditDrawer.locator('.el-table__body')).toContainText(name)
  await page.screenshot({ path: 'output/mcp-audit.png', animations: 'disabled' })
  await button(auditDrawer, '关闭').last().click()
  await expect(auditDrawer).toBeHidden()

  await button(panel, '服务设置').click()
  const settings = dialog('服务设置')
  const restricted = { list_tasks: {}, list_assets: assetFilter, get_asset_detail: scopedReads.get_asset_detail }
  const option = tool => settings.locator('.el-checkbox').filter({ has: page.getByText(tool, { exact: true }) })
  const checkbox = tool => option(tool).getByRole('checkbox')
  const selected = settings.locator('.el-checkbox-group').getByRole('checkbox', { checked: true })
  const listTools = () => requestMCP('tools/list', {}).tools.map(tool => tool.name).sort()
  const baseline = listTools()
  const limited = baseline.filter(tool => !Object.hasOwn(restricted, tool))
  assert.equal(baseline.length, 9)
  assert.equal(limited.length, 6)
  await expect(selected).toHaveCount(9)
  async function saveSelection() {
    await button(settings, '保存设置').click()
    const saved = await observe('mcp/config/save', () => button(page.locator('.el-message-box'), '确认保存').click())
    await expect(settings).toBeHidden()
    return saved
  }
  await option('list_tasks').click()
  await option('list_assets').click()
  await expect(checkbox('get_asset_detail')).not.toBeChecked()
  await expect(checkbox('get_asset_detail')).toBeDisabled()
  await expect(selected).toHaveCount(6)
  const saved = await saveSelection()
  try {
    assert.deepEqual(saved.body.allowedTools.sort(), limited)
    assert.deepEqual(saved.data.config.allowedTools.sort(), limited)
    assert.deepEqual(listTools(), limited)
    checkDenied(requestMCP, restricted)
    const metadata = requestMCP('tools/call', { name: 'get_project', arguments: { id: second.id } }).structuredContent
    assert.equal(metadata.project.id, second.id)
    assert.equal(metadata.assetExport, false)
    assert.equal(metadata.target, undefined)
    assert.equal(metadata.name, undefined)
  } finally {
    await button(panel, '服务设置').click()
    await option('list_tasks').click()
    await option('list_assets').click()
    await expect(checkbox('get_asset_detail')).toBeEnabled()
    await expect(checkbox('get_asset_detail')).not.toBeChecked()
    await option('get_asset_detail').click()
    await expect(selected).toHaveCount(9)
    const restored = await saveSelection()
    assert.deepEqual(restored.data.config.allowedTools.sort(), baseline)
  }
  assert.deepEqual(listTools(), baseline)
  assert.equal(requestMCP('tools/call', { name: 'get_project', arguments: { id: second.id } }).structuredContent.assetExport, true)
  for (const [tool, args] of Object.entries(restricted)) {
    assert.ok(requestMCP('tools/call', { name: tool, arguments: args }).structuredContent, tool)
  }
  await expect(panel.locator('.capability-card')).toContainText('9 / 56')
  await page.screenshot({ path: 'output/mcp-admin.png', animations: 'disabled' })
  await page.setViewportSize({ width: 375, height: 812 })
  await expect(panel.locator('.endpoint')).toBeVisible()
  // The sidebar switches to a drawer on the next resize event. The endpoint
  // is visible even while the desktop sidebar still occupies most of the page.
  const checkMobileLayout = () => expect.poll(() => panel.evaluate(el => {
    const cards = [...el.querySelectorAll('.access-card, .capability-card, .el-card__body')]
    return Math.max(innerWidth - 48 - el.clientWidth, document.documentElement.scrollWidth - innerWidth,
      ...[el, ...cards].map(node => node.scrollWidth - node.clientWidth))
  })).toBeLessThanOrEqual(1)
  await checkMobileLayout()
  await page.screenshot({ path: 'output/mcp-mobile.png', animations: 'disabled', fullPage: true })
  const search = panel.locator('.catalog-search input')
  await search.fill('get_certificate_alerts')
  await expect(panel.locator('.capability')).toHaveCount(1)
  await expect(panel.locator('.expanded code')).toBeVisible()
  await checkMobileLayout()
  await search.fill('batchId')
  await expect(panel.locator('.capability')).toHaveCount(1)
  await expect(panel.locator('.expanded code')).toHaveText('get_validation_result')
  await expect(panel.locator('.jobs-notice')).toContainText('仅限凭据签发人')
  await expect(panel.locator('.job-hint')).toContainText('taskId 或 batchId')
  await checkMobileLayout()
  await panel.locator('.capability-card').screenshot({ path: 'output/mcp-jobs-mobile.png', animations: 'disabled' })
  await search.clear()
  await expect(panel.locator('.capability')).toHaveCount(14)
  await page.setViewportSize({ width: 1440, height: 1000 })
  await page.goto(web + '/profile?tab=token')
  await expect(page.locator('.token-table')).toBeVisible()
  await expect(page.locator('.token-table')).not.toContainText(name)
  console.log('PASS separate grants on the same URL, organization and tool isolation, audit, policy changes and restoration')
  return discovery
}
