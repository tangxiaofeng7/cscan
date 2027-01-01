import { expect, test } from './fixtures/offline-page.js'
import { readFile } from 'node:fs/promises'
import { releaseVersion } from './fixtures/version.js'

const url = '/asset-management/space-search'
const records = Array.from({ length: 101 }, (_, i) => ({
  id: String(i + 1), host: 'item' + (i + 1) + '.invalid', port: 443, service: 'https',
}))
const failure = { code: 500 }
const list = rows => ({ code: 0, total: rows.length, list: rows })
const stats = { code: 0, data: { metrics: [] } }
const button = (scope, name) => scope.getByRole('button', { name, exact: true })
const refreshPage = page => button(page, '刷新当前页').click()

test.use({ locale: 'zh-CN', serviceWorkers: 'block' })

async function open(page, baseURL, query, reply, language = 'zh-CN') {
  const requests = []
  const origin = new URL(baseURL).origin
  await page.addInitScript(locale => {
    Object.assign(localStorage, { token: 'inventory-fixture', username: 'Admin', role: 'admin', isAdmin: '1', locale })
  }, language)
  await page.route('**/*', async route => {
    const request = route.request()
    const { pathname, origin: target } = new URL(request.url())
    if (pathname.endsWith('/VERSION')) return route.fulfill({ body: releaseVersion, headers: { 'Access-Control-Allow-Origin': '*' } })
    if (origin !== target) return route.abort()
    if (!pathname.startsWith('/api/')) return route.continue()
    const api = pathname.replace('/api/v1/', '')
    if (api === 'role/menus/sync') return route.fulfill({ json: { code: 0, isAdmin: true, allPaths: [url], menuPaths: [url] } })
    const params = request.postDataJSON() || {}
    requests.push({ api, params })
    const json = await reply?.(api, params) ?? (api === 'asset/stat' ? stats : { ...list([]), done: true })
    return route.fulfill({ json })
  })
  await page.goto(query == null ? url : url + '?view=global&tab=' + query)
  await expect(page.locator(query == null ? '.targets-view' : '.global-attack-surface-view')).toBeVisible({ timeout: 20000 })
  return requests
}

for (const [tab, api] of [['dir', 'dirscan/result/list'], ['js', 'jsfinder/list']]) {
  test(tab + ' 清单与详情不显示研判，点击抽屉外侧须确认', async ({ page, baseURL }) => {
    const record = {
      id: 'sample', url: 'https://example.invalid/resource', path: '/resource', statusCode: 200,
      vulName: '示例', severity: 'info', legacyNote: 'old-reason'
    }
    const detailApi = api.replace(/list$/, 'detail')
    const requests = await open(page, baseURL, tab, name => {
      if (name === api) return list([record])
      if (name === detailApi) return { code: 0, data: {
        ...record, request: 'record-detail', tags: ['info-leak', 'dirscan'],
        result: '路径: /resource | 状态码: 200 | AI研判: old-reason'
      } }
    })
    const view = page.locator('.attack-surface-inventory')
    await expect(button(view, '详情')).toBeVisible()
    await expect(view).not.toContainText(/研判|old-reason/)
    await expect(view.locator('.batch-left .el-input-number')).toHaveCount(0)
    await button(view, '详情').click()
    const drawer = page.locator('.app-drawer:visible')
    await expect(drawer).toContainText('record-detail')
    if (tab === 'js') await expect(drawer).toContainText('路径: /resource | 状态码: 200')
    await expect(drawer).not.toContainText(/研判|old-reason/)
    await page.mouse.click(12, 180)
    const prompt = page.locator('.drawer-close-confirm')
    await button(prompt, '继续查看').click()
    await expect(prompt).toBeHidden()
    await expect(drawer).toContainText('record-detail')
    await page.mouse.click(12, 180)
    await button(prompt, '确认关闭').click()
    await expect(drawer).toBeHidden()
    expect(requests.filter(row => row.api.includes('/ai/'))).toEqual([])
    expect(requests.filter(row => row.api === detailApi)).toEqual([{ api: detailApi, params: { id: record.id } }])
    const params = requests.find(row => row.api === api).params
    expect(Object.keys(params).some(key => /^ai[A-Z_]/.test(key))).toBe(false)
  })
}

