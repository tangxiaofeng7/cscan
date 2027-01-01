import { expect, test } from './fixtures/offline-page.js'
import { releaseVersion } from './fixtures/version.js'

const summary = {
  vulnAccepted: 0, vulnDeferred: 0, vulnFalsePositive: 0,
  generatedAt: '2026-12-24T09:38:30+08:00', evaluated: true, vulnOpenUnknown: 0,
  code: 0, evaluatedAssets: 12864, assetTotal: 12864, assetNew: 48, domainCount: 984, ipCount: 5260, siteCount: 3321, portCount: 875,
  groups: 48, dirScans: 126, vulnTotal: 652, vulnFixed: 167, vulnIgnored: 57,
  vulnOpen: 428, vulnOpenCritical: 18, vulnOpenHigh: 64, vulnOpenMedium: 156, vulnOpenLow: 118, vulnOpenInfo: 72,
  taskTotal: 1262, taskCompleted: 1194, taskPartial: 6, taskRunning: 26, taskPending: 14, taskFailed: 22, workerOnline: 18, workerOffline: 2,
  trendDays: ['12-18', '12-19', '12-20', '12-21', '12-22', '12-23', '12-24'],
  trendCompleted: [36, 68, 52, 94, 72, 113, 92], trendPartial: [1, 0, 0, 0, 1, 2, 2], trendFailed: [7, 16, 8, 25, 13, 28, 12],
  topPorts: [80, 443, 22, 53, 8080, 8000, 3306, 5432, 110, 25].map((port, i) => ({ name: String(port), count: 3500 - 360 * i })),
  topService: ['HTTP', 'HTTPS', 'SSH', 'SMTP', 'DNS'].map((name, i) => ({ name, count: 800 - 185 * i })),
  topApp: ['Nginx', 'Express', 'Apache', 'IIS', 'Vue'].map((name, i) => ({ name, count: 900 - 185 * i })),
  asset: { total: 12864, newInWindow: 326, growthRate: 2.534, byCategory: { domain: 236, ip: 90 } },
  risk: { open: 428, newInWindow: 32, fixedInWindow: 46, netChange: -14 }
}

test.use({ locale: 'zh-CN', serviceWorkers: 'block', timezoneId: 'Asia/Shanghai' })

const GiB = 1024 ** 3

function nodeSnapshot(name, resources) {
  return { name, online: true, sampledAt: new Date().toISOString(), resources }
}

async function openDashboard(page, baseURL, initial = summary, workers = [], inventoryAdmin = false) {
  const host = nodeSnapshot('cscan-box', {
    cpuPercent: 2, cpuCores: 4, memoryPercent: 22, memoryUsed: 7 * GiB / 4, memoryTotal: 8 * GiB,
    diskPercent: 34, diskFree: 132 * GiB, diskTotal: 200 * GiB, uptimeSeconds: 11829600
  })
  const state = { response: initial, host, errors: [], versionChecks: [] }
  const origin = new URL(baseURL).origin
  page.on('pageerror', error => state.errors.push(error.message))
  await page.addInitScript(admin => {
    Object.assign(localStorage, { token: 'ui-fixture', username: 'Admin', role: 'admin' })
    if (admin) Object.assign(localStorage, { isAdmin: '1', userId: 'inventory-admin' })
  }, inventoryAdmin)
  await page.route('**/*', route => {
    const url = new URL(route.request().url())
    if (url.pathname.endsWith('/build-images.yml/runs')) {
      state.versionChecks.push(route.request().headers().referer || '')
      return route.fulfill({ json: { workflow_runs: [
        { conclusion: 'success', event: 'push', head_branch: 'main', head_sha: 'a'.repeat(40) }
      ] }, headers: { 'Access-Control-Allow-Origin': '*' } })
    }
    if (url.pathname.endsWith('/' + 'a'.repeat(40) + '/VERSION')) {
      state.versionChecks.push(route.request().headers().referer || '')
      return route.fulfill({ body: releaseVersion, headers: { 'Access-Control-Allow-Origin': '*' } })
    }
    if (url.origin !== origin) return route.abort()
    if (inventoryAdmin && url.pathname === '/api/v1/role/menus/sync') {
      const paths = ['/dashboard', '/asset-management/space-search']
      return route.fulfill({ json: { code: 0, isAdmin: true, allPaths: paths, menuPaths: paths } })
    }
    if (url.pathname === '/api/v1/dashboard/summary') return route.fulfill({ json: state.response })
    if (url.pathname === '/api/v1/dashboard/resources' && route.request().method() === 'POST') {
      return route.fulfill({ json: { code: 0, data: { host, workers, workersUnavailable: false } } })
    }
    if (url.pathname.startsWith('/api/')) return route.fulfill({ json: { code: 0, done: true } })
    return route.continue()
  })
  await page.goto('/dashboard')
  // 首次冷启动需要 Vite 编译工作台和图表依赖，等待路由就绪后再检查动效。
  await expect(page.locator('.dashboard')).toBeVisible({ timeout: 15000 })
  return state
}

