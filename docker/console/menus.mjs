// node docker/console/menus.mjs http://127.0.0.1:17860 PRIVATE_LOGIN_JSON RECEIPT_DIR
// Real first-page reads only. No traces, raw UI text, cookies, request bodies or headers in receipts.
import { createRequire } from 'node:module'
import { existsSync, lstatSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { get } from 'node:http'

const [base, loginFile, directory] = process.argv.slice(2)
// Independent expectations for route, rendered menu label, page root and a static content marker.
const menus = [
  ['/dashboard', '工作台', '.dashboard .metrics', '资产', 'dashboard/summary', 'dashboard/resources'],
  ['/asset-management/space-search', '攻击面管理', '.asset-space-search', '目标视图', 'asset/target/list'],
  ['/task', '任务记录', '.task-page', '任务记录', 'task/list'],
  ['/task/create', '新建任务', '.task-create-page', '任务名称', 'organization/list', 'worker/list', 'task/list', 'user/scanConfig/get'],
  ['/cron-task', '定时计划', '.cron-task-page', '定时计划', 'task/cron/list'],
  ['/cron-task/create', '新建计划', '.cron-task-create-page', '计划名称', 'organization/list', 'task/template/list'],
  ['/task/template', '扫描模板', '.scan-template-page', '扫描模板', 'task/template/list'],
  ['/space-engine/online-search', '在线搜索', '.online-search-page', '查询语句'],
  ['/space-engine/api-config', 'API密钥配置', '.space-engine-api-config', 'API密钥配置', 'onlineapi/config/list'],
  ['/space-engine/cron-task', '定时任务管理', '.space-engine-cron-task', '定时任务管理', 'task/cron/list'],
  ['/settings-subfinder', '子域名扫描配置', '.subfinder-config-page', '子域名扫描配置', 'subfinder/provider/info', 'subfinder/provider/list'],
  ['/poc', 'POC管理', '.poc-page', '默认模板', 'poc/nuclei/categories', 'poc/nuclei/templates', 'ai/config/get'],
  ['/fingerprint', '指纹管理', '.fingerprint-page', '内置指纹', 'fingerprint/categories', 'fingerprint/list'],
  ['/blacklist', '扫描黑名单', '.blacklist-page', '全局黑名单', 'blacklist/config/get'],
  ['/proxy-pool', '代理池管理', '.proxy-page', '代理池', 'proxy/config/get'],
  ['/report', '报告管理', '.report-page', '任务报告', 'report/history'],
  ['/ai-config', 'AI配置', '.ai-config-page', 'AI配置', 'ai/config/get'],
  ['/settings-mcp', 'MCP 中心', '.mcp-page', 'MCP 中心', 'mcp/config/get'],
  ['/worker', '扫描节点', '.worker-page', '扫描节点', 'worker/list'],
  ['/worker-logs', '容器日志', '.container-logs-page', '容器日志', 'container/logs/dates'],
  ['/settings-notify', '通知设置', '.notify-config-page', '通知设置', 'notify/providers', 'notify/config/list'],
  ['/high-risk-filter', '高危过滤配置', '.high-risk-filter-page', '高危过滤配置', 'notify/highrisk/config/get',
    'asset/fingerprints/list', 'asset/ports/stats', 'fingerprint/list'],
  ['/user', '用户管理', '.user-management-page', '用户管理', 'user/list', 'role/list'],
  ['/registration-config', '注册配置', '.registration-config-page', '注册配置', 'registration/config/get'],
  ['/organization', '组织管理', '.organization-management-page', '组织管理', 'organization/list'],
  ['/settings-branding', '外观配置', '.branding-config-page', '品牌信息', 'branding/config/get'],
  ['/settings-role', '角色管理', '.role-management-page', '角色管理', 'role/list', 'role/menus/options']
]
// Search lists all 27 destinations. The two creation links are separate
// accessible buttons next to their parent rows in both sidebar layouts.
const rowActions = new Map([['/task/create', '任务记录'], ['/cron-task/create', '定时计划']])
const profile = ['/profile', '个人中心', '.profile-page', '个人信息', 'user/profile/get', 'user/token/list', 'user/token/scopes']
const routes = new Set(['/login', profile[0], ...menus.map(([path]) => path)])
const boot = new Set(['system/status', 'theme/config/get', 'branding/config/get', 'user/onboarding/status',
  'user/profile/get', 'role/menus/sync'])
const report = { ok: false, mode: 'local-console', menus: [], pages: [], denied: [], blocked: [], errors: [], screenshots: [] }
let origin, output, browser, expect, stage = 'arguments'
function requireCheck(ok, reason) {
  if (!ok) {
    report.errors.push({ stage, reason })
    throw new Error('Verification stopped')
  }
}
const routeName = page => {
  const url = new URL(page.url())
  return url.origin === origin && routes.has(url.pathname) ? url.pathname : 'unexpected-route'
}

async function health() {
  // Use a direct loopback socket, ignoring proxy environment variables and redirects.
  const response = await new Promise((ok, fail) => {
    get(base + '/healthz', { agent: false, signal: AbortSignal.timeout(5000) }, ok).on('error', fail)
  })
  requireCheck(response.statusCode === 200 && response.headers['content-type']?.includes('application/json'), 'invalid-health-http')
  let body = ''
  for await (const chunk of response) {
    body += chunk
    requireCheck(body.length < 8192, 'oversize-health-response')
  }
  const data = JSON.parse(body)
  requireCheck(data.ok === true && data.mode === 'local-console' &&
    typeof data.revision === 'string' && /^[a-f0-9]{7,40}$/.test(data.revision), 'unexpected-health-identity')
  report.revision ??= data.revision
  requireCheck(report.revision === data.revision, 'deployment-changed')
}

// Requests are forwarded unchanged to the real local HTTP endpoint. Only a
// single login per context is allowed. The UI itself issues all other reads.
async function forward(ui, route) {
  const request = route.request()
  const reason = error => {
    report.blocked.push({ stage, error, resource: request.resourceType(), method: request.method() })
    return route.abort('blockedbyclient').catch(() => {})
  }
  const url = new URL(request.url())
  if (url.origin !== origin || url.username || url.password) return reason('cross-origin')
  const method = request.method(), path = url.pathname
  const api = path.startsWith('/api/v1/') ? path.slice(8) : ''
  const navigation = request.isNavigationRequest()
  let response
  try {
    if (api) {
      if (api === 'login' && ui.allowLogin && method === 'POST' && !url.search) {
        ui.allowLogin = false
        await health()
      } else if (!ui.allowed.has(api) || (api === 'container/logs/dates'
        ? method !== 'GET' : method !== 'POST') || url.search) return reason('unexpected-api-or-method')
    } else if (method !== 'GET' || path.startsWith('/api/') || (navigation
      ? !routes.has(path) : !/\.(?:js|css|woff2?|jpg|png|svg|ico)$/.test(path))) {
      return reason('unexpected-resource')
    }
    response = await route.fetch({ maxRedirects: 0, maxRetries: 0, timeout: 12000 })
    const status = response.status()
    if (status >= 300 && status < 400) return reason('redirect')
    if (api || navigation || !response.ok()) {
      const event = { method, path: api || (navigation ? path : 'static-resource'), status }
      ui.http.push(event)
      // Do not parse authentication or token responses. Never copy messages,
      // IDs or arbitrary data into the diagnostic record.
      if (api && api !== 'login' && !boot.has(api) && !api.startsWith('user/token/')) {
        const json = await response.json().catch(() => null)
        const code = json?.code === 0 ? (json.data?.code ?? 0) : json?.code
        event.code = Number.isInteger(code) ? code : 'invalid-response'
      }
    }
    await route.fulfill({ response })
  } catch {
    await reason('local-request-failed')
  } finally { await response?.dispose().catch(() => {}) }
}

function allow(ui, entry) {
  ui.allowed = new Set([...boot, ...entry.slice(4)])
}

async function ready(page) {
  await page.waitForLoadState('networkidle')
  await page.evaluate(async () => {
    await document.fonts.ready
    await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)))
  })
  requireCheck(!report.blocked.length, 'request-guard')
}