test('手动添加资产抽屉误点保留草稿，确认后关闭，窄屏操作可见', async ({ page, baseURL }) => {
  const requests = await open(page, baseURL, null)
  const launch = button(page, '手动添加资产')
  await launch.click()
  const drawer = page.locator('.app-drawer:visible')
  const input = drawer.locator('textarea')
  await input.fill('sample.invalid')
  await page.mouse.click(8, 150)
  const prompt = page.locator('.drawer-close-confirm')
  await expect(prompt).toContainText('未保存')
  await page.mouse.click(8, 150)
  await expect(prompt).toBeVisible()
  await button(prompt, '继续编辑').click()
  await expect(input).toHaveValue('sample.invalid')
  await page.mouse.click(8, 150)
  await button(prompt, '确认关闭').click()
  await expect(drawer).toBeHidden()
  await launch.click()
  await expect(input).toHaveValue('')
  await page.setViewportSize({ width: 320, height: 560 })
  await expect(button(drawer, '取消')).toBeInViewport({ ratio: 0.99 })
  await expect(button(drawer, '确认')).toBeInViewport({ ratio: 0.99 })
  await button(drawer, '取消').click()
  await expect(drawer).toBeHidden()
  expect(requests.some(row => row.api === 'asset/import')).toBe(false)
})

test('英文归档说明在手机上可完整换行', async ({ page, baseURL }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  const requests = await open(page, baseURL, null, api => {
    if (api === 'asset/target/list') return list([
      { id: 'domain:sample.invalid', targetValue: 'sample.invalid', targetType: 'domain', archived: false },
      { id: 'domain:legacy.invalid', targetValue: 'legacy.invalid', targetType: 'domain' }
    ])
  }, 'en-US')
  const selection = page.locator('.targets-view .el-table__row .el-checkbox')
  const archive = page.locator('.targets-view .toolbar-right .el-button--danger')
  await selection.last().click()
  await expect(archive).toBeDisabled()
  await selection.first().click()
  await expect(archive).toBeDisabled()
  await selection.last().click()
  await expect(archive).toBeEnabled()
  await archive.click()
  expect(requests.some(row => row.api === 'asset/target/delete/review')).toBe(false)
  const label = page.locator('.cascade-choice .el-checkbox__label')
  await expect(label).toContainText(/permanent/i)
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 844 })
    await expect.poll(() => label.evaluate(node => {
      const dialog = node.closest('.el-drawer').getBoundingClientRect()
      const range = document.createRange()
      range.selectNodeContents(node)
      return [...range.getClientRects()].every(r => r.left >= dialog.left && r.right <= Math.min(innerWidth, dialog.right))
    })).toBe(true)
  }
})

test('目标视图按启用组织查询当前台账，清空后恢复原筛选，窄屏工具栏不溢出', async ({ page, baseURL }) => {
  const orgId = 'a'.repeat(24)
  const requests = await open(page, baseURL, null, (api, params) => {
    if (api === 'organization/list') return list([
      { id: orgId, name: '示例分部', status: 'enable' },
      { id: 'b'.repeat(24), name: '停用分部', status: 'disable' },
    ])
    if (api === 'asset/target/list') {
      const id = params.orgId ? (params.refresh ? 'latest' : params.page === 2 ? 'next' : 'branch') : params.archived ? 'archived' : 'all'
      return {
        ...list([{ id, targetValue: id + '.invalid' }]), page: params.page, pageSize: params.pageSize,
        total: params.orgId ? 11 : 1,
        verifiedOrgId: params.orgId, selectionVerified: true,
      }
    }
  })
  const view = page.locator('.targets-view')
  const org = view.locator('.org-filter')
  const archived = view.locator('.toolbar-left .el-checkbox')
  const latest = () => requests.filter(row => row.api === 'asset/target/list').at(-1).params
  await expect(view.locator('.target-value')).toHaveText('all.invalid')
  await expect(button(view, '刷新')).toHaveCount(0)
  await expect(org).toContainText('全部组织')
  await view.locator('.search-input input').fill('invalid')
  await archived.click()
  await expect(view.locator('.target-value')).toHaveText('archived.invalid')
  expect(requests.some(row => row.api === 'organization/list')).toBe(false)
  await org.click()
  const option = page.getByRole('option', { name: '示例分部' })
  await expect(option).toBeVisible()
  await expect(page.getByRole('option', { name: '停用分部' })).toHaveCount(0)
  await org.locator('input').fill('示例')
  await option.click()
  await expect(view.locator('.target-value')).toHaveText('branch.invalid')
  await expect(archived).toBeHidden()
  expect(latest()).toMatchObject({ orgId, page: 1, query: 'invalid' })
  for (const key of ['archived', 'targetType', 'scanStatus', 'scope']) expect(latest()).not.toHaveProperty(key)
  await view.locator('.btn-next').click()
  await expect(view.locator('.target-value')).toHaveText('next.invalid')

  await page.setViewportSize({ width: 360, height: 800 })
  const fits = () => view.locator('.toolbar').evaluate(el =>
    el.scrollWidth <= el.clientWidth + 1 && el.getBoundingClientRect().right <= innerWidth + 1)
  await expect.poll(fits).toBe(true)
  const before = requests.length
  await refreshPage(page)
  await expect(view.locator('.target-value')).toHaveText('latest.invalid')
  expect(latest()).toMatchObject({ orgId, page: 2, query: 'invalid', refresh: true })
  expect(requests.slice(before).map(row => row.api).sort()).toEqual(['asset/target/list', 'organization/list'])
  await org.hover()
  await org.locator('.el-select__clear').click()
  await expect(view.locator('.target-value')).toHaveText('archived.invalid')
  await expect(archived.locator('input')).toBeChecked()
  expect(latest()).toMatchObject({ archived: true, query: 'invalid' })
  expect(latest()).not.toHaveProperty('orgId')
  await expect.poll(fits).toBe(true)
})

