import { readFileSync } from 'node:fs'
import { expect, test } from '@playwright/test'

test.use({ locale: 'zh-CN', serviceWorkers: 'block', timezoneId: 'Asia/Shanghai' })

const generatedAt = '2026-03-01 10:30:00'
const task = {
  taskId: 'task-a', taskName: '年度复核', status: 'PARTIAL', versionId: 'version-a', generatedAt,
  kind: 'task', source: 'execution', evidenceState: 'captured', evidenceAt: '2026-02-28 08:08:00',
  assetCount: 2, vulCount: 1, dirScanCount: 0, vulStats: { unknown: 1 },
  vulnerabilityConclusion: 'FINDINGS', vuls: [{ severity: 'unknown' }], contentCheck: 'matched',
  target: 'example.invalid', createTime: '2026-02-28 08:00:00',
  assets: [{ authority: 'example.invalid' }, { authority: 'example.test' }]
}
const requestPage = { kind: 'task', byTask: true, page: 1, pageSize: 15 }
const row = {
  taskId: task.taskId, taskName: task.taskName, target: task.target, status: task.status, statusSource: 'recorded',
  source: 'execution', createTime: task.createTime, assetCount: 2, vulCount: 1, dirScanCount: 0
}
const examples = [
  { ...row, taskId: 'task-f', taskName: '办公网资产复核', target: 'office.example.test', status: 'SUCCESS',
    assetCount: 2, vulCount: 5, dirScanCount: 3, createTime: '2026-03-01 11:20:16' },
  { ...row, taskId: 'task-e', taskName: '业务系统巡检', target: 'portal.example.test', status: 'STARTED',
    source: 'preview', assetCount: null, vulCount: null, dirScanCount: null, createTime: '2026-03-01 10:30:00' },
  { ...row, taskId: 'task-d', taskName: '门户网站', target: 'www.example.test', status: 'SUCCESS',
    assetCount: 35, vulCount: 0, dirScanCount: 6, createTime: '2026-02-28 18:23:17' },
  { ...row, taskId: 'task-c', taskName: '客户服务平台', target: 'support.example.test', status: 'PARTIAL',
    assetCount: 168, vulCount: 12, dirScanCount: 36, createTime: '2026-02-28 17:32:50' },
  { ...row, taskId: 'task-b', taskName: '研发环境', target: 'dev.example.test', status: 'FAILURE',
    source: 'preview', assetCount: null, vulCount: null, dirScanCount: null, createTime: '2026-02-28 11:10:08' },
  row
]

