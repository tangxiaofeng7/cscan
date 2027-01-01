import { expect, test as base } from './fixtures/offline-page.js'
import JSZip from 'jszip'
import { readFile } from 'node:fs/promises'
import { load as readYaml } from 'js-yaml'
import installDefaults from '../src/config/application-defaults.json' with { type: 'json' }
import zhCN from '../src/i18n/locales/zh-CN.json' with { type: 'json' }
import scanCenter from '../src/tests/fixtures/scanCenterMenus.json' with { type: 'json' }

// These tests use the Vite app with a fresh browser context and no backend.
// Block external resources and fail on any unrecognised API call, including writes.
const test = base.extend({
  page: async ({ page, baseURL }, use) => {
    const errors = []
    const origin = new URL(baseURL).origin
    const responses = {
      '/branding/config/get': { config: { title: 'Example' } },
      '/theme/config/get': { config: { theme: 'light', themeStyle: 'console' } },
      '/user/profile/get': { username: 'Taylor', status: 'enable' },
      '/user/token/list': { list: [] },
      '/user/token/scopes': { list: [] },
      '/user/onboarding/status': { done: true },
      '/notify/providers': { list: [] },
      '/notify/config/list': { list: [] }
    }
    page.on('pageerror', error => errors.push(error.message))
    await page.route('**/*', route => {
      const request = route.request()
      const url = new URL(request.url())
      if (url.origin !== origin) return route.abort()
      if (!url.pathname.startsWith('/api/')) return route.continue()
      const path = url.pathname.replace(/^\/api\/v1/, '')
      if (path === '/theme/config/save') {
        responses['/theme/config/get'].config = request.postDataJSON()
        return route.fulfill({ json: { code: 0 } })
      }
      if (!Object.hasOwn(responses, path)) {
        errors.push('Unexpected API request: ' + path)
        return route.abort()
      }
      return route.fulfill({ json: { code: 0, ...responses[path] } })
    })
    await use(page)
    expect(errors).toEqual([])
  }
})

test.use({ locale: 'zh-CN', serviceWorkers: 'block' })

for (const extension of ['js', 'css']) {
  test(`登录页 ${extension} 分包不可用时仅自动重载一次，资源恢复后可手动重试`, async ({ page }) => {
    let unavailable = true
    let documents = 0
    page.on('request', request => {
      if (request.isNavigationRequest() && request.frame() === page.mainFrame()) documents++
    })
    await page.route('**/api/v1/system/status', route =>
      route.fulfill({ json: { code: 0, hasUsers: true } }))
    await page.route(`**/Login-*.${extension}`, route => unavailable ? route.abort() : route.fallback())
    await page.goto('/login', { waitUntil: 'commit' })
    await expect.poll(() => documents).toBe(2)
    const alert = page.getByRole('alert').filter({ hasText: zhCN.common.loadFailed })
    await expect(alert).toBeVisible()
    unavailable = false
    await alert.getByRole('button', { name: zhCN.readState.retry }).click()
    await expect(page.locator('input[name=username]')).toBeVisible()
    await expect(alert).toHaveCount(0)
    expect(documents).toBe(3)
  })
}

async function expectProductTitle(page, title) {
  const banner = page.locator('.product-title')
  await expect(banner.locator('.sr-only')).toHaveText(title)
  expect((await banner.locator('[aria-hidden=true]').allTextContents()).join('')).toBe(title)
}

// A non-overlay vertical scrollbar takes space away from the CSS layout.
async function expectDocumentWidth(page, viewport) {
  const { inner, available, content } = await page.evaluate(() => ({
    inner: window.innerWidth,
    available: document.documentElement.clientWidth,
    content: document.documentElement.scrollWidth,
  }))
  expect(inner).toBe(viewport)
  expect(content).toBe(available)
  return available
}

test('登录页自定义品牌、语言与主题可切换，注册入口服从服务端开关', async ({ page }) => {
  let registerEnabled = false
  await page.route('**/api/v1/system/status', route =>
    route.fulfill({ json: { code: 0, hasUsers: true, registerEnabled } }))
  await page.goto('/login')
  await expect(page.locator('.brand')).toContainText('Example')
  await expectProductTitle(page, '暴露面/攻击面扫描平台')
  const logo = page.locator('.login-logo')
  await expect(logo).toHaveAttribute('src', '/logo.svg')
  await expect.poll(() => logo.evaluate(img => img.naturalWidth)).toBeGreaterThan(0)
  // The public configuration specifies light. An explicit guest choice survives reload.
  await expect(logo).toHaveCSS('color-scheme', 'light')
  await page.getByRole('button', { name: zhCN.theme.switchToDark }).click()
  await expect(logo).toHaveCSS('color-scheme', 'dark')
  await expect(page.locator('link[rel=icon][type="image/svg+xml"]')).toHaveAttribute('href', '/logo.svg')
  await expect(page.locator('link[rel=icon][href="/favicon.ico"]')).toHaveCount(1)
  await expect(page.getByRole('heading', { name: '欢迎回来' })).toBeVisible()
  await expect(page.locator('.toggle-link')).toHaveCount(0)
  await page.locator('.login-btn').click()
  await expect(page.locator('.el-form-item__error')).toHaveCount(2)
  registerEnabled = true
  await page.setViewportSize({ width: 320, height: 640 })
  await page.reload()
  await expect(logo).toHaveCSS('color-scheme', 'dark')
  await page.locator('.toggle-link').click()
  await expect(page.locator('input[name="confirm-password"]')).toBeVisible()
  await page.getByRole('button', { name: 'English' }).click()
  await expect(page.getByRole('heading', { name: 'Create an account' })).toBeVisible()
  await expectProductTitle(page, 'Exposure Surface / Attack Surface Scanning Platform')
  await page.getByRole('button', { name: 'Switch to Light Theme' }).click()
  await expect(page.locator('html')).toHaveClass(/\blight\b/)
  await expect(logo).toHaveCSS('color-scheme', 'light')
  await expect(logo).toHaveCSS('filter', 'none')
  await expectDocumentWidth(page, 320)
  await page.reload()
  await expectProductTitle(page, 'Exposure Surface / Attack Surface Scanning Platform')
  await expect(logo).toHaveCSS('color-scheme', 'light')
  await page.getByRole('button', { name: '简体中文' }).click()
  await expectProductTitle(page, '暴露面/攻击面扫描平台')
})

test('无菜单账号登录只进入个人中心，直接访问受管页面仍回到个人中心', async ({ page }) => {
  const allPaths = ['/dashboard', '/task', '/report']
  await page.route('**/api/v1/system/status', route => route.fulfill({ json: { code: 0, hasUsers: true } }))
  await page.route('**/api/v1/login', route => route.fulfill({ json: {
    code: 0, token: 'fixture-visitor', userId: 'sample', username: 'Taylor', role: 'visitor', allPaths
  } }))
  await page.route('**/api/v1/user/profile/get', route => route.fulfill({ json: {
    code: 0, id: 'sample', username: 'Taylor', role: 'visitor', status: 'enable'
  } }))
  await page.route('**/api/v1/role/menus/sync', route => route.fulfill({ json: {
    code: 0, allPaths, menuPaths: []
  } }))
  await page.goto('/login')
  await page.locator('[name=username]').fill('Taylor')
  await page.locator('[name=password]').fill('fixture-only')
  await page.locator('.login-btn').click()
  await expect(page).toHaveURL('/profile')
  await expect(page.locator('.page-crumb')).toBeVisible()
  await page.goto('/report')
  await expect(page).toHaveURL('/profile')
  await expect(page.locator('.page-crumb')).toBeVisible()
  await expect(page.locator('#navigation')).not.toContainText('报告管理')
  expect(await page.evaluate(() => localStorage.getItem('menuPaths'))).toBe('[]')
})

test('首装向导在窄屏可前进和返回，完成前不出现普通登录表单', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 720 })
  await page.route('**/api/v1/system/status', route =>
    route.fulfill({ json: { code: 0, hasUsers: false } }))
  await page.goto('/login')
  await page.getByRole('button', { name: '下一步' }).click()
  await expect(page.locator('.setup-container input')).toHaveCount(3)
  await expect(page.locator('.login-form')).toHaveCount(0)
  await page.getByRole('button', { name: '上一步' }).click()
  await expect(page.getByRole('button', { name: '下一步' })).toBeVisible()
})

test('登录页在桌面分栏，在窄屏将品牌移到表单上方', async ({ page }) => {
  await page.route('**/api/v1/system/status', route =>
    route.fulfill({ json: { code: 0, hasUsers: true, registerEnabled: true } }))
  await page.goto('/login')
  await expect(page.locator('.login-btn')).toBeVisible()
  for (const width of [1366, 1024, 1023, 390, 320]) {
    await page.setViewportSize({ width, height: 640 })
    const banner = await page.locator('.login-banner').boundingBox()
    const panel = page.locator('.login-panel')
    const form = await panel.boundingBox()
    const available = await expectDocumentWidth(page, width)
    if (available >= 1024) {
      expect(banner.width).toBeCloseTo(available / 3, 0)
      expect(form.x).toBeGreaterThan(banner.width)
    } else {
      expect(form.y).toBeGreaterThanOrEqual(banner.height)
    }
    const cssWidth = await panel.evaluate(el => Number.parseFloat(getComputedStyle(el).width))
    expect(cssWidth).toBeLessThanOrEqual(448)
    expect(form.width).toBeCloseTo(cssWidth, 2)
    await expect(page.locator('.login-btn')).toBeInViewport({ ratio: 1 })
  }
})

const scanCenterEntries = scanCenter.rows.flat()

async function openConsole(page, url = '/profile', role = 'admin', grants, cachedGrants) {
  const allPaths = ['/dashboard', '/user', '/organization', '/settings-branding', '/settings-notify', '/worker-logs', '/high-risk-filter']
  if (url === '/registration-config') allPaths.push(url)
  if (grants) allPaths.push(...scanCenterEntries, ...scanCenter.recordPages, '/report', '/space-engine/cron-task')
  const menuPaths = grants ?? (role === 'viewer' ? ['/high-risk-filter'] : allPaths)
  await page.route('**/api/v1/role/menus/sync', route => route.fulfill({ json: {
    code: 0, allPaths, menuPaths, isAdmin: role === 'admin'
  } }))
  await page.addInitScript(({ role, menuPaths, allPaths }) => {
    const limited = role === 'viewer'
    Object.assign(localStorage, {
      token: 'ui-fixture',
      username: 'Taylor',
      userId: 'sample',
      role,
      isAdmin: limited ? '0' : '1',
      managedPaths: JSON.stringify(allPaths),
      menuPaths: JSON.stringify(menuPaths)
    })
    if (limited) {
      // Favorites from before a role change must not make hidden menus reappear.
      localStorage.setItem('cscan:stars:sample', JSON.stringify(['/worker-logs', '/settings-branding', '/settings-notify', '/high-risk-filter']))
    }
  }, { role, menuPaths: cachedGrants ?? menuPaths, allPaths })
  await page.goto(url)
  await expect(page.locator('.page-crumb')).toBeVisible()
}

test.describe('扫描中心新建菜单', () => {
  test.beforeEach(async ({ page }) => {
    for (const path of ['organization/list', 'task/template/list', 'user/scanConfig/get']) {
      await page.route('**/api/v1/' + path, route => route.fulfill({ json: { code: 0, total: 0, list: [] } }))
    }
  })

  async function allowLists(page) {
    for (const path of ['task/list', 'task/cron/list']) {
      await page.route('**/api/v1/' + path, route => route.fulfill({ json: { code: 0, total: 0, list: [], availableTags: [] } }))
    }
  }

  test('记录页保留原筛选，切换至计划时不继承任务参数', async ({ page }) => {
    await allowLists(page)
    const filters = '?status=CREATED&pageSize=50'
    await openConsole(page, '/task' + filters, 'viewer', scanCenterEntries)
    const create = page.getByRole('button', { name: '新建任务', exact: true })
    const back = { name: zhCN.common.back, exact: true }
    await create.click()
    await expect(page).toHaveURL('/task/create' + filters)
    await page.locator('.task-create-page').getByRole('button', back).click()
    await expect(page).toHaveURL('/task' + filters)
    await create.click()
    await page.locator('.creation-nav a').click()
    await expect(page).toHaveURL('/cron-task/create')
    await page.locator('.cron-task-create-page').getByRole('button', back).click()
    await expect(page).toHaveURL('/cron-task')
    await page.getByRole('button', { name: '新建计划', exact: true }).click()
    await expect(page).toHaveURL('/cron-task/create')
  })

  test('只有列表权限时，直达、菜单、列表操作和搜索均不提供新建入口', async ({ page }) => {
    await allowLists(page)
    await openConsole(page, '/task/create', 'viewer', ['/task', '/cron-task'])
    await expect(page).toHaveURL('/task')
    await expect(page.locator('.task-page .last-read')).toBeVisible()
    await expect(page.locator('#navigation .menu-create')).toHaveCount(0)
    await expect(page.getByText('新建任务', { exact: true })).toHaveCount(0)
    await page.locator('#navigation').getByText('定时计划', { exact: true }).click()
    await expect(page.locator('.cron-task-page .last-read')).toBeVisible()
    await expect(page.getByText('新建计划', { exact: true })).toHaveCount(0)
    await page.locator('.search-launch').click()
    const dialog = page.locator('.menu-search-dialog')
    await dialog.getByRole('textbox').fill('新建')
    await expect(dialog.locator('.search-results button')).toHaveCount(0)
  })

  test('侧栏、搜索和页内切换使用同一路由，保留未保存确认', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await allowLists(page)
    await openConsole(page, '/profile', 'viewer', scanCenterEntries)
    const menu = page.locator('#navigation')
    const current = menu.locator('.el-menu-item.is-active')
    await expect(menu.locator('.menu-pair .el-menu-item')).toHaveText(['任务记录', '定时计划'])
    await expect(menu.locator('.menu-create')).toHaveText(['新建', '新建'])
    await expect(menu.getByRole('menuitem', { name: '扫描模板', exact: true })).toHaveCount(1)
    await menu.getByRole('menuitem', { name: '新建任务', exact: true }).click()
    await expect(current).toHaveText('任务记录')
    await expect(page.locator('span.parent-crumb')).toHaveText(['扫描中心', '任务记录'])
    await expect(page.locator('.page-crumb')).toHaveText('新建任务')
    const nav = page.getByRole('navigation', { name: '新建方式' })
    await expect(nav.locator('[aria-current]')).toHaveText('单次任务')
    const name = page.locator('.record-identity input').first()
    await name.fill('保留草稿')
    await nav.getByRole('link', { name: '定时计划' }).click()
    await page.getByRole('button', { name: zhCN.common.keepEditing, exact: true }).click()
    await expect(name).toHaveValue('保留草稿')
    await expect(current).toHaveText('任务记录')
    await nav.getByRole('link', { name: '定时计划' }).click()
    await page.getByRole('button', { name: zhCN.common.discardChanges, exact: true }).click()
    await expect(page).toHaveURL('/cron-task/create')
    await expect(current).toHaveText('定时计划')
    await expect(page.locator('span.parent-crumb')).toHaveText(['扫描中心', '定时计划'])
    await expect(page.locator('.page-crumb')).toHaveText('新建计划')
    await expect(nav.locator('[aria-current]')).toHaveText('定时计划')
    await expect(name).toHaveValue('')
    await page.locator('.search-launch').click()
    const dialog = page.locator('.menu-search-dialog')
    await dialog.getByRole('textbox').fill('新建任务')
    await expect(dialog.locator('.search-results button')).toHaveCount(1)
    await dialog.getByRole('textbox').press('Enter')
    await expect(page).toHaveURL('/task/create')
    await expect(current).toHaveText('任务记录')
    await page.setViewportSize({ width: 375, height: 812 })
    await expect(nav).toBeInViewport({ ratio: 1 })
    await nav.getByRole('link').click()
    await expect(page).toHaveURL('/cron-task/create')
    await expect(nav).toBeInViewport({ ratio: 1 })
    await expect(page.locator('.record-identity input').first()).toBeVisible()
    await expectDocumentWidth(page, 375)
  })

  test('按键可分别激活任务记录和行尾新建，列表筛选仅随当前任务传递', async ({ page }) => {
    await allowLists(page)
    const filter = '?status=CREATED&pageSize=50'
    await openConsole(page, '/task' + filter, 'viewer', scanCenterEntries)
    const menu = page.locator('#navigation')
    const list = menu.getByRole('menuitem', { name: '任务记录', exact: true })
    await list.focus()
    await page.keyboard.press('Tab')
    await expect(menu.getByRole('menuitem', { name: '新建任务' })).toBeFocused()
    await page.keyboard.press('Enter')
    await expect(page).toHaveURL('/task/create' + filter)
    await page.locator('.task-create-page').getByRole('button', { name: zhCN.common.back, exact: true }).click()
    await expect(page).toHaveURL('/task' + filter)
    await menu.getByRole('menuitem', { name: '新建计划' }).press('Space')
    await expect(page).toHaveURL('/cron-task/create')
    await expect(menu.locator('.menu-create[aria-current]')).toHaveAttribute('aria-label', '新建计划')
    await list.press('Enter')
    await expect(page).toHaveURL('/task')
    await expect(menu.locator('.menu-create[aria-current]')).toHaveCount(0)
  })

  test('抽屉行尾新建不经过列表，点击后恢复工作区，混合权限不显示无权操作', async ({ page }) => {
    await allowLists(page) // 有查看权限时，表单会读取任务列表中的常用标签。
    await page.setViewportSize({ width: 360, height: 780 })
    await openConsole(page, '/profile', 'viewer', ['/task', '/task/create', '/cron-task'])
    const toggle = page.locator('button[aria-controls="navigation"]')
    await toggle.click()
    const action = page.locator('#navigation .menu-create')
    await expect(action).toHaveCount(1)
    await expect(action).toHaveAccessibleName('新建任务')
    await expect(action).toBeInViewport({ ratio: 1 })
    const bounds = await action.boundingBox()
    expect(Math.min(bounds.height, bounds.width)).toBeGreaterThanOrEqual(44)
    await action.click()
    await expect(page).toHaveURL('/task/create')
    await expect(page.locator('.record-identity input').first()).toBeVisible()
    await expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await expect(page.locator('.workspace')).toHaveJSProperty('inert', false)
    await expect(page.locator('.creation-nav')).toHaveCount(0)
    expect(await page.evaluate(() => JSON.parse(localStorage.getItem('cscan:tabs:sample')))).toEqual(['/profile', '/task/create'])
  })

  for (const mode of ['rail', 'top']) {
    test(mode + ' 导航通过同一弹出菜单访问列表和新建，切换后高亮正确', async ({ page }) => {
      await page.addInitScript(value => localStorage.setItem('cscan:appearance', JSON.stringify({ navMode: value })), mode)
      await allowLists(page)
      await openConsole(page, '/profile', 'viewer', scanCenterEntries)
      const parent = page.locator('#navigation .el-sub-menu[aria-label="定时计划"]')
      const openPlanMenu = async () => {
        await parent.locator('.el-sub-menu__title').hover()
        return page.locator('.el-menu--popup:visible')
      }
      const popup = await openPlanMenu()
      await popup.getByText('新建计划', { exact: true }).click()
      await expect(page).toHaveURL('/cron-task/create')
      await expect(parent).toHaveClass(/is-active/)
      await openPlanMenu()
      await expect(popup.locator('.el-menu-item.is-active')).toHaveText('新建计划')
      await popup.getByText('定时计划', { exact: true }).click()
      await expect(page).toHaveURL('/cron-task')
      await expect(page.locator('.cron-task-page .last-read')).toBeVisible()
    })
  }

  test('英文窄侧栏保留行内新建、可搜索的收藏和独立页签', async ({ page }) => {
    await allowLists(page)
    await page.addInitScript(() => {
      localStorage.setItem('locale', 'en-US')
      localStorage.setItem('cscan:appearance', JSON.stringify({ favorite: true, rememberTabs: true }))
      localStorage.setItem('cscan:sidebar-width:sample', '180')
    })
    await openConsole(page, '/task/create?page=3', 'viewer', scanCenterEntries)
    const pair = page.locator('#navigation .menu-pair.selected')
    await expect(pair.locator('.el-menu-item')).toHaveText('Task records')
    await expect(pair.locator('.menu-create')).toHaveAccessibleName('New Task')
    expect(await pair.evaluate(row => row.scrollWidth <= row.clientWidth)).toBe(true)
    const schedule = page.locator('#navigation .menu-pair').last().locator('.el-menu-item span')
    expect(await schedule.evaluate(el => el.clientHeight < 36 && el.scrollWidth <= el.clientWidth)).toBe(true)
    await page.locator('button.favorite').click()
    await expect(page.locator('button.favorite')).toHaveAttribute('aria-pressed', 'true')
    expect(await page.evaluate(() => JSON.parse(localStorage.getItem('cscan:tabs:sample')))).toEqual(['/task/create'])
    await page.keyboard.press('Control+k')
    const dialog = page.locator('.menu-search-dialog')
    await dialog.getByRole('textbox').fill('New Task')
    await expect(dialog.locator('.search-results button')).toHaveCount(1)
    await expect(dialog.locator('.saved-star')).toBeVisible()
  })

  for (const [path, title, other] of [
    ['/task/create', '新建任务', '新建计划'],
    ['/cron-task/create', '新建计划', '新建任务']
  ]) {
    test(title + '旧书签先核对权限，撤权时不加载表单', async ({ page }) => {
      await allowLists(page)
      const list = path.replace('/create', '')
      const formRequests = []
      page.on('request', request => {
        const url = new URL(request.url())
        if (['/api/v1/task/template/list', '/api/v1/user/scanConfig/get'].includes(url.pathname)) {
          formRequests.push(url.pathname)
        }
      })
      await openConsole(page, path, 'viewer', [list], [path])
      await expect(page).toHaveURL(list)
      await expect(page.locator('.last-read')).toBeVisible()
      expect(formRequests).toEqual([])
    })

    test(title + '首次直达以新授权为准，旧缓存不会阻止打开表单', async ({ page }) => {
      await openConsole(page, path, 'viewer', [path], [])
      await expect(page).toHaveURL(path)
      await expect(page.locator('.record-identity input').first()).toBeVisible()
      await expect(page.locator('#navigation .is-active')).toHaveText(title)
    })

    test('仅授权' + title + '时隐藏另一入口，返回个人中心', async ({ page }) => {
      await openConsole(page, path + '?page=3', 'viewer', [path])
      await expect(page.locator('#navigation .is-active')).toHaveText(title)
      await expect(page.locator('#navigation').getByText(other, { exact: true })).toHaveCount(0)
      await expect(page.locator('.creation-nav')).toHaveCount(0)
      await expect(page.locator('.record-identity input').first()).toBeVisible()
      await page.getByRole('button', { name: zhCN.common.back, exact: true }).click()
      await expect(page).toHaveURL('/profile')
    })
  }
})

