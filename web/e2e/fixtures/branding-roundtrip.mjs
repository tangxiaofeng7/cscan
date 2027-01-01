// Invoked by TestBrandingBrowserMongo. Avoid touching a configured service.
import { chromium, expect } from '@playwright/test'
import { existsSync } from 'node:fs'

const origin = process.argv[2]
if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(origin)) throw new Error('Expected disposable local test server')
const browser = await chromium.launch(!existsSync(chromium.executablePath()) ? { channel: 'chrome' } : {})
try {
  const context = await browser.newContext({ locale: 'zh-CN', serviceWorkers: 'block', reducedMotion: 'reduce' })
  await context.addInitScript(() => Object.assign(localStorage, {
    role: 'admin', token: 'ui-fixture', username: 'Tester', userId: 'sample', 'cscan:login-session': 'test-session'
  }))
  const errors = []
  const shell = {
    'theme/config/get': { config: { theme: 'light' } },
    'role/menus/sync': { isAdmin: true, allPaths: ['/settings-branding'], menuPaths: ['/settings-branding'] },
    'user/profile/get': { username: 'Tester', status: 'enable' },
    'user/onboarding/status': { done: true }
  }
  await context.route('**/*', route => {
    const url = new URL(route.request().url())
    if (url.origin !== origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    const path = url.pathname.slice('/api/v1/'.length)
    if (['branding/config/get', 'branding/config/save'].includes(path)) return route.continue()
    if (!Object.hasOwn(shell, path)) {
      errors.push(path)
      return route.abort()
    }
    return route.fulfill({ json: { code: 0, ...shell[path] } })
  })
  const open = async () => {
    const page = await context.newPage()
    page.on('pageerror', err => errors.push(err.message))
    await page.goto(origin + '/settings-branding')
    const title = page.locator('.identity-panel input.el-input__inner').first()
    await expect(title).toBeEditable()
    return { page, title, submit: page.locator('.identity-panel button[type=submit]') }
  }
  const first = await open()
  const other = await open()
  await first.title.fill('Unsaved fixture')
  const refresh = first.page.getByRole('button', { name: '刷新当前页', exact: true })
  await refresh.click()
  await first.page.getByText('留在此页', { exact: true }).click()
  await expect(first.title).toHaveValue('Unsaved fixture')
  await refresh.click()
  await first.page.getByText('放弃更改', { exact: true }).click()
  await expect(first.title).not.toHaveValue('Unsaved fixture')
  await first.title.fill('Shared fixture')
  await first.submit.click()
  await expect(first.page.locator('.feedback-banner')).toBeVisible()
  await other.title.fill('Conflicting draft')
  await other.submit.click()
  await expect(other.page.locator('.branding-recovery')).toContainText('当前输入已保留')
  await expect(other.title).toHaveValue('Conflicting draft')
  await other.page.locator('.branding-recovery button').click()
  await expect(other.title).toHaveValue('Shared fixture')
  await first.page.reload()
  await expect(first.title).toHaveValue('Shared fixture')
  expect(errors).toEqual([])
} finally {
  await browser.close()
}