async function mockReports(page, baseURL, { limited = false, saved = false } = {}) {
  const origin = new URL(baseURL).origin
  const state = { calls: [], errors: [], searches: [], task, excelError: false, history: [row] }
  page.on('pageerror', error => state.errors.push(error.message))
  await page.addInitScript(({ limited, saved }) => {
    Object.assign(localStorage, { token: 'fixture', userId: 'tester-a', username: 'Tester', role: limited || saved ? 'user' : 'admin' })
    if (limited || saved) {
      localStorage.setItem('managedPaths', JSON.stringify(['/report', '/dashboard', '/task']))
      localStorage.setItem('menuPaths', JSON.stringify(saved ? ['/report', '/dashboard'] : ['/dashboard']))
    }
  }, { limited, saved })
  await page.route('**/*', async route => {
    const req = route.request()
    const url = new URL(req.url())
    if (url.origin !== origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    const path = url.pathname.replace('/api/v1/', '')
    if (path.startsWith('report/') || path === 'task/list') state.calls.push([path, req.postDataJSON()])
    const ok = data => route.fulfill({ json: { code: 0, ...data } })
    if (path === 'report/history') {
      if (state.historyError) return ok({ code: state.historyError })
      const { keyword = '', status, page, pageSize, kind, byTask } = req.postDataJSON()
      if (!byTask || kind !== 'task') return ok({ code: 400 })
      state.searches.push(keyword)
      const list = state.history.filter(item => (!status || item.status === status) &&
        (!keyword || item.taskName?.includes(keyword) || item.taskId === keyword || !saved && item.target?.includes(keyword)))
      return ok({ scope: saved ? 'saved' : 'tasks', list: list.slice((page - 1) * pageSize, page * pageSize), total: list.length })
    }
    if (path === 'report/detail') return ok({ data: state.task })
    if (path === 'report/export') {
      if (state.excelError) return route.fulfill({ json: { code: state.excelError === true ? 500 : state.excelError, msg: 'failed' } })
      const body = readFileSync(new URL('./fixtures/report.xlsx', import.meta.url))
      return route.fulfill({ contentType: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet', body })
    }
    return ok({ done: true })
  })
  return state
}
const button = (locator, name) => locator.getByRole('button', { name, exact: true })
const refreshPage = page => button(page, '刷新当前页').click()

test('报告首页只列任务和本次摘要，不批量读取正文，导出时核对任务与文件', async ({ page, baseURL }, info) => {
  const state = await mockReports(page, baseURL)
  state.history = examples
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/report')
  const rows = page.locator('.report-index tbody tr')
  await expect(rows).toHaveCount(examples.length)
  await expect(rows.locator('.report-status .el-tag')).toHaveText(['已完成', '执行中', '已完成', '部分完成', '执行失败', '部分完成'])
  await expect(rows.first().locator('.report-status .el-tag')).toHaveCSS('opacity', '1')
  await expect(rows.first().locator('.metric')).toHaveText([/2$/, /5$/, /3$/])
  await expect(rows.nth(3).locator('.metric')).toHaveText([/168$/, /12$/, /36$/])
  await expect(rows.nth(1).locator('.metric')).toHaveText([/—$/, /—$/, /—$/])
  await expect(rows.nth(1).locator('button')).toHaveText('预览')
  await expect(rows.nth(4).locator('button')).toHaveText('预览')
  await expect(page.locator('.report-page')).not.toContainText(/周期报告|周报|月报|日报|证书提醒|新版本|从任务生成/)
  expect(state.calls).toEqual([['report/history', requestPage]])
  await page.screenshot({ path: info.outputPath('task-list.png'), animations: 'disabled' })
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(rows.first().locator('.report-time .field-label')).toBeVisible()
  await page.screenshot({ path: info.outputPath('task-list-mobile.png'), animations: 'disabled' })
  const [download] = await Promise.all([page.waitForEvent('download'), rows.last().locator('.row-download').click()])
  expect(download.suggestedFilename()).toContain('version-a.xlsx')
  expect(state.calls.slice(1)).toEqual([
    ['report/detail', { taskId: task.taskId, refresh: false }],
    ['report/export', { taskId: task.taskId, versionId: task.versionId }]
  ])
  expect(state.errors).toEqual([])
})

test('英文深色界面按状态与目标筛选，中文任务名保持原样', async ({ page, baseURL }, info) => {
  const state = await mockReports(page, baseURL)
  state.history = examples
  await page.addInitScript(() => Object.assign(localStorage, { locale: 'en-US', theme: 'dark', themeOverride: 'all' }))
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/report')
  await expect(page.locator('html')).toHaveClass(/\bdark\b/)
  const rows = page.locator('.report-index tbody tr')
  await expect(rows).toHaveCount(examples.length)
  await expect(page.locator('.report-index thead')).toContainText('Task status')
  await page.screenshot({ path: info.outputPath('task-list-dark.png'), animations: 'disabled' })
  for (const width of [1440, 768, 390, 320]) {
    await page.setViewportSize({ width, height: 850 })
    await expect.poll(() => rows.first().locator('.report-action button').evaluateAll(items =>
      Math.abs(items[0].getBoundingClientRect().top - items[1].getBoundingClientRect().top)
    )).toBeLessThanOrEqual(2)
    await expect.poll(() => page.locator('.report-index').evaluate(el =>
      Math.max(...[el, ...el.querySelectorAll('tbody td, tbody th, .el-tag')].map(n => n.scrollWidth - n.clientWidth))
    )).toBeLessThanOrEqual(1)
  }
  await page.setViewportSize({ width: 1440, height: 900 })
  const search = page.locator('.report-toolbar .el-input__inner')
  await search.fill('example.test')
  await search.press('Enter')
  await expect.poll(() => state.searches.at(-1)).toBe('example.test')
  await page.locator('.report-toolbar .el-select').click()
  await page.locator('.el-select-dropdown__item').filter({ hasText: /^Completed$/ }).click()
  await expect(rows).toHaveCount(2)
  await expect(rows.first()).toContainText('办公网资产复核')
  expect(state.calls.at(-1)).toEqual(['report/history', { ...requestPage, keyword: 'example.test', status: 'SUCCESS' }])
  expect(page.url()).not.toContain('example.test')
  expect(state.errors).toEqual([])
})

test('仅有报告权限按保存编号打开本人报告，不加载任务列表', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL, { saved: true })
  state.history = [{ ...row, generatedAt, versionId: task.versionId }]
  await page.goto('/report')
  await expect(page.locator('.report-page')).toContainText('仅显示你已保存的任务报告')
  await expect(page.locator('.report-index')).toContainText(generatedAt)
  await expect(page.locator('.report-index')).not.toContainText(row.target)
  await page.locator('.open-report').click()
  await expect(page.locator('.report-header h2')).toHaveText(task.taskName)
  expect(state.calls).toEqual([
    ['report/history', requestPage], ['report/detail', { taskId: task.taskId, versionId: task.versionId }]
  ])
  await expect(page.locator('.report-context')).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test('旧周期和证书链接回到任务报告，不读取或生成周期报告', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  for (const query of ['kind=periodic', 'kind=periodic&versionId=old', 'filter=periodic', 'kind=certs']) {
    await page.goto('/report?' + query)
    await expect(page).toHaveURL(/\/report$/)
    await expect(page.locator('.report-index .open-report')).toBeVisible()
  }
  expect(state.calls).toEqual(Array(4).fill(['report/history', requestPage]))
  expect(state.errors).toEqual([])
})

test('从分级统计跳转到明细，筛选未知等级和关键词，工作簿仍以完整版本为准', async ({ page, baseURL }, info) => {
  const state = await mockReports(page, baseURL)
  state.history = examples
  state.task = {
    ...task, ...examples[0], generatedAt: '2026-03-01 11:30:00', evidenceAt: '2026-03-01 11:28:00',
    vulStats: undefined, dirScanStat: { total: 3, status_2xx: 2, status_3xx: 1 },
    dirScans: ['/docs', '/help', '/news'].map((path, i) => ({ path, authority: 'office.example.test', statusCode: i === 2 ? 301 : 200 })),
    vuls: ['critical', ' high ', 'High', 'low', 'legacy'].map((severity, index) => ({
      severity, authority: 'record-' + index + '.invalid', result: '样例 ' + index
    })),
    topPorts: [{ name: '443', count: 2 }, { name: '80', count: 1 }],
    topServices: [{ name: 'HTTPS', count: 2 }, { name: 'HTTP', count: 1 }],
    topApps: [{ name: 'Nginx', count: 2 }]
  }
  await page.setViewportSize({ width: 1440, height: 950 })
  await page.goto('/report')
  await page.locator('.report-index .open-report').first().click()
  await expect(page.locator('.report-header h2')).toHaveText(examples[0].taskName)
  await expect(page.locator('.report-header .el-tag')).toHaveText('已完成')
  await expect(page.locator('.task-info .stat-number')).toHaveText(['2', '5', '3'])
  await expect(page.locator('.vul-item.high .count')).toHaveText('2')
  await expect(page.locator('.vul-item.unknown .count')).toHaveText('1')
  await page.screenshot({ path: info.outputPath('task-preview.png'), animations: 'disabled' })
  await page.locator('.vul-item.high button').click()
  const panel = page.locator('#pane-vuls')
  const rows = panel.locator('.el-table__row')
  await expect(rows).toHaveCount(2)
  await expect(panel.locator('.total-info')).toContainText('2 / 5')
  await panel.locator('.tab-header .el-input__inner').fill('样例 2')
  await expect(rows).toHaveCount(1)
  await expect(rows.first()).toContainText('record-2.invalid')
  await page.locator('#tab-overview').click()
  await page.locator('.vul-item.unknown button').click()
  await expect(rows).toHaveCount(1)
  await expect(rows.first()).toContainText('record-4.invalid')
  const [file] = await Promise.all([page.waitForEvent('download'), button(page, '导出 Excel').click()])
  expect(file.suggestedFilename()).toContain('version-a.xlsx')
  expect(state.calls).toEqual([
    ['report/history', requestPage], ['report/detail', { taskId: examples[0].taskId, refresh: false }],
    ['report/export', { taskId: examples[0].taskId, versionId: 'version-a' }]
  ])
  expect(state.errors).toEqual([])
})

test('大报告只渲染打开的表格，分页与筛选可到达末条', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  const size = 501
  const rows = Array.from({ length: size }, (_, index) => ({
    authority: 'record-' + index + '.invalid', severity: 'unknown', path: '/' + index, statusCode: 200
  }))
  state.task = { ...task, assetCount: size, assets: rows, vulCount: size, vuls: rows,
    vulStats: { unknown: size }, dirScanCount: 25, dirScans: rows.slice(0, 25) }
  await page.goto('/report?kind=task&taskId=task-a')
  const tabs = page.locator('.report-tabs')
  await expect(tabs.locator('#tab-overview')).toBeVisible()
  await expect(tabs.locator('.el-table__row')).toHaveCount(0)
  for (const name of ['assets', 'vuls']) {
    await tabs.locator('#tab-' + name).click()
    const panel = tabs.locator('#pane-' + name)
    const items = panel.locator('.el-table__row')
    await expect(items.first()).toContainText('record-0.invalid')
    expect(await items.count()).toBeLessThanOrEqual(100)
    await panel.locator('.el-pager li.number').last().click()
    await expect(items.last()).toContainText('record-500.invalid')
    const input = panel.getByRole('textbox')
    await input.fill('record-13.invalid')
    await expect(items).toHaveCount(1)
    await expect(items.first()).toContainText('record-13.invalid')
    await input.fill('')
    await expect(items.first()).toContainText('record-0.invalid')
  }
  await tabs.locator('#tab-dirscan').click()
  const groups = tabs.locator('.el-collapse-item')
  await expect(groups).toHaveCount(25)
  await expect(groups.locator('.el-table__row')).toHaveCount(1)
  await groups.last().locator('.el-collapse-item__header').click()
  await expect(groups.last().locator('.el-table__row')).toContainText('/24')
  await expect(groups.locator('.el-table__row')).toHaveCount(2)
  expect(state.errors).toEqual([])
})

test('台账地址较长时人工关联与状态码都在地址单元格内', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  await page.goto('/report?kind=task&taskId=task-a')
  await expect(page.locator('.report-context button')).toBeVisible()
  state.task = { ...task, versionId: '', evidenceState: 'ledger', source: 'current', evidenceAt: '', contentCheck: undefined,
    assets: ['200', '403'].map(httpStatus => ({ authority: 'long-address-'.repeat(6) + '.invalid:443', manual: true, httpStatus })) }
  await page.locator('.report-context button').click()
  await expect(page.locator('.report-context button')).toContainText('返回任务报告')
  await page.locator('.report-tabs #tab-assets').click()
  const cells = page.locator('.asset-cell')
  await expect(cells).toHaveCount(2)
  await expect(cells.first()).toContainText('人工关联')
  await expect(cells.last()).toContainText('403')
  for (const width of [1920, 1366, 1024, 768, 390]) {
    await page.setViewportSize({ width, height: 768 })
    await expect.poll(() => cells.evaluateAll(items => items.every(cell => {
      const bounds = cell.closest('td').getBoundingClientRect()
      const tags = [...cell.querySelectorAll('.el-tag')]
      return tags.length === 2 && tags.every(tag => {
        const rect = tag.getBoundingClientRect()
        return rect.width > 0 && rect.left >= bounds.left && rect.right <= bounds.right && tag.scrollWidth <= tag.clientWidth + 1
      })
    })), { message: String(width) }).toBe(true)
  }
  expect(state.errors).toEqual([])
})