test('AI辅助编写POC子抽屉单独确认，取消关闭不影响父表单', async ({ page }) => {
  await page.setViewportSize({ width: 1366, height: 768 })
  await page.route('**/api/v1/ai/config/get', route => route.fulfill({ json: { code: 0, data: {} } }))
  await page.route('**/api/v1/poc/custom/categories', route => route.fulfill({ json: { code: 0, categories: [] } }))
  await page.route('**/api/v1/poc/custom/list', route => route.fulfill({ json: { code: 0, list: [], total: 0 } }))
  await openConsole(page, '/poc?tab=customPoc')
  await page.getByRole('button', { name: zhCN.poc.addPoc, exact: true }).click()
  const editor = page.getByRole('dialog', { name: zhCN.poc.addPocTitle, exact: true })
  const parentDraft = editor.locator('textarea').last()
  await parentDraft.fill('父表单草稿')
  await editor.getByRole('button', { name: zhCN.poc.aiAssist, exact: true }).click()
  const child = page.getByRole('dialog', { name: zhCN.poc.aiAssistTitle, exact: true })
  const draft = child.locator('textarea').first()
  await draft.fill('界面测试')
  await expect(page.locator('.app-drawer:visible')).toHaveCount(2)
  await page.mouse.click(520, 220)
  const prompt = page.locator('.drawer-close-confirm')
  await expect(prompt).toHaveCount(1)
  await expect(prompt.getByRole('button', { name: zhCN.drawer.keepEditing })).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(prompt).toBeHidden()
  await expect(draft).toHaveValue('界面测试')
  await expect(draft).toBeFocused()
  await page.mouse.click(520, 220)
  await prompt.getByRole('button', { name: zhCN.drawer.closeAction }).click()
  await expect(child).toBeHidden()
  await expect(editor).toBeVisible()
  await expect(parentDraft).toHaveValue('父表单草稿')
  await editor.getByRole('button', { name: zhCN.poc.cancel, exact: true }).click()
  await expect(editor).toBeHidden()
})

for (const [response, summary, detail] of [
  [{ code: 0, imported: 0, failed: 2, errors: ['private-fixture'] }, '导入失败，成功 0 条，失败 2 条', '接口未说明 2 条记录的失败原因'],
  [{ code: 206, imported: 1, failed: 1, errors: ['第2条：写入失败'] }, '部分导入，成功 1 条，失败 1 条', '第 2 个文件，写入失败'],
  [{ code: 0, imported: 2, failed: 1 }, '导入失败，成功 0 条，失败 0 条', '待确认 2 条'],
  [{ code: 0, imported: 2, failed: 0 }, '导入成功，成功 2 条，失败 0 条', '']
]) {
  test(`自定义文档批量回执 ${summary}`, async ({ page }) => {
    await page.route('**/api/v1/ai/config/get', route => route.fulfill({ json: { code: 0, data: {} } }))
    await page.route('**/api/v1/poc/custom/categories', route => route.fulfill({ json: { code: 0 } }))
    await page.route('**/api/v1/poc/custom/list', route => route.fulfill({ json: { code: 0, list: [], total: 0 } }))
    let attempts = 0
    await page.route('**/api/v1/poc/custom/batchImport', route => {
      attempts++
      expect(route.request().postDataJSON().pocs.map(row => row.name)).toEqual(['one', 'two'])
      return route.fulfill({ json: response })
    })
    await openConsole(page, '/poc?tab=customPoc')
    await page.getByRole('button', { name: '导入POC', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: '导入POC' })
    const zip = new JSZip()
    zip.file('one.yaml', 'id: one')
    zip.file('two.yaml', 'id: two')
    await dialog.locator('input[type="file"]').setInputFiles({
      name: 'fixture.zip', mimeType: 'application/zip', buffer: await zip.generateAsync({ type: 'nodebuffer' })
    })
    await dialog.getByRole('button', { name: '开始导入' }).click()
    await expect(dialog.getByRole('status')).toContainText(summary)
    if (detail) await expect(dialog.getByRole('status')).toContainText(detail)
    await expect(dialog).not.toContainText('private-fixture')
    await expect(page.locator('.el-message--success')).toHaveCount(0)
    expect(attempts).toBe(1)
  })
}

for (const [reply, summary] of [
  [{ code: 206, imported: 1, skipped: 2 }, '部分导入，新增 1 条，跳过 2 条'],
  [{ code: 500, imported: 0, skipped: 2 }, '导入失败，新增 0 条，跳过 2 条'],
  [{ code: 0, imported: 1 }, '无法确认导入结果'],
  [{ code: 0, data: { code: 500 } }, '无法确认导入结果'],
  [{ code: 0, imported: 0, skipped: 201 }, '全部跳过，共 201 条'],
  [{ code: 0, imported: 2, skipped: 0 }, '导入成功，新增 2 条，跳过 0 条']
]) {
  test(`自定义文件回执 ${summary} ${JSON.stringify(reply)}`, async ({ page }) => {
    await page.route('**/api/v1/fingerprint/categories', route => route.fulfill({ json: { code: 0, categories: [] } }))
    await page.route('**/api/v1/fingerprint/list', route => route.fulfill({ json: { code: 0, total: 0, list: [] } }))
    await page.route('**/api/v1/fingerprint/import', route => route.fulfill({ json: { ...reply, msg: 'private-error' } }))
    await openConsole(page, '/fingerprint?tab=custom')
    await page.getByRole('button', { name: '导入指纹', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: '导入自定义指纹' })
    await dialog.locator('input[type="file"]').setInputFiles({
      name: 'sample.yml', mimeType: 'text/yaml', buffer: Buffer.from('synthetic')
    })
    await dialog.getByRole('button', { name: '导入 (1)' }).click()
    const issues = reply.code !== 0 || reply.skipped == null
    const result = issues ? dialog.locator('.import-feedback') : page.locator('.feedback-toast')
    await expect(page.locator('.el-message-box')).toHaveCount(0)
    await expect(result).toContainText(summary)
    await expect(result).not.toContainText('private-error')
    await expect(result).not.toContainText('导入完成')
    if (issues) {
      await expect(result).toContainText('第 1 个文件')
      await expect(result).toHaveAttribute('role', 'alert')
      await expect(dialog.getByText('sample.yml')).toBeVisible()
    } else {
      await expect(dialog).not.toBeVisible()
    }
  })
}

for (const scenario of ['完整文件', '第二页失败', '混入内置记录', '跨页重复']) {
  test(`自定义记录分页导出 ${scenario}`, async ({ page }, testInfo) => {
    const all = Array.from({ length: 201 }, (_, i) => ({
      id: String(i + 1), name: '样例 "' + i + '" \\ 备注', rule: "标签 '甲' # " + i + '\n第二行',
      isBuiltin: false, enabled: false
    }))
    const requests = []
    const downloads = []
    page.on('download', item => downloads.push(item))
    await page.route('**/api/v1/fingerprint/categories', route => route.fulfill({ json: { code: 0, categories: [] } }))
    await page.route('**/api/v1/fingerprint/list', route => {
      const body = route.request().postDataJSON()
      const size = Math.min(body.pageSize, 100)
      const list = all.slice((body.page - 1) * size, body.page * size)
      if (size === 100) requests.push(body)
      if (body.page === 2) {
        if (scenario === '第二页失败') return route.fulfill({ json: { code: 500, msg: 'private-fixture' } })
        if (scenario === '混入内置记录') list[0] = { ...list[0], isBuiltin: true }
        if (scenario === '跨页重复') list[0] = all[0]
      }
      return route.fulfill({ json: { code: 0, total: all.length, list } })
    })
    await openConsole(page, '/fingerprint?tab=custom')
    await expect(page.getByText('共 201 条规则', { exact: true })).toBeVisible()
    const button = page.getByRole('button', { name: '导出指纹', exact: true })
    if (scenario === '完整文件') {
      const [download] = await Promise.all([page.waitForEvent('download'), button.click()])
      expect(requests.map(r => r.page)).toEqual([1, 2, 3])
      expect(requests.every(r => r.isBuiltin === false && r.pageSize === 100)).toBe(true)
      const path = testInfo.outputPath('synthetic.yml')
      await download.saveAs(path)
      const content = await readFile(path, 'utf8')
      expect(readYaml(content)).toEqual(all.map(({ name, rule }) => ({ name, rule })))
      await expect(page.locator('.el-message--success')).toContainText('201')
    } else {
      await button.click()
      await expect(page.locator('.el-message--error')).toContainText('导出失败')
      await expect(page.locator('body')).not.toContainText('private-fixture')
      await expect(page.locator('.el-message--success')).toHaveCount(0)
      expect(downloads).toHaveLength(0)
    }
  })
}

for (const [reply, summary, detail] of [
  [{ code: 206, imported: 1, skipped: 0, errors: ['第 2 项为内置、重名或已变更的模板'] }, '部分导入，成功 1 个，跳过 0 个，失败 1 个', '第 2 项'],
  [{ code: 500, imported: 0, skipped: 1, errors: ['第 1 项读取或写入失败'] }, '导入失败，成功 0 个，跳过 1 个，失败 1 个', '第 1 项'],
  [{ code: 0, imported: 0, skipped: 2, errors: [] }, '已跳过全部 2 个模板', ''],
  [{ code: 0, imported: 2, skipped: 0, errors: ['private-fixture'] }, '无法确认模板导入结果', ''],
  [{ code: 0, imported: 2, skipped: 0, errors: [] }, '导入完成：成功 2 个，跳过 0 个', '']
]) {
  test(`配置模板导入回执 ${summary}`, async ({ page }) => {
    await page.route('**/api/v1/task/template/list', route => route.fulfill({ json: { code: 0, total: 0, list: [] } }))
    let attempts = 0
    await page.route('**/api/v1/task/template/import', route => {
      attempts++
      return route.fulfill({ json: { ...reply, msg: 'private-fixture' } })
    })
    await openConsole(page, '/task/template')
    await page.getByRole('button', { name: '导入', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: '导入模板' })
    const input = JSON.stringify([{ name: 'one', config: '{}' }, { name: 'two', config: '{}' }])
    await dialog.locator('textarea').fill(input)
    await dialog.getByRole('button', { name: '导入', exact: true }).click()
    if (!reply.errors.length && reply.imported > 0) {
      await expect(page.locator('.el-message--success')).toContainText(summary)
      await expect(dialog).not.toBeVisible()
    } else {
      const status = dialog.getByRole('status')
      await expect(status).toContainText(summary)
      if (detail) await expect(status).toContainText(detail)
      await expect(dialog.locator('textarea')).toHaveValue(input)
      await expect(page.locator('.el-message--success')).toHaveCount(0)
    }
    await expect(page.locator('body')).not.toContainText('private-fixture')
    expect(attempts).toBe(1)
  })
}

for (const section of ['dirscan', 'subdomain']) {
  test(`管理列表仅允许删除明确标为自定义的记录 ${section}`, async ({ page }) => {
    const list = [
      { id: 'a', name: 'Protected', isBuiltin: true },
      { id: 'b', name: 'Unknown' },
      { id: 'c', name: 'Custom', isBuiltin: false }
    ]
    await page.route('**/api/v1/ai/config/get', route => route.fulfill({ json: { code: 0, data: {} } }))
    await page.route(`**/api/v1/${section}/dict/list`, route =>
      route.fulfill({ json: { code: 0, list, total: list.length } }))
    await openConsole(page, `/poc?tab=${section}Dict`)
    const remove = name => page.getByRole('row').filter({ hasText: name })
      .getByRole('button', { name: zhCN.poc.delete, exact: true })
    await expect(remove('Protected')).toBeDisabled()
    await expect(remove('Unknown')).toBeDisabled()
    await expect(remove('Custom')).toBeEnabled()
  })
}

for (const [reply, expected] of [
  [{ code: 503, msg: 'private-fixture' }, '校验工具不可用'],
  [{ code: 504, msg: 'private-fixture' }, '校验超时'],
  [{ code: 499, msg: 'private-fixture' }, '校验已取消'],
  [{ code: 400, msg: '内容必须是单个 YAML 对象' }, '内容必须是单个 YAML 对象'],
  [{ code: 0, valid: false, error: 'private-fixture' }, '无法确认校验结果']
]) {
  test(`模板校验失败时保留草稿且不回显原始错误 ${expected}`, async ({ page }) => {
    const row = { id: 'fixture', templateId: 'local', name: 'Local', content: 'label: local', tags: [], enabled: false, severity: 'info' }
    await page.route('**/api/v1/ai/config/get', route => route.fulfill({ json: { code: 0, data: {} } }))
    await page.route('**/api/v1/poc/custom/categories', route => route.fulfill({ json: { code: 0, categories: [] } }))
    await page.route('**/api/v1/poc/custom/list', route => route.fulfill({ json: { code: 0, list: [row], total: 1 } }))
    await page.route('**/api/v1/poc/custom/validateSyntax', route => route.fulfill({ json: reply }))
    await page.route('**/api/v1/poc/custom/save', route => route.fulfill({ json: reply.code ? reply : { code: 500, msg: '无法确认校验结果' } }))
    await openConsole(page, '/poc?tab=customPoc')
    await page.getByRole('button', { name: '编辑', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: '编辑POC' })
    for (const action of ['验证语法', '保存']) {
      await dialog.getByRole('button', { name: action, exact: true }).click()
      const error = page.locator('.el-message--error')
      await expect(error).toHaveText(expected)
      await expect(dialog.locator('.yaml-editor-wrapper textarea')).toHaveValue(row.content)
      await expect(page.locator('.el-message--success')).toHaveCount(0)
      await error.getByRole('button', { name: '关闭提示' }).click()
      await expect(error).toHaveCount(0)
    }
  })
}

for (const [code, successCount, errorCount, summary] of [
  [400, 0, 2, '导入失败'],
  [206, 1, 1, '部分导入'],
  [0, 2, 0, '导入成功']
]) {
  test(`同步模板只更新同编号记录并显示真实计数 ${summary}`, async ({ page }) => {
    const writes = []
    await page.route('**/api/v1/ai/config/get', route => route.fulfill({ json: { code: 0, data: {} } }))
    await page.route('**/api/v1/poc/nuclei/categories', route => route.fulfill({ json: { code: 0, categories: [] } }))
    await page.route('**/api/v1/poc/nuclei/templates', route => route.fulfill({ json: { code: 0, list: [], total: 0 } }))
    await page.route('**/api/v1/poc/nuclei/sync', route => {
      writes.push(route.request().postDataJSON())
      return route.fulfill({ json: { code, successCount, errorCount, invalidCount: errorCount, writeErrorCount: 0 } })
    })
    await openConsole(page, '/poc?tab=nucleiTemplates')
    await page.getByRole('button', { name: '同步模板', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: '同步 Nuclei 模板库' })
    const zip = new JSZip()
    zip.file('fixture-a.yaml', 'one')
    zip.file('fixture-b.yaml', 'two')
    await dialog.locator('input[type="file"]').setInputFiles({
      name: 'fixture.zip', mimeType: 'application/zip', buffer: await zip.generateAsync({ type: 'nodebuffer' })
    })
    const start = dialog.getByRole('button', { name: '开始导入' })
    await expect(start).toBeDisabled()
    const consent = '我已确认更新同编号模板，保留其他模板和启停状态。'
    await dialog.getByText(consent, { exact: true }).click()
    await expect(dialog.getByRole('checkbox', { name: consent })).toBeChecked()
    await expect(start).toBeEnabled()
    expect(writes).toHaveLength(0)
    await start.click()
    await expect(dialog.getByRole('status')).toContainText(`${summary}，成功 ${successCount} 条，失败 ${errorCount} 条`)
    expect(writes).toHaveLength(1)
    expect(writes[0].force).toBe(false)
    expect(writes[0].templates).toHaveLength(2)
    if (errorCount > 0) {
      await expect(dialog).toContainText(`格式无效 ${errorCount} 条`)
      await expect(dialog.getByRole('button', { name: '重试' })).toBeVisible()
      await expect(page.locator('.el-message--success')).toHaveCount(0)
    } else {
      await dialog.getByRole('button', { name: '完成' }).click()
      await expect(dialog).toBeHidden()
    }
  })
}

test('同步模板只更新已确认的内容，空包和损坏包不会向后台写入', async ({ page }) => {
  const writes = []
  await page.route('**/api/v1/ai/config/get', route => route.fulfill({ json: { code: 0, data: {} } }))
  await page.route('**/api/v1/poc/nuclei/categories', route => route.fulfill({ json: { code: 0, categories: [] } }))
  await page.route('**/api/v1/poc/nuclei/templates', route => route.fulfill({ json: { code: 0, list: [], total: 0 } }))
  await page.route('**/api/v1/poc/nuclei/sync', route => {
    writes.push(route.request().postDataJSON())
    return route.fulfill({ json: { code: 500 } })
  })
  await openConsole(page, '/poc?tab=nucleiTemplates')
  await page.getByRole('button', { name: '同步模板', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '同步 Nuclei 模板库' })
  for (const [buffer, message] of [
    [await new JSZip().generateAsync({ type: 'nodebuffer' }), 'ZIP包中未找到模板文件'],
    [Buffer.from('invalid'), '解析ZIP文件失败']
  ]) {
    await dialog.locator('input[type="file"]').setInputFiles({ name: 'fixture.zip', mimeType: 'application/zip', buffer })
    const start = dialog.getByRole('button', { name: '开始导入' })
    await expect(start).toBeDisabled()
    await dialog.getByText('我已确认更新同编号模板，保留其他模板和启停状态。').click()
    await start.click()
    await expect(dialog.getByRole('alert')).toHaveText(message)
    await dialog.getByRole('button', { name: '重试' }).click()
    await expect(start).toBeDisabled()
    expect(writes).toHaveLength(0)
  }
})