test('全局刷新只重读当前页签的清单、统计和筛选选项', async ({ page, baseURL }) => {
  const requests = await open(page, baseURL, 'service')
  const view = page.locator('.global-attack-surface-view')
  const tabs = view.locator('.inventory-tabs [role="tab"]')
  await expect(tabs).toHaveCount(5)
  expect(await tabs.evaluateAll(nodes => nodes.every(tab => {
    const pane = document.getElementById(tab.getAttribute('aria-controls'))
    return pane?.getAttribute('role') === 'tabpanel' && pane.getAttribute('aria-labelledby') === tab.id
  }))).toBe(true)
  for (const [tab, reads] of [
    ['service', ['asset/inventory', 'asset/filterOptions']],
    // The unfiltered statistics endpoint gives incorrect totals for a filtered list.
    ['dir', ['dirscan/result/list']],
    ['js', ['jsfinder/list']],
    ['sensitive', ['jsfinder/list']],
    ['vuln', ['vul/list', 'vul/stat']],
  ]) {
    const start = tab === 'service' ? 0 : requests.length
    const current = view.locator('#tab-' + tab)
    if (tab !== 'service') await current.click()
    await expect(current).toHaveAttribute('aria-selected', 'true')
    await expect.poll(() => requests.slice(start).map(item => item.api)).toEqual(expect.arrayContaining(reads))
    await expect(view.locator('.inventory-tabs [role="tabpanel"]:visible')).toHaveCount(1)
    if (tab !== 'service') {
      const search = view.locator('.pro-table-top-toolbar [role="combobox"]')
      await expect(search).toHaveAccessibleName(/\S/)
      await expect(search.locator('input')).toHaveAccessibleName(await search.getAttribute('aria-label'))
    }
    await expect(button(view, '刷新')).toHaveCount(0)
    const before = requests.length
    await refreshPage(page)
    await expect(button(page, '刷新当前页')).toBeEnabled()
    await expect(current).toHaveAttribute('aria-selected', 'true')
    expect(requests.slice(before).map(row => row.api).sort()).toEqual(['asset/stat', ...reads].sort())
    if (tab === 'sensitive' || tab === 'js') {
      const { params } = requests.slice(before).find(row => row.api === 'jsfinder/list')
      expect(params.sensitiveOnly).toBe(tab === 'sensitive' ? true : undefined)
      expect(Object.keys(params).some(key => /^ai[A-Z_]/.test(key))).toBe(false)
    }
  }
})

for (const [tab, endpoint] of [
  ['service', 'asset/inventory'], ['dir', 'dirscan/result/list'], ['js', 'jsfinder/list'],
  ['sensitive', 'jsfinder/list'], ['vuln', 'vul/list']
]) {
  test(`台账 ${tab} 首屏与每次重试只读一次，内层失败禁止导出，恢复后显示空表`, async ({ page, baseURL }) => {
    const empty = list([])
    const nested = { ...empty, data: { ...empty, code: 500 } }
    const replies = [failure, nested, empty]
    const requests = await open(page, baseURL, tab, api => {
      if (api === endpoint) return replies.shift() ?? failure
    })
    const reads = () => requests.filter(item => item.api === endpoint).length
    const panel = page.locator('#pane-' + tab)
    const retry = button(panel, '重试')
    for (const count of [1, 2]) {
      await expect.poll(reads).toBe(count)
      await expect(retry).toBeEnabled()
      await expect(panel).toContainText('数据加载失败')
      await expect(panel.locator('.el-table__row:visible, .el-table__empty-block:visible, .global-clear:visible')).toHaveCount(0)
      await expect(button(panel, '导出')).toBeDisabled()
      expect(reads()).toBe(count)
      await retry.click()
    }
    // The empty table can briefly appear as soon as the error clears, before the retry response.
    await expect.poll(reads).toBe(3)
    await expect(panel.locator('.el-loading-mask:visible')).toHaveCount(0)
    await expect(panel.locator('.el-table__empty-block')).toBeVisible()
    await expect(retry).toHaveCount(0)
    await expect(page.locator('#tab-' + tab)).toHaveAttribute('aria-selected', 'true')
    expect(reads()).toBe(3)
  })
}