test('历史快照并列展示原任务结论与数量核对限制', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  state.task = {
    ...task, source: 'execution', evidenceState: 'captured', evidenceAt: '2026-02-28 10:00:00',
    status: 'SUCCESS', vulnerabilityConclusion: 'NO_FINDINGS', vulCount: 0, vuls: [], vulStats: {}
  }
  await page.goto('/report?kind=task&versionId=version-a')
  await expect(page.locator('.version-notes')).toBeHidden()
  await page.locator('.version-info summary').click()
  await expect(page.locator('.body-check')).toBeVisible()
  await expect(page.locator('.version-info')).toContainText('按时间范围及资产、风险数量核对')
  await expect(page.locator('.body-check')).toContainText('正文与保存时的摘要一致')
  const conclusion = page.locator('.report-conclusion')
  await expect(conclusion).toContainText('原任务评估结论')
  await expect(conclusion.locator('.snapshot-limit')).toBeVisible()
  await expect(conclusion).toContainText('未逐条核对记录，无法排除等量替换')
  await expect(conclusion).toContainText('无法据此证明当时没有风险')
  expect(state.calls).toEqual([['report/detail', { versionId: 'version-a' }]])
  expect(state.errors).toEqual([])
})

test('报告正文与保存时一致但原结论与分级统计矛盾时不展示或下载', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  state.task = { ...task, status: 'SUCCESS', vulnerabilityConclusion: 'NO_FINDINGS', vulCount: 0, vuls: [] }
  await page.goto('/report?kind=task&versionId=version-a')
  await expect(page.locator('.report-notice')).toContainText('报告与请求的记录或版本不一致')
  await expect(page.locator('.report-header,.report-conclusion,.body-check,.action-section')).toHaveCount(0)
  expect(state.calls).toEqual([['report/detail', { versionId: 'version-a' }]])
  expect(state.errors).toEqual([])
})