for (const [status, imported, failed, remaining, reason, title] of [
  ['partial', 100, 0, 150, '第 2 页未能完整导入，第三方请求超时', '资产导入部分完成'],
  ['failed', 0, 0, 250, '第 1 页未能完整导入，配额不足', '资产导入失败'],
  ['partial', 249, 1, 1, '1 条资产或关联记录保存失败，请重试', '资产导入部分完成'],
  ['completed', 249, 0, 0, '', '资产导入已完成']
]) {
  test(`在线导入回执 ${status} 剩余 ${remaining}`, async ({ page }) => {
    let submitted
    let polls = 0
    const receipt = {
      code: 0, taskId: 'import-task', status, imported, failed, remaining, errorMsg: reason, total: 250,
      repaired: status === 'completed' ? 1 : 0, skipped: 0, estimated: status === 'failed',
      platform: 'fofa', importType: 'all', totalFetched: imported + failed, totalPages: imported ? 1 : 0
    }
    await page.route('**/api/v1/onlineapi/search', route => route.fulfill({ json: { code: 0, total: 250, list: [] } }))
    await page.route('**/api/v1/onlineapi/importAll', route => {
      submitted = route.request().postDataJSON()
      return route.fulfill({ json: { code: 0, taskId: receipt.taskId } })
    })
    await page.route('**/api/v1/onlineapi/import/progress', route => {
      polls++
      return route.fulfill({ json: receipt })
    })
    await page.route('**/api/v1/onlineapi/import/result', route => route.fulfill({ json: receipt }))
    await openConsole(page, '/space-engine/online-search')
    await page.locator('.query-input input').fill('fixture')
    await page.locator('.query-input input').press('Enter')
    await page.getByRole('button', { name: '导入全部', exact: true }).click()
    await page.locator('.el-message-box__btns .el-button--primary').click()
    const bar = page.locator('.persistent-task-bar')
    await expect(bar).toContainText(title)
    expect(submitted.expectedTotal).toBe(250)
    await bar.getByRole('button', { name: '查看结果' }).click()
    const dialog = page.getByRole('dialog', { name: '导入结果' })
    await expect(dialog).toBeVisible()
    if (reason) {
      const gap = (status === 'failed' ? '预计' : '') + `未完成 ${remaining} 条`
      await expect(bar).toContainText(gap)
      await expect(bar).toContainText(reason)
      await expect(dialog).toContainText(reason)
      await expect(dialog).toContainText(gap)
      await expect(dialog).not.toContainText('已完成')
    } else {
      await expect(dialog).toContainText('补齐 1 条')
    }
    expect(polls).toBe(1)
  })
}

test('在线导入回执的失败行不能被 completed 遮盖，刷新后也要保留原因', async ({ page }) => {
  const receipt = {
    code: 0, taskId: 'import-task', status: 'completed', total: 250, completed: 250, imported: 249,
    failed: 1, remaining: 1, repaired: 0, skipped: 0, errorMsg: 'private-response', platform: 'fofa', importType: 'all'
  }
  await page.route('**/api/v1/onlineapi/search', route => route.fulfill({ json: { code: 0, total: 250, list: [] } }))
  await page.route('**/api/v1/onlineapi/importAll', route => route.fulfill({ json: { code: 0, taskId: receipt.taskId } }))
  await page.route('**/api/v1/onlineapi/import/progress', route => route.fulfill({ json: receipt }))
  await page.route('**/api/v1/onlineapi/import/result', route => route.fulfill({ json: receipt }))
  await openConsole(page, '/space-engine/online-search')
  const input = page.locator('.query-input input')
  await input.fill('fixture')
  await input.press('Enter')
  await page.getByRole('button', { name: '导入全部', exact: true }).click()
  await page.locator('.el-message-box__btns .el-button--primary').click()
  const bar = page.locator('.persistent-task-bar')
  await expect(bar).toContainText('资产导入部分完成')
  await expect(bar).toContainText('未完成 1 条')
  await expect(bar).not.toContainText('private-response')
  await page.reload()
  await expect(bar).toContainText('导入回执不一致')
  await bar.getByRole('button', { name: '查看结果' }).click()
  const dialog = page.getByRole('dialog', { name: '导入结果' })
  await expect(dialog).toContainText('资产导入部分完成')
  await expect(dialog).toContainText('未完成 1 条')
  await expect(dialog).not.toContainText('已完成')
  await expect(dialog).not.toContainText('private-response')
})

test('在线导入回执暂时不可读会提示重试，过期后保留未确认状态', async ({ page }) => {
  let polls = 0
  await page.route('**/api/v1/onlineapi/search', route => route.fulfill({ json: { code: 0, total: 1, list: [{ host: 'fixture.invalid' }] } }))
  await page.route('**/api/v1/onlineapi/import', route => route.fulfill({ json: { code: 0, taskId: 'import-task' } }))
  await page.route('**/api/v1/onlineapi/import/progress', route => route.fulfill({ json: { code: ++polls === 1 ? 500 : 404 } }))
  await openConsole(page, '/space-engine/online-search')
  await page.locator('.query-input input').fill('fixture')
  await page.locator('.query-input input').press('Enter')
  await page.getByRole('button', { name: '导入当前页', exact: true }).click()
  await page.locator('.el-message-box__btns .el-button--primary').click()
  const bar = page.locator('.persistent-task-bar')
  await expect(bar).toContainText('正在重试')
  await expect(bar).toContainText('导入回执已过期')
  await expect(bar).toContainText('无法确认导入状态')
  await expect(bar).not.toContainText('已完成')
  expect(polls).toBe(2)
})

test('主题读取挂起时仍能打开个人中心，资料服务恢复后原地重试', async ({ page }) => {
  const theme = Promise.withResolvers()
  let restored = false
  await page.route('**/api/v1/theme/config/get', async route => {
    await theme.promise
    await route.fulfill({ json: { code: 0, config: { theme: 'light' } } })
  })
  await page.route('**/api/v1/user/profile/get', route => restored
    ? route.fulfill({ json: { code: 0, username: 'Taylor', status: 'enable' } })
    : route.fulfill({ status: 503, json: { code: 503, msg: 'internal diagnostics' } }))
  try {
    const pendingTheme = page.waitForRequest('**/api/v1/theme/config/get')
    await openConsole(page, '/profile?tab=info')
    await pendingTheme
    const profile = page.locator('.profile-page')
    await expect(profile.locator('.read-failure')).toContainText('读取失败')
    await expect(page.getByText('internal diagnostics')).toHaveCount(0)
    await expect(profile.locator('.profile-form .el-input__inner').first()).toBeDisabled()
    restored = true
    await profile.getByRole('button', { name: '重新加载' }).click()
    await expect(profile.locator('.read-failure')).toHaveCount(0)
    await expect(profile.locator('.profile-form .el-input__inner').first()).toHaveValue('Taylor')
  } finally {
    theme.resolve()
  }
})

async function openAppearance(page, name = '应用配置') {
  const trigger = page.locator('.app-settings-btn')
  await expect(trigger).toHaveAccessibleName(name)
  await trigger.click()
  const panel = page.getByRole('dialog', { name, exact: true })
  await expect(panel).toBeVisible()
  return panel
}

async function mockConfigClipboard(page) {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'clipboard', { value: {
      writeText: async text => { window.copiedConfig = text }
    } })
  })
}

test('资料失败保留输入，重试成功替换错误并跨页面保留提示', async ({ page }) => {
  let email = 'before@example.test'
  let attempts = 0
  await page.route('**/api/v1/user/profile/get', route =>
    route.fulfill({ json: { code: 0, username: 'Taylor', status: 'enable', email } }))
  await page.route('**/api/v1/user/profile/update', route => {
    if (++attempts === 1) return route.fulfill({ status: 503, json: { code: 503, msg: 'private-fixture' } })
    email = route.request().postDataJSON().email
    return route.fulfill({ json: { code: 0 } })
  })
  await openConsole(page, '/profile?tab=info')
  const form = page.locator('.profile-form')
  const input = form.getByRole('textbox', { name: '邮箱' })
  const toast = page.locator('.feedback-toast')
  await expect(input).toHaveValue(email)
  await input.fill('after@example.test')
  await form.getByRole('button', { name: '保存', exact: true }).click()
  await expect(toast).toHaveCount(1)
  await expect(toast.getByRole('alert')).toHaveText(zhCN.error.serviceUnavailable)
  await expect(input).toHaveValue('after@example.test')
  await form.getByRole('button', { name: zhCN.feedback.saveAgain }).click()
  await expect(toast).toHaveText(zhCN.feedback.profile)
  await expect(toast.getByRole('alert')).toHaveCount(0)
  await page.keyboard.press('Control+k')
  const query = page.getByRole('dialog', { name: '搜索并跳转到页面' }).getByRole('textbox')
  await query.fill('/settings-branding')
  await query.press('Enter')
  await expect(page.locator('.branding-config-page')).toBeVisible()
  await expect(toast).toHaveText(zhCN.feedback.profile)
  await expect(page.locator('.feedback-live[aria-live=polite]')).toHaveText(zhCN.feedback.profile)
  await expect(toast).toHaveCount(0)
  expect(attempts).toBe(2)
})

test('个人令牌启停失败后重试，只有对应行短暂标记成功，错误不残留', async ({ page }) => {
  const changes = []
  const list = ['Alpha', 'Delta'].map((name, index) => ({
    name, id: String(index + 1).repeat(24), status: 'enable', scopes: ['asset:read'], expiresAt: 0
  }))
  await page.route('**/api/v1/user/token/list', route => route.fulfill({ json: { code: 0, list } }))
  await page.route('**/api/v1/user/token/setStatus', route => {
    changes.push(route.request().postDataJSON())
    return changes.length === 1
      ? route.fulfill({ status: 503, json: { code: 503, msg: 'private-fixture' } })
      : route.fulfill({ json: { code: 0 } })
  })
  await openConsole(page, '/profile')
  await page.getByRole('tab', { name: zhCN.profile.tabToken }).click()
  const rows = page.locator('.token-table tbody tr')
  const row = rows.filter({ hasText: 'Alpha' })
  const button = row.getByRole('switch')
  const mark = row.locator('.action-mark svg')
  await expect(button).toBeChecked()
  await row.locator('.el-switch').click()
  await expect(page.locator('.feedback-toast [role=alert]')).toHaveText(zhCN.error.serviceUnavailable)
  await expect(button).toBeChecked()
  await expect(mark).toHaveCount(0)
  await row.locator('.el-switch').click()
  await expect(mark).toBeVisible()
  await expect(rows.filter({ hasText: 'Delta' }).locator('.action-mark svg')).toHaveCount(0)
  await expect(page.locator('.feedback-live')).toHaveText(zhCN.common.statusUpdateSuccess)
  await expect(page.locator('.feedback-toast')).toHaveCount(0)
  await expect(mark).toHaveCount(0)
  await expect(button).not.toBeChecked()
  expect(changes).toEqual(Array(2).fill({ kind: 'api', id: list[0].id, status: 'disable' }))
})

test('模板编辑遇到请求失败或内层拒绝时只显示一条错误，重试成功后关闭抽屉', async ({ page }) => {
  let attempts = 0
  const templates = []
  await page.route('**/api/v1/task/template/list', route =>
    route.fulfill({ json: { code: 0, total: templates.length, list: templates } }))
  await page.route('**/api/v1/task/template/save', route => {
    attempts++
    if (attempts === 1) return route.fulfill({ status: 503, json: { code: 503, msg: 'private-fixture' } })
    if (attempts === 2) return route.fulfill({ json: { code: 0, data: { code: 400 } } })
    templates.push({ ...route.request().postDataJSON(), id: 'fixture' })
    return route.fulfill({ json: { code: 0 } })
  })
  await openConsole(page, '/task/template')
  await page.getByRole('button', { name: zhCN.task.createTemplate }).click()
  const drawer = page.getByRole('dialog', { name: zhCN.task.createTemplate })
  const title = drawer.getByPlaceholder(zhCN.task.pleaseEnterTemplateName)
  const toast = page.locator('.feedback-toast')
  await title.fill('本地验收模板')
  await drawer.getByRole('button', { name: zhCN.common.save, exact: true }).click()
  for (const message of [zhCN.error.serviceUnavailable, zhCN.feedback.failed]) {
    await expect(toast).toHaveCount(1)
    await expect(toast.getByRole('alert')).toHaveText(message)
    await expect(title).toHaveValue('本地验收模板')
    await drawer.getByRole('button', { name: zhCN.feedback.saveAgain }).click()
  }
  await expect(drawer).toBeHidden()
  await expect(toast).toHaveText(zhCN.common.saveSuccess)
  await expect(page.getByText('本地验收模板', { exact: true })).toBeVisible()
  expect(attempts).toBe(3)
})

test('本人改密后退出旧会话，登录页保留重新登录提示', async ({ page }) => {
  await page.route('**/api/v1/user/profile/get', route =>
    route.fulfill({ json: { code: 0, username: 'Taylor', status: 'enable' } }))
  await page.route('**/api/v1/user/password/change', route => route.fulfill({ json: { code: 0 } }))
  await page.route('**/api/v1/system/status', route => route.fulfill({ json: { code: 0, hasUsers: true } }))
  await openConsole(page, '/profile')
  await page.getByRole('tab', { name: zhCN.profile.tabPassword }).click()
  const form = page.locator('.pwd-form')
  const inputs = form.locator('input[type=password]')
  await inputs.nth(0).fill('ExampleOld1')
  await inputs.nth(1).fill('ExampleNew2')
  await inputs.nth(2).fill('ExampleNew2')
  await form.getByRole('button', { name: zhCN.profile.tabPassword }).click()
  await expect(page).toHaveURL(/\/login$/)
  await expect(page.locator('.login-btn')).toBeVisible()
  await expect(page.locator('.feedback-toast')).toHaveText(zhCN.profile.passwordChanged)
  await expect(page.locator('.feedback-live')).toHaveText(zhCN.profile.passwordChanged)
  expect(await page.evaluate(() => localStorage.getItem('token'))).toBeNull()
})

test('窄屏规则编辑器在回执缺失后只读核对，确认时间随下一次编辑失效', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 764 })
  let config = { rules: '', status: 'enable', revision: 'initial' }
  let writes = 0
  const receipt = Promise.withResolvers()
  await page.route('**/api/v1/blacklist/config/get', route =>
    route.fulfill({ json: { code: 0, data: config } }))
  await page.route('**/api/v1/blacklist/config/save', async route => {
    writes++
    config = { ...route.request().postDataJSON(), revision: 'new' }
    await receipt.promise
    await route.fulfill({ json: { code: 0, data: {} } })
  })
  await openConsole(page, '/blacklist')
  const field = page.locator('.rules-editor textarea')
  const actions = page.locator('.blacklist-page .actions')
  const status = actions.locator('.inline-feedback')
  await field.fill('example.invalid')
  await expect(status).toHaveText(zhCN.feedback.unsaved)
  try {
    await actions.getByRole('button', { name: zhCN.blacklist.saveRules }).click()
    await expect(status).toHaveText(zhCN.feedback.saving)
    await expect(field).toBeDisabled()
  } finally {
    receipt.resolve()
  }
  await expect(actions.getByRole('alert')).toHaveText(zhCN.feedback.notConfirmed)
  await expect(field).toHaveValue('example.invalid')
  await actions.getByRole('button', { name: zhCN.feedback.verify }).click()
  await expect(status).toHaveText(/^已保存于 \d+:\d+:\d+$/)
  await expect(status).toHaveAttribute('aria-live', 'polite')
  expect(await actions.evaluate(node => node.scrollWidth <= node.clientWidth)).toBe(true)
  await field.fill('next.invalid')
  await expect(status).toHaveText(zhCN.feedback.unsaved)
  await expect(page.locator('.feedback-toast')).toHaveCount(0)
  expect(writes).toBe(1)
})

test('跨标签页会话变化时全站横幅和读屏消息一并清除', async ({ page, baseURL }) => {
  await openConsole(page)
  const panel = await openAppearance(page)
  await panel.getByRole('button', { name: '应用主题' }).click()
  await expect(page.locator('.feedback-banner')).toHaveText(zhCN.feedback.theme)
  await expect(page.locator('.feedback-live')).toHaveText(zhCN.feedback.theme)
  const other = await page.context().newPage()
  try {
    await other.route('**/*', route => route.fulfill({ contentType: 'text/html', body: '<title>Fixture</title>' }))
    await other.goto(baseURL)
    await other.evaluate(() => localStorage.removeItem('token'))
    await expect(page.locator('.session-changed')).toBeVisible()
    await expect(page.locator('.feedback-banner, .feedback-toast')).toHaveCount(0)
    await expect(page.locator('.feedback-live')).toBeEmpty()
  } finally {
    await other.close()
  }
})

test('复制配置只改变触发按钮并播报，关闭面板后不遗留 Toast', async ({ page }) => {
  await mockConfigClipboard(page)
  await openConsole(page)
  const panel = await openAppearance(page)
  const copy = panel.getByRole('button', { name: '复制配置' })
  await copy.click()
  await expect(panel.getByRole('button', { name: zhCN.feedback.copied })).toBeVisible()
  await expect(page.locator('.feedback-live[aria-live=polite]')).toHaveText(zhCN.appearance.copied)
  await expect(page.locator('.feedback-toast')).toHaveCount(0)
  await expect(copy).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(panel).toBeHidden()
  await expect(page.locator('.feedback-toast')).toHaveCount(0)
})

test('键盘重试复制成功后仅保留按钮反馈，拒绝原因和配置不进入提示', async ({ page }) => {
  await page.addInitScript(() => {
    let rejected = false
    Object.defineProperty(navigator, 'clipboard', { value: {
      writeText: async () => {
        if (rejected) return
        rejected = true
        throw new DOMException('private-fixture', 'NotAllowedError')
      }
    } })
  })
  await openConsole(page)
  const panel = await openAppearance(page)
  const copy = panel.getByRole('button', { name: '复制配置' })
  const messages = page.locator('.feedback-toast')
  await copy.press('Enter')
  await expect(messages).toHaveCount(1)
  await expect(messages.getByRole('alert')).toHaveText(zhCN.feedback.copyFailed)
  await expect(copy).toBeFocused()
  await copy.press('Enter')
  await expect(messages).toHaveCount(0)
  await expect(panel.getByRole('button', { name: zhCN.feedback.copied })).toBeFocused()
  await expect(page.locator('.feedback-live')).toHaveText(zhCN.appearance.copied)
})

test('注册开关仅在版本回读通过后显示原位结果，无成功弹层', async ({ page }) => {
  const readback = Promise.withResolvers()
  let snapshot = { config: { enabled: false, requireApproval: true }, revision: '1'.repeat(24) }
  await page.route('**/api/v1/registration/config/get', async route => {
    if (snapshot.config.enabled) await readback.promise
    await route.fulfill({ json: { code: 0, ...snapshot } })
  })
  await page.route('**/api/v1/registration/config/save', route => {
    snapshot = { config: { enabled: true, requireApproval: true }, revision: '2'.repeat(24) }
    return route.fulfill({ json: { code: 0, ...snapshot } })
  })
  await openConsole(page, '/registration-config')
  const config = page.locator('.registration-options')
  const mark = config.locator('.action-mark svg')
  const enabled = config.getByRole('switch', { name: zhCN.settings.registration.enabled, exact: true })
  try {
    await expect(enabled).not.toBeChecked()
    const verify = page.waitForRequest('**/api/v1/registration/config/get')
    await enabled.press('Space')
    await verify
    await expect(mark).toHaveCount(0)
  } finally {
    readback.resolve()
  }
  await expect(enabled).toBeChecked()
  await expect(mark).toHaveCount(1)
  await expect(page.locator('.feedback-live[aria-live=polite]')).toContainText(zhCN.settings.registration.enabled)
  await expect(page.locator('.feedback-toast')).toHaveCount(0)
  await expect(mark).toHaveCount(0)
})

