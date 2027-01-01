// Invoked by TestRegistrationBrowserMongo. Only the five registration-related
// endpoints reach Go, and the origin must be its temporary loopback listener.
import { chromium, expect } from '@playwright/test'
import { existsSync } from 'node:fs'
import { releaseVersion } from './version.js'

const origin = process.argv[2]
if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(origin)) throw new Error('Expected a loopback fixture')
const path = '/asset-management/space-search'
const handlers = new Set(['asset/target/list', 'asset/stat', 'asset/inventory', 'asset/target/update', 'asset/target/registration/history'])
const shell = {
  'role/menus/sync': { isAdmin: true, allPaths: [path], menuPaths: [path] },
  'theme/config/get': { config: { theme: 'light' } },
  'branding/config/get': { config: {} },
  'user/profile/get': { username: 'Tester', status: 'enable' },
  'user/onboarding/status': { done: true },
  'asset/filterOptions': { labels: [] },
  'organization/list': { list: [], total: 0 }
}
const browser = await chromium.launch(existsSync(chromium.executablePath()) ? {} : { channel: 'chrome' })
try {
  const context = await browser.newContext({ locale: 'zh-CN', serviceWorkers: 'block', reducedMotion: 'reduce' })
  await context.addInitScript(() => Object.assign(localStorage, {
    role: 'admin', token: 'ui-fixture', username: 'Tester', userId: 'fixture-id',
    'cscan:login-session': 'test-session', isAdmin: '1', locale: 'zh-CN'
  }))
  const errors = []
  const writes = []
  await context.route('**/*', route => {
    const request = route.request()
    const url = new URL(request.url())
    if (url.pathname.endsWith('/VERSION')) return route.fulfill({ body: releaseVersion, headers: { 'Access-Control-Allow-Origin': '*' } })
    if (url.origin !== origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    const api = url.pathname.slice('/api/v1/'.length)
    if (api === 'asset/target/update') writes.push(request.postDataJSON().targetId)
    if (handlers.has(api)) return route.continue()
    if (Object.hasOwn(shell, api)) return route.fulfill({ json: { code: 0, ...shell[api] } })
    errors.push(api)
    return route.abort()
  })
  const page = await context.newPage()
  page.setDefaultTimeout(6500)
  page.on('pageerror', error => errors.push(error.message))
  for (const [target, affiliation, person] of [
    ['new.invalid', '', ''],
    ['revoked.invalid', '原所属', ''],
    ['edit.invalid', '原所属', '原负责人']
  ]) {
    await page.goto(origin + path)
    const cell = page.locator('.target-main').filter({ has: page.getByText(target, { exact: true }) })
    await cell.locator('.edit-icon').click()
    const drawer = page.locator('.target-settings-drawer')
    const field = text => drawer.locator('.form-row').filter({ hasText: text }).locator('input')
    await expect(field('资产所属')).toHaveValue(affiliation)
    await expect(field('负责人')).toHaveValue(person)
    await field('资产所属').fill('所属 ' + target)
    await field('负责人').fill('负责人 ' + target)
    await drawer.locator('.save-btn').click()
    await expect(drawer.locator('.save-btn')).toBeDisabled()
    await drawer.locator('.history-toggle').click()
    const history = drawer.locator('.registration-history article')
    await expect(history).toHaveCount(1)
    await expect(history).toContainText('Tester')
    await history.locator('summary').click()
    await expect(history.locator('tbody tr')).toHaveCount(2)
    await expect(history.locator('table')).toContainText('所属 ' + target)
    await expect(history.locator('table')).toContainText('负责人 ' + target)
  }
  expect(writes).toEqual(['domain:new.invalid', 'domain:revoked.invalid', 'domain:edit.invalid'])
  expect(errors).toEqual([])
} finally {
  await browser.close()
}