test('报告管理独立导航，预览与工作簿绑定同一任务，JSON 错误不下载', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  await page.goto('/dashboard')
  const menu = page.locator('.menu-wrapper')
  await expect(menu.getByText('报告管理', { exact: true })).toBeVisible({ timeout: 15000 })
  await menu.getByRole('menuitem', { name: '报告管理', exact: true }).click()
  await expect(page).toHaveURL(/\/report$/)
  await expect(page.getByRole('heading', { name: '报告管理' })).toBeVisible()
  await expect(page.locator('.report-index tbody tr')).toHaveCount(1)
  await page.locator('.open-report').click()
  await expect(page.locator('.report-header .el-tag')).toHaveText('部分完成')
  await expect(page.locator('.vul-item.unknown .count')).toHaveText('1')
  await expect(page.locator('.version-info')).toContainText('version-a')
  const downloads = []
  page.on('download', item => downloads.push(item))
  const excel = page.locator('.report-header .el-button--primary')
  state.excelError = true
  await excel.click()
  await expect(page.getByText('服务暂时不可用，请稍后重试', { exact: true })).toBeVisible()
  await expect(page.locator('.el-message--error')).toHaveCount(1)
  expect(downloads).toHaveLength(0)
  state.excelError = false
  const [file] = await Promise.all([page.waitForEvent('download'), excel.click()])
  expect(file.suggestedFilename()).toContain('version-a.xlsx')
  expect(state.calls.at(-1)).toEqual(['report/export', { taskId: task.taskId, versionId: 'version-a' }])
  await button(page, '返回报告列表').click()
  await expect(page.locator('.report-index tbody tr')).toHaveCount(1)
  expect(state.errors).toEqual([])
})

