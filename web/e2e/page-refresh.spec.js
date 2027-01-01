import { expect, test } from '@playwright/test'
import { policy } from '../src/tests/mcpFixtures.js'

test.use({ locale: 'zh-CN', serviceWorkers: 'block' })

const pages = [
  '/dashboard', '/task', '/task/template', '/cron-task', '/worker', '/worker-logs',
  '/organization', '/user', '/settings-role', '/profile', '/registration-config',
  '/settings-branding', '/settings-notify', '/settings-mcp', '/report',
  '/space-engine/api-config', '/space-engine/cron-task', '/asset-management/space-search',
  '/asset-management/space-search?view=global&tab=service', '/blacklist', '/high-risk-filter',
  '/ai-config', '/settings-subfinder', '/fingerprint', '/poc',
]

const responses = {
  'branding/config/get': { config: { title: '', logoData: '' } },
  'theme/config/get': { config: { theme: 'light' } },
  'user/profile/get': { username: 'Taylor', status: 'enable' },
  'dashboard/summary': { assetTotal: 0, taskTotal: 0, vulnOpen: 0, workerOnline: 0 },
  'registration/config/get': { config: { enabled: false, requireApproval: true } },
  'mcp/config/get': { ...policy, canConfigure: false },
  'asset/stat': { data: { metrics: [] } },
  'role/menus/options': { menuPaths: [] },
  'role/menus/sync': { isAdmin: true, allPaths: pages, menuPaths: pages },
}

for (const url of pages) {
  test('全局刷新重新请求当前视图的接口 ' + url, async ({ page, baseURL }) => {
    const calls = []
    const origin = new URL(baseURL).origin
    await page.addInitScript(() => Object.assign(localStorage, {
      token: 'refresh-fixture', username: 'Taylor', userId: 'sample', role: 'admin', menuPaths: JSON.stringify(['/settings-mcp']),
    }))
    await page.route('**/*', route => {
      const target = new URL(route.request().url())
      if (target.origin !== origin) return route.abort()
      if (!target.pathname.startsWith('/api/')) return route.continue()
      const path = target.pathname.replace(/^\/api\/v1\//, '')
      calls.push(path)
      return route.fulfill({ json: {
        code: 0, done: true, total: 0, availableTags: [], categories: [], list: [], dates: [],
        page: 1, pageSize: 20, ...responses[path],
      } })
    })

    await page.goto(url)
    const refresh = page.getByRole('button', { name: '刷新当前页', exact: true })
    await expect(refresh).toBeVisible()
    await page.waitForLoadState('networkidle')
    await expect(page.locator('.main').getByRole('button', { name: /^刷新(概览|列表|状态)?$/ })).toHaveCount(0)

    // Exclude shell initialization unless the same data is part of this page.
    const initial = calls.splice(0).filter(path =>
      !['user/onboarding/status', 'theme/config/get', 'role/menus/sync'].includes(path) &&
      (path !== 'branding/config/get' || url === '/settings-branding') &&
      (path !== 'user/profile/get' || url === '/profile'))
    expect(initial.length).toBeGreaterThan(0)
    const expected = [...new Set(initial)].sort()
    await refresh.click()
    await expect.poll(() => [...calls].sort()).toEqual(expected)
    await expect(refresh).toBeEnabled()
    await page.waitForLoadState('networkidle')
    expect([...calls].sort()).toEqual(expected)
  })
}