async function screenshot(ui, name) {
  const page = ui.page
  if (['/login', 'unexpected-route'].includes(routeName(page)) || await page.locator('.login-form:visible').count()) return
  const file = ui.role + '-' + name + '.png'
  // A Playwright mask is above the drawer, even when its target is behind it.
  // Hide the welcome text in place to keep the foreground menu legible.
  await page.screenshot({ path: resolve(output, file), animations: 'disabled', maskColor: '#dbe5ed',
    style: '.greeting { visibility: hidden !important }',
    mask: [page.locator('.user-info, .account-name, .user-name, .el-avatar, .account-summary h2, ' +
      '.avatar-updater, .main input, .main textarea, .el-table__body, .token-table tbody, .el-dialog:not(.menu-search-dialog), .el-message')] })
  report.screenshots.push(file)
}

async function login(role, credentials) {
  stage = role + '/login'
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 },
    locale: 'zh-CN', timezoneId: 'Asia/Shanghai', reducedMotion: 'reduce', serviceWorkers: 'block', acceptDownloads: false })
  const ui = { role, context, http: [], entries: role === 'admin' ? menus : menus.slice(0, 1) }
  allow(ui, menus[0])
  await context.route('**/*', route => forward(ui, route))
  await context.routeWebSocket('**/*', ws => { report.blocked.push({ stage, error: 'websocket' }); ws.close() })
  const page = ui.page = await context.newPage()
  page.setDefaultTimeout(8000)
  page.on('pageerror', () => report.errors.push({ stage, reason: 'uncaught-page-error' }))
  await page.goto(base + '/login')
  await expect(page.locator('.login-container')).toHaveAttribute('data-system-status', 'ready')
  await ready(page)
  await page.locator('.login-form [name=username]').fill(credentials.username)
  await page.locator('.login-form [name=password]').fill(credentials.password)
  ui.allowLogin = true
  await page.locator('.login-form button[type=submit]').click()
  stage = role + '/login-redirect'
  await page.waitForURL(url => url.pathname === '/dashboard')
  stage = role + '/dashboard-load'
  await expect(page.locator('.dashboard .metrics')).toBeVisible()
  await expect(page.locator('.el-message--success')).toHaveCount(0)
  await ready(page)
  requireCheck(!ui.allowLogin && ui.http.every(r => r.status === 200), 'login-or-dashboard-http')
  return ui
}