test('刷新和重试保持同一任务，缺少分区时禁止下载', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  await page.goto('/report?kind=task')
  await page.locator('.open-report').click()
  await expect(page.locator('.version-info')).toContainText('version-a')
  expect(state.calls.at(-1)).toEqual(['report/detail', { taskId: 'task-a', refresh: false }])
  state.task = { ...task, versionId: '', contentCheck: undefined, unavailable: ['vuls'] }
  await expect(button(page, '生成新版本')).toHaveCount(0)
  await refreshPage(page)
  await expect(page.locator('.report-notice')).toContainText('漏洞列表')
  await expect(page.locator('.task-info .stat-number')).toHaveText(['2', '—', '0'])
  await expect(page.locator('.report-header .el-button--primary')).toBeDisabled()
  expect(state.calls.at(-1)).toEqual(['report/detail', { taskId: 'task-a', refresh: false }])
  state.task = { ...task, versionId: 'version-new' }
  await page.locator('.report-notice button').click()
  await expect(page.locator('.version-info')).toContainText('version-new')
  await page.getByRole('tab', { name: '资产列表' }).click()
  await expect(page.locator('.report-tabs .el-table__row').first()).toContainText('无截图')
  const filter = page.locator('#pane-assets input')
  await filter.fill('example.test')
  state.task = { ...state.task, taskName: '重读后的标题' }
  await refreshPage(page)
  await expect(page.locator('.report-header h2')).toHaveText('重读后的标题')
  expect(state.calls.at(-1)).toEqual(['report/detail', { taskId: 'task-a', refresh: false }])
  await expect(filter).toHaveValue('example.test')
  await expect(page.locator('#pane-assets .el-table__row')).toHaveCount(1)
  expect(state.errors).toEqual([])
})

test('无报告权限时隐藏独立导航和侧栏入口', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL, { limited: true })
  await page.goto('/dashboard')
  await expect(page.locator('.dashboard')).toBeVisible({ timeout: 15000 })
  await expect(page.locator('#navigation').getByText('报告管理')).toHaveCount(0)
  expect(state.calls).toHaveLength(0)
})