test('服务清单只允许完整导出，刷新异常显示只读快照，失权清空', async ({ page, baseURL }) => {
  let mode = 'failed'
  const files = []
  page.on('download', download => files.push(download))
  await open(page, baseURL, 'service', (api, { page, pageSize }) => {
    if (api !== 'asset/inventory') return
    if (mode === 'failed' || (mode === 'partial' && page === 2)) return failure
    if (mode === 'denied') return { code: 403 }
    return { code: 0, total: records.length, page, pageSize, list: records.slice((page - 1) * pageSize, page * pageSize) }
  })
  const view = page.locator('.global-asset-view')
  const save = button(view, '导出')
  await expect(view).toContainText('数据加载失败')
  await expect(view).not.toContainText('暂无数据')
  await expect(save).toBeDisabled()
  mode = 'partial'
  await button(view, '重试').click()
  await save.click()
  await expect(page.locator('.el-message').filter({ hasText: '导出失败' })).toBeVisible()
  expect(files).toHaveLength(0)
  mode = 'ready'
  const [download] = await Promise.all([page.waitForEvent('download'), save.click()])
  const csv = await readFile(await download.path(), 'utf8')
  expect(csv.trim().split(/\r?\n/).slice(1).map(row => row.split(',')[0])).toEqual(records.map(row => row.host))
  mode = 'failed'
  await refreshPage(page)
  await expect(view).toContainText('只读')
  await expect(view.locator('.global-table')).toHaveAttribute('inert', '')
  await expect(save).toBeDisabled()
  mode = 'denied'
  await button(view, '重试').click()
  await expect(view).toContainText('没有权限')
  await expect(view.locator('.endpoint-host')).toHaveCount(0)
})

test('取消阻塞中的导出后不再翻页，重新导出完整 UTF-8 CSV 并将公式前缀保存为文本', async ({ page, baseURL }) => {
  let release
  const gate = new Promise(resolve => { release = resolve })
  const pages = []
  const files = []
  const rows = records.map((row, i) => ({ ...row, title: i === 0 ? '=2+2' : '样例' + i }))
  page.on('download', file => files.push(file))
  await open(page, baseURL, 'service', async (api, { page, pageSize }) => {
    if (api !== 'asset/inventory') return
    if (pageSize === 100) {
      pages.push(page)
      if (pages.length === 1) await gate
    }
    return { code: 0, total: rows.length, page, pageSize, list: rows.slice((page - 1) * pageSize, page * pageSize) }
  })
  const view = page.locator('.global-asset-view')
  await button(view, '导出').click()
  await expect.poll(() => pages.slice()).toEqual([1])
  try {
    const [aborted] = await Promise.all([
      page.waitForEvent('requestfailed', {
        predicate: req => req.url().endsWith('/asset/inventory') && req.postDataJSON()?.pageSize === 100,
        timeout: 5000,
      }),
      button(view, '取消导出').click(),
    ])
    expect(aborted.failure()?.errorText).toMatch(/ERR_ABORTED|NS_BINDING_ABORTED|cancel/i)
  } finally {
    release()
  }
  await page.waitForLoadState('networkidle')
  await expect(page.locator('.el-message--error')).toHaveCount(0)
  expect(pages).toEqual([1])
  expect(files).toHaveLength(0)
  const [file] = await Promise.all([page.waitForEvent('download'), button(view, '导出').click()])
  expect(pages).toEqual([1, 1, 2, 1, 2])
  expect(files).toHaveLength(1)
  const bytes = await readFile(await file.path())
  expect([...bytes.subarray(0, 3)]).toEqual([0xef, 0xbb, 0xbf])
  const csv = new TextDecoder('utf-8', { fatal: true }).decode(bytes)
  expect(csv.endsWith('\r\n')).toBe(true)
  expect(csv.replaceAll('\r\n', '')).not.toMatch(/[\r\n]/)
  const data = csv.split('\r\n').slice(1, -1)
  expect(data).toHaveLength(101)
  expect(data.map(row => row.split(',')[0])).toEqual(rows.map(row => row.host))
  expect(data[0].split(',')[5]).toBe("'=2+2")
  expect(data[100].split(',')[5]).toBe('样例100')
})

