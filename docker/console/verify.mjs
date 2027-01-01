// node docker/console/verify.mjs http://127.0.0.1:PORT PRIVATE_JSON RECEIPT_DIR
// Only local-console may receive credentials. No recordings, traces or request logs.
import { createRequire } from 'node:module'
import { existsSync, lstatSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { isDeepStrictEqual } from 'node:util'
import { randomUUID } from 'node:crypto'

const [base, privateFile, destination] = process.argv.slice(2)
const paths = { branding: '/settings-branding', registration: '/registration-config' }
const defaults = { branding: { title: 'CSCAN', logoData: '' }, registration: { enabled: false, requireApproval: true } }
const reads = new Set(['system/status', 'theme/config/get', 'user/profile/get', 'role/menus/sync',
  'user/token/list', 'user/token/scopes', 'user/onboarding/status', 'dashboard/summary', 'dashboard/resources',
  'branding/config/get', 'registration/config/get'])
const result = { ok: false, mode: 'local-console', adminContexts: 0, profileReads: [], checks: [],
  blocked: 0, pageErrors: 0, screens: [] }
let stage = 'arguments', browser, output, expect, revision
const check = condition => { if (!condition) throw new Error('Local check failed') }
const issued = value => typeof value === 'string' && /^[0-9a-f]{24}$/.test(value)

async function health() {
  const res = await fetch(base + '/healthz', {
    redirect: 'error', credentials: 'omit', signal: AbortSignal.timeout(5000)
  })
  check(res.status === 200 && res.headers.get('content-type')?.includes('application/json'))
  const data = await res.json()
  check(data.ok === true && data.mode === 'local-console' &&
    typeof data.revision === 'string' && /^[0-9a-f]{7,40}$/.test(data.revision))
  revision ??= data.revision
  check(revision === data.revision)
  result.revision = revision
}

// Every browser request goes through this gate. Forward the original request to
// the real HTTP server without following redirects, even for scripts and fonts.
async function gate(ui, route) {
  try {
    const req = route.request()
    const url = new URL(req.url())
    check(url.origin === new URL(base).origin && !url.username && !url.password)
    const api = url.pathname.startsWith('/api/v1/') ? url.pathname.slice(8) : ''
    const match = /^(branding|registration)\/config\/(save|get)$/.exec(api)
    if (url.pathname.startsWith('/api/')) {
      check(api && !url.search && req.method() === 'POST')
      if (api === 'login') {
        check(ui.allowLogin)
        ui.allowLogin = false
        await health()
      } else if (api === 'user/profile/update') {
        const permit = ui.profilePermit
        ui.profilePermit = null
        check(permit && isDeepStrictEqual(req.postDataJSON(), permit))
        await health()
      } else if (match?.[2] === 'save') {
        const permit = ui.permit
        ui.permit = null
        check(permit?.key === match[1] && isDeepStrictEqual(req.postDataJSON(), permit.body))
        await health()
      } else check(reads.has(api))
      if (api === 'user/profile/get') ui.profileReads++
    } else {
      check(req.method() === 'GET' && (
        ['/login', '/dashboard', '/profile', ...Object.values(paths)].includes(url.pathname) ||
        /\.(?:js|css|woff2?|jpg|png|svg|ico)$/.test(url.pathname)))
    }
    const res = await route.fetch({ maxRedirects: 0, maxRetries: 0, timeout: 12000 })
    check(res.ok())
    if (api === 'user/profile/update') {
      check((await res.json()).code === 0)
      ui.profileUpdates++
    } else if (match) {
      const [, key, action] = match
      const { code, revision, config, configured } = await res.json()
      const event = { action, code, revision, config, configured }
      ui.events[key].push(event)
      if (action === 'save' && code === 0) ui.written[key] = event
    }
    await route.fulfill({ response: res })
  } catch {
    result.blocked++
    await route.abort('blockedbyclient').catch(() => {})
  }
}

async function snapshot(ui, name) {
  const { page } = ui
  check(['/profile', '/dashboard', ...Object.values(paths)].includes(new URL(page.url()).pathname))
  await expect(page.locator('.login-form:visible')).toHaveCount(0)
  await page.screenshot({ path: resolve(output, name + '.png'), animations: 'disabled', maskColor: '#d9e3ec',
    mask: [page.locator('.user-info, .account-name, .greeting, .profile-form input, .account-summary h2, .pwd-form, .el-dialog')] })
  result.screens.push(name + '.png')
}

async function signIn(admin, width) {
  const context = await browser.newContext({ viewport: { width, height: 900 }, locale: 'zh-CN',
    timezoneId: 'Asia/Shanghai', serviceWorkers: 'block', reducedMotion: 'reduce', acceptDownloads: false })
  const ui = { events: { branding: [], registration: [] }, written: {}, profileReads: 0, profileUpdates: 0 }
  await context.route('**/*', route => gate(ui, route))
  await context.routeWebSocket('**/*', ws => { result.blocked++; ws.close() })
  const page = ui.page = await context.newPage()
  page.setDefaultTimeout(10000)
  page.on('pageerror', () => { result.pageErrors++ })
  stage = 'login-' + width
  await page.goto(base + '/login')
  await expect(page.locator('.login-container')).toHaveAttribute('data-system-status', 'ready')
  await page.waitForLoadState('networkidle')
  check(!result.blocked && !result.pageErrors)
  const form = page.locator('.login-form')
  await form.locator('[name=username]').fill(admin.username)
  await form.locator('[name=password]').fill(admin.password)
  ui.allowLogin = true
  await form.locator('button[type=submit]').click()
  await page.waitForURL(new URL('/dashboard', base).href)
  stage = 'dashboard-' + width
  await expect(page.locator('.dashboard .metrics')).toBeVisible()
  await page.waitForLoadState('networkidle')
  check(!ui.allowLogin && !result.blocked && !result.pageErrors)
  result.adminContexts++
  if (result.adminContexts === 1) await snapshot(ui, 'dashboard')

  stage = 'profile-' + width
  const before = ui.profileReads
  await page.goto(base + '/profile')
  const profile = page.locator('.profile-form')
  await expect(profile.locator('.el-button--primary')).toBeEnabled()
  await page.waitForLoadState('networkidle')
  check(await profile.locator('input[type=text]').first().inputValue() === admin.username)
  check(ui.profileReads - before === 1 && !result.blocked && !result.pageErrors)
  result.profileReads.push(ui.profileReads - before)
  if (result.adminContexts === 1) await snapshot(ui, 'profile')
  ui.title = page.locator('.identity-panel input[type=text]')
  ui.submit = page.locator('.identity-panel button[type=submit]')
  ui.recovery = page.locator('.branding-recovery')
  ui.switches = page.locator('.registration-options').getByRole('switch')
  ui.toggle = page.locator('.registration-options .el-switch__core').first()
  return ui
}

async function verifyProfile(a, b) {
  stage = 'profile-save'
  const email = ui => ui.page.locator('.profile-form input[type=text]').nth(1)
  const refresh = async (ui, value) => {
    await ui.page.goto(base + '/profile')
    await expect(ui.page.locator('.profile-form .el-button--primary')).toBeEnabled()
    await ui.page.waitForLoadState('networkidle')
    await expect(email(ui)).toHaveValue(value)
  }
  const save = async (value, count) => {
    const reads = a.profileReads
    await email(a).fill(value)
    a.profilePermit = {email: value}
    await a.page.locator('.profile-form .el-button--primary').click()
    await expect.poll(() => a.profileUpdates).toBe(count)
    await expect.poll(() => a.profileReads).toBe(reads + 1)
    await a.page.waitForLoadState('networkidle')
    await expect(email(a)).toHaveValue(value)
  }
  const sample = 'local-' + randomUUID().slice(0,8) + '@example.invalid'
  check(await email(a).inputValue() === '' && await email(b).inputValue() === '')
  try {
    await save(sample, 1)
    await refresh(b, sample)
  } finally {
    if (a.profileUpdates === 1) {
      await refresh(a, sample)
      await save('', 2)
      await refresh(b, '')
    }
  }
  check(a.profileUpdates === 2 && !result.blocked && !result.pageErrors)
  result.profileRestored = true
}

function matches(key, event, expected) {
  return event?.code === 0 && (issued(event.revision) || event.revision === 'absent') &&
    Object.keys(expected).every(field => event.config?.[field] === expected[field]) &&
    (key !== 'registration' || event.configured === (event.revision !== 'absent'))
}

async function visible(ui, key, value) {
  if (key === 'branding') {
    await expect(ui.title).toHaveValue(value.title)
    await expect(ui.submit).toBeEnabled()
  } else {
    await expect(ui.switches.first()).toHaveAttribute('aria-checked', String(value.enabled))
    await expect(ui.switches.nth(1)).toHaveAttribute('aria-checked', 'true')
    await expect(ui.switches.first()).toBeEnabled()
  }
}

async function inspect(ui, key, expected) {
  const events = ui.events[key], start = events.length
  await ui.page.goto(base + paths[key])
  await visible(ui, key, expected)
  await ui.page.waitForLoadState('networkidle')
  check(events.length === start + 1 && events[start].action === 'get' && matches(key, events[start], expected))
  return events[start]
}

async function submit(ui, key, previous, value, conflict = false) {
  const events = ui.events[key], start = events.length
  // Branding confirms the site-wide change in a banner. Registration marks
  // the individual switch only after the saved revision has been read back.
  const success = key === 'branding'
    ? ui.page.locator('.feedback-banner')
    : ui.page.locator('.registration-options .option').first().locator('.action-mark svg')
  await expect(success).toHaveCount(0)
  if (key === 'branding') await ui.title.fill(value.title)
  ui.permit = { key, body: { ...value, revision: previous.revision } }
  try {
    await (key === 'branding' ? ui.submit : ui.toggle).click()
    if (!conflict) {
      await expect(success).toBeVisible()
      if (key === 'branding') await expect(success).toHaveText('全站品牌设置已保存。')
    } else {
      if (key === 'branding') {
        await expect(ui.recovery).toContainText('输入已保留')
        await expect(ui.title).toHaveValue(value.title)
        await expect(ui.submit).toBeDisabled()
        check(events.length === start + 1)
        await snapshot(ui, key + '-conflict')
        await ui.recovery.getByRole('button').click()
        await expect(ui.recovery).toHaveCount(0)
      } else {
        await expect(ui.page.locator('.el-message--warning')).toContainText('注册配置已变更')
        await visible(ui, key, value)
        await snapshot(ui, key + '-conflict')
      }
      await expect(success).toHaveCount(0)
      await expect(ui.page.locator('.el-message--success')).toHaveCount(0)
    }
    await expect.poll(() => events.length).toBe(start + 2)
    await ui.page.waitForLoadState('networkidle')
    const [save, read] = events.slice(start)
    check(!ui.permit && events.length === start + 2 && save.action === 'save' &&
      save.code === (conflict ? 409 : 0) && read.action === 'get' && issued(read.revision) &&
      read.revision !== previous.revision)
    if (!conflict) {
      check(matches(key, save, value) && matches(key, read, value) &&
        read.revision === save.revision && isDeepStrictEqual(read.config, save.config))
      await visible(ui, key, value)
    }
    return read
  } finally { ui.permit = null }
}

async function exercise(a, b, key, initial) {
  const before = defaults[key]
  const changed = key === 'branding' ? { title: 'CSCAN Local ' + randomUUID().slice(0, 8), logoData: '' }
    : { enabled: true, requireApproval: true }
  const stale = key === 'branding' ? { title: 'CSCAN Local draft', logoData: '' } : changed
  const report = { key, staleRejected: false, restored: false }
  result.checks.push(report)
  stage = key + '-initial'
  for (const ui of [a,b]) check((await inspect(ui, key, before)).revision === initial.revision)
  check(!result.blocked && !result.pageErrors)
  try {
    stage = key + '-first-save'
    const saved = await submit(a, key, initial, changed)
    stage = key + '-conflict'
    check(!result.blocked && !result.pageErrors)
    const recovered = await submit(b, key, initial, stale, true)
    check(isDeepStrictEqual(recovered, saved))
    await visible(b, key, changed)
    await snapshot(b, key + '-reloaded')
    report.staleRejected = true
    report.conflictCode = 409
  } finally {
    // Restore only a confirmed write of ours. Never overwrite an intervening
    // revision, guess a missing receipt, or retry an uncertain save.
    const own = b.written[key] || a.written[key]
    if (own) {
      const previousStage = stage
      stage = key + '-restore'
      const originalWrite = b.written[key] ? stale : changed
      check(issued(own.revision) && matches(key, own, originalWrite))
      const latest = await inspect(a, key, originalWrite)
      check(latest.revision === own.revision && isDeepStrictEqual(latest.config, own.config))
      const restored = await submit(a, key, latest, before)
      const independent = await inspect(b, key, before)
      check(isDeepStrictEqual(restored, independent))
      report.restored = true
      report.confirmedVersions = 2
      await snapshot(b, key + '-restored')
      stage = previousStage
    }
  }
  check(report.restored && report.staleRejected && !result.blocked && !result.pageErrors)
  report.automaticResubmissions = 0
}

try {
  check(process.argv.length === 5 && /^http:\/\/127\.0\.0\.1:[1-9]\d{0,4}$/.test(base) &&
    Number(base.split(':').at(-1)) <= 65535)
  check(privateFile && destination && ![privateFile, destination].some(path => /^[/\\]{2}/.test(path)))
  const stat = lstatSync(privateFile)
  check(stat.isFile() && (process.platform === 'win32' || (stat.uid === process.getuid() && !(stat.mode & 0o077))))
  mkdirSync(destination, { recursive: true, mode: 0o700 })
  check(lstatSync(destination).isDirectory() && resolve(destination, 'verify.json') !== resolve(privateFile))
  output = resolve(destination)
  stage = 'health'
  await health()
  stage = 'local-input'
  const { admin } = JSON.parse(readFileSync(privateFile, 'utf8').replace(/^\uFEFF/, ''))
  check(typeof admin?.username === 'string' && admin.username && typeof admin.password === 'string' && admin.password)
  stage = 'browser'
  const playwright = createRequire(new URL('../../web/package.json', import.meta.url))('@playwright/test')
  expect = playwright.expect
  browser = await playwright.chromium.launch({
    ...(existsSync(playwright.chromium.executablePath()) ? {} : { channel: 'chrome' }),
    args: ['--disable-background-networking', '--no-proxy-server', '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1']
  })
  const a = await signIn(admin, 1440)
  const b = await signIn(admin, 768)
  await verifyProfile(a, b)
  const baseline = {}
  for (const key of Object.keys(paths)) {
    stage = key + '-preflight'
    baseline[key] = await inspect(a, key, defaults[key])
    check(isDeepStrictEqual(await inspect(b, key, defaults[key]), baseline[key]))
  }
  for (const key of Object.keys(paths)) await exercise(a, b, key, baseline[key])
  stage = 'final'
  await health()
  await browser.close()
  browser = null
  check(!result.blocked && !result.pageErrors && result.checks.length === 2)
  result.ok = true
} catch {
  // Playwright errors can include input values or headers. Log only static stage identifiers.
  result.failedStage = stage
  process.exitCode = 1
} finally {
  if (browser) await browser.close().catch(() => {})
  if (output) {
    try { writeFileSync(resolve(output, 'verify.json'), JSON.stringify(result, null, 2) + '\n', { mode: 0o600 }) }
    catch { process.exitCode = 1; result.failedStage = 'write-receipt' }
  }
  console.log(result.failedStage ? 'Local console verification failed at ' + result.failedStage : 'Local console verification passed')
}
