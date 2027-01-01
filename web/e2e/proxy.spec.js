import { expect, test } from '@playwright/test'
import { SCAN_PHASES } from '../src/views/settings/scanPhases.js'

test.use({ locale: 'zh-CN', serviceWorkers: 'block' })

// 旧接口不返回 phases 时前端按全部阶段经代理提交。
const ALL = [...SCAN_PHASES]

async function mockProxyPage(page, baseURL, initial, extra = {}) {
  const paths = ['/settings-branding', '/proxy-pool']
  await page.addInitScript(menu => Object.assign(localStorage, {
    token: 'fixture-only', username: 'Taylor', userId: 'sample', role: 'admin',
    isAdmin: '1', managedPaths: JSON.stringify(menu), menuPaths: JSON.stringify(menu)
  }), paths)
  const responses = {
    'branding/config/get': { config: { title: 'Example' } },
    'theme/config/get': { config: { theme: 'light' } },
    'role/menus/sync': { allPaths: paths, menuPaths: paths, isAdmin: true },
    'user/profile/get': { username: 'Taylor', status: 'enable' },
    'user/onboarding/status': { done: true },
    'user/token/list': { list: [] },
    'user/token/scopes': { list: [] }
  }
  const errors = []
  const writes = []
  let reads = 0
  let data = initial
  const history = [{
    at: '2026-01-02T03:04:05Z', actorId: 'sample', actorName: 'Taylor', ip: '10.0.0.2',
    outcome: 'success', revision: 3,
    changes: [{ target: 'scan', action: 'update', fields: { enabled: [false, true], nodes: [[], ['Office']] } }]
  }]
  page.on('pageerror', err => errors.push(err.message))
  await page.route('**/*', route => {
    const request = route.request()
    const url = new URL(request.url())
    if (url.origin !== new URL(baseURL).origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    const path = url.pathname.replace(/^\/api\/v1\//, '')
    if (Object.hasOwn(responses, path)) return route.fulfill({ json: { code: 0, ...responses[path] } })
    if (request.method() === 'POST' && Object.hasOwn(extra, path)) {
      const result = extra[path](request.postDataJSON())
      if (result.config) data = result.config
      return route.fulfill({ json: { code: 0, data: result } })
    }
    if (request.method() === 'POST' && path === 'proxy/config/get') {
      reads++
    } else if (request.method() === 'POST' && path === 'proxy/status/get') {
      return route.fulfill({ json: { code: 0, data: { list: [] } } })
    } else if (request.method() === 'POST' && path === 'proxy/config/history') {
      return route.fulfill({ json: { code: 0, data: { total: history.length, list: history } } })
    } else if (request.method() === 'POST' && path === 'proxy/config/save') {
      const body = request.postDataJSON()
      writes.push(body)
      data = {
        revision: data.revision + 1,
        scanRoute: body.scanRoute,
        nodes: body.nodes.map(({ password, clearPassword, ...node }) => ({
          ...node, hasPassword: !clearPassword && !!(password || data.nodes.find(previous => previous.id === node.id)?.hasPassword)
        }))
      }
    } else {
      errors.push('Unexpected API request: ' + path)
      return route.abort()
    }
    return route.fulfill({ json: { code: 0, data } })
  })
  return { errors, writes, readCount: () => reads }
}

for (const width of [1440, 360]) {
  test(`管理员从扫描配置添加代理，配置扫描出口并查看变更历史（${width}px）`, async ({ page, baseURL }) => {
    await page.setViewportSize({ width, height: 800 })
    const { errors, writes, readCount } = await mockProxyPage(page, baseURL, {
      revision: 0, scanRoute: { enabled: false, nodeIds: [] }, nodes: []
    })

    await page.goto('/profile')
    if (width < 768) await page.locator('button[aria-controls="navigation"]').click()
    const menu = page.locator('#navigation')
    await menu.getByText('扫描配置', { exact: true }).click()
    await menu.getByText('代理池管理', { exact: true }).click()
    await expect(page).toHaveURL('/proxy-pool')
    await page.getByRole('button', { name: '添加代理' }).click()
    const drawer = page.getByRole('dialog')
    await drawer.getByLabel('名称').fill('Office')
    await drawer.getByLabel('主机名或 IP 地址').fill('proxy.example.org')
    await expect(drawer).not.toContainText('CSCAN_PROXY_KEY')
    await drawer.getByLabel('用户名（可选）').fill('service')
    await drawer.getByLabel('密码（可选）').fill('fixture-private')
    await drawer.getByRole('button', { name: '保存' }).click()
    await expect(page.getByText('http://proxy.example.org:8080')).toBeVisible()
    const node = {
      id: expect.stringMatching(/^[0-9a-f]{24}$/), name: 'Office', host: 'proxy.example.org',
      protocol: 'http', port: 8080, username: 'service', password: 'fixture-private', remark: '', enabled: true
    }
    expect(writes).toEqual([{ revision: 0, scanRoute: { enabled: false, nodeIds: [], phases: ALL }, nodes: [node] }])
    await page.reload()
    await expect(page.getByText('http://proxy.example.org:8080')).toBeVisible()
    await expect(page.getByText('HTTP 通知出口')).toHaveCount(0)
    await expect(page.locator('a[href="/settings-notify"]')).toHaveCount(0)

    const scan = page.locator('.scan-route')
    await scan.locator('.scan-nodes').click()
    await page.getByRole('option', { name: 'Office' }).click()
    await page.getByRole('dialog').getByRole('button', { name: '确认' }).click()
    await expect.poll(() => writes.length).toBe(2)
    expect(writes[1].scanRoute).toEqual({ enabled: false, nodeIds: [writes[0].nodes[0].id], phases: ALL })
    expect(writes[1].nodes[0]).not.toHaveProperty('password')
    await page.keyboard.press('Escape')
    await scan.locator('.el-select').first().click()
    await page.getByRole('option', { name: '代理池' }).click()
    await page.getByRole('dialog').getByRole('button', { name: '确认' }).click()
    await expect.poll(() => writes.length).toBe(3)
    expect(writes[2].scanRoute).toEqual({ enabled: true, nodeIds: [writes[0].nodes[0].id], phases: ALL })
    // 取消“指纹识别”后该阶段直连，其余阶段仍经代理。
    const fingerprint = scan.locator('.scan-phases .el-checkbox', { hasText: '指纹识别' })
    await fingerprint.click()
    await expect.poll(() => writes.length).toBe(4)
    const narrowed = ALL.filter(key => key !== 'fingerprint')
    expect(writes[3].scanRoute).toEqual({ enabled: true, nodeIds: [writes[0].nodes[0].id], phases: narrowed })
    await expect(fingerprint).not.toHaveClass(/is-checked/)

    await page.getByRole('button', { name: '变更历史' }).click()
    const historyDrawer = page.locator('.el-drawer:visible')
    await expect(historyDrawer.getByText('代理节点: — → Office')).toBeVisible()
    await expect(historyDrawer.getByText('版本', { exact: true })).toBeVisible()
    await historyDrawer.locator('.el-drawer__close-btn').click()

    await page.reload()
    await expect(scan.getByText('代理池', { exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: '删除' })).toBeDisabled()
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)
    expect(readCount()).toBe(3)
    expect(writes).toHaveLength(4)
    expect(writes[2].scanRoute).toEqual({ enabled: true, nodeIds: [writes[0].nodes[0].id], phases: ALL })
    expect(errors).toEqual([])
  })

  test(`扫描出口跨页全选和取消全选只影响筛选范围内的可选代理（${width}px）`, async ({ page, baseURL }) => {
    await page.setViewportSize({ width, height: 800 })
    const nodes = Array.from({ length: 14 }, (_, i) => ({
      id: (i + 1).toString(16).padStart(24, '0'), name: i ? 'East ' + i : 'West',
      host: `edge-${i}.example.com`, port: 8000 + i, protocol: 'https', remark: '',
      enabled: i !== 12, username: i === 13 ? 'team' : '', hasPassword: i === 13
    }))
    const { errors, writes } = await mockProxyPage(page, baseURL, {
      revision: 1, passwordReady: false, nodes, scanRoute: { enabled: true, nodeIds: [nodes[0].id, nodes[1].id] }
    })
    await page.goto('/proxy-pool')
    const search = page.getByLabel('搜索代理', { exact: true })
    const all = page.getByRole('checkbox', { name: /全选匹配的已启用代理/ })
    const dialog = page.getByRole('dialog')
    await search.fill('East')
    await expect(all).toBeChecked({ indeterminate: true })
    await page.getByText('全选匹配的已启用代理（1/12）').click()
    await expect(dialog).toContainText('共选中 13 个代理')
    await dialog.getByRole('button', { name: '取消' }).click()
    await expect(all).toBeChecked({ indeterminate: true })
    expect(writes).toHaveLength(0)

    await all.press('Space')
    await dialog.getByRole('button', { name: '确认' }).click()
    await expect(all).toBeChecked()
    expect(writes).toHaveLength(1)
    expect(writes[0].scanRoute).toEqual({ enabled: true, nodeIds: nodes.filter(node => node.enabled).map(node => node.id), phases: ALL })
    await expect(page.locator('.bulk input[type=checkbox]')).not.toBeChecked()
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)

    await page.getByText('全选匹配的已启用代理（12/12）').click()
    await expect(dialog).toContainText('共选中 1 个代理')
    await dialog.getByRole('button', { name: '确认' }).click()
    await expect(all).not.toBeChecked()
    expect(writes).toHaveLength(2)
    expect(writes[1].scanRoute).toEqual({ enabled: true, nodeIds: [nodes[0].id], phases: ALL })
    await search.fill('East 13')
    await expect(all).toBeEnabled()
    await search.fill('East 12')
    await expect(all).toBeDisabled()
    expect(errors).toEqual([])
  })

  test(`管理员翻页、搜索并单独编辑代理备注（${width}px）`, async ({ page, baseURL }) => {
    await page.setViewportSize({ width, height: 800 })
    const records = Array.from({ length: 13 }, (_, i) => ({
      id: (i + 1).toString(16).padStart(24, '0'),
      name: i === 12 ? 'Branch' : 'Region ' + String(i + 1).padStart(2, '0'),
      host: `edge-${i + 1}.example.com`, port: 8001 + i, protocol: i === 11 ? 'https' : 'http',
      enabled: true, username: i === 0 || i === 11 ? 'team' : '', remark: i === 11 ? '财务组' : ''
    }))
    const scanRoute = { enabled: false, nodeIds: [records[0].id], phases: ALL }
    const { errors, writes, readCount } = await mockProxyPage(page, baseURL, {
      revision: 7, scanRoute,
      nodes: records.map(node => ({ ...node, hasPassword: !!node.username }))
    })
    await page.goto('/settings-proxy')
    await expect(page).toHaveURL('/proxy-pool')
    const search = page.getByLabel('搜索代理', { exact: true })
    const rows = page.locator('.pool .node-list > li')
    await expect(rows).toHaveCount(10)
    await expect(rows.first()).toContainText('Region 01')
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)
    await page.locator('.pool .btn-next').click()
    await expect(rows).toHaveCount(3)
    await expect(rows.first()).toContainText('Region 11')

    // 仍有两页匹配时也应回到第一页。
    await search.fill('REGION')
    await expect(rows).toHaveCount(10)
    await expect(rows.first()).toContainText('Region 01')
    await search.fill('no-such-node')
    await expect(rows).toHaveCount(0)
    await search.fill('')
    await expect(rows).toHaveCount(10)
    for (const term of ['财务组', '8012', 'HTTPS', 'EDGE-12.example.com']) {
      await search.fill(term)
      await expect(rows).toHaveCount(1)
      await expect(rows.first()).toContainText('Region 12')
    }

    const editor = page.locator('.pool .remark-editor')
    await rows.locator('.remark-action').click()
    await expect(editor.locator('textarea')).toHaveValue('财务组')
    await editor.getByRole('button', { name: '取消' }).click()
    await expect(editor).toHaveCount(0)
    expect(writes).toHaveLength(0)
    await rows.locator('.remark-action').click()
    await editor.locator('textarea').fill('财务组 · 已复核')
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)
    await editor.getByRole('button', { name: '保存' }).click()
    await expect(editor).toHaveCount(0)
    await expect(rows.first()).toContainText('财务组 · 已复核')
    expect(writes).toEqual([{
      revision: 7, scanRoute,
      nodes: records.map((node, i) => i === 11 ? { ...node, remark: '财务组 · 已复核' } : node)
    }])
    expect(readCount()).toBe(1)
    await page.reload()
    await search.fill('已复核')
    await expect(rows).toHaveCount(1)
    await expect(rows.first()).toContainText('Region 12')
    expect(errors).toEqual([])
  })
}