test('站点深链接在统计失败、筛选缺失时不加载，恢复后查询和导出都带 webOnly', async ({ page, baseURL }) => {
  let release
  let response = new Promise(resolve => { release = resolve })
  const queries = []
  await open(page, baseURL, 'service&metric=exposure.sites', (api, body) => {
    if (api === 'asset/stat') return response
    if (api === 'asset/inventory') {
      queries.push(body)
      return list(body.webOnly ? records.slice(0, 1) : [records[0], { id: 'other', host: 'other.invalid', port: 123, title: '' }])
    }
  })
  const label = page.getByText('无法核对指标筛选条件', { exact: false })
  await expect(page.locator('.metrics-loading')).toBeVisible()
  await expect(page.locator('.global-asset-view')).toHaveCount(0)
  expect(queries).toEqual([])
  release(failure)
  await expect(label).toBeVisible()
  await expect(page.locator('.global-asset-view')).toHaveCount(0)
  const metric = { key: 'exposure.sites', value: 1, applicable: true, drilldown: { tab: 'service', filters: {} } }
  response = { code: 0, data: { metrics: [metric] } }
  await button(page.locator('.metrics-section'), '重试').click()
  await expect(page.locator('.metric-bubble')).toBeVisible()
  await expect(label).toBeVisible()
  expect(queries).toEqual([])
  metric.drilldown.filters = { webOnly: true }
  await refreshPage(page)
  await expect(page.locator('.endpoint-host')).toHaveText(records[0].host)
  const [download] = await Promise.all([page.waitForEvent('download'), button(page.locator('.global-asset-view'), '导出').click()])
  const csv = await readFile(await download.path(), 'utf8')
  expect(csv).toContain(records[0].host)
  expect(csv).not.toContain('other.invalid')
  expect(queries.length).toBeGreaterThanOrEqual(2)
  expect(queries.every(row => row.webOnly === true)).toBe(true)
})

test('敏感信息下钻校验筛选，刷新和 CSV 保留条件，切回 JS 后恢复完整列表', async ({ page, baseURL }) => {
  const metric = { key: 'risk.sensitiveInfo', value: 1, applicable: true, drilldown: { tab: 'sensitive', filters: {} } }
  const flagged = { id: 'flagged', vulName: '风险记录', tags: ['info-leak'] }
  const normal = { id: 'normal', vulName: '普通文件', tags: ['js-file'] }
  const queries = []
  await open(page, baseURL, 'sensitive&metric=risk.sensitiveInfo', (api, body) => {
    if (api === 'asset/stat') return { code: 0, data: { metrics: [metric] } }
    if (api === 'jsfinder/list') {
      queries.push(body)
      return list(body.sensitiveOnly ? [flagged] : [flagged, normal])
    }
  })
  await expect(page.getByText('无法核对指标筛选条件', { exact: false })).toBeVisible()
  expect(queries).toEqual([])
  metric.drilldown.filters = { sensitiveOnly: true }
  await refreshPage(page)
  const panel = page.locator('#pane-sensitive')
  await expect(panel).toContainText(flagged.vulName)
  await page.reload()
  await expect(panel).toContainText(flagged.vulName)
  await button(panel, '导出').click()
  await page.getByRole('menuitem', { name: /CSV/i }).click()
  const confirm = page.getByRole('dialog', { name: '导出' })
  await expect(confirm).toContainText('敏感信息')
  const [download] = await Promise.all([page.waitForEvent('download'), button(confirm, '确定').click()])
  const csv = await readFile(await download.path(), 'utf8')
  expect(csv).toContain(flagged.vulName)
  expect(csv).not.toContain(normal.vulName)
  expect(queries.length).toBeGreaterThanOrEqual(3)
  expect(queries.every(row => row.sensitiveOnly === true)).toBe(true)
  const before = queries.length
  await page.locator('#tab-js').click()
  await expect(page.locator('#pane-js')).toContainText(normal.vulName)
  await expect(page).not.toHaveURL(/metric=/)
  for (const row of queries.slice(before)) expect(row).not.toHaveProperty('sensitiveOnly')
})