test('首页显示主机和多个 Worker 的资源，刷新后更新读数，旧节点缺失的磁盘用量显示为横线', async ({ page, baseURL }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  const worker = nodeSnapshot('worker-a', {
    cpuPercent: 41, cpuCores: 8, memoryPercent: 50, memoryUsed: 8 * GiB, memoryTotal: 16 * GiB,
    diskPercent: 75, diskFree: 64 * GiB, diskTotal: 256 * GiB, uptimeSeconds: 7200
  })
  const legacy = nodeSnapshot('worker-legacy-0123456789abcdef0123456789abcdef', {
    cpuPercent: 0, memoryPercent: 19, diskPercent: null
  })
  const state = await openDashboard(page, baseURL, { ...summary, workerOnline: 2, workerOffline: 0 }, [worker, legacy])
  const panel = page.locator('.system-resources')
  const gauges = panel.locator('.resource-gauge')
  const rows = panel.locator('.resource-worker')
  await expect(panel).toContainText('系统资源')
  await expect(gauges).toHaveCount(3)
  await expect(gauges).toContainText(['2%', '22%', '34%'])
  await expect(rows).toHaveCount(2)
  await expect(rows.filter({ hasText: worker.name })).toContainText(/41%.*50%.*75%/s)
  await expect(rows.filter({ hasText: legacy.name })).toContainText(/0%.*19%.*—/s)
  await rows.first().getByRole('button').click()
  await expect(rows.first().locator('.resource-gauge')).toContainText(['8 核', '8 GB / 16 GB', '剩余 64 GB / 256 GB'])

  state.host.resources.cpuPercent = 63
  state.host.sampledAt = new Date(Date.parse(state.host.sampledAt) + 10000).toISOString()
  worker.resources.cpuPercent = 87
  worker.sampledAt = state.host.sampledAt
  await page.getByRole('button', { name: '刷新当前页' }).click()
  await expect(gauges.first()).toContainText('63%')
  await expect(rows.filter({ hasText: worker.name })).toContainText('87%')
  await expect(rows.first().locator('.sparkline')).toHaveCount(3)

  for (const width of [320, 1440]) {
    await page.setViewportSize({ width, height: 820 })
    await expect.poll(() => page.locator('.dashboard, .system-resources, .resource-worker').evaluateAll(elements =>
      elements.filter(el => el.scrollWidth > el.clientWidth + 1).map(el => el.className)
    )).toEqual([])
  }
  expect(state.errors).toEqual([])
})