for (const width of [1440, 360]) {
  test(`批量导入与停用并查看三类请求日志（${width}px）`, async ({ page, baseURL }) => {
    await page.setViewportSize({ width, height: 820 })
    const imports = []
    const logQueries = []
    const original = { revision: 0, nodes: [], scanRoute: { enabled: false, nodeIds: [], phases: ALL } }
    const first = {
      id: 'a'.repeat(24), name: 'lab.example:8080', host: 'lab.example', username: '', port: 8080,
      enabled: true, remark: '', protocol: 'http', hasPassword: false
    }
    const second = { ...first, id: 'b'.repeat(24), name: 'test.example:443', host: 'test.example', port: 443, protocol: 'https', username: 'editor', hasPassword: true }
    const at = '2026-12-28T00:00:00Z'
    const taskId = '018d9213-cd9f-7e0a-8dc2-59f17f9b2d7a-13'
    const { errors, writes } = await mockProxyPage(page, baseURL, original, {
      'proxy/import': body => {
        imports.push(body)
        return imports.length === 1
          ? { imported: 1, existed: 1, updated: 0, invalid: 1, invalidLines: [{ line: 4, reason: 'invalidPort' }],
              config: { ...original, revision: 1, nodes: [first] } }
          : { imported: 1, existed: 0, updated: 0, invalid: 0, invalidLines: [],
              config: { ...original, revision: 2, nodes: [first, second] } }
      },
      'proxy/status/get': () => ({ list: [
        { nodeId: second.id, checkedAt: at, ok: true, latencyMs: 17, exitIp: '2001:db8::1', region: 'us' }
      ] }),
      'proxy/pool/request-logs': body => {
        logQueries.push(body)
        if (body.kind === 'traffic') return {
          items: [
            { at, taskId, nodeId: first.id, nodeName: first.name, method: 'POST', status: 202, durationMs: 27 },
            { at, taskId: '', nodeId: second.id, nodeName: second.name, method: 'GET', status: 0, durationMs: 145 }
          ]
        }
        return body.kind === 'admin' ? { items: [
          { at, operation: 'import', status: 200, durationMs: 4, ip: '127.0.0.1', actor: 'Taylor' }
        ] } : { items: [
          { at, nodeId: second.id, nodeName: second.name, ok: true, latencyMs: 17, exitIp: '2001:db8::1', region: 'us' },
          { at, nodeId: first.id, nodeName: first.name, ok: false, latencyMs: 0, error: '代理不可达' }
        ] }
      }
    })
    await page.goto('/proxy-pool')
    await page.getByRole('button', { name: '批量导入' }).click()
    const drawer = page.getByRole('dialog')
    await expect(drawer).not.toContainText('CSCAN_PROXY_KEY')
    const content = '# import\nlab.example:8080\nlab.example:8080\nbad'
    const editor = drawer.getByRole('textbox')
    await editor.fill(content)
    await drawer.getByRole('button', { name: '确认导入' }).click()
    await expect(drawer.getByText('第 4 行')).toBeVisible()
    await drawer.getByText('第 4 行').click()
    await expect(editor).toBeFocused()
    expect(await editor.evaluate(el => el.value.slice(el.selectionStart, el.selectionEnd))).toBe('bad')
    const authenticated = 'https://editor:fixture-private@test.example:443'
    await editor.fill(authenticated)
    await drawer.getByRole('button', { name: '确认导入' }).click()
    await expect(drawer).toHaveCount(0)
    expect(imports).toEqual([{ revision: 0, content }, { revision: 1, content: authenticated }])
    await expect(page.locator('.node-list > li')).toHaveCount(2)
    await page.locator('.node-list .el-checkbox').first().click()
    await page.getByRole('button', { name: '批量停用' }).click()
    await drawer.getByRole('button', { name: '批量停用' }).click()
    await expect.poll(() => writes.length).toBe(1)
    expect(writes[0].nodes.map(row => row.enabled)).toEqual([false, true])
    expect(writes[0].nodes[1]).not.toHaveProperty('password')
    await expect(page.locator('.node-list')).not.toContainText('fixture-private')
    expect(writes[0].scanRoute).toEqual(original.scanRoute)
    await expect(page.locator('.node-list .el-checkbox.is-checked')).toHaveCount(0)
    const open = async name => {
      const tab = page.getByRole('tab', { name, exact: true })
      await tab.click()
    }
    const selectField = (container, name) => container.locator('.el-select').filter({
      has: page.getByRole('combobox', { name, exact: true })
    })
    // 订阅功能已移除：页签只剩代理节点和请求日志。
    await expect(page.locator('.proxy-tabs').getByRole('tab')).toHaveCount(2)
    await expect(page.getByRole('tab', { name: '平台管理' })).toHaveCount(0)
    await expect(page.getByRole('tab', { name: '订阅管理' })).toHaveCount(0)
    await open('请求日志')
    const journal = page.locator('.request-journal')
    await expect(journal).toContainText('POST /proxy/import')
    await journal.getByText('连通性检测', { exact: true }).click()
    await expect(journal.locator('tbody tr')).toHaveCount(2)
    await expect(journal).toContainText('代理不可达')
    await expect(journal).toContainText('2001:db8::1')
    await expect(selectField(journal, '当前所属平台')).toHaveCount(0)
    const search = journal.getByRole('textbox')
    await search.fill('2001:db8::1')
    await expect(journal.locator('tbody tr')).toHaveCount(1)
    await expect(journal.locator('tbody')).toContainText(second.name)
    await search.fill('lab.example')
    await expect(journal.locator('tbody')).toContainText(first.name)
    await search.fill('')
    await selectField(journal, '结果').click()
    await page.getByRole('option', { name: '失败', exact: true }).click()
    await expect(journal.locator('tbody tr')).toHaveCount(1)
    await expect(journal.locator('tbody')).toContainText('代理不可达')
    await journal.getByText('扫描流量', { exact: true }).click()
    await expect(journal.locator('tbody tr')).toHaveCount(2)
    await expect(journal.locator('tbody')).toContainText(taskId)
    await expect(journal.locator('tbody')).toContainText('未收到响应')
    await expect(journal.locator('tbody')).toContainText('202')
    await expect(journal).not.toContainText('fixture-private')
    await expect(journal).not.toContainText('代理不可达')
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)
    await search.fill('cd9f-7e0a')
    await expect(journal.locator('tbody tr')).toHaveCount(1)
    await expect(journal.locator('tbody')).toContainText('POST')
    await search.fill('')
    await expect(selectField(journal, '当前所属平台')).toHaveCount(0)
    await selectField(journal, '结果').click()
    await page.getByRole('option', { name: '未收到响应', exact: true }).click()
    await expect(journal.locator('tbody')).toContainText('GET')
    await journal.getByText('管理请求', { exact: true }).click()
    await expect(journal).toContainText('Taylor')
    expect(logQueries).toEqual([{ kind: 'admin' }, { kind: 'checks' }, { kind: 'traffic' }, { kind: 'admin' }])
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width)
    expect(errors).toEqual([])
  })
}