test('应用脚本加载前按安装默认值、本机选择和预览模式设置首屏主题', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'light' })
  await page.route('**/*.js', route => route.abort())
  await page.goto('/login')
  const root = page.locator('html')
  await expect(root).toHaveClass(/\bdark\b/)
  await expect(root).toHaveCSS('color-scheme', 'dark')
  await page.evaluate(() => localStorage.setItem('theme', 'light'))
  await page.reload()
  await expect(root).toHaveClass(/\blight\b/)
  await page.evaluate(() => localStorage.setItem('theme', 'dark'))
  await page.goto('/login?preview=fantastic')
  await expect(root).toHaveClass(/\blight\b/)
})

test('首次安装和恢复默认使用同一份主题、布局与语言配置', async ({ page }) => {
  await mockConfigClipboard(page)
  await page.emulateMedia({ colorScheme: 'light' })
  await page.route('**/api/v1/system/status', route => route.fulfill({ json: { code: 0, hasUsers: false } }))
  await page.route('**/theme/config/get', route => route.fulfill({ json: { code: 0, config: { theme: 'system' } } }))
  await page.goto('/login')
  await expect(page.getByRole('button', { name: '下一步' })).toBeVisible()
  const root = page.locator('html')
  await expect(root).toHaveAttribute('lang', 'zh-CN')
  await expect(root).toHaveClass(/\bdark\b/)
  await expect(root).toHaveAttribute('data-theme', 'default')
  await expect(root).toHaveCSS('--radius', '0.5rem')
  const response = page.waitForResponse('**/theme/config/get')
  await openConsole(page)
  await response
  await expect(page).toHaveTitle('个人中心 - Example')
  await expect(page.locator('.layout-container')).not.toHaveClass(/edge-nav/)
  await expect(page.locator('#navigation')).not.toHaveClass(/nav-dark/)
  await expect(page.locator('#navigation')).toHaveAttribute('data-indicator', 'arrow')
  await expect(page.locator('.workspace-header')).toHaveClass(/modern-crumb/)
  await expect(page.locator('.workspace-header')).toHaveCSS('height', '96px')
  const top = (await page.locator('.workspace-header').boundingBox()).y
  for (const [row, offset] of [['.tools', 0], ['.tabs-bar', 48]]) {
    const { y, height } = await page.locator('.workspace-header ' + row).boundingBox()
    expect({ offset: y - top, height }).toEqual({ offset, height: 48 })
  }
  await expect(page.locator('.tabs-list a')).toHaveText(['个人中心'])
  await expect(page.locator('.page-watermark')).toHaveCount(0)
  const panel = await openAppearance(page)
  const button = name => panel.getByRole('button', { name, exact: true })
  async function checkExport() {
    await page.evaluate(() => { delete window.copiedConfig })
    await button('复制配置').click()
    expect(JSON.parse(await page.evaluate(() => window.copiedConfig))).toEqual(installDefaults)
  }
  await checkExport()
  await button('浅色模式').click()
  await button('蓝色').click()
  await button('图标导航').click()
  await panel.getByRole('switch', { name: '水印', exact: true }).press('Space')
  await panel.getByRole('combobox', { name: '默认语言' }).selectOption('en-US')
  await expect(root).toHaveClass(/\blight\b/)
  await expect(root).toHaveAttribute('data-theme', 'blue')
  await expect(page.locator('.page-watermark')).toBeVisible()
  await button('恢复默认').click()
  await checkExport()
  await button('保存到本机').click()
  await expect(panel).toBeHidden()
  await page.reload()
  await expect(root).toHaveClass(/\bdark\b/)
  await expect(root).toHaveAttribute('data-theme', 'default')
  await expect(page.locator('.page-watermark')).toHaveCount(0)
  await openAppearance(page)
  await checkExport()
})

test('深浅主题下优先显示自定义 Logo，恢复默认仅更新未保存的预览', async ({ page }) => {
  const logoData = 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw=='
  await page.route('**/api/v1/branding/config/get', route =>
    route.fulfill({ json: { code: 0, config: { title: 'CSCAN', logoData } } }))
  await openConsole(page, '/settings-branding')
  const sidebarLogo = page.locator('#navigation .brand img')
  const preview = page.locator('.brand-preview .brand img')
  const wordmark = page.locator('.brand-preview .brand svg.wordmark')
  const previewTitle = page.locator('.brand-preview .banner > span')
  await expect(previewTitle).toHaveText('暴露面/攻击面扫描平台')
  await expect(preview).toHaveAttribute('src', logoData)
  await expect(wordmark).toHaveCount(0)
  await page.locator('.theme-switch-btn').click()
  await expect(sidebarLogo).toHaveCSS('color-scheme', 'dark')
  await expect(sidebarLogo).toHaveAttribute('src', logoData)
  await expect(sidebarLogo).toHaveCSS('filter', 'none')
  await expect(preview).toHaveAttribute('src', logoData)
  await page.locator('.theme-switch-btn').click()
  await expect(sidebarLogo).toHaveCSS('color-scheme', 'light')
  await page.locator('.branding-logo-actions').getByRole('button', { name: '恢复默认' }).click()
  await expect(preview).toHaveAttribute('src', '/logo.svg')
  await expect(page.locator('.branding-logo-preview img')).toHaveAttribute('src', '/logo.svg')
  await expect(wordmark).toBeVisible()
  await page.locator('.identity-panel input[type=text]').fill('Example')
  await expect(page.locator('.brand-preview .brand')).toHaveText('Example')
  await expect(wordmark).toHaveCount(0)
  await expect(sidebarLogo).toHaveAttribute('src', logoData)
})

test('搜索支持键盘跳转，标签保留查询参数并可关闭', async ({ page }) => {
  await openConsole(page, '/profile?tab=info')
  await page.keyboard.press('Control+k')
  const dialog = page.getByRole('dialog', { name: '搜索并跳转到页面' })
  const input = dialog.getByRole('textbox')
  await expect(input).toBeFocused()
  await input.fill('/settings-branding')
  await expect(dialog.getByRole('button', { name: /外观配置/ })).toBeVisible()
  await input.press('Enter')
  await expect(dialog).toBeHidden()
  await expect(page).toHaveURL('/settings-branding')
  await expect(page.locator('.branding-config-page')).toBeVisible()
  await expect(page.locator('#navigation .el-menu-item.is-active')).toBeInViewport({ ratio: 0.99 })
  const tabs = page.getByRole('navigation', { name: '已打开页面' })
  await expect(tabs.getByRole('link')).toHaveText(['个人中心', '外观配置'])
  await tabs.getByRole('button', { name: '关闭 外观配置' }).click()
  await expect(page).toHaveURL('/profile?tab=info')
  await expect(tabs.getByRole('link')).toHaveText(['个人中心'])
  await expect(page.locator('.profile-page')).toBeVisible()
})

test('收藏跨刷新保留，在菜单搜索中置顶，取消后仍可搜索原页面', async ({ page }) => {
  await openConsole(page, '/settings-branding')
  const star = page.locator('.favorite')
  await expect(star).toHaveCount(0)
  const panel = await openAppearance(page)
  await panel.getByRole('switch', { name: '收藏夹', exact: true }).press('Space')
  await panel.getByRole('button', { name: '保存到本机' }).click()
  await expect(panel).toBeHidden()
  await expect(star).toHaveAttribute('aria-pressed', 'false')
  await star.click()
  await expect(star).toHaveAttribute('aria-pressed', 'true')
  await page.reload()
  await expect(star).toHaveAttribute('aria-pressed', 'true')
  const search = page.locator('.search-launch')
  const results = page.locator('.search-results button')
  await search.click()
  await expect(results.first()).toContainText('外观配置')
  await expect(results.first().locator('.saved-star')).toHaveAttribute('aria-label', '收藏')
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toBeHidden()
  await star.click()
  await expect(star).toHaveAttribute('aria-pressed', 'false')
  await search.click()
  await expect(results.filter({ hasText: '外观配置' })).toBeVisible()
  await expect(results.locator('.saved-star')).toHaveCount(0)
})

test('菜单、收藏、标签和搜索遵守角色与菜单权限', async ({ page }) => {
  await openConsole(page, '/profile', 'viewer')
  await expect(page.locator('.tabs-list a')).toHaveText(['个人中心'])
  const menu = page.locator('#navigation')
  await menu.getByText('高级配置', { exact: true }).click()
  await expect(menu.getByText('高危过滤配置')).toBeVisible()
  await expect(menu.getByText('通知设置')).toHaveCount(0)
  await expect(menu.getByText('外观配置')).toHaveCount(0)
  await expect(menu.getByText('容器日志')).toHaveCount(0)
  await page.locator('.search-launch').click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.locator('.search-results button:has(.saved-star)')).toHaveCount(1)
  await expect(dialog.locator('.search-results button').first()).toContainText('高危过滤配置')
  for (const path of ['/settings-branding', '/worker-logs', '/settings-notify', '/dashboard']) {
    await dialog.getByRole('textbox').fill(path)
    await expect(dialog.getByText('暂无数据')).toBeVisible()
  }
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await expect(page).toHaveURL('/profile')
})

test('顶栏单击切换明暗，不弹窗、不写入全站，迟到的共享色板和刷新都保留个人模式', async ({ page }) => {
  let release
  const pending = new Promise(resolve => { release = resolve })
  let color = 'indigo'
  let saves = 0
  page.on('request', request => {
    if (request.url().endsWith('/theme/config/save')) saves++
  })
  await page.route('**/theme/config/get', async route => {
    await pending
    const config = { theme: 'dark', themeStyle: 'fantastic:' + JSON.stringify({ light: { color }, sync: true }) }
    await route.fulfill({ json: { code: 0, config } })
  })
  const loading = page.waitForRequest('**/theme/config/get')
  await openConsole(page)
  await loading
  const root = page.locator('html')
  const toggle = page.locator('.theme-switch-btn')
  await expect(toggle).toHaveAccessibleName('切换到浅色主题')
  await toggle.click()
  await expect(root).toHaveClass(/\blight\b/)
  await expect(page.getByRole('dialog')).toHaveCount(0)
  release()
  await expect(root).toHaveAttribute('data-theme', 'indigo')
  await expect(root).toHaveClass(/\blight\b/)
  color = 'emerald'
  await page.reload()
  await expect(root).toHaveAttribute('data-theme', 'emerald')
  await expect(root).toHaveClass(/\blight\b/)
  await expect(toggle).toHaveAccessibleName('切换到深色主题')
  await toggle.click()
  await expect(root).toHaveClass(/\bdark\b/)
  await expect(page.getByRole('dialog')).toHaveCount(0)
  expect(saves).toBe(0)
})

test('顶栏切换明暗时浅色画面向按钮收拢或从按钮展开，减少动态效果时直接切换', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  await openConsole(page)
  const toggle = page.locator('.theme-switch-btn')
  const root = page.locator('html')
  const { x, y, width, height } = await toggle.boundingBox()
  const center = `${x + width / 2}px ${y + height / 2}px`
  await page.evaluate(() => {
    window.themeAnimations = []
    document.addEventListener('animationstart', ({ animationName, pseudoElement }) => {
      if (!['theme-circle', 'theme-reveal'].includes(animationName)) return
      const style = getComputedStyle(document.documentElement, pseudoElement)
      const shape = animationName === 'theme-circle' ? style.clipPath : style.maskImage
      window.themeAnimations.push([animationName, pseudoElement, style.animationDirection,
        style.getPropertyValue('--theme-origin'), !!shape && shape !== 'none'])
    })
  })
  const animations = () => page.evaluate(() => window.themeAnimations)
  const collapse = ['theme-circle', '::view-transition-old(root)', 'normal', center, true]
  const reveal = ['theme-reveal', '::view-transition-old(root)', 'normal', center, true]
  await toggle.click({ position: { x: 5, y: 8 } })
  await expect.poll(animations).toEqual([collapse])
  await toggle.press('Enter')
  await expect.poll(animations).toEqual([collapse, reveal])
  await expect(root).not.toHaveClass(/theme-transition/)
  await expect(root).toHaveCSS('color-scheme', 'light')

  await page.emulateMedia({ reducedMotion: 'reduce' })
  await toggle.click()
  await expect(root).toHaveCSS('color-scheme', 'dark')
  await expect(root).not.toHaveClass(/theme-transition/)
  expect(await animations()).toHaveLength(2)
})

test('普通用户可预览、复制和本机保存应用配置，取消后恢复工具栏且无全站写入', async ({ page }) => {
  let saves = 0
  page.on('request', request => {
    if (request.url().endsWith('/theme/config/save')) saves++
  })
  await mockConfigClipboard(page)
  await openConsole(page, '/profile', 'viewer')
  const search = page.locator('.search-launch')
  await expect(search).toBeVisible()
  const panel = await openAppearance(page)
  await expect(panel.getByRole('button', { name: '应用主题' })).toHaveCount(0)
  await panel.getByRole('switch', { name: '导航搜索', exact: true }).press('Space')
  await expect(search).toBeHidden()
  await page.keyboard.press('Escape')
  await expect(panel).toBeHidden()
  await expect(search).toBeVisible()
  await openAppearance(page)
  await panel.getByRole('switch', { name: '导航搜索', exact: true }).press('Space')
  await panel.getByRole('button', { name: '翡翠绿' }).click()
  await panel.getByRole('button', { name: '复制配置' }).click()
  const copied = await page.evaluate(() => window.copiedConfig)
  expect(JSON.parse(copied)).toMatchObject({
    theme: 'light', themeStyle: expect.stringContaining('emerald'), layout: { search: false }
  })
  expect(copied).not.toContain('ui-fixture')
  await panel.getByRole('button', { name: '保存到本机' }).click()
  await expect(panel).toBeHidden()
  await page.reload()
  await expect(page.locator('.page-crumb')).toBeVisible()
  await expect(search).toBeHidden()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'emerald')
  expect(saves).toBe(0)
})

test('主题与语言切换即时更新面包屑、标签和页面，刷新后仍生效', async ({ page }) => {
  await openConsole(page)
  await expect(page.locator('.page-crumb')).toHaveText('个人中心')
  const current = page.locator('.breadcrumb').getByRole('listitem').and(page.locator('[aria-current="page"]'))
  await expect(current).toHaveAccessibleName(/个人中心$/)
  await page.locator('.language-switcher').click()
  await page.getByRole('menuitem', { name: 'English' }).click()
  await expect(page.locator('.page-crumb')).toHaveText('Profile')
  await expect(current).toHaveAccessibleName(/Profile$/)
  await expect(page.locator('.visit-tab.active')).toHaveText('Profile')
  const panel = await openAppearance(page, 'Application settings')
  const styles = panel.locator('.theme-switcher')
  await styles.getByRole('button', { name: 'Dark Mode', exact: true }).click()
  await expect(page.locator('html')).toHaveClass(/\bdark\b/)
  await styles.getByRole('button', { name: 'Mist', exact: true }).click()
  await styles.getByRole('button', { name: 'Indigo', exact: true }).click()
  const saved = page.waitForResponse('**/theme/config/save')
  await page.getByRole('button', { name: 'Apply theme' }).click()
  await saved
  await expect(panel).toBeHidden()
  const banner = page.locator('.feedback-banner')
  await expect(banner).toContainText('Site-wide default theme saved')
  await expect(page.locator('.feedback-toast')).toHaveCount(0)
  await page.setViewportSize({ width: 320, height: 640 })
  await expect(banner).toBeInViewport({ ratio: 1 })
  await expect(banner.getByRole('button', { name: 'Dismiss message' })).toBeInViewport({ ratio: 1 })
  await banner.getByRole('button', { name: 'Dismiss message' }).click()
  await expect(banner).toHaveCount(0)
  await page.setViewportSize({ width: 1280, height: 720 })
  await expect(page.locator('html')).toHaveAttribute('data-base-color', 'mist')
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'indigo')
  await page.reload()
  await expect(page.locator('.page-crumb')).toHaveText('Profile')
  await expect(page.locator('html')).toHaveClass(/\bdark\b/)
  await expect(page.locator('html')).toHaveAttribute('data-base-color', 'mist')
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'indigo')
})

test('应用配置预览导航、顶栏和页面，关闭后复原，隐藏工具栏仍能打开设置', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await openConsole(page)
  const panel = await openAppearance(page)
  const layout = page.locator('.layout-container')
  const button = name => panel.getByRole('button', { name, exact: true })
  const toggle = name => panel.getByRole('switch', { name, exact: true }).press('Space')
  await expect(panel.locator('.nav-options button')).toHaveCount(7)
  await expect(panel.locator('.transition-options button')).toHaveCount(6)
  await button('图标导航').click()
  await expect(page.locator('#navigation')).toHaveCSS('width', '64px')
  await button('顶部导航').click()
  await expect(layout).toHaveClass(/top-nav/)
  await toggle('深色模式')
  await expect(page.locator('#navigation')).toHaveClass(/nav-dark/)
  await expect(page.locator('html')).toHaveClass(/\blight\b/)
  await toggle('分行显示')
  await expect(page.locator('.workspace-header')).toHaveCSS('height', '48px')
  await button('方块').click()
  await expect(page.locator('.tabs-bar')).toHaveAttribute('data-style', 'block')
  await toggle('动态标题')
  await expect(page).toHaveTitle('Example')
  await toggle('居中显示')
  await expect(layout).toHaveAttribute('data-center', 'inner')
  await page.keyboard.press('Escape')
  await expect(panel).toBeHidden()
  await expect(page).toHaveTitle('个人中心 - Example')
  await expect(page.locator('#navigation')).toHaveCSS('width', '272px')
  await expect(page.locator('#navigation')).not.toHaveClass(/nav-dark/)
  await expect(page.locator('.workspace-header')).toHaveCSS('height', '96px')
  await expect(page.locator('.tabs-bar')).toHaveAttribute('data-style', 'default')
  await openAppearance(page)
  await toggle('标签栏')
  await toggle('工具栏')
  await toggle('次导航菜单展开/收起按钮')
  await button('保存到本机').click()
  await page.reload()
  await expect(page.locator('.workspace-header')).toBeHidden()
  await openAppearance(page)
  await button('恢复默认').click()
  await button('保存到本机').click()
  await expect(page.locator('.theme-switch-btn')).toBeVisible()
})

test('标签记忆只恢复有权限的路径，不会跨刷新保留查询内容', async ({ page }) => {
  await openConsole(page, '/profile?tab=info')
  await page.goto('/settings-branding')
  await expect(page.locator('.tabs-list a')).toHaveText(['个人中心', '外观配置'])
  await expect(page.locator('.tabs-list a').first()).toHaveAttribute('href', '/profile')
  await expect(page.locator('.breadcrumb')).toHaveText('系统管理外观配置')
  const panel = await openAppearance(page)
  await panel.getByRole('switch', { name: '记忆功能' }).press('Space')
  await panel.getByRole('button', { name: '保存到本机' }).click()
  await expect(panel).toBeHidden()
  await page.reload()
  await expect(page.locator('.tabs-list a')).toHaveText(['外观配置'])
})

test('已记忆的标签不能恢复已撤权的页面或详情页', async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem('cscan:appearance', JSON.stringify({ rememberTabs: true }))
    localStorage.setItem('cscan:tabs:sample', JSON.stringify(['/profile', '/settings-branding', '/worker-logs', '/task/abc']))
  })
  await openConsole(page, '/profile', 'viewer')
  await expect(page.locator('.tabs-list a')).toHaveText(['个人中心'])
})

