import { chromium, expect } from '@playwright/test'
import { existsSync } from 'node:fs'
import { releaseVersion } from './version.js'

export async function withLocalConsole({ paths, handlers, fixtures }, check) {
  const origin = process.argv[2]
  if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(origin)) throw new Error('Expected a loopback fixture')
  const shell = {
    'role/menus/sync': { isAdmin: true, allPaths: paths, menuPaths: paths },
    'theme/config/get': { config: { theme: 'light' } },
    'branding/config/get': { config: {} },
    'user/profile/get': { username: 'Tester', status: 'enable' },
    'user/onboarding/status': { done: true },
    ...fixtures
  }
  const browser = await chromium.launch(existsSync(chromium.executablePath()) ? {} : { channel: 'chrome' })
  try {
    const context = await browser.newContext({ locale: 'zh-CN', serviceWorkers: 'block', reducedMotion: 'reduce' })
    await context.addInitScript(() => Object.assign(localStorage, {
      role: 'admin', token: 'ui-fixture', username: 'Tester', userId: 'fixture-id',
      'cscan:login-session': 'test-session', isAdmin: '1', locale: 'zh-CN'
    }))
    const errors = []
    await context.route('**/*', route => {
      const url = new URL(route.request().url())
      if (url.pathname.endsWith('/VERSION')) return route.fulfill({ body: releaseVersion, headers: { 'Access-Control-Allow-Origin': '*' } })
      if (url.origin !== origin) return route.abort()
      if (!url.pathname.startsWith('/api/')) return route.continue()
      const api = url.pathname.slice('/api/v1/'.length)
      if (handlers.includes(api)) return route.continue()
      if (Object.hasOwn(shell, api)) return route.fulfill({ json: { code: 0, ...shell[api] } })
      errors.push(api)
      return route.abort()
    })
    const page = await context.newPage()
    page.on('pageerror', err => errors.push(err.message))
    await check(page, origin)
    expect(errors).toEqual([])
  } finally {
    await browser.close()
  }
}
