import { expect, test } from '@playwright/test'
import { policy } from '../src/tests/mcpFixtures.js'
import { baseColors, themeColors } from '../src/config/palettes.js'

// Render normal text and its background as sRGB pixels so the check also
// works with modern CSS color functions instead of parsing rgb() strings.
async function contrast(locator, pseudo = null) {
  return locator.evaluate((element, pseudo) => {
    const pixel = document.createElement('canvas').getContext('2d')
    function luminance() {
      const [r, g, b] = pixel.getImageData(0, 0, 1, 1).data
      const [red, green, blue] = [r, g, b].map(value => {
        const s = value / 255
        return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4
      })
      return red * 0.2126 + green * 0.7152 + blue * 0.0722
    }
    const stack = []
    for (let node = element; node; node = node.parentElement) {
      stack.unshift(getComputedStyle(node).backgroundColor)
    }
    for (const color of ['white', ...stack]) {
      pixel.fillStyle = color
      pixel.fillRect(0, 0, 1, 1)
    }
    const bg = luminance()
    const style = getComputedStyle(element, pseudo)
    pixel.globalAlpha = Number(style.opacity)
    pixel.fillStyle = style.color
    pixel.fillRect(0, 0, 1, 1)
    const fg = luminance()
    return (Math.max(fg, bg) + 0.05) / (Math.min(fg, bg) + 0.05)
  }, pseudo)
}