async function inspectLabels(ui, source, locator) {
  const expected = ui.entries.filter(([path]) => source !== 'sidebar' || !rowActions.has(path)).map(([, label]) => label)
  const labels = (await locator.allTextContents()).map(s => s.trim())
  const missing = expected.filter(name => !labels.includes(name))
  const extra = labels.filter(name => !expected.includes(name)).length
  const row = { role: ui.role, source, width: ui.page.viewportSize().width, count: labels.length,
    names: labels.filter(name => expected.includes(name)), missing, extra }
  report.menus.push(row)
  if (missing.length || extra || labels.length !== expected.length) report.errors.push({ stage, reason: source + '-menu-mismatch' })
  if (source === 'sidebar') {
    const actions = ui.entries.filter(([path]) => rowActions.has(path))
    const aside = ui.page.locator('#navigation')
    await expect(aside.locator('.menu-create')).toHaveCount(actions.length)
    row.actions = []
    for (const [path, label] of actions) {
      const pair = aside.locator('.menu-pair').filter({ has: ui.page.getByRole('menuitem', { name: label, exact: true }) })
      await expect(pair.locator('.el-menu-item')).toHaveText(rowActions.get(path))
      await expect(pair.locator('.menu-create')).toBeVisible()
      row.actions.push(label)
    }
  }
}

async function sidebar(ui) {
  const { page } = ui
  const width = page.viewportSize().width
  stage = ui.role + '/sidebar-' + width
  const aside = page.locator('#navigation')
  const button = page.locator('.workspace-header button[aria-controls=navigation]')
  if (width < 768) {
    await expect(button).toHaveAttribute('aria-expanded', 'false')
    await button.click()
    await expect(button).toHaveAttribute('aria-expanded', 'true')
    await expect(aside).toBeInViewport({ ratio: 0.99 })
    await expect(page.locator('.workspace[inert]')).toHaveCount(1)
  }
  await expect(aside.locator('.menu-wrapper')).toBeVisible()
  stage = ui.role + '/expand-groups-' + width
  const groups = aside.locator('.el-sub-menu')
  for (const group of await groups.all()) {
    if (!await group.evaluate(el => el.classList.contains('is-opened'))) await group.locator('.el-sub-menu__title').click()
  }
  const names = aside.locator('.el-menu-item span[title]:visible')
  await page.locator('#navigation .el-collapse-transition').first().waitFor({ state: 'hidden', timeout: 1000 }).catch(() => {})
  await inspectLabels(ui, 'sidebar', names)
  const view = aside.locator('.menu-wrapper')
  await view.evaluate(el => { el.scrollTop = 0 })
  await screenshot(ui, 'sidebar-' + width)
  if (await names.count() > 1) {
    await names.last().scrollIntoViewIfNeeded()
    await expect(names.last()).toBeInViewport()
    await screenshot(ui, 'sidebar-end-' + width)
  }
  if (width < 768) {
    await aside.getByRole('button', { name: '收起菜单', exact: true }).click()
    await expect(button).toHaveAttribute('aria-expanded', 'false')
    await expect(page.locator('#navigation[inert]')).toHaveCount(1)
  }
}