test('桌面、平板、手机之间自适应，并在关闭导航时还原键盘焦点', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await openConsole(page)
  const toggle = page.locator('button[aria-controls="navigation"]')
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
  await expect(page.locator('#navigation .brand-row + .menu-wrapper')).toBeVisible()
  await expect(page.locator('#navigation .rail-items')).toHaveCount(0)
  await page.setViewportSize({ width: 1024, height: 768 })
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await expect(page.locator('#navigation')).toHaveCSS('width', '64px')
  await expect(page.locator('.el-menu--collapse')).toBeVisible()
  await toggle.click()
  await expect(page.locator('.menu-pane')).toBeVisible()
  await page.setViewportSize({ width: 320, height: 640 })
  await expect(page.locator('.tabs-bar')).toHaveCount(0)
  await expect(page.locator('#navigation')).toHaveJSProperty('inert', true)
  await toggle.click()
  await expect(page.locator('.sidebar-backdrop')).toBeVisible()
  await expect(page.locator('.workspace')).toHaveJSProperty('inert', true)
  await page.keyboard.press('Escape')
  await expect(toggle).toBeFocused()
  await expect(page.locator('.sidebar-backdrop')).toHaveCount(0)
  await toggle.click()
  await expect(page.locator('#navigation .brand-row + .menu-wrapper')).toBeVisible()
  await expect(page.locator('#navigation .rail-items')).toHaveCount(0)
  await page.locator('#navigation').getByText('系统管理', { exact: true }).click()
  await page.locator('#navigation').getByText('外观配置').click()
  await expect(page).toHaveURL('/settings-branding')
  await expect(page.locator('.sidebar-backdrop')).toHaveCount(0)
  await expect(page.locator('.branding-config-page')).toBeVisible()
  await expect(page.locator('.workspace')).toHaveJSProperty('inert', false)
  await expect(page.locator('.user-info')).toBeInViewport({ ratio: 1 })
  await page.setViewportSize({ width: 1440, height: 900 })
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
})

test('小屏桌面可以滚动至系统菜单并打开外观配置', async ({ page }) => {
  await page.setViewportSize({ width: 1024, height: 440 })
  await openConsole(page)
  await page.locator('button[aria-controls="navigation"]').click()
  const aside = page.locator('.aside')
  await aside.getByText(zhCN.navigation.systemManagement, { exact: true }).click()
  const item = aside.getByText(zhCN.navigation.brandingConfig, { exact: true })
  await expect(item).toBeVisible()
  await aside.locator('.menu-wrapper').hover()
  // The submenu grows during its opening transition. Continue scrolling until its last row is visible.
  await expect(async () => {
    await page.mouse.wheel(0, 1800)
    await expect(item).toBeInViewport({ ratio: 0.99, timeout: 500 })
  }).toPass({ timeout: 5000 })
  await item.click()
  await expect(page).toHaveURL(/\/settings-branding$/)
})

test('用户改名后仍按 ID 隐藏自己的删除按钮', async ({ page }) => {
  const list = [
    { id: 'sample', username: 'Renamed', role: 'admin', status: 'enable' },
    { id: 'other', username: 'Other', role: 'user', status: 'enable' }
  ]
  await page.route('**/api/v1/user/list', route => route.fulfill({ json: { code: 0, list, total: list.length } }))
  await page.route('**/api/v1/role/list', route => route.fulfill({ json: { code: 0, list: [] } }))
  await openConsole(page, '/user')
  const self = page.getByRole('row').filter({ hasText: 'Renamed' })
  const other = page.getByRole('row').filter({ hasText: 'Other' })
  await expect(self).toBeVisible()
  const button = { name: zhCN.common.delete, exact: true }
  await expect(other.getByRole('button', button)).toBeVisible()
  await expect(self.getByRole('button', button)).toHaveCount(0)
})

test('窄桌面可从折叠菜单访问子项，展开后当前入口在可见区域', async ({ page }) => {
  await page.setViewportSize({ width: 1024, height: 650 })
  await openConsole(page)
  const menu = page.locator('#navigation')
  const system = menu.locator('.el-sub-menu[aria-label="系统管理"]')
  await system.hover()
  await page.getByRole('menuitem', { name: '外观配置', exact: true }).click()
  await expect(page).toHaveURL('/settings-branding')
  await page.locator('button[aria-controls="navigation"]').click()
  await expect(menu.locator('.el-menu-item.is-active')).toBeInViewport({ ratio: 0.99 })
  await expect(page.locator('.visit-tab.active')).toBeInViewport({ ratio: 0.99 })
  await expect(page.locator('.workspace-header')).toHaveCSS('height', '96px')
})

test('服务不提供任务引导时首登直接进入页面，手动点击说明原因且不写入', async ({ page }) => {
  await page.route('**/api/v1/user/onboarding/status', route =>
    route.fulfill({ json: { code: 0, done: false, guideAvailable: false } }))
  await openConsole(page)
  const guide = page.getByRole('button', { name: '扫描引导' })
  await expect(guide).toBeEnabled()
  await expect(page.locator('.og-overlay')).toHaveCount(0)
  await guide.click()
  await expect(page.locator('.feedback-toast')).toContainText('当前服务不支持引导创建任务')
  await expect(page.locator('.feedback-live[aria-live="polite"]')).toContainText('当前服务不支持引导创建任务')
  await expect(page.locator('.og-overlay')).toHaveCount(0)
  await expect(page).toHaveURL('/profile')
})

test('引导状态异常时可重试，不把无效响应当成首次登录', async ({ page }) => {
  let reads = 0
  await page.route('**/api/v1/user/onboarding/status', route =>
    route.fulfill({ json: { code: 0, done: false, guideAvailable: ++reads === 1 ? 'false' : false } }))
  await openConsole(page)
  const guide = page.getByRole('button', { name: '扫描引导' })
  await expect(guide).toHaveAttribute('aria-description', /点击重试/)
  await guide.click()
  await expect(guide).toHaveAttribute('aria-description', /不支持/)
  await expect(page.locator('.og-overlay')).toHaveCount(0)
  expect(reads).toBe(2)
})

for (const denied of ['providers', 'config/list']) {
  test(`通知设置的 ${denied} 撤权后只显示权限提示，恢复授权后再显示新记录`, async ({ page }) => {
    let state = 'initial'
    for (const path of ['providers', 'config/list']) {
      await page.route('**/api/v1/notify/' + path, route => {
        if (state === 'denied' && path === denied) {
          const error = { code: 403, msg: 'private-notification-denial' }
          return path === 'providers'
            ? route.fulfill({ status: 403, json: error })
            : route.fulfill({ json: { code: 0, data: error } })
        }
        const list = path === 'providers' ? [{ id: 'mock', name: 'Mock' }] : [{
          id: 'fixed', provider: 'mock', name: state === 'restored' ? '获准后的渠道' : '过期渠道',
          revision: state, status: 'disable', config: '{}'
        }]
        return route.fulfill({ json: { code: 0, list } })
      })
    }
    await openConsole(page, '/settings-notify')
    const item = page.locator('.notify-item')
    const refresh = page.getByRole('button', { name: '刷新当前页' })
    const add = page.getByRole('button', { name: '添加通知渠道' })
    await expect(item).toContainText('过期渠道')
    await item.locator('.notify-select').click()
    state = 'denied'
    await refresh.click()
    const notice = page.locator('.notify-config-page .el-alert')
    await expect(notice).toContainText('没有权限执行此操作')
    await expect(page.locator('.notify-container, .read-failure, .el-message--error')).toHaveCount(0)
    await expect(page.locator('body')).not.toContainText('private-notification-denial')
    await expect(add).toBeDisabled()
    state = 'restored'
    await refresh.click()
    await expect(notice).toHaveCount(0)
    await expect(item).toContainText('获准后的渠道')
    await expect(add).toBeEnabled()
  })
}

test('通知抽屉退出清除草稿，保存被拒时不保留旧渠道或私密输入', async ({ page }) => {
  let reads = 0
  let writes = 0
  await page.route('**/api/v1/notify/providers', route => route.fulfill({ json: {
    code: 0, list: [{ id: 'local', name: 'Example', configFields: [{ name: 'secret', type: 'password', label: 'Secret' }] }]
  } }))
  await page.route('**/api/v1/notify/config/list', route => {
    reads++
    return route.fulfill({ json: { code: 0, list: [{
      id: 'fixed', name: 'Sample', provider: 'local', status: 'disable', revision: 'rev-' + reads, config: '{}'
    }] } })
  })
  await page.route('**/api/v1/notify/config/save', route => {
    writes++
    return route.fulfill({ json: { code: 0, data: { code: 403, msg: 'synthetic-denial' } } })
  })
  await openConsole(page, '/settings-notify')
  const select = page.locator('.notify-select')
  const edit = page.locator('.notify-detail-actions button').first()
  const drawer = page.locator('.notify-config-page .el-drawer')
  const input = drawer.locator('input[type=password]')
  await select.click()
  for (const close of ['cancel', 'escape', 'save']) {
    await edit.click()
    await expect(input).toHaveValue('')
    await input.fill('synthetic-draft')
    if (close === 'escape') await page.keyboard.press('Escape')
    else await drawer.getByRole('button', { name: close === 'save' ? '保存' : '取消', exact: true }).click()
    await expect(drawer).not.toBeVisible()
    await expect(input).toHaveCount(0)
  }
  const notice = page.locator('.notify-config-page .el-alert')
  await expect(notice).toContainText('没有权限执行此操作')
  await expect(page.locator('.notify-container, .read-failure, .el-message')).toHaveCount(0)
  await expect(page.locator('body')).not.toContainText('synthetic-denial')
  expect([reads, writes]).toEqual([1, 1])
  await page.getByRole('button', { name: '刷新当前页' }).click()
  await select.click()
  await expect(notice).toHaveCount(0)
  await edit.click()
  await expect(input).toHaveValue('')
  expect([reads, writes]).toEqual([2, 1])
})

test('同编号通知渠道被重建时旧操作暂停，手动回读后才能修改新版本', async ({ page }) => {
  const attempts = []
  let reads = 0
  await page.route('**/api/v1/notify/config/list', route => {
    reads++
    const row = {
      id: 'fixed', provider: 'mock', name: reads === 1 ? '旧渠道' : '重建渠道',
      revision: 'version-' + reads, status: reads > 2 ? 'enable' : 'disable', config: '{}', messageTemplate: ''
    }
    return route.fulfill({ json: { code: 0, data: { code: 0, list: [row] } } })
  })
  await page.route('**/api/v1/notify/config/save', route => {
    const { id, revision, status } = route.request().postDataJSON()
    attempts.push({ id, revision, status })
    return route.fulfill({ json: { code: 0, data: attempts.length === 1
      ? { code: 409, msg: 'private-fixture-conflict' } : { code: 0 } } })
  })
  await openConsole(page, '/settings-notify')
  const item = page.locator('.notify-item')
  await expect(item).toContainText('旧渠道')
  await item.locator('.notify-select').click()
  await item.locator('.el-switch').click()
  const notice = page.locator('.notify-version')
  await expect(notice).toBeVisible()
  await expect(page.locator('body')).not.toContainText('private-fixture-conflict')
  await expect(item.getByRole('switch')).toBeDisabled()
  await expect(page.locator('.notify-detail-actions button:enabled')).toHaveCount(0)
  expect(attempts).toEqual([{ id: 'fixed', revision: 'version-1', status: 'enable' }])
  expect(reads).toBe(1)
  await notice.getByRole('button').click()
  await expect(item).toContainText('重建渠道')
  await expect(notice).toHaveCount(0)
  expect(attempts).toHaveLength(1)
  await item.locator('.el-switch').click()
  await expect(item.getByRole('switch')).toBeChecked()
  expect(reads).toBe(3)
  expect(attempts).toHaveLength(2)
  expect(attempts[1]).toEqual({ id: 'fixed', revision: 'version-2', status: 'enable' })
})

test('横屏手机上的删除确认框保留管理页设置的宽度上限', async ({ page }) => {
  await page.route('**/api/v1/notify/config/list', route => route.fulfill({ json: {
    code: 0, list: [{ id: 'sample', name: '示例渠道', provider: 'mock', status: 'disable', revision: 'initial' }]
  } }))
  await page.setViewportSize({ width: 740, height: 390 })
  await openConsole(page, '/settings-notify')
  await page.locator('.notify-select').click()
  await page.locator('.notify-detail-actions').getByRole('button', { name: '删除' }).click()
  const prompt = page.locator('.admin-prompt')
  await expect(prompt).toHaveCSS('width', '440px')
  await prompt.getByRole('button', { name: '取消' }).click()
  await expect(prompt).toBeHidden()
})

test('窄屏通知抽屉与引导弹层可见、可取消，不触发提交', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 667 })
  await openConsole(page, '/settings-notify')
  await page.getByRole('button', { name: '添加通知渠道' }).click()
  const drawer = page.locator('.notify-config-page .el-drawer')
  await expect(drawer).toBeInViewport({ ratio: 0.99 })
  await page.keyboard.press('Control+k')
  await expect(page.locator('.menu-search-dialog')).toHaveCount(0)
  await drawer.getByRole('button', { name: '取消' }).click()
  await expect(drawer).toBeHidden()
  const guide = page.getByRole('button', { name: '扫描引导' })
  await guide.click()
  const intro = page.getByRole('dialog', { name: '欢迎使用 Example' })
  await expect(intro).toBeVisible()
  await page.keyboard.press('Tab')
  await expect(intro.getByRole('button', { name: '跳过引导' })).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(intro).toBeHidden()
  await expect(guide).toBeFocused()
})

test('深色应用配置在确认关闭后才撤销预览，点击抽屉内侧不触发确认', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 840 })
  await openConsole(page)
  const panel = await openAppearance(page)
  const root = page.locator('html')
  const prompt = page.locator('.drawer-close-confirm')
  await panel.getByRole('button', { name: '深色模式', exact: true }).click()
  await expect(root).toHaveClass(/dark/)
  await panel.locator('h2').click()
  await expect(prompt).toHaveCount(0)
  await page.mouse.click(18, 230)
  await expect(prompt).toBeVisible()
  await prompt.getByRole('button', { name: zhCN.drawer.keepEditing }).click()
  await expect(panel).toBeVisible()
  await expect(root).toHaveClass(/dark/)
  await page.mouse.click(18, 230)
  await prompt.getByRole('button', { name: zhCN.drawer.closeAction }).click()
  await expect(panel).toBeHidden()
  await expect(root).toHaveClass(/light/)
})

test('预览黑白配色时不覆盖原有设置，应用后清理预览参数并保留页面查询', async ({ page }) => {
  let saves = 0
  page.on('request', request => {
    if (request.url().endsWith('/theme/config/save')) saves++
  })
  await page.addInitScript(() => {
    Object.assign(localStorage, { theme: 'dark', themeStyle: 'console' })
  })
  await openConsole(page, '/profile?tab=info&preview=fantastic')
  await expect(page.locator('html')).toHaveClass(/style-fantastic/)
  await expect(page.locator('html')).toHaveClass(/light/)
  await expect(page.locator('#navigation')).toHaveCSS('width', '272px')
  await expect(page.locator('.workspace-header')).toHaveCSS('height', '96px')
  const panel = await openAppearance(page)
  await expect(page.locator('.palette.base button')).toHaveCount(7)
  await expect(page.locator('.palette.color button')).toHaveCount(18)
  await page.locator('.mode-option').nth(1).click()
  await page.getByRole('button', { name: '翡翠绿' }).click()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'emerald')
  await expect(page.locator('html')).toHaveClass(/dark/)
  await page.keyboard.press('Escape')
  await expect(panel).toBeHidden()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'default')
  await expect(page.locator('html')).toHaveClass(/light/)
  expect(saves).toBe(0)
  expect(await page.evaluate(() => [localStorage.theme, localStorage.themeStyle])).toEqual(['dark', 'console'])
  await openAppearance(page)
  await page.getByRole('button', { name: '应用主题' }).click()
  await expect(page).toHaveURL('/profile?tab=info')
  await expect(page.locator('.visit-tab.active a')).toHaveAttribute('href', '/profile?tab=info')
  await expect.poll(() => saves).toBe(1)
  expect(await page.evaluate(() => [localStorage.theme, localStorage.themeStyle])).toEqual(['light', 'fantastic'])
})

test('导航默认标志跟随实际底色，自定义标志保持页面主题', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'light' })
  await openConsole(page, '/profile', 'viewer')
  const logo = page.locator('#navigation .brand img')
  await expect(logo).toHaveAttribute('src', '/logo.svg')
  await expect(page.locator('html')).toHaveCSS('color-scheme', 'light')
  await expect(logo).toHaveCSS('color-scheme', 'light')
  await page.locator('.theme-switch-btn').click()
  await expect(logo).toHaveCSS('color-scheme', 'dark')
  await page.locator('.theme-switch-btn').click()
  await expect(logo).toHaveCSS('color-scheme', 'light')

  await page.evaluate(() => localStorage.setItem('cscan:appearance', JSON.stringify({ navDark: true })))
  await page.reload()
  await expect(page.locator('#navigation .menu-pane')).toHaveCSS('background-color', 'rgb(24, 24, 27)')
  await expect(logo).toHaveCSS('color-scheme', 'dark')
  await page.emulateMedia({ colorScheme: 'dark' })
  await expect(logo).toHaveCSS('color-scheme', 'dark')

  const logoData = 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw=='
  await page.route('**/api/v1/branding/config/get', route =>
    route.fulfill({ json: { code: 0, config: { title: 'Custom', logoData } } }))
  await page.reload()
  await expect(page.locator('#navigation')).toHaveClass(/nav-dark/)
  await expect(logo).toHaveAttribute('src', logoData)
  await expect(logo).toHaveCSS('color-scheme', 'light')
})

test('旧款式兼容黑白主题，深浅色可同步或分别选择，取消和恢复默认均不提交', async ({ page }) => {
  let saves = 0
  page.on('request', request => {
    if (request.url().endsWith('/theme/config/save')) saves++
  })
  await openConsole(page)
  const root = page.locator('html')
  await expect(root).toHaveAttribute('data-base-color', 'neutral')
  await expect(root).toHaveAttribute('data-theme', 'default')
  await expect(page.locator('#navigation .brand img')).toHaveAttribute('src', '/logo.svg')
  await page.setViewportSize({ width: 320, height: 740 })
  await expect(page.locator('.theme-switch-btn')).toBeInViewport({ ratio: 1 })
  await expect(page.locator('.app-settings-btn')).toBeInViewport({ ratio: 1 })
  const panel = await openAppearance(page)
  await expect(page.locator('.appearance-drawer')).toBeInViewport({ ratio: 0.99 })
  const body = panel.locator('.el-drawer__body')
  expect(await body.evaluate(el => el.scrollWidth - el.clientWidth)).toBe(0)
  await panel.getByRole('button', { name: '锌灰' }).click()
  await panel.getByRole('button', { name: '蓝色' }).click()
  await panel.getByRole('button', { name: '深色模式', exact: true }).click()
  await expect(root).toHaveAttribute('data-base-color', 'zinc')
  await expect(root).toHaveAttribute('data-theme', 'blue')
  await panel.getByRole('switch', { name: '主题同步' }).press('Space')
  await panel.getByRole('button', { name: '紫色' }).click()
  await panel.getByRole('button', { name: '浅色模式', exact: true }).click()
  await expect(root).toHaveAttribute('data-theme', 'blue')
  await panel.getByRole('button', { name: '深色模式', exact: true }).click()
  await expect(root).toHaveAttribute('data-theme', 'purple')
  await panel.getByRole('slider', { name: '圆角', exact: true }).press('End')
  await expect(root).toHaveCSS('--radius', '1rem')
  await panel.getByRole('switch', { name: '色弱模式' }).press('Space')
  await expect(root).toHaveClass(/color-amblyopia/)
  await expect(panel.getByRole('button', { name: '应用主题' })).toBeInViewport({ ratio: 1 })
  await panel.getByRole('button', { name: '恢复默认' }).click()
  await expect(root).toHaveClass(/\bdark\b/)
  await expect(root).toHaveAttribute('data-theme', 'default')
  await expect(root).toHaveAttribute('data-base-color', 'neutral')
  await expect(root).toHaveCSS('--radius', '0.5rem')
  await expect(root).not.toHaveClass(/color-amblyopia/)
  await page.keyboard.press('Escape')
  await expect(panel).toBeHidden()
  await expect(root).toHaveClass(/\blight\b/)
  await expect(root).toHaveAttribute('data-theme', 'default')
  await expect(root).toHaveCSS('--radius', '0.5rem')
  expect(saves).toBe(0)
})