test('迟到的资产响应不能覆盖新抽屉，证书限定服务端口，时间线报错可重试', async ({ page, baseURL }) => {
  let release
  const gate = new Promise(resolve => { release = resolve })
  let offline = true
  const requests = await open(page, baseURL, 'service', async (api, body) => {
    if (api === 'asset/inventory') return list([{ ...records[0], tls: { status: 'unavailable' } }, { ...records[1], tls: { status: 'expired', issuerOrg: 'issuer-443' } }])
    if (api === 'asset/detail') {
      if (body.id === records[0].id) await gate
      return { code: 0, data: records.find(row => row.id === body.id) }
    }
    if (api === 'asset/target/certs') return list([{ host: records[1].host, port: 443, status: 'expired', issuerOrg: 'issuer-443' }])
    if (['assets/history', 'vul/list'].includes(api)) return offline ? failure : list([])
  })
  const drawer = page.locator('.asset-detail-sheet')
  const rows = page.locator('.global-table .el-table__row .port-cell')
  await expect(page.locator('.global-table .el-table__row').first()).toContainText('未能核对当前服务证书')
  await rows.first().click()
  await expect.poll(() => requests.some(row => row.api === 'asset/detail')).toBeTruthy()
  await drawer.locator('.el-drawer__close-btn').click()
  await expect(drawer).toBeHidden()
  await rows.nth(1).click()
  await expect(drawer).toContainText('issuer-443')
  const observed = page.waitForResponse(response => response.url().endsWith('/asset/detail'))
  release()
  await observed
  await expect(drawer.locator('.el-drawer__title')).toContainText(records[1].host)
  expect(requests.filter(row => row.api === 'asset/target/certs').map(row => row.params)).toEqual([
    expect.objectContaining({ host: records[1].host, port: 443 }),
  ])
  await drawer.locator('#tab-timeline').click()
  await expect(drawer).toContainText('资产变更读取失败')
  await expect(drawer).toContainText('风险历史读取失败')
  await expect(drawer).not.toContainText('暂无变化记录')
  expect(requests.find(row => row.api === 'assets/history').params).toMatchObject({ assetId: records[1].id, fieldsOnly: true })
  expect(requests.find(row => row.api === 'vul/list').params).toMatchObject({ host: records[1].host, port: 443, timeline: true })
  offline = false
  await button(drawer, '重试').click()
  await expect(drawer).toContainText('暂无变化记录')
})

test('漏洞状态与复验状态可组合筛选，刷新后列表和统计保留相同条件', async ({ page, baseURL }) => {
  const requests = await open(page, baseURL, 'vuln')
  const view = page.locator('.vul-view')
  const panel = view.locator('.filters-panel')
  const select = label => panel.locator('.el-form-item').filter({ has: page.getByText(label, { exact: true }) }).locator('.el-select')
  const filters = [['状态', '已标记修复'], ['复验状态', '目标不可达']]
  async function expectFiltered() {
    for (const api of ['vul/list', 'vul/stat']) {
      await expect.poll(() => requests.findLast(row => row.api === api)?.params)
        .toMatchObject({ status: 'marked_fixed', reverifyStatus: 'unreachable' })
    }
  }

  await button(view, '过滤器').click()
  for (const [label, value] of filters) {
    await select(label).click()
    await page.getByRole('option', { name: value, exact: true }).click()
  }
  await button(panel, '应用').click()
  await expectFiltered()
  await expect.poll(() => Object.fromEntries(new URL(page.url()).searchParams))
    .toMatchObject({ riskStatus: 'marked_fixed', riskReverifyStatus: 'unreachable' })

  requests.length = 0
  await page.reload()
  await expectFiltered()
  await button(view, '过滤器').click()
  for (const [label, value] of filters) await expect(select(label)).toContainText(value)
})

test('已修复记录复验时图标与文字保持单行，再次检出后列表和详情同步为待修复', async ({ page, baseURL }) => {
  const risk = { id: 'r1', vulName: '合成记录', severity: 'high' }
  const fixed = { ...risk, status: 'fixed', fixedAt: '2026-01-01 12:00:00', fixConfirmSource: 'manual' }
  let record = { ...fixed, reverifyStatus: 'failed', verifyPending: true, reverifyConclusion: 'unreachable' }
  await open(page, baseURL, 'vuln', api => {
    if (api === 'vul/list') return list([record])
    if (api === 'worker/list') return list([{ status: 'running' }])
    if (api === 'vul/reverify') {
      record = { ...fixed, reverifyStatus: 'reverifying' }
      return { code: 0 }
    }
    if (api === 'vul/detail') return { code: 0, data: record }
  })
  const row = page.locator('.vul-view .el-table__row')
  await expect(row.locator('.el-tag--info')).toHaveText('已标记修复')
  await expect(row.locator('.reverify-tag')).toHaveText('目标不可达')
  await button(row, '更多').click()
  await page.getByRole('menuitem', { name: '复验' }).click()
  await button(page.locator('.el-message-box'), '确定').click()

  async function expectSingleLine(scope) {
    const tag = scope.locator('.el-tag').filter({ hasText: '复验中' })
    await expect(tag.locator('.is-loading')).toBeVisible()
    expect(await tag.evaluate(el => el.querySelector('.el-tag__content').offsetHeight <= el.clientHeight)).toBe(true)
  }
  await expectSingleLine(row)
  await button(row, '详情').click()
  const drawer = page.locator('.app-drawer:visible')
  await expectSingleLine(drawer)
  await expect(drawer).toContainText(fixed.fixedAt)
  record = { ...risk, status: 'open', reverifyStatus: 'done', reverifyConclusion: 'still_vuln' }
  for (const scope of [row, drawer]) {
    await expect(scope.locator('.reverify-tag.el-tag--danger')).toHaveText('漏洞仍存在', { timeout: 10000 })
    await expect(scope.locator('.el-tag').getByText('待修复', { exact: true })).toBeVisible()
  }
  await expect(drawer).not.toContainText(fixed.fixedAt)
  await expect(drawer).not.toContainText('manual')
})