async function search(ui) {
  await ui.page.locator('.search-launch').click()
  const results = ui.page.locator('.menu-search-dialog .search-results:visible')
  await expect(results).toBeVisible()
  return results
}

async function observe(ui, entry, mode, start) {
  const { page, role } = ui
  const [path, name, selector, marker, ...required] = entry
  stage = role + path + '/' + mode
  const root = page.locator('.main ' + selector).first()
  // SPA navigation can reuse the previous document's networkidle state.
  // Wait for the actual page content, not the shell around a loading skeleton.
  // The checks below still report missing content without logging page text.
  await expect(root).toContainText(marker, { useInnerText: true, timeout: 8000 }).catch(() => {})
  await ready(page)
  const actual = routeName(page)
  const http = ui.http.slice(start)
  const content = await root.isVisible() ? await root.evaluate((el, label) => {
    const text = el.innerText.trim()
    return { chars: text.length, marker: text.includes(label) ? label : null,
      controls: el.querySelectorAll('button, [role=switch], input').length }
  }, marker) : null
  const overflow = await page.evaluate(() => {
    const el = document.querySelector('.main')
    return { root: document.documentElement.scrollWidth - innerWidth, main: el ? el.scrollWidth - el.clientWidth : null }
  })
  const errors = []
  if (actual !== path) errors.push('route-mismatch')
  if (!content?.marker) errors.push('missing-content')
  const editable = role === 'admin' && ['/profile','/settings-branding','/registration-config'].includes(path)
  if (await page.locator('.local-preview').isVisible() !== (path !== '/dashboard' && !editable)) errors.push('wrong-preview-label')
  if (role === 'viewer' && entry === menus[0] &&
      await page.locator('.dashboard .metrics button:enabled, .dashboard .quick-links a:not([href="/profile"])').count()) {
    errors.push('restricted-dashboard-link')
  }
  if (await page.locator('.page-crumb').first().textContent({ timeout: 750 }).catch(() => '') !== name) errors.push('wrong-breadcrumb')
  if (await page.locator('.read-failure:visible, .el-alert--error:visible, .el-message--error:visible, .access-lost:visible').count()) {
    errors.push('visible-error')
  }
  if (overflow.root > 0 || overflow.main > 0) errors.push('horizontal-overflow')
  if (http.some(e => e.status !== 200 || ('code' in e && e.code !== 0))) errors.push('failed-http-or-business-code')
  if (mode === 'reload' || rowActions.has(path)) {
    for (const api of required) if (!http.some(r => r.path === api)) errors.push('missing-read ' + api)
  }
  if (mode === 'reload') {
    if (!http.some(r => r.method === 'GET' && r.path === path && r.status === 200)) errors.push('missing-document')
    await screenshot(ui, path.slice(1).replaceAll('/', '-'))
  }
  report.pages.push({ role, width: page.viewportSize().width, path, name, mode, actual, content, overflow, http, errors })
  if (errors.length) report.errors.push({ stage, reason: errors.join(', ') })
}

async function desktop(ui) {
  const { page, role } = ui
  await sidebar(ui)
  stage = role + '/search'
  const list = await search(ui)
  await inspectLabels(ui, 'search', list.locator('button > span'))
  await screenshot(ui, 'search-1440')
  await page.keyboard.press('Escape')
  await expect(list).toBeHidden()
  for (const entry of [...ui.entries, profile]) {
    const [path, label] = entry
    stage = role + path + '/select'
    allow(ui, entry)
    let start = ui.http.length
    if (entry === profile) {
      await page.locator('.user-info').click()
      await page.locator('.el-dropdown-menu__item:visible').filter({ hasText: label }).click()
    } else {
      const results = await search(ui)
      // Parent labels also appear in the <small> context of creation links.
      const choice = results.locator('button > span').and(results.getByText(label, { exact: true }))
      if (await choice.count() !== 1) {
        report.errors.push({ stage, reason: 'missing-or-duplicate-menu-label' })
        await page.keyboard.press('Escape')
        await expect(results).toBeHidden()
        continue
      }
      await choice.click()
      await expect(results).toBeHidden()
    }
    await page.waitForURL(url => url.pathname === path, { timeout: 3500 }).catch(() => {})
    await observe(ui, entry, 'click', start)
    if (entry === profile) {
      // Personal credentials load only on the dedicated tab. Exercise the
      // account shortcut and check the read-only build after a direct reload.
      await page.locator('.user-info').click()
      await page.getByRole('menuitem', { name: 'API Token', exact: true }).click()
      await page.waitForURL(base + '/profile?tab=token')
      await expect(page.locator('.token-table')).toBeVisible()
      await expect(page.getByRole('button', { name: '新建 Token' })).toBeDisabled()
    }
    start = ui.http.length
    stage = role + path + '/direct-refresh'
    await page.reload()
    await observe(ui, entry, 'reload', start)
  }
}