test('服务端旧款式保留深色模式，跟随系统时使用分别保存的色板', async ({ page }) => {
  let config = { theme: 'dark', themeStyle: 'yuanli' }
  await page.route('**/theme/config/get', route => route.fulfill({ json: { code: 0, config } }))
  await page.route('**/theme/config/save', route => {
    config = route.request().postDataJSON()
    return route.fulfill({ json: { code: 0, config } })
  })
  await page.emulateMedia({ colorScheme: 'dark' })
  await openConsole(page, '/settings-branding')
  const root = page.locator('html')
  await expect(root).toHaveClass(/\bdark\b/)
  await expect(root).toHaveAttribute('data-theme', 'default')
  const active = page.locator('.menu-wrapper .el-menu-item.is-active')
  await expect(active).toHaveCSS('color', 'rgb(229, 229, 229)')
  const panel = await openAppearance(page)
  await panel.getByRole('switch', { name: '深色模式', exact: true }).press('Space')
  await expect(active).toHaveCSS('color', 'rgb(255, 255, 255)')
  await panel.getByRole('switch', { name: '主题同步' }).press('Space')
  await panel.getByRole('button', { name: '跟随系统' }).click()
  await panel.getByRole('button', { name: '琥珀' }).click()
  await page.emulateMedia({ colorScheme: 'light' })
  await expect(root).toHaveAttribute('data-theme', 'default')
  await panel.getByRole('button', { name: '靛蓝' }).click()
  await panel.getByRole('button', { name: '应用主题' }).click()
  await expect(panel).toBeHidden()
  await page.reload()
  await expect(page.locator('.branding-config-page')).toBeVisible()
  await expect(root).toHaveAttribute('data-theme', 'indigo')
  await page.emulateMedia({ colorScheme: 'dark' })
  await expect(root).toHaveAttribute('data-theme', 'amber')
})

test('任务详情显示资产所属、负责人和未登记组数，未评估时明确显示证据不足', async ({ page }) => {
  const item = {
    id: 'example', name: '登记演示', target: 'example.invalid\npending.invalid', status: 'SUCCESS', statusSource: 'recorded', progress: 100,
    archived: false, archivable: true,
    scanSummary: { complete: true, vulnerabilityConclusion: 'NO_FINDINGS',
      phases: { p: { phase: 'poc', status: 'SKIPPED_NOT_APPLICABLE' } } }
  }
  await page.route('**/api/v1/task/detail', route => route.fulfill({ json: { code: 0, data: item } }))
  await page.route('**/api/v1/task/logs', route => route.fulfill({ json: { code: 0, list: [], total: 0 } }))
  await page.route('**/api/v1/asset/target/registrationAdvice', route => route.fulfill({ json: {
    code: 0, missing: 1, incomplete: false,
    groups: [{ id: 'domain:example.invalid', label: 'example.invalid' }, { id: 'domain:pending.invalid', label: 'pending.invalid' }],
    registrations: [{ label: 'example.invalid', registration: { assetAffiliation: '财务中心', responsiblePerson: '张三' } }]
  } }))
  await openConsole(page, '/task/detail?id=example')
  await expect(page.locator('.registration-review')).toContainText('财务中心')
  await expect(page.locator('.registration-review')).toContainText('张三')
  await expect(page.locator('.registration-review')).toContainText('1 个目标组未登记')
  await expect(page.locator('.assessment-note')).toHaveText('评估证据不足')
  await expect(page.locator('.toolbar-actions').getByRole('button', { name: '归档' })).toBeEnabled()
})

test('任务归档被拒后仅提示一次并重新核对当前列表，不回显服务端原文', async ({ page }) => {
  const item = { id: 'saved-record', name: '历史记录', status: 'COMPLETED', statusSource: 'recorded',
    archived: false, archivable: true, progress: 100 }
  const writes = []
  const reads = []
  await page.route('**/api/v1/task/list', route => {
    reads.push(route.request().postDataJSON())
    const name = writes.length ? '重新核对的历史记录' : item.name
    return route.fulfill({ json: { code: 0, list: [{ ...item, name }], total: 1, availableTags: [] } })
  })
  await page.route('**/api/v1/task/archive', route => {
    writes.push(route.request().postDataJSON())
    return route.fulfill({ status: 403, json: { code: 0, msg: 'private-archive-diagnostic' } })
  })
  await openConsole(page, '/task?status=COMPLETED')
  const row = page.locator('.task-page .el-table__row')
  await expect(row.locator('.record-name')).toHaveText(item.name)
  const action = { name: '归档', exact: true }
  await row.getByRole('button', action).click()
  const before = reads.length
  await page.locator('.el-message-box').getByRole('button', action).click()
  await expect(row.locator('.record-name')).toHaveText('重新核对的历史记录')
  await expect(row.getByRole('button', action)).toBeEnabled()
  await expect(page.locator('.feedback-toast')).toHaveText([zhCN.error.forbidden])
  await expect(page.locator('body')).not.toContainText('private-archive-diagnostic')
  expect(writes).toEqual([{ ids: [item.id] }])
  expect(reads.slice(before)).toEqual([reads[before - 1]])
  expect(reads.at(-1)).toMatchObject({ archived: false, status: 'COMPLETED' })
})