test('不同屏宽下保留焦点，不横向滚动，长名称和无效记录互不影响', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  const taskName = '年度财务复核' + 'long-name'.repeat(12)
  state.history = [{ ...row, taskName, target: 'long-target'.repeat(20), assetCount: 12000 },
    { ...row, taskId: 'task-b', statusSource: 'inferred' }, { invalid: true }]
  state.task = { ...task, taskName }
  await page.goto('/report')
  const rows = page.locator('.report-index tbody tr')
  await expect(rows).toHaveCount(3)
  const entry = rows.first().locator('.open-report')
  await entry.focus()
  const fits = async () => {
    await expect.poll(() => page.locator('.report-page').evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
  }
  for (const width of [1920, 1440, 1196, 1024, 768, 390, 320]) {
    await page.setViewportSize({ width, height: 860 })
    await fits()
    await expect(entry).toBeFocused()
    await expect(rows.first().locator('.report-status')).toContainText('部分完成')
    await expect(rows.nth(1).locator('.report-status')).toContainText('状态待核对')
    await expect(rows.first().locator('.task-name')).toHaveText(taskName)
    await expect.poll(() => rows.first().locator('.metric').evaluateAll(cells =>
      Math.min(...cells.map(cell => cell.getBoundingClientRect().width))
    )).toBeGreaterThan(60)
    await expect.poll(() => page.locator('.report-index table').evaluate(
      el => Math.max(...[el, ...el.querySelectorAll('tbody td, tbody th, .open-report')].map(n => n.scrollWidth - n.clientWidth))
    )).toBeLessThanOrEqual(1)
  }
  await expect(rows.first().locator('.report-time .field-label')).toBeVisible()
  await expect(rows.last().locator('button')).toHaveCount(0)
  await page.keyboard.press('Enter')
  await expect(page.locator('.report-header')).toBeVisible()
  await fits()
  await button(page, '返回报告列表').click()
  await expect(entry).toBeFocused()
  await fits()
  expect(state.errors).toEqual([])
})

test('运行中禁止正式导出，完成后刷新展示新结果', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  state.task = { ...task, status: 'STARTED', versionId: '', contentCheck: undefined }
  await page.goto('/report?kind=task&taskId=task-a')
  await expect(page.locator('.report-notice')).toContainText('仅供预览')
  const excel = page.locator('.report-header .el-button--primary')
  await expect(excel).toBeDisabled()
  state.task = { ...task, status: 'SUCCESS' }
  await expect(button(page.locator('.report-header'), '刷新')).toHaveCount(0)
  await refreshPage(page)
  await expect(excel).toBeEnabled()
  await expect(page.locator('.report-header .el-tag')).toHaveText('已完成')
})

test('同名报告键盘打开后按任务恢复焦点，任务消失时回到标题', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  const second = { ...row, taskId: 'task-c' }
  state.history = [row, second]
  state.task = { ...task, taskId: second.taskId, versionId: 'version-c' }
  await page.goto('/report?filter=task')
  const entries = page.locator('.report-index .open-report')
  const back = button(page, '返回报告列表')
  await entries.nth(1).press('Enter')
  await expect(back).toBeFocused()
  await expect(page.locator('.version-info')).toContainText(state.task.versionId)
  state.history = [second, row]
  await page.keyboard.press('Enter')
  await expect(entries.first()).toBeFocused()
  await expect(entries.first()).toHaveAttribute('data-task', second.taskId)
  await page.keyboard.press('Enter')
  await expect(back).toBeFocused()
  await expect(page.locator('.version-info')).toContainText(state.task.versionId)
  state.history = [row]
  await page.goBack()
  await expect(page.locator('.report-page h1')).toBeFocused()
  await expect(entries).toHaveCount(1)
  expect(state.errors).toEqual([])
})

test('筛选无匹配时可清除筛选，从第一页查看全部报告', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  await page.goto('/report?status=FAILURE')
  await expect(page.locator('.report-index .empty-list')).toContainText('未找到匹配的任务报告')
  await button(page, '清除筛选').press('Enter')
  await expect(page.locator('.open-report')).toBeVisible()
  await expect(page.locator('.report-toolbar .el-input__inner')).toBeFocused()
  expect(new URL(page.url()).searchParams.has('status')).toBe(false)
  expect(state.calls).toEqual([
    ['report/history', { ...requestPage, status: 'FAILURE' }],
    ['report/history', requestPage]
  ])
  expect(state.errors).toEqual([])
})