test('工作台先显示本地版本，用户主动联网检查才请求版本文件', async ({ page, baseURL }) => {
  await page.setViewportSize({ width: 360, height: 780 })
  const state = await openDashboard(page, baseURL)
  const version = page.locator('.version-bar')
  await expect(version.locator('strong')).toHaveText(process.env.APP_VERSION || releaseVersion)
  await expect(version.getByRole('button', { name: '联网检查更新' })).toBeVisible()
  await page.waitForLoadState('networkidle')
  expect(state.versionChecks).toEqual([])
  await version.getByRole('button', { name: '联网检查更新' }).click()
  await expect(version.getByRole('status')).toContainText(releaseVersion)
  expect(state.versionChecks).toEqual(['', ''])
  expect(await version.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
  expect(state.errors).toEqual([])
})

test('显示真实生成时间，未评估不打分，待处理卡片保留筛选条件', async ({ page, baseURL }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  const state = await openDashboard(page, baseURL, { ...summary, evaluated: false })
  await expect(page.locator('.timestamp')).toContainText('09:38:30')
  await expect(page.locator('.score-details')).toContainText('尚未评估')
  await expect(page.locator('.score')).toHaveText('—')
  state.response = { ...summary, vulnOpenUnknown: 2, vulnOpenInfo: 70 }
  await page.getByRole('button', { name: '刷新当前页' }).click()
  await expect(page.locator('.score-details')).toContainText('未知（待核实）')
  await expect(page.locator('.score')).toHaveText('69')
  await page.locator('.metric.risk button').click()
  await expect(page).toHaveURL(/space-search\?view=global&tab=vuln&status=open/)
  expect(state.errors).toEqual([])
})

test('数字和图表可刷新，刷新失败保留上次成功的快照', async ({ page, baseURL }) => {
  const state = await openDashboard(page, baseURL)
  const assets = page.locator('.metric.assets .number')
  const refresh = page.getByRole('button', { name: '刷新当前页' })
  await expect(page.locator('.overview-toolbar .refresh')).toHaveCount(0)
  await expect(assets).toHaveText('12,864')
  await expect(page.locator('.plot canvas')).toHaveCount(4)
  const bars = page.getByTitle('柱状图')
  await bars.click()
  await expect(bars).toHaveAttribute('aria-pressed', 'true')
  state.response = { ...summary, assetTotal: 812, topApp: [] }
  await refresh.click()
  await expect(assets).toHaveText('812')
  await expect(bars).toHaveAttribute('aria-pressed', 'true')
  await expect(page.locator('.plot canvas')).toHaveCount(3)
  state.response = { code: 500 }
  await refresh.click()
  await expect(page.getByText('更新失败，显示上次获取的数据')).toBeVisible()
  await expect(assets).toHaveText('812')
  state.response = { ...summary, assetTotal: 2000 }
  await refresh.click()
  await expect(assets).toHaveText('2,000')
  await expect(page.locator('.plot canvas')).toHaveCount(4)
  await expect(page.locator('.dashboard .el-alert')).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test('概览忽略内层错误夹带的数字，失权后清除旧快照', async ({ page, baseURL }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  const state = await openDashboard(page, baseURL)
  const assets = page.locator('.metric.assets .number')
  await expect(assets).toHaveText('12,864')
  const refresh = page.getByRole('button', { name: '刷新当前页' })
  const alert = page.locator('.dashboard .el-alert')
  async function requestSummary(response, retry = false) {
    await expect(refresh).toBeEnabled()
    const trigger = retry ? alert.getByRole('button') : refresh
    await expect(trigger).toBeEnabled()
    state.response = response
    const [received] = await Promise.all([
      page.waitForResponse(res => new URL(res.url()).pathname === '/api/v1/dashboard/summary'),
      retry ? trigger.press('Enter') : trigger.click()
    ])
    expect(await received.json()).toEqual(response)
    await expect(refresh).toBeEnabled()
  }
  for (const response of [{ code: 0 }, { ...summary, data: { ...summary, code: 500, assetTotal: 987 } }]) {
    await requestSummary(response)
    await expect(alert).toContainText('更新失败')
    await expect(assets).toHaveText('12,864')
  }
  await requestSummary({ ...summary, data: { ...summary, code: 403 } })
  await expect(alert).toContainText('暂时无法获取概览数据')
  await expect(assets).toHaveCount(0)
  await expect(page.locator('.dashboard .timestamp')).toHaveCount(0)
  await requestSummary({ code: 0, data: summary }, true)
  await expect(alert).toHaveCount(0)
  await expect(assets).toHaveText('12,864')
  expect(state.errors).toEqual([])
})

test('工作台停留期间自动显示新任务和后续状态', async ({ page, baseURL }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.clock.install()
  const empty = {
    ...summary, taskTotal: 0, taskCompleted: 0, taskPartial: 0, taskRunning: 0, taskPending: 0, taskFailed: 0,
    trendDays: ['12-24'], trendCompleted: [0], trendPartial: [0], trendFailed: [0]
  }
  const state = await openDashboard(page, baseURL, empty)
  const card = page.locator('.metric.tasks')
  await expect(card.locator('.number')).toHaveText('0')
  state.response = { ...empty, taskTotal: 1, taskRunning: 1 }
  await page.clock.fastForward(10000)
  await expect(card.locator('.number')).toHaveText('1')
  await expect(card.locator('.detail')).toHaveText('1')
  state.response = { ...empty, taskTotal: 1, taskPartial: 1, trendPartial: [1] }
  await page.clock.fastForward(10000)
  await expect(card.locator('.detail')).toHaveText('0')
  await expect(card.locator('.number')).toHaveText('1')
  await expect(page.locator('.task-grid > div').filter({ hasText: '部分完成' }).locator('.count-value')).toHaveText('1')
  expect(state.errors).toEqual([])
})

test('部分完成计入总数，状态及每日趋势与已完成、失败分开显示', async ({ page, baseURL }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  const state = await openDashboard(page, baseURL, {
    ...summary, taskTotal: 1, taskCompleted: 0, taskPartial: 1, taskRunning: 0, taskPending: 0, taskFailed: 0,
    trendDays: ['12-24'], trendCompleted: [0], trendPartial: [1], trendFailed: [0]
  })
  await expect(page.locator('.metric.tasks .number')).toHaveText('1')
  const states = page.locator('.summary-grid > div')
  await expect(states.filter({ hasText: '部分完成' }).locator('.count-value')).toHaveText('1')
  await expect(states.filter({ hasText: '已完成' }).locator('.count-value')).toHaveText('0')
  await expect(page.locator('.plot').first()).toHaveAttribute('aria-label', /已完成 0 部分完成 1 失败 0/)
  expect(state.errors).toEqual([])
})

test('成功、历史完成与待核对单列，旧版汇总及缺失值不会冒充成功', async ({ page, baseURL }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  const split = {
    ...summary, taskTotal: 1265, taskSuccess: 1190, taskLegacyCompleted: 4, taskUnverified: 3,
    trendDays: ['12-24'], trendCompleted: [5], trendSuccess: [3], trendLegacyCompleted: [2],
    trendPartial: [0], trendFailed: [1]
  }
  const state = await openDashboard(page, baseURL, split)
  const grid = page.locator('.task-grid')
  const chart = page.locator('.plot').first()
  const refresh = page.getByRole('button', { name: '刷新当前页' })
  for (const [label, count, status] of [
    ['任务成功', '1,190', 'SUCCESS'], ['历史完成', '4', 'COMPLETED'], ['状态待核对', '3', 'UNVERIFIED']
  ]) {
    await expect(grid.getByRole('link', { name: label })).toHaveAttribute('href', new RegExp('/task\\?status=' + status + '$'))
    await expect(grid.locator('div').filter({ hasText: label }).locator('.count-value')).toHaveText(count)
  }
  await expect(chart).toHaveAttribute('aria-label', /任务成功 3 历史完成 2 部分完成 0 失败 1/)
  await expect(page.locator('.flow .endpoints').getByRole('button', { name: /任务成功/ })).toContainText('1,190')
  state.response = { ...split, unavailable: ['tasks'] }
  await refresh.click()
  await expect(grid.getByRole('link')).toHaveCount(0)
  await expect(grid.locator('div').filter({ hasText: '状态待核对' }).locator('.count-value')).toHaveText('—')
  state.response = summary
  await refresh.click()
  await expect(grid.locator('div').filter({ hasText: '已完成合计' }).locator('.count-value')).toHaveText('1,194')
  await expect(chart).toHaveAttribute('aria-label', /已完成 36/)
  await expect(chart).not.toHaveAttribute('aria-label', /任务成功/)
  await expect(page.getByText('已完成合计未区分成功与历史完成。')).toBeVisible()
  expect(state.errors).toEqual([])
})

test('漏洞统计失败时其他分区仍刷新，重试后能区分真实零值与统计不可用', async ({ page, baseURL }) => {
  const state = await openDashboard(page, baseURL)
  const risk = page.locator('.metric.risk .number')
  const score = page.locator('.score')
  const alert = page.locator('.dashboard .el-alert')
  await expect(risk).toHaveText('428')

  const zeroVulns = {
    ...summary, evaluatedAssets: 12865, assetTotal: 12865, vulnTotal: 0, vulnFixed: 0, vulnIgnored: 0,
    vulnOpen: 0, vulnOpenCritical: 0, vulnOpenHigh: 0, vulnOpenMedium: 0, vulnOpenLow: 0, vulnOpenInfo: 0
  }
  state.response = { ...zeroVulns, unavailable: ['vuln'] }
  await page.getByRole('button', { name: '刷新当前页' }).click()
  await expect(page.locator('.metric.assets .number')).toHaveText('12,865')
  await expect(risk).toHaveText('—')
  await expect(score).toHaveText('—')
  await expect(page.locator('.score-row')).toContainText('暂不可用')
  await expect(page.locator('.severity')).not.toBeVisible()

  state.response = { ...zeroVulns, risk: { open: 0, newInWindow: 0, fixedInWindow: 0, netChange: 0 } }
  await alert.locator('button').click()
  await expect(alert).toHaveCount(0)
  await expect(risk).toHaveText('0')
  await expect(score).toHaveText('100')
  expect(state.errors).toEqual([])
})

test('单项查询出错时只隐藏依赖它的合计，趋势保留查询成功的日期', async ({ page, baseURL }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  const state = await openDashboard(page, baseURL, {
    ...summary, unavailable: ['assetOverview', 'portCount', 'trend', 'topApp'],
    trendCompleted: [36, null, 52], trendPartial: [1, null, 0], trendFailed: [7, null, 8], trendDays: summary.trendDays.slice(0, 3)
  })
  await expect(page.locator('.metric.assets .number')).toHaveText('—')
  await expect(page.locator('.metric.assets .detail')).toHaveText('+326')
  await expect(page.locator('.score')).toHaveText('—')
  await expect(page.locator('.severity .total')).toHaveText('428')
  await expect(page.locator('.flow .core')).toHaveCount(0)
  await expect(page.locator('.flow .endpoints .count-value').first()).toHaveText('—')
  await expect(page.locator('.flow .endpoints .count-value').nth(1)).toHaveText('3,321')
  await expect(page.locator('.plot')).toHaveCount(3)
  await expect(page.locator('.plot').first()).toHaveAttribute('aria-label', /12-18.*36.*12-19.*暂不可用.*12-20.*52/)
  await expect(page.locator('.dashboard .el-empty')).toContainText('暂不可用')
  expect(state.errors).toEqual([])
})

test('首屏错误可重试，空响应不展示虚构趋势或无效数值', async ({ page, baseURL }) => {
  const state = await openDashboard(page, baseURL, { code: 500 })
  await expect(page.getByText('暂时无法获取概览数据')).toBeVisible()
  await expect(page.locator('.metric')).toHaveCount(0)
  state.response = Object.fromEntries(Object.entries(summary).map(([key, value]) => [key, typeof value === 'number' ? 0 : null]))
  await page.locator('.dashboard .el-alert button').click()
  await expect(page.locator('.welcome')).toBeVisible()
  await expect(page.locator('.dashboard .el-empty')).toHaveCount(0)
  await page.getByRole('button', { name: '查看详细统计' }).click()
  await expect(page.locator('.dashboard .el-empty')).toHaveCount(5)
  await expect(page.locator('.number')).toHaveText(['0', '0', '0', '0'])
  await expect(page.locator('.score')).toHaveText('—')
  await page.getByRole('button', { name: '收起详细统计' }).click()
  await expect(page.locator('.welcome')).toBeVisible()
  state.response = summary
  await page.getByRole('button', { name: '刷新当前页' }).click()
  await expect(page.locator('.welcome')).toHaveCount(0)
  await expect(page.locator('.plot canvas')).toHaveCount(4)
  await expect(page.locator('.dashboard')).not.toContainText(/NaN|undefined|Infinity/)
  expect(state.errors).toEqual([])
})

test('卡片跟随鼠标倾斜，移开复位，减少动态效果时关闭倾斜', async ({ page, baseURL }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  const state = await openDashboard(page, baseURL)
  const card = page.locator('.metric.assets')
  const face = card.locator('.face')
  await expect(card.locator('.number')).toHaveText('12,864')
  await card.hover({ position: { x: 30, y: 30 } })
  await expect(face).not.toHaveCSS('transform', 'none')
  await expect.poll(() => face.evaluate(el => getComputedStyle(el, '::after').opacity)).toBe('1')
  await page.mouse.move(0, 0)
  await expect(face).toHaveCSS('transform', 'none')
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await card.hover({ position: { x: 20, y: 40 } })
  await expect(face).toHaveCSS('transform', 'none')
  expect(state.errors).toEqual([])
})

test('拖动侧栏不改变窗口宽度，图表随内容区缩放并在刷新后保留菜单宽度', async ({ page, baseURL }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.addInitScript(() => localStorage.setItem('userId', 'layout-fixture'))
  const state = await openDashboard(page, baseURL)
  const menu = page.locator('#navigation')
  const handle = page.getByRole('separator', { name: '导航菜单宽度' })
  const plot = page.locator('.plot').first()
  const canvas = plot.locator('canvas')
  await expect(canvas).toBeVisible()
  await expect(menu).toHaveCSS('width', '272px')
  const initial = await plot.evaluate(el => el.clientWidth)
  const box = await handle.boundingBox()
  const x = box.x + box.width / 2
  await page.mouse.move(x, 320)
  await page.mouse.down()
  await page.mouse.move(x + 100, 320, { steps: 5 })
  await expect(handle).toHaveAttribute('aria-valuenow', '372')
  await page.mouse.up()
  await expect(menu).toHaveCSS('width', '372px')
  await expect.poll(() => plot.evaluate(el => el.clientWidth)).toBeLessThan(initial)
  await expect.poll(() => plot.evaluate(el =>
    Math.abs(el.querySelector('canvas').clientWidth - el.clientWidth)
  )).toBeLessThan(2)
  await page.reload()
  await expect(menu).toHaveCSS('width', '372px')
  await handle.press('ArrowLeft')
  await expect(menu).toHaveCSS('width', '362px')
  await handle.dblclick()
  await expect(menu).toHaveCSS('width', '272px')
  expect(state.errors).toEqual([])
})

test('跳转分段并适应窄屏、平板与宽屏，图表跟随可用宽度', async ({ page, baseURL }) => {
  await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: 'dark' })
  const state = await openDashboard(page, baseURL)
  await page.setViewportSize({ width: 390, height: 844 })
  const title = page.locator('.chapter')
  await title.click()
  await page.getByRole('menuitem', { name: '资产与风险' }).click()
  await expect(title).toHaveText('资产与风险')
  await page.locator('main').evaluate(el => { el.scrollTop = el.scrollHeight })
  await expect(title).toHaveText('服务与指纹')
  await title.click()
  await page.getByRole('menuitem', { name: '安全概览' }).click()
  await expect(title).toHaveText('安全概览')
  await page.setViewportSize({ width: 1920, height: 1500 })
  await title.click()
  await page.getByRole('menuitem', { name: '资产与风险' }).click()
  await expect(title).toHaveText('资产与风险')
  for (const width of [320, 390, 768, 1024, 1200, 1280, 1366, 1920]) {
    await page.setViewportSize({ width, height: 830 })
    await expect.poll(() => page.evaluate(() => {
      const elements = document.querySelectorAll('main,.dashboard,.metric,.story,.panel,.severity,.workspace-header')
      return Array.from(elements).filter(el => el.scrollWidth > el.clientWidth + 1).map(el => el.className)
    })).toEqual([])
    await expect.poll(() => page.locator('.plot').first().evaluate(el =>
      Math.abs(el.querySelector('canvas').clientWidth - el.clientWidth)
    )).toBeLessThan(2)
    await page.locator('main').evaluate(el => { el.scrollTop = 0 })
    await expect.poll(() => page.locator('.dashboard').evaluate(el =>
      el.querySelector('.metrics').getBoundingClientRect().top -
      el.querySelector('.overview-toolbar').getBoundingClientRect().bottom
    )).toBeGreaterThanOrEqual(0)
  }
  expect(state.errors).toEqual([])
})

test('严重及高危只查待修复两级，统计业务异常和空结果分开', async ({ page, baseURL }) => {
  await openDashboard(page, baseURL)
  let response = { code: 500 }
  const calls = []
  await page.route('**/api/v1/asset/stat', route => route.fulfill({ json: response }))
  await page.route('**/api/v1/vul/list', route => {
    calls.push(route.request().postDataJSON())
    return route.fulfill({ json: { code: 0, total: 0, list: [] } })
  })
  await page.locator('.flow-container button').filter({ hasText: '严重及高危' }).click()
  await expect.poll(() => calls.at(-1)).toMatchObject({ status: 'open', criticalOrHigh: true })
  const metrics = page.locator('.metrics-section')
  await expect(metrics).toContainText('加载失败')
  response = { code: 403 }
  await metrics.locator('button').click()
  await expect(metrics).toContainText('没有权限')
  response = { code: 0, data: { metrics: [] } }
  await page.reload()
  await expect(metrics).toContainText('暂无数据')
  await page.locator('.el-radio-button').filter({ hasText: /^待修复$/ }).click()
  await expect.poll(() => calls.at(-1)?.criticalOrHigh).toBeUndefined()
  expect(calls.at(-1).status).toBe('open')
})

test('风险批删确认说明审计留存，部分删除提示实际数量并刷新列表', async ({ page, baseURL }) => {
  const state = await openDashboard(page, baseURL, summary, [], true)
  const rows = ['first', 'second'].map(id => ({ id, authority: id + '.invalid', vulName: id, severity: 'high', status: 'open' }))
  const requests = []
  await page.route('**/api/v1/vul/list', route => {
    const list = requests.length ? rows.slice(1) : rows
    return route.fulfill({ json: { code: 0, total: list.length, list } })
  })
  await page.route('**/api/v1/vul/batchDelete', route => {
    requests.push(route.request().postDataJSON())
    return route.fulfill({ json: { code: 207, msg: '已确认删除 1/2 条，请核对' } })
  })
  await page.locator('.metric.risk button').click()
  const table = page.locator('.vul-view')
  const records = table.locator('.el-table__body-wrapper .el-table__row')
  await expect(records).toHaveCount(2)
  await table.locator('.el-table__header-wrapper .el-checkbox').first().click()
  await table.getByRole('button', { name: /批量删除.*2/ }).click()
  const dialog = page.locator('.el-message-box')
  await expect(dialog).toContainText('处置审计仅保留状态、时间和操作人')
  await dialog.locator('button.el-button--primary').click()
  await expect(page.locator('.el-message--warning')).toContainText('已确认删除 1/2 条')
  await expect(records).toHaveCount(1)
  expect(requests).toEqual([{ ids: ['first', 'second'] }])
  expect(state.errors).toEqual([])
})

test('全局清理预览显示保留的处置事件，清理中断后刷新数据', async ({ page, baseURL }) => {
  const state = await openDashboard(page, baseURL, summary, [], true)
  const requests = []
  const previewId = 'a'.repeat(64)
  await page.route('**/api/v1/vul/list', route => {
    const list = (requests.length < 2 ? ['first', 'second'] : ['second']).map(id => ({ id, vulName: id, status: 'open' }))
    return route.fulfill({ json: { code: 0, total: list.length, list } })
  })
  await page.route('**/api/v1/vul/clear/review', route => {
    const body = route.request().postDataJSON()
    requests.push(body)
    return route.fulfill({ json: body.preview
      ? { code: 0, count: 2, retainedEvents: 3, previewId }
      : { code: 409, deletedCount: 1, msg: '清理未全部确认' } })
  })
  await page.goto('/asset-management/space-search?view=global&tab=vuln')
  const table = page.locator('.vul-view')
  const records = table.locator('.el-table__body-wrapper .el-table__row')
  await expect(records).toHaveCount(2)
  await table.locator('.global-clear').click()
  const dialog = page.locator('.el-message-box')
  await expect(dialog).toContainText('保留 3 条处置事件')
  await dialog.getByRole('button', { name: '确认全局清理' }).click()
  await expect(page.locator('.el-message--error')).toContainText('已确认删除 1/2 条')
  await expect(records).toHaveCount(1)
  expect(requests).toEqual([{ scope: 'global', preview: true }, { scope: 'global', confirm: true, expectedCount: 2, previewId }])
  expect(state.errors).toEqual([])
})

for (const mode of ['static', 'sticky']) {
  test('工作台章节实际滚动并随容器位置更新，顶栏模式 ' + mode, async ({ page, baseURL }) => {
    await page.setViewportSize({ width: 1240, height: 720 })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.addInitScript(headerMode => localStorage.setItem('cscan:appearance', JSON.stringify({ headerMode })), mode)
    await openDashboard(page, baseURL)
    const title = page.locator('.chapter')
    const scroll = page.locator('.workspace')
    await title.click()
    await page.getByRole('menuitem', { name: '资产与风险' }).click()
    await expect.poll(() => scroll.evaluate(el => el.scrollTop)).toBeGreaterThan(0)
    await expect(title).toHaveText('资产与风险')
    await scroll.evaluate(el => { el.scrollTop = el.scrollHeight })
    await expect(title).toHaveText('服务与指纹')
  })
}