test('任务列表在桌面和手机之间切换时保留选择、时间和行操作', async ({ page }) => {
  const item = {
    id: 'example', name: '示例任务', target: 'example.invalid', status: 'COMPLETED', statusSource: 'recorded', progress: 100, archived: false, archivable: true,
    createTime: '2026-01-20 10:34:56', startTime: '2026-01-20 10:35:12', endTime: '2026-01-20 10:40:03'
  }
  await page.route('**/api/v1/task/list', route => route.fulfill({ json: { code: 0, list: [item], total: 1 } }))
  await page.route(/\/api\/v1\/(worker|organization)\/list$/, route =>
    route.fulfill({ json: { code: 0, list: [], total: 0 } }))
  await openConsole(page, '/task?preview=fantastic')
  const row = page.locator('.task-page .el-table__row')
  await expect(row).toContainText('历史任务已结束')
  const more = row.getByRole('button', { name: '更多' })
  await expect(row.locator('.el-dropdown')).toHaveCount(0)
  await more.press('Enter')
  await expect(page.getByRole('menuitem', { name: '报告', exact: true })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(more).toBeFocused()
  await expect(more).toHaveAttribute('aria-expanded', 'false')
  await expect(page.getByRole('menuitem', { name: '报告', exact: true })).toBeHidden()
  await more.click()
  await expect(more).toHaveAttribute('aria-expanded', 'true')
  await expect(page.getByRole('menuitem', { name: '日志', exact: true })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(more).toHaveAttribute('aria-expanded', 'false')
  await expect(page.getByRole('menuitem', { name: '日志', exact: true })).toBeHidden()
  await expect(more).toBeFocused()
  await row.locator('.el-checkbox').click()
  for (const width of [1440, 1196, 390, 320, 1440]) {
    await page.setViewportSize({ width, height: 900 })
    await expect(row.getByRole('checkbox')).toBeChecked()
    await expect(row.locator('time')).toHaveText([item.createTime, item.startTime, item.endTime])
    await expect(row.getByRole('button', { name: '详情' })).toBeInViewport()
    await expect(row.getByRole('button', { name: '归档' })).toBeInViewport()
    await expect(row.getByRole('button', { name: '删除' })).toHaveCount(0)
    await expect.poll(() => row.evaluate(el => {
      const wrap = el.closest('.el-scrollbar__wrap')
      return wrap.scrollWidth - wrap.clientWidth
    })).toBeLessThanOrEqual(1)
  }

  await row.getByRole('button', { name: '归档' }).click()
  const confirm = page.locator('.el-message-box')
  await expect(confirm).toHaveCSS('width', '420px')
  await page.setViewportSize({ width: 320, height: 640 })
  await expect(confirm).toHaveCSS('width', '288px')
  await expect(confirm.getByRole('button', { name: '归档' })).toBeInViewport({ ratio: 1 })
  await confirm.getByRole('button', { name: '取消' }).click()
  await expect(confirm).toBeHidden()
})

test('桌面长表随视口高度和批量操作栏重新分配空间，分页留在首屏', async ({ page }) => {
  const list = Array.from({ length: 20 }, (_, i) => ({
    id: 'row-' + i, name: '记录 ' + i, status: 'SUCCESS', statusSource: 'recorded',
    progress: 100, archived: false, archivable: true, createTime: '2026-01-20 10:34:56'
  }))
  await page.route('**/api/v1/task/list', route =>
    route.fulfill({ json: { code: 0, list, total: list.length, availableTags: [] } }))
  await page.route(/\/api\/v1\/(worker|organization)\/list$/, route =>
    route.fulfill({ json: { code: 0, list: [], total: 0 } }))
  await page.setViewportSize({ width: 1366, height: 768 })
  await openConsole(page, '/task')
  const card = page.locator('.table-card')
  await expect(card.locator('.el-table__row')).toHaveCount(list.length)
  async function checkLayout() {
    await expect.poll(() => card.evaluate(el => {
      const main = el.closest('main')
      const bottom = main.getBoundingClientRect().bottom - parseFloat(getComputedStyle(main).paddingBottom)
      return Math.abs(el.getBoundingClientRect().bottom - bottom)
    })).toBeLessThanOrEqual(1)
    await expect(card.locator('.pagination')).toBeInViewport({ ratio: 1 })
    const scroll = card.locator('.el-table__body-wrapper .el-scrollbar__wrap')
    expect(await scroll.evaluate(el => el.scrollHeight > el.clientHeight)).toBe(true)
    return (await scroll.boundingBox()).height
  }
  const original = await checkLayout()
  await card.locator('.el-table__row .el-checkbox').first().click()
  await expect(card.locator('.selection-bar')).toBeVisible()
  expect(await checkLayout()).toBeLessThan(original)
  await page.setViewportSize({ width: 1920, height: 1080 })
  expect(await checkLayout()).toBeGreaterThan(original)
})

for (const locale of ['zh-CN', 'en-US']) {
  test(`组织引用缺少权限时只显示本地说明，撤销组织菜单后清除编辑内容（${locale}）`, async ({ page }) => {
    const english = locale === 'en-US'
    const org = { id: '123456789012345678901234', name: 'Fixture department', status: 'enable', revision: 'initial' }
    let detailReads = 0
    await page.addInitScript(lang => localStorage.setItem('locale', lang), locale)
    await page.route('**/api/v1/organization/list', route => route.fulfill({ json: { code: 0, list: [org], total: 1 } }))
    await page.route('**/api/v1/organization/ownership', route => {
      detailReads++
      return english
        ? route.fulfill({ status: 403, json: { msg: 'untranslated detail' } })
        : route.fulfill({ json: { code: 0, data: { code: 403, msg: 'untranslated detail' } } })
    })
    await page.setViewportSize({ width: english ? 1024 : 1366, height: 768 })
    await openConsole(page, '/organization')
    const row = page.locator('.organization-management-page .el-table__row')
    await row.getByRole('button', { name: english ? 'Check ownership' : '核对归属' }).click()
    const dialog = page.getByRole('dialog')
    await expect(dialog.getByTestId('ownership-error')).toContainText(
      english ? 'You do not have permission to perform this action.' : '没有权限执行此操作')
    await expect(page.locator('.el-message')).toHaveCount(0)
    await expect(dialog).not.toContainText('untranslated detail')
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    await expect(row.locator('.org-title')).toHaveText(org.name)
    await row.getByRole('button', { name: english ? 'Edit' : '编辑' }).click()
    await dialog.locator('textarea').first().fill('temporary local note')
    await page.route('**/api/v1/role/menus/sync', route => route.fulfill({ json: {
      code: 0, isAdmin: true, allPaths: ['/dashboard', '/organization'], menuPaths: ['/dashboard']
    } }))
    await page.evaluate(() => window.dispatchEvent(new Event('focus')))
    await expect(page.locator('.access-lost')).toBeVisible()
    await expect(dialog).toHaveCount(0)
    await expect(page.locator('.organization-management-page')).toHaveCount(0)
    expect(detailReads).toBe(1)
  })

  test(`组织列表的固定操作不遮挡创建时间和数字（${locale}）`, async ({ page }) => {
    const org = {
      id: '123456789012345678901234', name: 'ExampleAdministrationDepartment2026', status: 'enable',
      revision: 'initial', createTime: '2026-12-31 23:59:59', description: 'Example description '.repeat(8).trim(),
      businessApps: Array.from({ length: 123 }, (_, n) => 'App ' + n)
    }
    await page.addInitScript(lang => localStorage.setItem('locale', lang), locale)
    await page.route('**/api/v1/organization/list', route => route.fulfill({ json: { code: 0, list: [org], total: 1 } }))
    const table = page.locator('.organization-management-page .el-table')
    const row = table.locator('.el-table__row')
    for (const width of [1024, 1366]) {
      await page.setViewportSize({ width, height: 768 })
      if (width === 1024) await openConsole(page, '/organization')
      else await page.reload()
      await expect(row.locator('.org-id')).toHaveText(org.id)
      await expect(table.locator('.el-loading-mask')).toBeHidden()
      await expect(table.locator('th').nth(4)).toContainText(locale === 'zh-CN' ? '创建时间' : 'Create Time')
      await expect(row.locator('td').nth(1)).toHaveText('123', { useInnerText: true })
      await expect(row.locator('td').nth(4)).toHaveText(org.createTime, { useInnerText: true })
      await page.evaluate(() => document.fonts.ready)
      await expect.poll(() => table.evaluate(el => {
        const scrolling = el.querySelector('.el-table__body-wrapper .el-scrollbar__wrap')
        const visible = [...el.querySelectorAll('th .cell, .org-id, td:nth-child(2) .cell, td:nth-child(5) .cell')]
        return scrolling.scrollLeft === 0 && visible.every(cell => {
          const range = document.createRange()
          range.selectNodeContents(cell)
          const bounds = cell.getBoundingClientRect()
          const lines = [...range.getClientRects()].filter(r => r.width > 0)
          return lines.length > 0 && lines.every(r => r.left >= bounds.left && r.right <= bounds.right &&
            cell.contains(document.elementFromPoint(r.right - 1, r.top + r.height / 2)))
        })
      })).toBe(true)
    }
  })
}

test('管理列表的全文提示可按 Escape 关闭，保持焦点并能重新聚焦打开', async ({ page }) => {
  const text = 'A long description of the organization. '.repeat(5).trim()
  await page.route('**/api/v1/organization/list', route => route.fulfill({ json: {
    code: 0, list: [{ id: 'local', name: 'Example', description: text, status: 'enable', revision: 'initial' }], total: 1
  } }))
  await openConsole(page, '/organization')
  const target = page.locator('.organization-management-page .list-description')
  const tip = page.locator('.full-text-tip').filter({ hasText: text })
  await target.focus()
  await expect(tip).toBeVisible()
  await expect(tip).toHaveText(text)
  await page.keyboard.press('Escape')
  await expect(tip).toBeHidden()
  await expect(target).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(target).not.toBeFocused()
  await page.keyboard.press('Shift+Tab')
  await expect(target).toBeFocused()
  await expect(tip).toBeVisible()
  await page.keyboard.press('Tab')
  await expect(tip).toBeHidden()
})

test('手机顶栏刷新重新请求用户和角色，保留筛选，切换页面后只更新当前页', async ({ page }) => {
  const filters = []
  let roles = 0
  let orgs = 0
  await page.route('**/api/v1/role/list', route => {
    roles++
    return route.fulfill({ json: { code: 0, list: [] } })
  })
  await page.route('**/api/v1/user/list', route => {
    filters.push(route.request().postDataJSON().search)
    return route.fulfill({ json: { code: 0, list: [{ id: '1', username: 'Taylor' + filters.length }], total: 1 } })
  })
  await page.route('**/api/v1/organization/list', route => {
    orgs++
    return route.fulfill({ json: { code: 0, list: [], total: 0 } })
  })
  await page.setViewportSize({ width: 320, height: 720 })
  await openConsole(page, '/user')
  const list = page.locator('.user-management-page')
  await expect(list).toContainText('Taylor1')
  const search = list.locator('.management-toolbar .el-input input')
  await search.fill('Tay')
  await expect(list).toContainText('Taylor2')
  const refresh = page.getByRole('button', { name: '刷新当前页' })
  await expect(refresh).toBeInViewport({ ratio: 1 })
  await refresh.click()
  await expect(list).toContainText('Taylor3')
  await expect(search).toHaveValue('Tay')
  expect(filters).toEqual(['', 'Tay', 'Tay'])
  expect(roles).toBe(2)
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.locator('#navigation').getByText('组织管理', { exact: true }).click()
  await expect.poll(() => orgs).toBe(1)
  await page.keyboard.press('Alt+r')
  await expect.poll(() => orgs).toBe(2)
  expect(filters).toHaveLength(3)
  expect(roles).toBe(2)
})

test('任务列表跨页核对状态来源，刷新超时只读，权限失效清空记录', async ({ page }) => {
  let issue = 0
  const record = { id: '65af3cf895caf0ea34ef75b1', name: '待核对示例', status: 'SUCCESS',
    statusSource: 'inferred', progress: 100, archived: false, archivable: false }
  await page.route(/\/api\/v1\/(worker|organization)\/list$/, route =>
    route.fulfill({ json: { code: 0, list: [], total: 0 } }))
  await page.route('**/api/v1/task/list', route => {
    if (issue) return route.fulfill({ json: { code: issue } })
    const item = route.request().postDataJSON().page === 2
      ? { ...record, name: '第二页草稿', status: 'CREATED', statusSource: 'recorded', progress: 0 }
      : record
    return route.fulfill({ json: { code: 0, list: [item], total: 21, availableTags: [] } })
  })
  await openConsole(page, '/task')
  const row = page.locator('.task-page .el-table__row')
  await expect(row.locator('.task-status')).toHaveText('状态待核对')
  await expect(row.locator('.assessment-note')).toHaveText('暂无最终结论')
  const edit = row.getByRole('button', { name: '编辑' })
  await expect(edit).toHaveCount(0)
  await page.locator('.task-page .el-pager').getByText('2', { exact: true }).click()
  await expect(row).toContainText('第二页草稿')
  await expect(edit).toBeVisible()
  const refresh = page.getByRole('button', { name: '刷新当前页' })
  await expect(page.locator('.refresh-actions button')).toHaveCount(0)
  issue = 504
  await refresh.click()
  await expect(page.locator('.task-read-issue')).toContainText('刷新超时，当前为只读。上次更新时间')
  await expect(row).toContainText('第二页草稿')
  await expect(edit).toHaveCount(0)
  issue = 0
  await refresh.click()
  await expect(page.locator('.task-read-issue')).toHaveCount(0)
  await expect(edit).toBeVisible()
  issue = 500
  await refresh.click()
  await expect(page.locator('.task-read-issue')).toContainText('刷新失败')
  await expect(row).toContainText('第二页草稿')
  await expect(edit).toHaveCount(0)
  issue = 403
  await refresh.click()
  await expect(page.locator('.task-read-issue')).toContainText('无权查看')
  await expect(row).toHaveCount(0)
  await expect(page.locator('.task-page .table-toolbar')).toHaveCount(0)
})

test('首次读取超时不误报空列表，记录、详情与计划均可原地恢复', async ({ page }) => {
  const item = { id: '65af3cf895caf0ea34ef75b1', name: '已存复核记录', status: 'SUCCESS',
    statusSource: 'recorded', progress: 100, archived: false, archivable: false }
  await page.route(/\/api\/v1\/(worker|organization)\/list$/, route =>
    route.fulfill({ json: { code: 0, list: [], total: 0 } }))
  const requests = []
  const response = (key, data) => async route => {
    const timeout = !requests.includes(key)
    requests.push(key)
    if (timeout) return route.fulfill({ status: 504, json: { code: 500 } })
    return route.fulfill({ json: { code: 0, ...data } })
  }
  await page.route('**/api/v1/task/list', response('list', { list: [item], total: 1, availableTags: [] }))
  await page.route('**/api/v1/task/detail', response('detail', { data: item }))
  await page.route('**/api/v1/task/cron/list', response('plans', {
    list: [{ id: 'plan-a', name: '停用的示例计划', status: 'disable', runCount: 0 }], total: 1
  }))
  await openConsole(page, '/task')
  await expect(page.locator('.task-read-issue')).toContainText('任务列表读取超时')
  await page.getByRole('button', { name: '刷新当前页' }).click()
  await expect(page.locator('.task-page .el-table__row')).toContainText(item.name)
  await page.goto('/task/detail?id=' + item.id)
  await expect(page.locator('.detail-error')).toContainText('任务详情读取超时')
  await page.locator('.detail-error button').click()
  await expect(page.locator('.overview-card')).toContainText(item.name)
  await page.goto('/cron-task')
  await expect(page.locator('.read-alert')).toContainText('计划列表读取超时')
  await page.getByRole('button', { name: '刷新当前页' }).click()
  await expect(page.locator('.plan-title')).toHaveText('停用的示例计划')
  expect(requests).toEqual(['list', 'list', 'detail', 'detail', 'plans', 'plans'])
})

test('任务组合查询从详情与报告返回后恢复，刷新不提交未确认的名称，末页消失后仅回退一页', async ({ page }) => {
  const record = { id: 'sample', taskId: 'sample', name: '财务例行检查', status: 'PARTIAL',
    statusSource: 'recorded', progress: 100, archived: false, archivable: true }
  const requests = []
  let total = 101
  const row = page.locator('.task-page .el-table__row')
  await page.route('**/api/v1/organization/list', route => route.fulfill({
    json: { code: 0, list: [{ id: 'org-private', name: '财务部门', status: 'enable' }], total: 1 }
  }))
  await page.route('**/api/v1/task/list', route => {
    const body = route.request().postDataJSON()
    requests.push(body)
    const list = (body.page - 1) * body.pageSize >= total ? [] : [record]
    return route.fulfill({ json: { code: 0, list, total, availableTags: ['内部复核'] } })
  })
  await page.route('**/api/v1/task/detail', route => route.fulfill({ json: { code: 0, data: record } }))
  await page.route('**/api/v1/report/detail', route => route.fulfill({ json: { code: 404 } }))
  await openConsole(page, '/task')
  await expect(row).toBeVisible()
  const search = page.locator('.record-search input')
  await search.fill('财务')
  await page.getByRole('button', { name: '刷新当前页' }).click()
  await expect.poll(() => requests.length).toBe(2)
  expect(requests.at(-1)).not.toHaveProperty('name')
  await search.press('Enter')
  await expect.poll(() => requests.at(-1).name).toBe('财务')
  async function select(selector, label) {
    await page.locator(selector).click()
    await page.getByRole('option', { name: label }).click()
    await page.keyboard.press('Escape')
    await expect(row).toBeVisible()
  }
  await select('.record-filters .el-select >> nth=0', '部分完成')
  await select('.record-filters .el-select >> nth=1', '财务部门')
  await select('.record-filters .el-select >> nth=2', '内部复核')
  await select('.task-page .el-pagination__sizes', /50/)
  await page.locator('.task-page .el-pager').getByText('3', { exact: true }).click()
  const expected = { archived: false, page: 3, pageSize: 50, name: '财务', status: 'PARTIAL', orgId: 'org-private', tags: ['内部复核'] }
  async function restored() {
    await expect(row).toBeVisible()
    await expect(search).toHaveValue('财务')
    await expect(page.locator('.task-page .el-pager li.is-active')).toHaveText('3')
    expect(requests.at(-1)).toEqual(expected)
    expect(decodeURIComponent(page.url())).not.toMatch(/财务|org-private|内部复核/)
  }
  await restored()
  const detail = row.getByRole('button', { name: '详情', exact: true })
  await detail.press('Enter')
  await expect(page.locator('.task-detail-page .task-title')).toBeVisible()
  await expect(page.locator('.detail-toolbar > button')).toBeFocused()
  await page.goBack()
  await restored()
  await expect(detail).toBeFocused()
  await row.getByRole('button', { name: '详情' }).click()
  await page.locator('.toolbar-actions').getByRole('button', { name: '报告' }).click()
  await page.getByRole('button', { name: '返回任务详情' }).click()
  await page.locator('.detail-toolbar').getByRole('button', { name: '返回' }).click()
  await restored()
  await page.reload()
  await restored()
  await row.getByRole('button', { name: '更多' }).click()
  await page.getByRole('menuitem', { name: '报告', exact: true }).click()
  await page.getByRole('button', { name: '返回任务列表' }).click()
  await restored()
  const before = requests.length
  total = 100
  await page.getByRole('button', { name: '刷新当前页' }).click()
  await expect(page.locator('.task-page .el-pager li.is-active')).toHaveText('2')
  expect(requests.slice(before)).toEqual([expected, { ...expected, page: 2 }])
  await page.locator('.record-filters .filter-reset').click()
  await expect.poll(() => requests.at(-1)).toEqual({ archived: false, page: 1, pageSize: 50 })
  await expect(search).toHaveValue('')
  await expect(page).toHaveURL(/\/task\?pageSize=50$/)
})

test('任务列表仅保留仍可归档的选中项，跨页清空选择，失去权限清空筛选', async ({ page }) => {
  const record = { status: 'SUCCESS', statusSource: 'recorded', progress: 100, archived: false, archivable: true }
  const first = { ...record, id: 'first', name: '第一条' }
  const second = { ...record, id: 'second', name: '第二条' }
  let data = [first, second]
  let denied = false
  await page.route('**/api/v1/task/list', route => route.fulfill({
    json: denied ? { code: 403 } : { code: 0, list: data, total: 21, availableTags: [] }
  }))
  await openConsole(page, '/task')
  const rows = page.locator('.task-page .el-table__row')
  const selection = page.locator('.task-page .selection-bar')
  const refresh = page.getByRole('button', { name: '刷新当前页' })
  await expect(rows).toHaveCount(2)
  await page.locator('.task-page .el-table__header .el-checkbox').click()
  await expect(selection).toContainText('本页已选 2 条')
  data = [{ ...second, archivable: false }, first]
  await refresh.click()
  await expect(selection).toContainText('本页已选 1 条')
  await expect(rows.nth(0).getByRole('checkbox')).toBeDisabled()
  await expect(rows.nth(1).getByRole('checkbox')).toBeChecked()
  await page.locator('.task-page .el-pager').getByText('2', { exact: true }).click()
  await expect(selection).toHaveCount(0)
  const search = page.locator('.record-search input')
  await search.fill('保密条件')
  await page.locator('.record-search button').click()
  await expect(page).toHaveURL(/filters=[a-f0-9]{24}/)
  await expect(rows).toHaveCount(2)
  expect(await page.evaluate(() => JSON.stringify(sessionStorage))).toContain('保密条件')
  denied = true
  await refresh.click()
  await expect(page.locator('.task-read-issue')).toContainText('无权查看')
  expect(await page.evaluate(() => JSON.stringify(sessionStorage))).not.toContain('保密条件')
  await expect(rows).toHaveCount(0)
  await expect(search).toHaveCount(0)
})

test('任务筛选无法写入时在当前页面可用，返回后提示条件丢失并回到第一页', async ({ page }) => {
  await page.addInitScript(() => {
    const write = Storage.prototype.setItem
    Storage.prototype.setItem = function (key, value) {
      if (this === sessionStorage) throw new Error('Unavailable')
      write.call(this, key, value)
    }
  })
  const requests = []
  const record = { id: 'sample', name: '记录', status: 'SUCCESS', statusSource: 'recorded', archived: false }
  await page.route('**/api/v1/task/list', route => {
    requests.push(route.request().postDataJSON())
    return route.fulfill({ json: { code: 0, list: [record], total: 21, availableTags: [] } })
  })
  await page.route('**/api/v1/task/detail', route => route.fulfill({ json: { code: 0, data: record } }))
  await openConsole(page, '/task')
  const search = page.locator('.record-search input')
  await search.fill('内部条件')
  await search.press('Enter')
  await expect(page.locator('.filter-hints')).toContainText('无法保存筛选')
  await page.locator('.task-page .el-pager').getByText('2', { exact: true }).click()
  await expect.poll(() => requests.at(-1)).toMatchObject({ name: '内部条件', page: 2 })
  await page.locator('.task-page .record-name').click()
  await page.locator('.detail-toolbar').getByRole('button', { name: '返回' }).click()
  await expect(page.locator('.filter-hints')).toContainText('无法恢复原筛选')
  await expect(page.locator('.task-page .record-name')).toBeVisible()
  expect(requests.at(-1)).toEqual({ archived: false, page: 1, pageSize: 20 })
})

test('任务草稿首次校验聚焦名称，留在此页保留修改，确认放弃后恢复列表条件', async ({ page }) => {
  const record = { id: '65af3cf895caf0ea34ef75b1', name: '草稿名称', status: 'CREATED',
    statusSource: 'recorded', archived: false, draftRevision: 0 }
  await page.route('**/api/v1/task/list', route => route.fulfill({
    json: { code: 0, list: [record], total: 21, availableTags: [] }
  }))
  await page.route(/\/api\/v1\/(worker|organization)\/list$/, route =>
    route.fulfill({ json: { code: 0, list: [], total: 0 } }))
  await page.route('**/api/v1/task/detail', route => route.fulfill({ json: { code: 0, data: record } }))
  await openConsole(page, '/task?status=CREATED&page=2')
  await page.locator('.task-row-actions').getByRole('button', { name: '编辑' }).click()
  const name = page.locator('.record-identity input').first()
  await expect(name).toHaveValue('草稿名称')
  await name.fill('')
  await page.locator('.task-form .form-actions').getByRole('button', { name: '保存' }).click()
  await expect(name).toBeFocused()
  await name.fill('尚未保存')
  const back = page.locator('.task-create-page .page-header button')
  await back.click()
  await page.getByRole('button', { name: '留在此页' }).click()
  await expect(name).toHaveValue('尚未保存')
  await back.click()
  await page.getByRole('button', { name: '放弃更改' }).click()
  await expect(page).toHaveURL(/\/task\?status=CREATED&page=2$/)
  await expect(page.locator('.el-pager li.is-active')).toHaveText('2')
})

test('跨标签页切换账号时清除旧草稿、离开弹窗和保存栏，保留新登录且不写入', async ({ page, baseURL }) => {
  const record = { id: '65af3cf895caf0ea34ef75b1', name: '旧账号的季度草稿', tags: ['甲组旧标签'],
    status: 'CREATED', statusSource: 'recorded', archived: false, draftRevision: 3 }
  const requests = []
  await page.route(/\/api\/v1\/(task|organization)\//, route => {
    const path = new URL(route.request().url()).pathname
    requests.push(path)
    if (path === '/api/v1/task/detail') return route.fulfill({ json: { code: 0, data: record } })
    if (path === '/api/v1/task/list' || path === '/api/v1/organization/list') {
      return route.fulfill({ json: { code: 0, list: [], total: 0 } })
    }
    return route.abort()
  })
  await openConsole(page, '/task/edit/' + record.id)
  const name = page.locator('.record-identity input')
  const unsaved = '只存在旧标签页的改名'
  await expect(name).toHaveValue(record.name)
  await name.fill(unsaved)
  await expect(page.locator('.review-name')).toHaveText(unsaved)
  await expect(page.locator('.form-actions').getByRole('button', { name: '保存', exact: true })).toBeEnabled()
  await page.locator('.task-create-page .page-header button').click()
  await expect(page.locator('.el-message-box').getByRole('button', { name: '放弃更改' })).toBeVisible()

  // 同源空白页只写入虚构登录信息，浏览器自然派发 storage 事件，无需访问登录接口。
  const nextLogin = { token: 'fixture-b', userId: 'sample-b', username: 'Morgan', role: 'viewer',
    menuPaths: '["/dashboard"]', managedPaths: '["/task","/dashboard"]', 'cscan:login-session': 'session-b' }
  const otherTab = await page.context().newPage()
  try {
    await otherTab.route('**/*', route => route.fulfill({ contentType: 'text/html', body: '<title>Fixture</title>' }))
    await otherTab.goto(baseURL)
    await otherTab.evaluate(login => { Object.assign(localStorage, login) }, nextLogin)
    await expect(page.locator('.session-changed')).toContainText('已清除本页内容')
    await expect(page.locator('.task-create-page, .record-workspace, .save-review, .form-actions, .el-message-box')).toHaveCount(0)
    await expect(page.locator('body')).not.toContainText(/旧账号的季度草稿|只存在旧标签页的改名|甲组旧标签/)
    const stored = await otherTab.evaluate(keys => Object.fromEntries(keys.map(key => [key, localStorage.getItem(key)])),
      Object.keys(nextLogin))
    expect(stored).toEqual(nextLogin)
    expect(requests.sort()).toEqual(['/api/v1/organization/list', '/api/v1/task/detail', '/api/v1/task/list'])
  } finally { await otherTab.close() }
})

test('手机上草稿保存回执缺失时，折叠的核对栏仍提示先核对，保留只读输入', async ({ page }) => {
  const id = '65af3cf895caf0ea34ef75b1'
  const data = { id, name: '财务复核', status: 'CREATED', statusSource: 'recorded', archived: false, draftRevision: 0 }
  let saves = 0
  await page.setViewportSize({ width: 390, height: 844 })
  await page.route(/\/api\/v1\/(task|organization)\/list$/, route => route.fulfill({
    json: { code: 0, list: [], total: 0, availableTags: [] }
  }))
  await page.route('**/api/v1/task/detail', route => route.fulfill({ json: { code: 0, data } }))
  await page.route('**/api/v1/task/update', route => {
    saves++
    return route.fulfill({ json: {} })
  })
  await openConsole(page, '/task/edit/' + id)
  const name = page.locator('.record-identity input')
  const save = page.locator('.task-form .form-actions').getByRole('button', { name: '保存', exact: true })
  await name.fill('等待核对')
  await save.click()
  await expect(page.locator('.review-body')).toBeHidden()
  await expect(page.locator('.save-review [role="alert"]')).toContainText('无法确认是否已保存')
  await expect(page.locator('.form-actions')).toContainText('避免重复提交')
  await expect(name).toHaveValue('等待核对')
  await expect(name).toBeDisabled()
  await expect(save).toBeDisabled()
  await page.locator('.form-actions').getByRole('button', { name: '返回列表' }).click()
  await page.getByRole('button', { name: '留在此页' }).click()
  await expect(name).toHaveValue('等待核对')
  expect(saves).toBe(1)
})

test('旧草稿缺少其他必填信息时可以单独改名，纯空白被拦截且名称去除首尾空白', async ({ page }) => {
  const id = '65af3cf895caf0ea34ef75b1'
  const record = { id, name: '历史草稿', status: 'CREATED', statusSource: 'recorded', archived: false, draftRevision: 3 }
  const writes = []
  await page.route(/\/api\/v1\/(task|organization)\/list$/, route => route.fulfill({
    json: { code: 0, list: [], total: 0, availableTags: [] }
  }))
  await page.route('**/api/v1/task/detail', route => route.fulfill({ json: { code: 0, data: record } }))
  await page.route('**/api/v1/task/update', route => {
    writes.push(route.request().postDataJSON())
    return route.fulfill({ json: { code: 0 } })
  })
  await openConsole(page, '/task/edit/' + id)
  const name = page.locator('.record-identity input')
  const save = page.locator('.task-form .form-actions').getByRole('button', { name: '保存' })
  await name.fill('  　 ')
  await save.click()
  await expect(name).toBeFocused()
  await expect(page.locator('.record-identity .el-form-item__error')).toHaveText('请输入任务名称')
  expect(writes).toEqual([])
  await name.fill('  财务复核　')
  await expect(page.locator('.review-name')).toHaveText('财务复核')
  await save.click()
  await expect(page).toHaveURL(/\/task$/)
  expect(writes).toEqual([{ id, draftRevision: 3, name: '财务复核' }])
})

test('任务详情在进度满格时解释实际检查范围，窄屏下完整显示', async ({ page }) => {
  const record = {
    id: 'sample', name: '阶段覆盖示例', status: 'PARTIAL', statusSource: 'recorded', archived: false,
    progress: 100, subTaskCount: 6, subTaskDone: 6,
    scanSummary: { outcome: 'PARTIAL', warningCodes: ['coverage_incomplete'], phases: {
      sample: { phase: 'poc', status: 'PARTIAL', coverage: { input: 6, attempted: 3, succeeded: 3, uncovered: 3 } }
    } }
  }
  await page.route('**/api/v1/task/detail', route => route.fulfill({ json: { code: 0, data: record } }))
  await openConsole(page, '/task/detail?id=sample')
  const alert = page.locator('.overview-card [role=alert]')
  await expect(alert).toContainText('漏洞扫描已覆盖 3/6 个资产，3 个未覆盖')
  await expect(alert).toContainText('100% 表示所有子任务均已结束')
  await expect(page.locator('.progress-value')).toHaveText('100%')
  for (const width of [1280, 320]) {
    await page.setViewportSize({ width, height: 800 })
    await expect(alert).toBeVisible()
    await expect.poll(() => alert.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
  }
})

test('任务记录、详情和定时计划的英文长名称在六档宽度下可读，键盘可打开并返回', async ({ page }) => {
  const name = 'Records-'.repeat(21)
  const record = { id: 'sample', name, status: 'PARTIAL', statusSource: 'recorded', archived: false, progress: 100 }
  const plan = { id: 'plan-a', name, status: 'disable', runCount: 0 }
  let list = [record]
  await page.route('**/api/v1/task/list', route => route.fulfill({ json: { code: 0, list, total: list.length, availableTags: [] } }))
  await page.route('**/api/v1/task/detail', route => route.fulfill({ json: { code: 0, data: record } }))
  await page.route('**/api/v1/task/cron/list', route => route.fulfill({ json: { code: 0, list: [plan], total: 1 } }))
  await page.addInitScript(() => { localStorage.setItem('locale', 'en-US') })
  await page.route('**/api/v1/theme/config/get', route => route.fulfill({ json: { code: 0, config: { theme: 'dark', themeStyle: 'console' } } }))
  async function checkWidths(selector) {
    const heading = page.locator(selector)
    await expect(heading).toHaveText(name)
    await expect(page.locator('html')).toHaveClass(/\bdark\b/)
    for (const width of [1920, 1440, 1196, 768, 390, 320]) {
      await page.setViewportSize({ width, height: 900 })
      await expect(heading).toBeVisible()
      await expect.poll(() => page.evaluate(() => {
        const selectors = 'body, main, .table-card, .record-filters, .el-table__body-wrapper .el-scrollbar__wrap, .detail-toolbar, .task-title, .plan-name .cell'
        return [...document.querySelectorAll(selectors)].filter(el => el.scrollWidth > el.clientWidth + 1).map(el => el.className)
      })).toEqual([])
    }
  }
  await openConsole(page, '/task')
  await checkWidths('.record-name')
  await page.locator('.record-name').press('Enter')
  await checkWidths('.task-title')
  await expect(page.locator('.detail-toolbar > button')).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page.locator('.record-name')).toHaveText(name)
  await expect(page.locator('.record-name')).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page.locator('.detail-toolbar > button')).toBeFocused()
  list = [{ ...record, id: 'replacement' }]
  await page.keyboard.press('Enter')
  await expect(page.locator('.record-name')).toHaveText(name)
  await expect(page.locator('.task-page h1')).toBeFocused()
  await page.goto('/cron-task')
  await checkWidths('.plan-title')
  await expect(page.locator('.plan-times dd').last()).toHaveText('0')
})

