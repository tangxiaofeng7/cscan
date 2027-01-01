// Shared browser acceptance for the two isolated cscan deployments.
import assert from 'node:assert/strict'
import { expect } from '@playwright/test'
import { grantFromPage } from './mcp-client.mjs'
import { artexDiscovery } from './mcp-artex.mjs'

const jobNames = ['get_fingerprint_batch_progress', 'get_fingerprint_batch_result', 'get_validation_result']
const reconNames = ['search_external_assets', 'preview_task_chunks']
const personalNames = [...jobNames, ...reconNames]
const surfaceNames = ['list_surface_services', 'list_surface_directories', 'list_surface_js',
  'list_surface_sensitive_info', 'list_surface_vulnerabilities']
const unowned = '360be055-04c6-40aa-8248-8285f0ba7243'

// No console jobs run in the Docker lab. Positive job reads use native state
// fixtures and the ARTEX HTTP module in TestMCPNativeJobsARTEXTLS. Search has
// no third-party account in the lab; preview computes locally.
function verifyJobAccess(client) {
  const { tools } = client('tools/list', {})
  assert.deepEqual(tools.map(tool => tool.name).sort(), personalNames.slice().sort())
  return tools.map(({ name, inputSchema, annotations }) => {
    const fields = Object.keys(inputSchema.properties).sort()
    assert.equal(inputSchema.additionalProperties, false)
    assert.equal(annotations.readOnlyHint, true)
    if (reconNames.includes(name)) {
      const invalid = name === 'search_external_assets' ? { platform: 'shodan', query: 'x' }
        : { target: '1.1.1.1', projectId: unowned }
      const response = client('tools/call', { name, arguments: invalid })
      assert.equal(response.isError, true, name)
      assert.equal(response.structuredContent, undefined)
      return { name, fields, unownedDenied: true }
    }
    assert.deepEqual(fields, name === 'get_validation_result' ? ['batchId', 'taskId'] : ['taskId'])
    assert.equal(inputSchema.minProperties, 1)
    assert.equal(inputSchema.maxProperties, 1)
    for (const field of fields) {
      assert.equal(inputSchema.properties[field].type, 'string')
      const response = client('tools/call', { name, arguments: { [field]: unowned } })
      assert.equal(response.isError, true, name)
      assert.equal(response.structuredContent, undefined)
      assert.ok(!JSON.stringify(response).includes(unowned))
    }
    return { name, fields, unownedDenied: true }
  })
}

async function disableGrant(page, grant, client) {
  await grant.tokenRow.getByRole('button', { name: '停用凭据', exact: true }).click()
  await page.getByRole('dialog', { name: '停用凭据' }).getByRole('button', { name: '停用凭据', exact: true }).click()
  await expect(grant.tokenRow).toContainText('已停用')
  client('tools/list', {}, 401)
}