test('报告列表的大数字在桌面和手机上均不越过统计列边界', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  state.history = [{ ...row, assetCount: 123456789, vulCount: 23456789, dirScanCount: 345678901 }]
  await page.goto('/report')
  const cells = page.locator('.report-index td.metric')
  await expect(cells).toHaveCount(3)
  for (const width of [1366, 1440, 390, 320]) {
    await page.setViewportSize({ width, height: 850 })
    await expect(cells.first()).toContainText('123,456,789')
    await expect.poll(() => cells.evaluateAll(nodes =>
      Math.max(...nodes.map(n => n.scrollWidth - n.clientWidth))
    )).toBeLessThanOrEqual(1)
  }
})

test('用键盘翻页后焦点留在报告区，可直接访问新页的报告', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  state.history = [...Array.from({ length: 15 }, (_, i) => ({ ...row, taskId: 'other-' + i })), row]
  await page.goto('/report')
  const next = page.locator('.report-index .btn-next')
  await next.focus()
  await next.press('Enter')
  await expect(page.locator('.open-report')).toHaveCount(1)
  await expect(page.locator('.open-report')).toBeFocused()
})

test('报告列表读取失败时用键盘重试，焦点随结果恢复', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  state.historyError = 503
  await page.goto('/report')
  const retry = page.locator('.report-index .el-alert button')
  await expect(retry).toBeVisible()
  state.historyError = 0
  await retry.press('Enter')
  await expect(page.locator('.open-report')).toBeFocused()
})

test('翻页加载期间已移到搜索框时，不抢回键盘焦点', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  state.history = [...Array.from({ length: 15 }, (_, i) => ({ ...row, taskId: 'other-' + i })), row]
  await page.goto('/report')
  const next = page.locator('.report-index .btn-next')
  await expect(next).toBeVisible()
  const pending = Promise.withResolvers()
  await page.route('**/api/v1/report/history', async route => {
    await pending.promise
    await route.fallback()
  }, { times: 1 })
  await next.press('Enter')
  await expect(page).toHaveURL(/page=2/)
  const field = page.locator('.report-toolbar input').first()
  await field.focus()
  pending.resolve()
  await expect(page.locator('.open-report')).toHaveCount(1)
  await expect(field).toBeFocused()
})

test('仅有无效数据时键盘重试将焦点移到报告标题', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  state.historyError = 503
  await page.goto('/report')
  const retry = page.locator('.report-index .el-alert button')
  await expect(retry).toBeVisible()
  state.historyError = 0
  state.history = [{ invalid: true }]
  await retry.press('Enter')
  await expect(page.locator('.invalid-report')).toBeVisible()
  await expect(page.locator('.index-heading h2')).toBeFocused()
})

test('两种返回路径保留任务状态和页码，权限错误无重试', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  state.history = [...Array.from({ length: 15 }, (_, i) => ({ ...row, taskId: 'other-' + i })), row]
  await page.goto('/report?status=PARTIAL')
  await page.locator('.report-index .btn-next').click()
  await expect(page).toHaveURL(/page=2/)
  for (const browserBack of [true, false]) {
    await expect(page.locator('.open-report')).toHaveCount(1)
    await page.locator('.open-report').click()
    await expect(page.locator('.report-header')).toBeVisible()
    if (browserBack) await page.goBack()
    else await button(page, '返回报告列表').click()
    await expect(page.locator('.report-index .el-pager .is-active')).toHaveText('2')
    expect(state.calls.at(-1)[1]).toEqual({ ...requestPage, page: 2, status: 'PARTIAL' })
  }
  state.historyError = 403
  await expect(page.locator('.refresh-list')).toHaveCount(0)
  await refreshPage(page)
  await expect(page.locator('.report-index .el-alert')).toContainText('没有查看该报告的权限')
  expect(state.calls.at(-1)[1]).toMatchObject({ page: 2, kind: 'task' })
  await expect(page.locator('.report-index .el-alert button')).toHaveCount(0)
})

test('任务搜索条件在返回后恢复，过大的页码回到末页', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  await page.goto('/report?kind=task&page=20')
  await expect(page).toHaveURL(/page=1$/)
  const field = page.getByRole('textbox', { name: '搜索任务名称' })
  await field.fill('年度')
  await field.press('Enter')
  await expect.poll(() => new URL(page.url()).searchParams.get('reportFilters')).toMatch(/^[0-9a-f]{24}$/)
  expect(new URL(page.url()).searchParams.has('search')).toBe(false)
  await expect.poll(() => state.searches.at(-1)).toBe('年度')
  await page.locator('.open-report').click()
  expect(decodeURIComponent(page.url())).not.toContain('年度')
  await button(page, '返回报告列表').click()
  await expect(field).toHaveValue('年度')
  await page.reload()
  await expect(field).toHaveValue('年度')
  expect(state.errors).toEqual([])
})