test('草稿的保存前核对会随名称和登记刷新，冲突保留输入，提交只包含修改字段', async ({ page }) => {
  const id = '65af3cf895caf0ea34ef75b1'
  const record = { id, name: '财务复核', orgId: 'sample-a', tags: ['季度'], target: 'sample.invalid',
    draftRevision: 2, status: 'CREATED', statusSource: 'recorded', archived: false, config: JSON.stringify({ name: '过时名称' }) }
  const writes = []
  await page.route('**/api/v1/task/list', route => route.fulfill({ json: { code: 0, list: [] } }))
  await page.route('**/api/v1/organization/list', route => route.fulfill({
    json: { code: 0, list: [{ id: 'sample-a', name: '财务中心', status: 'enable' }] }
  }))
  await page.route('**/api/v1/task/detail', route => route.fulfill({ json: { code: 0, data: record } }))
  await page.route('**/api/v1/asset/target/registrationAdvice', route => route.fulfill({
    json: { code: 0, registrations: [], missing: 1, incomplete: false, serverTime: Date.now() }
  }))
  await page.route('**/api/v1/task/update', route => {
    writes.push(route.request().postDataJSON())
    return route.fulfill({ json: { code: 409 } })
  })
  await openConsole(page, '/task/edit/' + id)
  const sidebar = page.locator('.save-review')
  const name = page.locator('.record-identity input')
  const save = page.locator('.task-form .form-actions').getByRole('button', { name: '保存' })
  await expect(name).toHaveValue(record.name)
  await expect(save).toBeDisabled()
  await expect(sidebar.locator('.review-state')).toContainText(zhCN.task.reviewAttention)
  await expect(sidebar).toContainText('财务中心')
  await expect(sidebar).not.toContainText(record.orgId)
  await name.fill('财务复核二')
  await expect(sidebar.locator('.review-original')).toHaveText(record.name)
  await expect(sidebar.locator('.review-name')).toHaveText('财务复核二')
  await expect(sidebar.locator('.change-label')).toHaveText('任务名称')
  for (const width of [1440, 1196, 768, 390, 320]) {
    await page.setViewportSize({ width, height: 920 })
    if (width === 1440) {
      const formBox = await page.locator('.create-card').boundingBox()
      expect((await sidebar.boundingBox()).x).toBeGreaterThan(formBox.x + formBox.width)
    }
    await expect.poll(() => page.locator('.record-workspace').evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
  }
  const toggle = sidebar.locator('.toggle-review')
  await expect(sidebar.locator('.review-body')).toBeHidden()
  await toggle.press('Enter')
  await expect(sidebar.locator('.review-body')).toBeVisible()
  await expect(toggle).toBeFocused()
  await page.setViewportSize({ width: 1440, height: 920 })
  await expect(toggle).toBeHidden()
  await expect(sidebar.getByRole('heading')).toBeFocused()
  await page.setViewportSize({ width: 320, height: 920 })
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
  await save.click()
  await expect(sidebar).toContainText('版本冲突')
  expect(writes).toEqual([{ id, name: '财务复核二', draftRevision: 2 }])
  await expect(name).toBeDisabled()
  await expect(name).toHaveValue('财务复核二')
  await expect(save).toBeDisabled()
})

test('草稿覆盖风险须按本次输入确认，窄屏键盘可核对且修改后立即失效', async ({ page }) => {
  const id = '65af3cf895caf0ea34ef75b1'
  await page.route(/\/api\/v1\/(task|organization)\/list$/, route =>
    route.fulfill({ json: { code: 0, list: [], total: 0 } }))
  await page.route('**/api/v1/task/detail', route => route.fulfill({ json: { code: 0, data: {
    id, status: 'CREATED', statusSource: 'recorded', archived: false, name: '旧版复核', draftRevision: 2,
    config: '{"legacyNote":"匿名旧记录"}'
  } } }))
  await page.route('**/api/v1/asset/target/registrationAdvice', route => route.fulfill({
    json: { code: 0, missing: 1, registrations: [], incomplete: false, serverTime: Date.now() }
  }))
  await page.setViewportSize({ width: 320, height: 844 })
  await openConsole(page, '/task/edit/' + id)
  const editor = page.locator('.task-form')
  const check = editor.locator('.overwrite-review input')
  const save = editor.locator('.form-actions').getByRole('button', { name: '保存', exact: true })
  const input = editor.locator('.record-identity input')
  await expect(check).toHaveCount(0)
  await editor.locator('textarea').fill('旧记录占位')
  await expect(check).toBeVisible()
  await expect(check).toHaveAccessibleName('我已核对修改后的范围。')
  await expect(check).toHaveAccessibleDescription('范围已修改。保存时会保留原有扫描配置，请核对新范围。')
  await expect(save).toBeDisabled()
  await check.press('Space')
  const error = editor.locator('.el-form-item__error')
  await expect(error).toBeVisible()
  await expect.poll(() => editor.evaluate(form => {
    const lastError = form.querySelector('.el-form-item__error').getBoundingClientRect()
    return form.querySelector('.form-actions').getBoundingClientRect().top - lastError.bottom
  })).toBeGreaterThanOrEqual(8)
  await expect(check).toBeChecked()
  await expect(save).toBeEnabled()
  await expect.poll(() => editor.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
  await input.fill('旧版复核的补充说明')
  await expect(check).not.toBeChecked()
  await expect(save).toBeDisabled()
  await editor.locator('textarea').fill('')
  await expect(check).toHaveCount(0)
  await expect(save).toBeEnabled()
})

test.describe('停用计划单独改名', () => {
  const id = '65af3cf895caf0ea34ef75b3'
  const nameRevision = 'a'.repeat(64)
  const name = '季度复核乙组'
  const expectedWrites = [{ method: 'POST', path: '/api/v1/task/cron/rename', body: { id, name, nameRevision } }]

  async function editName(page, { code = 0, missingRevision = false } = {}) {
    const plan = { id, name: '匿名旧计划', taskType: 'scan', status: 'disable', runCount: 8 }
    const writes = []
    await page.route(/\/api\/v1\/(task\/template|organization)\/list$/, route =>
      route.fulfill({ json: { code: 0, list: [], total: 0 } }))
    await page.route('**/api/v1/task/cron/**', route => {
      const request = route.request()
      const url = new URL(request.url())
      const path = url.pathname + url.search
      if (path === '/api/v1/task/cron/detail') {
        const data = missingRevision ? plan : { ...plan, nameRevision }
        return route.fulfill({ json: { code: 0, data } })
      }
      if (path === '/api/v1/task/cron/list') {
        return route.fulfill({ json: { code: 0, list: [plan], total: 1 } })
      }
      // /save 及其他未声明接口交给全局拦截器拒绝并使测试失败。
      if (path !== '/api/v1/task/cron/rename') return route.fallback()
      const body = request.postDataJSON()
      writes.push({ method: request.method(), path, body })
      if (code === 0) plan.name = body.name
      return route.fulfill({ json: { code, msg: code === 0 ? '名称已更新' : '版本冲突' } })
    })
    await openConsole(page, '/cron-task/edit/' + id)
    const input = page.locator('.record-identity input')
    const actions = page.locator('.cron-task-form .form-actions')
    const save = actions.getByRole('button', { name: '保存', exact: true })
    await expect(input).toHaveValue(plan.name)
    await expect(save).toBeDisabled()
    await input.fill('  ' + name + '　')
    await expect(page.locator('.review-original')).toHaveText(plan.name)
    await expect(page.locator('.review-name')).toHaveText(name)
    await expect(page.locator('.change-label')).toHaveText('计划名称')
    expect(writes).toEqual([])
    return { input, actions, save, writes }
  }

  test('仅提交名称和版本，成功后列表保留停用状态与原有统计', async ({ page }) => {
    const { actions, save, writes } = await editName(page)
    await expect(actions).toContainText('只更新计划名称。原有配置和启用或停用状态保持不变。')
    await save.click()
    await expect(page).toHaveURL(/\/cron-task$/)
    await expect(page.locator('.plan-title')).toHaveText(name)
    await expect(page.locator('.plan-switch')).toContainText('已禁用')
    await expect(page.locator('.plan-times dd').last()).toHaveText('8')
    expect(writes).toEqual(expectedWrites)
  })

  test('版本冲突后保留只读输入，禁止重复保存', async ({ page }) => {
    const { input, save, writes } = await editName(page, { code: 409 })
    const pending = await input.inputValue()
    await save.click()
    await expect(page.locator('.save-review')).toContainText('版本冲突')
    await expect(page).toHaveURL('/cron-task/edit/' + id)
    await expect(input).toHaveValue(pending)
    await expect(input).toBeDisabled()
    await expect(save).toBeDisabled()
    expect(writes).toEqual(expectedWrites)
  })

  test('旧详情缺少名称版本时提示重新打开并禁用保存', async ({ page }) => {
    const { actions, save, writes } = await editName(page, { missingRevision: true })
    await expect(actions).toContainText('缺少有效的记录版本，无法单独改名。请返回列表重新打开。')
    await expect(save).toBeDisabled()
    expect(writes).toEqual([])
  })

  test('旧详情只给名称版本时禁止整份覆盖，撤销其他改动后仍可单独改名', async ({ page }) => {
    await page.route(/\/api\/v1\/(task\/template|organization)\/list$/, route =>
      route.fulfill({ json: { code: 0, list: [], total: 0 } }))
    await page.route('**/api/v1/asset/target/registrationAdvice', route => route.fulfill({
      json: { code: 0, missing: 1, registrations: [], incomplete: false, serverTime: Date.now() }
    }))
    await page.route('**/api/v1/task/cron/detail', route => route.fulfill({ json: { code: 0, data: {
      id, name: '匿名旧计划', nameRevision, status: 'disable', taskType: 'scan', config: '{}'
    } } }))
    await openConsole(page, '/cron-task/edit/' + id)
    const editor = page.locator('.cron-task-form')
    const actions = editor.locator('.form-actions')
    const save = actions.getByRole('button', { name: '保存', exact: true })
    await editor.locator('.record-identity input').fill(name)
    await expect(save).toBeEnabled()
    const input = editor.locator('textarea').first()
    await input.fill('匿名旧记录占位')
    await expect(actions).toContainText('无法核实计划版本，已禁止整份保存')
    await expect(save).toBeDisabled()
    await expect(actions.locator('.overwrite-review')).toHaveCount(0)
    await input.fill('')
    await expect(actions).toContainText('只更新计划名称')
    await expect(save).toBeEnabled()
  })

  test('旧配置损坏时仅提供改名，英文窄屏保留限制提示，接口不存在时不退回整表保存', async ({ page }) => {
    const writes = []
    const record = { id, name: 'Quarterly review', status: 'disable', taskType: 'scan', nameRevision, config: 'legacy::private' }
    await page.addInitScript(() => { localStorage.setItem('locale', 'en-US') })
    await page.route('**/api/v1/theme/config/get', route =>
      route.fulfill({ json: { code: 0, config: { theme: 'dark', themeStyle: 'console' } } }))
    // 只能改名时无需组织与模板选项，任何额外读取均由默认拦截器拒绝。
    await page.route('**/api/v1/task/cron/detail', route => route.fulfill({ json: { code: 0, data: record } }))
    await page.route('**/api/v1/task/cron/rename', route => {
      writes.push(route.request().postDataJSON())
      return route.fulfill({ status: 404, json: { code: 404 } })
    })
    await openConsole(page, '/cron-task/edit/' + id)
    await expect(page.locator('html')).toHaveClass(/\bdark\b/)
    const recordForm = page.locator('.record-workspace')
    const fields = recordForm.locator('input, textarea')
    await expect(fields).toHaveCount(1)
    await expect(fields).toHaveValue(record.name)
    const next = 'Review'.repeat(36)
    await fields.fill(next)
    await expect(recordForm).not.toContainText(record.config)
    await expect(recordForm).not.toContainText(nameRevision)
    for (const width of [1920, 1440, 1196, 768, 390, 320]) {
      await page.setViewportSize({ width, height: 844 })
      await expect(recordForm.locator('.review-state')).toBeVisible()
      await expect(recordForm.locator('.review-state')).toContainText('only change the schedule name')
      await expect.poll(() => recordForm.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
    }
    await recordForm.getByRole('button', { name: 'Expand' }).press('Enter')
    await expect(recordForm.locator('.review-original')).toHaveText(record.name)
    await expect(recordForm.locator('.review-name')).toHaveText(next)
    const save = recordForm.getByRole('button', { name: 'Save', exact: true })
    await save.press('Enter')
    await expect(recordForm.locator('[role=alert]')).toContainText('could not be found')
    await expect(fields).toBeDisabled()
    await expect(save).toBeDisabled()
    await recordForm.getByRole('button', { name: 'Back to list' }).press('Enter')
    await page.getByRole('button', { name: 'Stay on this page' }).click()
    await expect(fields).toHaveValue(next)
    expect(writes).toEqual([{ id, name: next, nameRevision }])
  })
})

test('定时计划的核对只显示登记状态和本次变更，归档详情按写入逆序显示', async ({ page }) => {
  const id = '65af3cf895caf0ea34ef75b2'
  await page.route(/\/api\/v1\/(task\/template|organization)\/list$/, route =>
    route.fulfill({ json: { code: 0, list: [], total: 0 } }))
  await page.route('**/api/v1/task/cron/detail', route => route.fulfill({ json: {
    code: 0, data: { id, name: '财务复核', status: 'disable', taskType: 'scan' }
  } }))
  const events = [
    { at: '2026-06-18T11:31:05.112Z', fromArchived: true, toArchived: false },
    { at: '2026-06-18T11:30:01Z', fromArchived: false, toArchived: true }
  ]
  await page.route('**/api/v1/task/detail', route => route.fulfill({ json: {
    code: 0, data: { id, name: '归档历史', status: 'SUCCESS', statusSource: 'recorded', archived: false,
      archiveHistory: { recordedCount: 2, truncated: false, events } }
  } }))
  await openConsole(page, '/cron-task/edit/' + id)
  await expect(page.locator('.review-result')).toContainText('启用或停用状态保持不变')
  await page.locator('.record-identity input').fill(' 　')
  await page.locator('.record-identity input').press('Tab')
  await expect(page.locator('.record-identity .el-form-item__error')).toHaveText('请输入定时任务名称')
  await page.locator('.record-identity input').fill('复核二')
  await expect(page.locator('.change-label')).toHaveText('计划名称')
  await page.locator('.record-identity input').fill('财务复核')
  await expect(page.locator('.review-changes')).toContainText('暂未修改')
  await page.goto('/task/detail?id=' + id)
  await expect(page.locator('.archive-history')).toHaveAttribute('data-state', 'recent')
  await expect(page.locator('.archive-events li span')).toHaveText(['恢复', '归档'])
  await expect(page.locator('.archive-events time').first()).toHaveText('2026-06-18 11:31:05.112 UTC')
  await page.setViewportSize({ width: 320, height: 880 })
  await expect.poll(() => page.locator('.archive-history').evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
})

test('任务编辑旧书签读取已结束记录时不进入新建表单', async ({ page }) => {
  const id = '65af3cf895caf0ea34ef75b1'
  await page.route('**/api/v1/task/detail', route =>
    route.fulfill({ json: { code: 0, data: { id, statusSource: 'recorded', status: 'SUCCESS', archived: false } } }))
  await openConsole(page, '/task/create?id=' + id)
  await expect(page).toHaveURL(new RegExp('/task/edit/' + id + '$'))
  await expect(page.locator('.task-create-page .el-alert')).toContainText('待启动')
  await expect(page.locator('.create-card')).toHaveCount(0)
})

test('页签菜单可切换并关闭其他页面', async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem('cscan:appearance', JSON.stringify({ homePinned: true }))
  })
  await openConsole(page)
  await page.locator('#navigation').getByText('系统管理', { exact: true }).click()
  await page.locator('#navigation').getByText('外观配置').click()
  const options = page.getByRole('button', { name: '标签页菜单' })
  await options.click()
  await page.locator('.tab-options').getByRole('menuitem', { name: '个人中心' }).click()
  await expect(page).toHaveURL('/profile')
  await options.click()
  await page.getByRole('menuitem', { name: '关闭其他标签' }).click()
  await expect(page.locator('.visit-tab a')).toHaveText(['工作台', '个人中心'])
})

for (const [path, role, result] of [
  ['/worker-logs', 'viewer', 'denied'],
  ['/settings-notify', 'viewer', 'denied'],
  ['/settings-notify', 'admin', 'denied'],
  ['/settings-notify', 'superadmin', 'missing-path'],
  ['/settings-notify', 'custom', 'missing-list'],
  ['/settings-notify', 'custom', 'unavailable'],
  ['/settings-notify', 'custom', 'recovered'],
  ['/settings-notify', 'custom', 'allowed']
]) {
  test(`旧管理员缓存不能替代本次授权 ${path} ${role} ${result}`, async ({ page }) => {
    const allPaths = ['/dashboard', '/settings-notify', '/worker-logs']
    const menuPaths = allPaths.slice(1)
    const expectedChecks = ['denied', 'allowed'].includes(result) ? 1 : 2
    await page.addInitScript(({ role, allPaths, menuPaths }) => Object.assign(localStorage, {
      token: 'permission-fixture', username: 'Taylor', userId: 'sample', role, isAdmin: '1',
      menuPaths: JSON.stringify(menuPaths), managedPaths: JSON.stringify(allPaths),
      'cscan:stars:sample': JSON.stringify(menuPaths), 'cscan:tabs:sample': JSON.stringify(menuPaths)
    }), { role, allPaths, menuPaths })
    await page.route('**/api/v1/user/profile/get', route => route.fulfill({ json: {
      code: 0, username: 'Taylor', status: 'enable', id: 'sample', role
    } }))
    const requests = []
    const pending = Promise.withResolvers()
    let checks = 0
    let checked = false
    await page.route('**/api/v1/role/menus/sync', async route => {
      const attempt = ++checks
      await pending.promise
      checked = true
      const failed = result === 'unavailable' || (result === 'recovered' && attempt === 1)
      return route.fulfill({ json: failed ? { code: 500 }
        : result === 'missing-path' ? { code: 0, allPaths: ['/dashboard'], menuPaths, isAdmin: true }
        : result === 'missing-list' ? { code: 0, allPaths, isAdmin: true }
        : { code: 0, allPaths, menuPaths, isAdmin: result === 'allowed' || result === 'recovered' } })
    })
    await page.route(/\/api\/v1\/(notify|container)\//, route => {
      requests.push({ checked, path: new URL(route.request().url()).pathname })
      return route.fulfill({ json: { code: 0, list: [], dates: [] } })
    })
    await page.goto(path)
    try {
      await expect.poll(() => checks).toBe(1)
      expect(requests).toEqual([])
      await expect(page.locator('.page-crumb')).toHaveCount(0)
    } finally {
      pending.resolve()
    }
    await expect(page.locator('.page-crumb')).toBeVisible()
    await expect.poll(() => checks).toBe(expectedChecks)
    await expect.poll(() => page.evaluate(() => localStorage.getItem('isAdmin')))
      .toBe(result === 'allowed' || result === 'recovered' ? '1' : '0')
    if (result === 'allowed') {
      await expect(page).toHaveURL(path)
      await expect.poll(() => requests.length).toBeGreaterThan(0)
      expect(requests.every(request => request.checked)).toBe(true)
    } else {
      expect(requests).toEqual([])
      await expect(page).toHaveURL('/profile')
      await expect(page.locator('.tabs-list a')).toHaveText(['个人中心'])
      await page.locator('.search-launch').click()
      const search = page.getByRole('dialog')
      if (result === 'recovered') {
        await search.getByRole('textbox').fill(path)
        await expect(search.locator('.search-results button').filter({ hasText: '通知设置' })).toBeVisible()
      } else {
        for (const denied of menuPaths) {
          await search.getByRole('textbox').fill(denied)
          await expect(search.getByText('暂无数据')).toBeVisible()
        }
      }
      expect(requests).toEqual([])
    }
    expect(checks).toBe(expectedChecks)
  })
}

test('原会话重新获得焦点时撤销页面访问并清理旧内容', async ({ page }) => {
  const allPaths = ['/settings-notify', '/dashboard']
  await page.addInitScript(all => Object.assign(localStorage, {
    token: 'menu-fixture', username: 'Taylor', role: 'admin', userId: 'user-fixture',
    menuPaths: JSON.stringify(all), managedPaths: JSON.stringify(all)
  }), allPaths)
  let revoked = false
  await page.route('**/api/v1/role/menus/sync', route => route.fulfill({ json: {
    code: 0, allPaths, menuPaths: revoked ? ['/dashboard'] : allPaths, isAdmin: true
  } }))
  await page.goto('/settings-notify')
  await expect(page.locator('.page-crumb')).toBeVisible()
  revoked = true
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await expect(page.locator('.access-lost')).toBeVisible()
  await expect(page.locator('.page-crumb')).toHaveCount(0)
  expect(await page.evaluate(() => JSON.parse(localStorage.menuPaths))).toEqual(['/dashboard'])
})