async function viewerRestrictions(ui) {
  // Restrict even the browser transport to dashboard reads before trying
  // denied bookmarks. A faulty client cannot request another page's data.
  allow(ui, menus[0])
  for (const [path] of menus.slice(1)) {
    stage = 'viewer' + path + '/guard'
    const start = ui.http.length
    await ui.page.goto(base + path)
    await ready(ui.page)
    const actual = routeName(ui.page)
    const http = ui.http.slice(start)
    const denied = actual === '/dashboard' && await ui.page.locator('.dashboard .metrics').isVisible() &&
      http.some(r => r.path === path && r.status === 200) && http.every(r => r.status === 200)
    report.denied.push({ path, actual, denied, http })
    if (!denied) report.errors.push({ stage, reason: 'restricted-route-did-not-return-to-dashboard' })
  }
}

async function run() {
  requireCheck(process.argv.length === 5 && /^http:\/\/127\.0\.0\.1:[1-9]\d{0,4}$/.test(base) &&
    Number(base.split(':').at(-1)) <= 65535, 'loopback-url-required')
  origin = new URL(base).origin
  requireCheck(loginFile && directory && ![loginFile, directory].some(p => /^[/\\]{2}/.test(p)), 'local-paths-required')
  const stat = lstatSync(loginFile)
  requireCheck(stat.isFile() && (process.platform === 'win32' || (stat.uid === process.getuid() && !(stat.mode & 0o077))),
    'private-file-required')
  mkdirSync(directory, { recursive: true, mode: 0o700 })
  requireCheck(lstatSync(directory).isDirectory() && resolve(directory, 'menus.json') !== resolve(loginFile), 'invalid-receipt-directory')
  output = resolve(directory)
  stage = 'health'
  await health()
  stage = 'private-input'
  const accounts = JSON.parse(readFileSync(loginFile, 'utf8').replace(/^\uFEFF/, ''))
  for (const role of ['admin', 'viewer']) {
    const account = accounts[role]
    requireCheck(account?.username === 'local-' + role && typeof account.password === 'string' && account.password,
      'missing-local-' + role)
  }
  stage = 'browser'
  delete process.env.DEBUG
  delete process.env.PWDEBUG
  const pw = createRequire(new URL('../../web/package.json', import.meta.url))('@playwright/test')
  expect = pw.expect
  browser = await pw.chromium.launch({
    ...(existsSync(pw.chromium.executablePath()) ? {} : { channel: 'chrome' }),
    args: ['--disable-background-networking', '--no-proxy-server', '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1']
  })
  for (const role of ['admin', 'viewer']) {
    const ui = await login(role, accounts[role])
    await desktop(ui)
    if (role === 'viewer') await viewerRestrictions(ui)
    stage = role + '/mobile'
    allow(ui, menus[0])
    await ui.page.setViewportSize({ width: 390, height: 844 })
    await ui.page.goto(base + '/dashboard')
    await ready(ui.page)
    await sidebar(ui)
    await ui.context.close()
  }
  stage = 'final'
  await health()
  // Admin: 27 destinations + profile. Viewer: dashboard + profile. Click and reload each.
  requireCheck(report.pages.length === 60 && report.denied.length === 26 && report.menus.length === 6, 'incomplete-coverage')
  report.ok = !report.errors.length && !report.blocked.length
}

try {
  await run()
} catch (error) {
  // Playwright exceptions may include input values, headers or full URLs.
  if (!report.errors.some(e => e.stage === stage)) report.errors.push({ stage,
    reason: error?.name === 'TimeoutError' ? 'timeout' : 'navigation-or-assertion-failed' })
} finally {
  if (browser) await browser.close().catch(() => {})
  if (output) {
    try { writeFileSync(resolve(output, 'menus.json'), JSON.stringify(report, null, 2) + '\n', { mode: 0o600 }) }
    catch { report.ok = false; report.errors.push({ stage: 'receipt', reason: 'write-failed' }) }
  }
  if (!report.ok) process.exitCode = 1
  console.log(JSON.stringify({ ok: report.ok, checks: report.pages.length, denied: report.denied.length,
    menus: report.menus.map(({ role, width, source, count }) => ({ role, width, source, count })),
    blocked: report.blocked, errors: report.errors }))
}