test('早期明文搜索链接清除检索词，无筛选引用时不向新会话重放', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  await page.goto('/report?kind=task&search=private-sample&page=3')
  await expect(page.locator('.filter-notice')).toContainText('无法恢复原筛选')
  expect(page.url()).not.toContain('private-sample')
  expect(state.searches).toEqual([])
  await refreshPage(page)
  await expect.poll(() => state.searches).toEqual([''])
  expect(state.errors).toEqual([])
})

test('损坏的历史条目仅占位，正常条目可打开，导出权限失效清空原报告', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  state.history = [{ invalid: true, taskName: '不应展示' }, row]
  await page.goto('/report')
  const broken = page.locator('.report-index tbody tr').first()
  await expect(broken).toContainText('无法核实这条任务报告')
  await expect(broken).not.toContainText('不应展示')
  await expect(broken.locator('button')).toHaveCount(0)
  await page.locator('.open-report').click()
  await expect(page.locator('.version-info')).toContainText(task.versionId)
  state.excelError = 403
  await page.locator('.report-header .el-button--primary').click()
  await expect(page.locator('.report-notice')).toContainText('没有查看该报告的权限')
  await expect(page.locator('.report-header,.version-info,.report-notice button')).toHaveCount(0)
  expect(state.errors).toEqual([])
})

test('同角色撤销菜单后卸载旧报告，保留账号并提供个人中心入口', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  let revoke
  const nextMenus = new Promise(resolve => { revoke = resolve })
  await page.route('**/api/v1/user/profile/get', route => route.fulfill({ json: {
    code: 0, id: 'tester-a', username: 'Tester', role: 'admin', status: 'enable'
  } }))
  await page.route('**/api/v1/role/menus/sync', async route => {
    await nextMenus
    return route.fulfill({ json: { code: 0, allPaths: ['/report', '/dashboard'], menuPaths: ['/dashboard'] } })
  })
  await page.goto('/report?kind=task&versionId=version-a')
  await expect(page.locator('.report-header')).toContainText(task.taskName)
  revoke()
  await expect(page.locator('.access-lost')).toContainText('权限已变化')
  await expect(page.locator('.access-lost a')).toHaveAttribute('href', '/profile')
  await expect(page.locator('body')).not.toContainText(task.taskName)
  expect(await page.evaluate(() => localStorage.getItem('userId'))).toBe('tester-a')
  expect(state.calls).toHaveLength(1)
  expect(state.errors).toEqual([])
})

test('跨标签页重新登录时清空报告，旧版本不自动重发', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  await page.goto('/report?kind=task&versionId=version-a')
  await expect(page.locator('.report-header')).toContainText(task.taskName)
  const otherTab = await page.context().newPage()
  try {
    await otherTab.route('**/*', route => route.fulfill({ contentType: 'text/html', body: '<title>Fixture</title>' }))
    await otherTab.goto(baseURL)
    await otherTab.evaluate(() => localStorage.setItem('cscan:login-session', 'new-session'))
    await expect(page.locator('.session-changed')).toContainText('已清除本页内容')
    await expect(page.locator('body')).not.toContainText(task.taskName)
    await expect(page.locator('.session-changed a')).toHaveAttribute('href', '/dashboard')
    expect(await page.evaluate(() => localStorage.getItem('cscan:login-session'))).toBe('new-session')
    await expect(page.locator('.report-header,.version-info,.report-index')).toHaveCount(0)
    expect(state.calls).toEqual([['report/detail', { versionId: 'version-a' }]])
    expect(state.errors).toEqual([])
  } finally { await otherTab.close() }
})

test('格式合法但版本不对应的工作簿禁止下载', async ({ page, baseURL }) => {
  const state = await mockReports(page, baseURL)
  state.task = { ...task, versionId: 'different-version' }
  const files = []
  page.on('download', file => files.push(file))
  await page.goto('/report?kind=task&versionId=different-version')
  await page.locator('.report-header .el-button--primary').click()
  await expect(page.getByText('导出失败', { exact: true })).toBeVisible()
  expect(files).toEqual([])
  expect(state.errors).toEqual([])
})