test('重新进入列表时继续显示复验中，未检出后显示已修复', async ({ page, baseURL }) => {
  const risk = { id: 'r1', vulName: '合成记录', severity: 'high' }
  let record = { ...risk, status: 'open', reverifyStatus: 'reverifying' }
  const requests = await open(page, baseURL, 'vuln', api => {
    if (api === 'vul/list') return list([record])
    if (api === 'vul/detail') return { code: 0, data: record }
  })
  const row = page.locator('.vul-view .el-table__row')
  await expect(row.locator('.reverify-tag')).toHaveText('复验中')
  record = { ...risk, status: 'fixed', reverifyStatus: 'done', reverifyConclusion: 'fixed', reverifyAt: '2026-01-02 12:00:00' }
  await expect(row.locator('.reverify-tag.el-tag--success')).toHaveText('未检出漏洞', { timeout: 10000 })
  await expect(row.locator('.el-tag').getByText('已修复', { exact: true })).toBeVisible()
  await expect(row).toContainText(record.reverifyAt)
  expect(requests.some(row => row.api === 'vul/reverify')).toBe(false)
})

test('悬停操作列不能遮挡详情抽屉', async ({ page, baseURL }) => {
  const risk = { id: 'r1', status: 'open', vulName: '合成记录', severity: 'high' }
  await open(page, baseURL, 'vuln', api => {
    if (api === 'vul/list') return list([risk])
    if (api === 'vul/detail') return { code: 0, data: risk }
  })
  const details = button(page, '详情').first()
  await details.hover()
  const box = await details.boundingBox()
  await details.click()
  const drawer = page.locator('.el-drawer:visible').last()
  await expect(drawer).toContainText(risk.vulName)
  await expect.poll(() => drawer.evaluate((panel, rect) =>
    panel.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2)), box)
  ).toBe(true)
})

test('风险详情失败提示摘要并可重试查看证据', async ({ page, baseURL }) => {
  const risk = { id: 'r1', source: 'jsfinder', status: 'open', vulName: '合成记录', severity: 'high', host: 'demo.invalid' }
  let offline = true
  await open(page, baseURL, 'vuln', api => {
    if (api === 'vul/list') return list([risk])
    if (api === 'vul/detail') return offline ? failure : { code: 0, data: { ...risk, evidence: { matcherName: '核对标记', extractedResults: ['DEMO-ONLY'] } } }
  })
  await button(page, '详情').first().click()
  const drawer = page.locator('.el-drawer:visible').last()
  await expect(drawer).toContainText('当前仅展示列表摘要')
  offline = false
  await button(drawer, '重试').click()
  await expect(drawer).toContainText('核对标记')
  await expect(drawer).toContainText('DEMO-ONLY')
  await expect(drawer).not.toContainText('当前仅展示列表摘要')
})

for (const language of ['zh-CN', 'en-US']) {
  test(language + ' 窄屏风险深链接及窗口改变后选中页签完整可见', async ({ page, baseURL }) => {
    await page.setViewportSize({ width: 360, height: 800 })
    await open(page, baseURL, 'vuln', undefined, language)
    const tab = page.locator('#tab-vuln')
    await expect(tab).toHaveAttribute('aria-selected', 'true')
    const search = page.locator('.attack-surface-inventory input:visible').first()
    for (const width of [360, 390, 320, 360]) {
      await search.focus()
      await page.setViewportSize({ width, height: 800 })
      if (width === 320) {
        const original = await tab.textContent()
        await page.locator('.language-switcher').click()
        await page.getByRole('menuitem', { name: language === 'zh-CN' ? 'English' : '简体中文' }).click()
        await expect(tab).not.toHaveText(original)
      }
      await expect(page.locator('.current-section')).toContainText(await tab.textContent())
      await expect.poll(() => tab.evaluate(node => {
        const box = node.getBoundingClientRect()
        const viewport = node.closest('.el-tabs__nav-scroll').getBoundingClientRect()
        const line = node.parentElement.querySelector('.el-tabs__active-bar').getBoundingClientRect()
        return document.activeElement !== node && line.width > 0 && line.left >= box.left - 1 && line.right <= box.right + 1 &&
          box.width > 0 && box.left >= Math.max(0, viewport.left) - 1 && box.right <= Math.min(innerWidth, viewport.right) + 1
      })).toBe(true)
      if (width !== 320) await expect(search).toBeFocused()
    }
  })
}