test.beforeEach(async ({ page, baseURL }) => {
  const origin = new URL(baseURL).origin
  await page.addInitScript(() => {
    Object.assign(localStorage, {
      theme: 'dark', themeOverride: 'all', token: 'fixture',
      username: 'Taylor', userId: 'sample', role: 'admin', isAdmin: '1'
    })
  })
  await page.route('**/*', route => {
    const url = new URL(route.request().url())
    if (url.origin !== origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    const paths = ['/worker-logs', '/report', '/settings-mcp', '/user']
    return route.fulfill({ json: {
      code: 0, username: 'Taylor', status: 'enable', done: true, guideAvailable: true,
      isAdmin: true, allPaths: paths, menuPaths: paths, list: []
    } })
  })
})

test('主题在加载应用前就绪，深色工具提示可读', async ({ page }) => {
  // First load the document without application JavaScript. A late theme
  // correction by the store must not conceal a flash of the wrong theme.
  const holdScripts = route => route.abort()
  await page.route('**/*.js', holdScripts)
  await page.goto('/profile')
  const root = page.locator('html')
  await expect(root).toHaveClass(/\bdark\b/)
  await page.unroute('**/*.js', holdScripts)
  await page.reload()
  const guide = page.locator('.scan-guide-btn')
  await expect(guide).toBeEnabled()
  await expect(root).toHaveClass(/\bdark\b/)
  await guide.hover()
  const tip = page.getByRole('tooltip')
  await expect(tip).toBeVisible()
  await expect(tip).not.toBeEmpty()
  await expect.poll(() => contrast(tip)).toBeGreaterThanOrEqual(4.5)
})

test('深色报告的活动标签保持可读', async ({ page }) => {
  await page.route('**/api/v1/report/detail', route => route.fulfill({ json: {
    code: 0, data: {
      taskId: 'a', taskName: 'Example', versionId: 'v1', status: 'SUCCESS', kind: 'task',
      source: 'execution', evidenceState: 'captured', evidenceAt: '2026-12-01 10:00:00',
      assetCount: 0, vulCount: 0, dirScanCount: 0, vulnerabilityConclusion: 'NO_FINDINGS'
    }
  } }))
  await page.goto('/report?kind=task&versionId=v1')
  await expect(page.locator('html')).toHaveClass(/\bdark\b/)
  const tab = page.locator('.report-tabs').getByRole('tab', { selected: true })
  await expect(tab).toBeVisible()
  await expect.poll(() => contrast(tab)).toBeGreaterThanOrEqual(4.5)
})

test('深色 MCP 接入页的操作链接保持可读', async ({ page }) => {
  await page.route('**/api/v1/mcp/config/get', route => route.fulfill({ json: { ...policy, canConfigure: false } }))
  await page.goto('/settings-mcp')
  await expect(page.locator('html')).toHaveClass(/\bdark\b/)
  const links = page.locator('.access-card .is-link, .access-card .profile-link')
  await expect(links.first()).toBeVisible()
  for (const link of await links.all()) {
    await expect.poll(() => contrast(link), { message: await link.innerText() }).toBeGreaterThanOrEqual(4.5)
  }
})

test('浅色主题各色板的文字链接保持可读', async ({ page }) => {
  await page.goto('/profile?preview=fantastic')
  const root = page.locator('html')
  await expect(root).toHaveClass(/\blight\b/)
  await page.locator('.profile-tabs #tab-token').click()
  const text = page.locator('.token-toolbar .is-link > span')
  await expect(text).toBeVisible()
  await expect(text).not.toBeEmpty()
  // 测量选中配色的最终文字颜色，避免读到前一色板过渡动画的中间帧。
  await page.addStyleTag({ content: '.token-toolbar, .token-toolbar * { transition: none !important; }' })
  await page.locator('.app-settings-btn').click()
  const palette = page.locator('.theme-switcher')
  await expect(palette).toBeVisible()
  for (const base of Object.keys(baseColors)) {
    await palette.locator(`.palette.base button[data-value="${base}"]`).dispatchEvent('click')
    await expect(root).toHaveAttribute('data-base-color', base)
    for (const color of Object.keys(themeColors)) {
      await palette.locator(`.palette.color button[data-value="${color}"]`).dispatchEvent('click')
      await expect(root).toHaveAttribute('data-theme', color)
      expect.soft(await contrast(text), `${base} / ${color}`).toBeGreaterThanOrEqual(4.5)
    }
  }
})

test('输入框和选择框的提示在明暗主题下都有足够对比度', async ({ page }) => {
  await page.goto('/user')
  const filters = page.locator('.user-management-page .management-toolbar')
  const input = filters.locator('input.el-input__inner[placeholder]')
  const select = filters.locator('.el-select__placeholder.is-transparent > span')
  await expect(input).toBeVisible()
  await expect(select).toBeVisible()
  await expect(select).not.toBeEmpty()
  await page.addStyleTag({ content: '.management-toolbar * { transition: none !important; }' })
  for (const theme of ['dark', 'light']) {
    if (theme === 'light') await page.locator('.theme-switch-btn').click()
    await expect(page.locator('html')).toHaveClass(new RegExp(theme))
    expect.soft(await contrast(input, '::placeholder'), theme + ' input').toBeGreaterThanOrEqual(4.5)
    expect.soft(await contrast(select), theme + ' select').toBeGreaterThanOrEqual(4.5)
  }
})

test('浅色工作台卡片标题与背景有足够对比度', async ({ page }) => {
  await page.route('**/api/v1/dashboard/summary', route => route.fulfill({ json: {
    code: 0, siteCount: 115, assetTotal: 115, taskTotal: 1, vulnOpen: 2, workerOnline: 1
  } }))
  await page.goto('/dashboard?preview=fantastic')
  await expect(page.locator('html')).toHaveClass(/\blight\b/)
  const headings = page.locator('.dashboard .panel h2')
  await expect(headings.first()).toBeVisible()
  for (const heading of await headings.all()) {
    await expect.poll(() => contrast(heading)).toBeGreaterThanOrEqual(4.5)
  }
})

for (const theme of ['dark', 'light']) {
  test(`日志级别标签保持可读 ${theme}`, async ({ page }) => {
    const data = {
      dates: { dates: ['2026-12-01'] },
      files: { files: [{ name: 'sample' }] },
      history: { total: 4, lines: ['[ERROR] A', '[WARN] B', '[INFO] C', '[TRACE] D'] }
    }
    await page.route('**/api/v1/container/logs/**', route => {
      const action = new URL(route.request().url()).pathname.split('/').pop()
      return route.fulfill({ json: { code: 0, ...data[action] } })
    })
    await page.goto('/worker-logs')
    if (theme === 'light') await page.locator('.theme-switch-btn').click()
    await expect(page.locator('html')).toHaveClass(new RegExp(theme))
    for (const level of ['error', 'warn', 'info', 'debug']) {
      const tag = page.locator('.log-level.level-' + level)
      await expect(tag).toBeVisible()
      expect.soft(await contrast(tag), level).toBeGreaterThanOrEqual(4.5)
    }
  })
}