export async function verifyInsights({ page, web, session, samples, baseline, clientForKey, artex }) {
  const details = !!artex
  const [first, second] = samples
  async function admin(path, data = {}) {
    const response = await page.request.post(web + '/api/v1/mcp/' + path, {
      data, headers: { Authorization: 'Bearer ' + session }, maxRedirects: 0
    })
    assert.ok(response.ok(), path)
    const body = await response.json()
    assert.equal(body.code, 0, path)
    return body
  }
  const initial = await admin('config/get')
  const original = initial.config.allowedTools.slice().sort()
  const names = client => client('tools/list', {}).tools.map(row => row.name).sort()
  const legacy = names(baseline)
  const added = initial.tools.filter(name => !original.includes(name)).sort()
  assert.equal(original.length, 9)
  assert.equal(legacy.length, details ? 9 : 7)
  assert.equal(added.length, 47)
  assert.deepEqual(initial.toolGroups.find(group => group.id === 'surface').tools, surfaceNames)
  assert.ok(!initial.tools.some(name => name.endsWith('_usage')))
  assert.ok(!initial.tools.some(name => name.endsWith('_receipt')))
  const platform = initial.toolGroups.filter(group => group.platform).flatMap(group => group.tools)
  assert.equal(platform.length, 10)
  const jobGroup = initial.toolGroups.find(group => group.id === 'jobs')
  assert.equal(jobGroup.personal, true)
  assert.ok(!jobGroup.platform)
  assert.deepEqual(jobGroup.tools.slice().sort(), jobNames)
  const reconGroup = initial.toolGroups.find(group => group.id === 'recon')
  assert.equal(reconGroup.personal, true)
  assert.ok(!reconGroup.platform)
  assert.deepEqual(reconGroup.tools.slice().sort(), reconNames.slice().sort())
  await page.goto(web + '/settings-mcp')
  const panel = page.locator('.mcp-page')
  const search = panel.locator('.catalog-search input')
  await search.fill('攻击面管理')
  await expect(panel.locator('.capability')).toHaveCount(1)
  await expect(panel.locator('.expanded code')).toHaveText(surfaceNames)
  await expect(panel.locator('.expanded')).toContainText('提取原文')
  await search.fill('证书有效期')
  await expect(panel.locator('.capability')).toHaveCount(1)
  await expect(panel.getByText('get_certificate_alerts', { exact: true })).toBeVisible()
  await search.fill('get_report_summary')
  await expect(panel.locator('.expanded code')).toHaveCount(1)
  await search.fill('本人作业')
  await expect(panel.locator('.capability')).toHaveCount(1)
  await expect(panel.locator('.expanded code')).toHaveCount(3)
  await expect(panel.locator('.jobs-notice')).toContainText('仅限凭据签发人')
  await expect(panel.locator('.job-hint').last()).toContainText('taskId 或 batchId')
  await search.fill('本人检索与规划')
  await expect(panel.locator('.capability')).toHaveCount(1)
  await expect(panel.locator('.expanded code')).toHaveCount(2)
  await expect(panel.locator('.jobs-notice')).toContainText('第三方账号及其额度')
  await expect(panel.locator('.job-hint').last()).toContainText('不创建任务')
  await search.fill('')
  await expect(panel.locator('.capability')).toHaveCount(14)
  await panel.getByRole('button', { name: '服务设置' }).click()
  const drawer = page.getByRole('dialog', { name: '服务设置' })
  const picked = drawer.locator('.tool-picker').getByRole('checkbox', { checked: true })
  await expect(picked).toHaveCount(9)
  const select = drawer.locator('.picker-actions .select-all')
  await select.click()
  await expect(picked).toHaveCount(initial.tools.length)
  await select.click()
  await expect(picked).toHaveCount(0)
  const find = drawer.locator('.picker-search input')
  await find.fill('本人作业')
  await drawer.locator('.group-heading .el-checkbox').click()
  await expect(picked).toHaveCount(jobNames.length)
  await find.fill('list_report_versions')
  await select.click()
  await find.fill('')
  await expect(picked).toHaveCount(jobNames.length + 1)
  await select.click()
  await expect(picked).toHaveCount(initial.tools.length)
  await drawer.getByRole('button', { name: '保存设置' }).click()
  await expect(page.locator('.el-message-box')).toContainText('仅限凭据签发人')
  await expect(page.locator('.el-message-box')).toContainText('最长保留 24 小时')
  await expect(page.locator('.el-message-box')).toContainText('第三方账号及其额度')
  const [save] = await Promise.all([
    page.waitForResponse(r => r.url() === web + '/api/v1/mcp/config/save' && r.request().method() === 'POST'),
    page.locator('.el-message-box').getByRole('button', { name: '确认保存' }).click()
  ])
  const saved = await save.json()
  assert.equal(saved.code, 0)
  let evidence
  try {
    assert.deepEqual(saved.config.allowedTools.slice().sort(), initial.tools.slice().sort())
    await expect(drawer).toBeHidden()
    assert.deepEqual(names(baseline), legacy)
    await panel.getByRole('button', { name: '接入说明' }).click()
    const guide = page.getByRole('dialog', { name: '外部接入说明' })
    await expect(guide).toContainText('作为 assetId')
    await expect(guide).toContainText('taskId 和 batchId 中二选一')
    await expect(guide).toContainText('scope 为 owner')
    await expect(guide).toContainText('默认第 1 页、50 条')
    await expect(guide).toContainText('只返回估算值')
    await guide.getByRole('button', { name: '关闭', exact: true }).last().click()
    await expect(guide).toBeHidden()
    if (details) {
      await page.setViewportSize({ width: 1440, height: 1800 })
      await panel.locator('.capability').filter({ hasText: '证书有效期' }).locator('summary').click()
      await expect(panel.locator('.endpoint')).toBeInViewport()
      await expect(panel.locator('.capability').last()).toBeInViewport()
      await panel.screenshot({ path: 'output/mcp-expanded.png', animations: 'disabled' })
      await page.setViewportSize({ width: 1440, height: 1000 })
      await search.fill('本人作业')
      await expect(panel.locator('.expanded code')).toHaveCount(3)
      await panel.screenshot({ path: 'output/mcp-jobs.png', animations: 'disabled' })
      await search.fill('本人检索与规划')
      await expect(panel.locator('.expanded code')).toHaveCount(2)
      await panel.screenshot({ path: 'output/mcp-recon.png', animations: 'disabled' })
    }
    const grant = await grantFromPage(page, web, [first], { details, title: 'ARTEX 受限查询核对', tools: added, expanded: true })
    const client = clientForKey(grant.key)
    const tools = names(client)
    assert.deepEqual(tools, added)
    const revoked = artex && artexDiscovery(artex.container, artex.token, artex.source, grant.key, added)
    const successful = []
    const denied = []
    function call(name, args, ok = true) {
      const result = client('tools/call', { name, arguments: args })
      if (!ok) {
        assert.equal(result.isError, true, name)
        assert.equal(result.structuredContent, undefined)
        denied.push(name)
        return
      }
      assert.ok(!result.isError && result.structuredContent, name)
      const raw = JSON.stringify(result)
      for (const r of samples) {
        if (r === first && surfaceNames.includes(name)) continue
        for (const value of [r.ip, r.domain, r.taskName, r.app]) {
          if (value) assert.ok(!raw.includes(value), 'unredacted ' + name)
        }
      }
      successful.push(name)
      return result.structuredContent
    }
    const org = { projectId: first.id }
    const task = { ...org, taskId: first.taskId }
    const profile = call('get_inventory_quality', org)
    assert.equal(profile.total, 2)
    assert.equal(profile.manual, 2)
    assert.equal(profile.registered, 2)
    assert.equal(call('get_asset_distribution', { ...org, groupBy: 'ip' }).total, 1)
    const records = call('list_inventory_records', { ...org, pageSize: 1 })
    assert.equal(records.total, 2)
    assert.equal(records.list.length, 1)
    const groups = call('list_inventory_groups', org)
    assert.ok(groups.total > 0)
    const members = call('get_inventory_group', { ...org, groupId: groups.list[0].id })
    assert.equal(members.total, groups.list[0].records)
    assert.equal(call('get_media_summary', org).total, 2)
    call('list_asset_history', { ...org, assetId: records.list[0].id })
    assert.equal(call('get_task_statistics', org).created, details ? 1 : 2)
    assert.equal(call('get_task_progress', task).status, 'CREATED')
    for (const name of ['get_task_log_totals', 'list_change_events', 'list_certificate_validity', 'get_certificate_alerts',
      'get_remediation_summary', 'list_remediation_records', 'list_report_versions']) {
      assert.equal(call(name, task).total, 0, name)
    }
    assert.equal(call('get_record_coverage', task).remediation, 0)
    const linkedAsset = { ...task, assetId: records.list[0].id }
    const services = call('list_surface_services', task)
    assert.equal(services.total, 2)
    assert.ok(services.list.some(row => row.host === first.domain && row.businessApp === first.app))
    assert.ok(services.list.some(row => row.id === linkedAsset.assetId && row.manual))
    for (const name of surfaceNames.slice(1)) {
      assert.deepEqual(call(name, linkedAsset), { total: 0, list: [] }, name)
      call(name, { ...linkedAsset, taskId: second.taskId }, false)
    }
    call('list_surface_services', { projectId: second.id }, false)
    assert.equal(call('get_record_coverage', linkedAsset).remediation, 0)
    assert.equal(call('list_certificate_validity', linkedAsset).total, 0)
    assert.equal(call('get_certificate_alerts', linkedAsset).total, 0)
    call('get_record_coverage', { ...task, assetId: second.assetIds[0] }, false)
    assert.equal(call('list_review_records', { ...task, kind: 'script' }).total, 0)
    assert.equal(call('list_schedules', org).total, 0)
    assert.equal(call('get_project_activity', org).inventory.total, 2)
    const day = new Date().toISOString().slice(0, 10)
    assert.equal(call('get_period_summary', { ...org, start: day, end: day }).inventory.total, 2)
    for (const name of platform.filter(key => !key.includes('catalog_revision'))) {
      assert.equal(call(name, {}).scope, 'platform', name)
    }
    // Search and preview run as the holder. The lab configures no third-party
    // account, so search returns the native "no platform configured" response.
    const searched = call('search_external_assets', { platform: 'fofa', query: 'domain="example.test"' })
    assert.equal(searched.scope, 'owner')
    assert.ok([0, 404, 500].includes(searched.data.code))
    assert.ok(Number.isInteger(searched.data.total))
    const planned = call('preview_task_chunks', { target: '192.0.2.0/29', config: { pocscan: { enable: true } } })
    assert.equal(planned.scope, 'owner')
    assert.equal(planned.data.code, 0)
    assert.ok(planned.data.totalTargets > 0 && planned.data.estimatedTime > 0)
    call('search_external_assets', { platform: 'shodan', query: 'x' }, false)
    call('preview_task_chunks', { target: '1.1.1.1', projectId: unowned }, false)
    for (const name of personalNames) {
      call(name, { taskId: unowned }, false)
      call(name, { days: 7 }, false)
    }
    call('get_validation_result', { taskId: unowned, batchId: unowned }, false)
    const catalog = call('list_catalog_revisions', { kind: 'preset', pageSize: 1 })
    assert.equal(catalog.scope, 'platform')
    if (catalog.data.list.length) {
      const record = catalog.data.list[0]
      assert.deepEqual(call('get_catalog_revision', { kind: 'preset', recordId: record.id }).data, record)
    } else call('get_catalog_revision', { kind: 'preset', recordId: first.id }, false)
    call('get_inventory_quality', { projectId: second.id }, false)
    call('get_task_progress', { ...org, taskId: second.taskId }, false)
    call('get_project', { id: first.id }, false)
    call('get_schedule', { ...org, scheduleId: first.id }, false)
    call('get_certificate_validity', { ...task, recordId: first.id }, false)
    call('get_remediation_record', { ...task, recordId: first.id }, false)
    call('get_review_record', { ...task, kind: 'script', recordId: first.id }, false)
    call('get_report_summary', { ...task, versionId: first.id }, false)
    call('compare_asset_versions', { ...org, assetId: records.list[0].id, fromVersion: first.id, toVersion: second.id }, false)
    const audit = await admin('audit/list', { tokenId: grant.id, page: 1, pageSize: 100 })
    for (const name of successful) {
      const row = audit.list.find(row => row.action === name && row.outcome === 'success')
      assert.ok(row, name)
      // Platform and personal tools act without a project; organization tools record the selected project.
      assert.deepEqual(row.orgIds ?? [], platform.includes(name) || personalNames.includes(name) ? [] : [first.id], name)
    }
    await disableGrant(page, grant, client)
    const discovery = revoked?.()
    const jobs = await grantFromPage(page, web, samples, {
      details, title: 'ARTEX 本人工具', tools: personalNames, expanded: true, jobsOnly: true
    })
    const limited = clientForKey(jobs.key)
    const jobChecks = verifyJobAccess(limited)
    const revokeJobs = artex && artexDiscovery(artex.container, artex.token, artex.source, jobs.key, personalNames)
    assert.equal(limited('tools/call', { name: 'get_platform_health', arguments: {} }).isError, true)
    assert.equal(limited('tools/call', { name: 'get_task_progress', arguments: task }).isError, true)
    await disableGrant(page, jobs, limited)
    for (const name of personalNames) limited('tools/call', { name, arguments: { taskId: unowned } }, 401)
    const jobDiscovery = revokeJobs?.()
    evidence = { tools, successful, denied, discovery, jobChecks, jobDiscovery, jobsOnlyDisabled: true,
      previousCredentialUnchanged: true, disabled: true }
  } finally {
    const restored = await admin('config/save', { enabled: initial.config.enabled,
      allowedTools: initial.config.allowedTools, revision: saved.config.revision })
    assert.deepEqual(restored.config.allowedTools.slice().sort(), original)
    assert.deepEqual(names(baseline), legacy)
  }
  console.log('PASS expanded tools, owner-only job schemas, unowned denials, revocation and restoration')
  return { ...evidence, restored: true }
}