test('普通资料并发冲突后保留草稿，按最新备注原值重试且不覆盖其他字段', async ({ page, baseURL }) => {
  const item = {
    id: 'domain:sample.invalid', targetValue: 'sample.invalid', targetType: 'domain',
    labels: ['原标签'], memo: '初始备注', colorTag: '#112233'
  }
  let stored = item
  const requests = await open(page, baseURL, null, (api, params) => {
    if (api === 'asset/target/list') return list([item])
    if (api === 'asset/stat') return { code: 0, data: { metrics: [], target: stored } }
    if (api === 'asset/target/detail') return { code: 0, data: { meta: stored } }
    if (api === 'asset/target/update') {
      if (stored === item) stored = { ...item, memo: '他人修改', labels: ['其他标签'], colorTag: '#445566' }
      if (params.expected?.memo !== stored.memo) return { code: 409 }
      stored = { ...stored, memo: params.memo }
      return { code: 0 }
    }
  })
  await page.locator('.edit-icon').first().click()
  const drawer = page.locator('.target-settings-drawer')
  const memo = drawer.locator('textarea')
  const save = button(drawer, '保存标签、备注和颜色')
  const updates = () => requests.filter(row => row.api === 'asset/target/update').map(row => row.params)
  await expect(memo).toHaveValue('初始备注')
  await memo.fill('待保存的草稿')
  await save.click()
  await expect(button(drawer, '核对最新内容')).toBeVisible()
  await expect(save).toBeDisabled()
  expect(updates()).toEqual([{ targetId: item.id, memo: '待保存的草稿', expected: { memo: '初始备注' } }])
  await button(drawer, '核对最新内容').click()
  await expect(drawer.locator('.detail-review')).toContainText('他人修改')
  await button(drawer, '保留草稿继续编辑').click()
  await expect(memo).toHaveValue('待保存的草稿')
  await expect(save).toBeEnabled()
  expect(updates()).toHaveLength(1)
  const saved = page.waitForResponse('**/asset/target/update')
  await save.click()
  await saved
  await expect(save).toBeDisabled()
  await expect(drawer.locator('.detail-review')).toHaveCount(0)
  expect(updates()).toHaveLength(2)
  expect(updates()[1]).toEqual({ targetId: item.id, memo: '待保存的草稿', expected: { memo: '他人修改' } })
  expect(stored).toMatchObject({ memo: '待保存的草稿', labels: ['其他标签'], colorTag: '#445566' })
})

test('资产登记仅填写负责人，取消关闭后保留草稿并且只保存一次', async ({ page, baseURL }) => {
  const item = { id: 'domain:sample.invalid', targetValue: 'sample.invalid', targetType: 'domain', registrationRevision: 0 }
  const requests = await open(page, baseURL, null, api => {
    if (api === 'asset/target/list') return list([item])
    if (api === 'asset/stat') return { code: 0, data: { metrics: [], target: item } }
    if (api === 'asset/target/update') return { code: 0 }
  })
  await page.locator('.edit-icon').first().click()
  const drawer = page.locator('.target-settings-drawer')
  const row = text => drawer.locator('.form-row').filter({ hasText: text })
  const person = row('负责人').locator('input')
  await expect(row('资产所属').locator('input')).toHaveValue('')
  await expect(row(/授权状态|网络归属|变更原因|授权范围|审批来源|有效起日|证据日期/)).toHaveCount(0)
  await person.fill('张三')
  await drawer.locator('.el-drawer__close-btn').click()
  await button(page, '留在此页').click()
  await expect(person).toHaveValue('张三')
  const updates = () => requests.filter(r => r.api === 'asset/target/update').map(r => r.params)
  expect(updates()).toEqual([])
  const saved = page.waitForResponse('**/asset/target/update')
  await drawer.locator('.save-btn').click()
  await saved
  await expect(drawer.locator('.save-btn:not(.is-loading)')).toBeDisabled()
  expect(updates()).toEqual([{
    targetId: item.id, registrationRevision: 0,
    registration: { assetAffiliation: '', responsiblePerson: '张三' }
  }])
})
