import { expect, test } from './fixtures/offline-page.js'
import { policy } from '../src/tests/mcpFixtures.js'

test.use({ serviceWorkers: 'block', reducedMotion: 'reduce' })

const workers = Array.from({ length: 25 }, (_, i) => ({
  name: 'example-' + i, status: 'running', healthStatus: 'healthy', updateTime: '2026-10-10 10:10:10',
  cpuLoad: 12, memUsed: 36, taskCount: i, runningCount: 0, concurrency: 5
}))
const logs = Array.from({ length: 500 }, (_, i) => i === 20 ? '[ERROR] first error' : '[INFO] row ' + i)

async function open(page, baseURL, path, locale = 'zh-CN', reply) {
  const origin = new URL(baseURL).origin
  const calls = []
  const paths = path === '/worker' ? ['/worker', '/worker-logs'] : [path]
  // Keep the 10 October fixtures in archive mode regardless of the runner's date.
  if (path === '/worker-logs') await page.clock.setFixedTime('2026-10-11T04:00:00Z')
  await page.addInitScript(lang => Object.assign(localStorage, {
    token: 'layout-fixture', role: 'admin', username: 'Taylor', userId: 'fixture', isAdmin: '1', locale: lang
  }), locale)
  const replies = {
    'role/menus/sync': { isAdmin: true, allPaths: paths, menuPaths: paths },
    'theme/config/get': { config: { theme: 'light' } },
    'user/profile/get': { username: 'Taylor', status: 'enable' },
    'worker/list': { list: workers, total: workers.length },
    'worker/logs/history': { list: [{ msg: 'fixture log', level: 'INFO' }] },
    'task/cron/list': { list: ['a', 'b'].map(id => ({ id, name: 'Example ' + id, query: 'fixture',
      taskType: 'space_engine', status: 'disable', platform: 'placeholder' })), total: 2 },
    'container/logs/dates': { dates: ['2026-10-10'], total: 1 },
    'container/logs/files': { files: [{ name: 'fixture' }], total: 1 },
    'container/logs/history': { total: logs.length, lines: logs },
    'mcp/config/get': { ...policy, canConfigure: false },
    'notify/highrisk/config/get': { config: { enabled: true, newAssetNotify: true, highRiskFingerprints: [],
      highRiskPorts: [], highRiskPocSeverities: [] } }
  }
  await page.route('**/*', route => {
    const url = new URL(route.request().url())
    if (url.origin !== origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    const key = url.pathname.replace(/^\/api\/v1\//, '')
    calls.push(key)
    const json = reply?.(key) ?? { code: 0, done: true, total: 0, list: [], ...replies[key] }
    return route.fulfill({ json })
  })
  await page.goto(path)
  return calls
}

for (const [name, path, endpoint, panel, result] of [
  ['外观配置', '/settings-branding', 'branding/config/get', '.branding-config-page',
    { config: { title: '恢复后样例', logoData: '' } }],
  ['个人资料', '/profile', 'user/profile/get', '.profile-page',
    { id: 'fixture', username: '恢复后样例', role: 'admin', status: 'enable' }]
]) {
  for (const width of [360, 768, 1440]) {
    test(`${name} 首屏业务失败只读一次，手动重试后恢复 ${width}`, async ({ page, baseURL }) => {
      await page.setViewportSize({ width, height: 860 })
      let retrying = false
      const calls = await open(page, baseURL, path, 'zh-CN', key => {
        if (key === endpoint) return retrying ? { code: 0, ...result } : { code: 500 }
      })
      const reads = () => calls.filter(key => key === endpoint)
      const view = page.locator(panel)
      const failure = view.locator('.read-failure')
      await expect(failure).toContainText('读取失败')
      await expect(failure.getByRole('button')).toBeEnabled()
      expect(reads()).toHaveLength(1)
      retrying = true
      await failure.getByRole('button').click()
      await expect(failure).toHaveCount(0)
      await expect(view.locator('.identity-panel, .profile-form').getByRole('textbox').first()).toHaveValue('恢复后样例')
      expect(reads()).toHaveLength(2)
    })
  }
}

for (const stage of ['info', 'list']) {
  for (const width of [1440, 360, 768]) {
    test(`数据源 ${stage} 读取失败时隐藏编辑，恢复后控件完整可见 ${width}`, async ({ page, baseURL }) => {
      await page.setViewportSize({ width, height: 860 })
      const prefix = 'subfinder/provider/'
      const info = prefix + 'info'
      const list = prefix + 'list'
      let recovering = false
      const calls = await open(page, baseURL, '/settings-subfinder', 'zh-CN', key => {
        if (!recovering && key === prefix + stage) return { code: 500 }
        if (key === info) return { code: 0, list: [{ provider: 'fixture', name: '样例项目', description: '本地管理样例' }] }
        if (key === list) return { code: 0, list: [{ provider: 'fixture', status: 'disable', keys: [], revision: 'original' }] }
      })
      const view = page.locator('.subfinder-config-page')
      const retry = view.locator('.read-failure button')
      const first = stage === 'info' ? [info] : [info, list]
      const requests = () => calls.filter(key => key.startsWith(prefix))
      await expect(retry).toBeVisible()
      await expect(view.locator('.el-table')).toHaveCount(0)
      expect(requests()).toEqual(first)
      recovering = true
      await retry.click()
      const row = view.locator('.el-table__row')
      await expect(row).toContainText('样例项目')
      await expect(retry).toHaveCount(0)
      const save = row.getByRole('button', { name: '保存', exact: true })
      for (const control of [row.locator('input[type=password]'), row.locator('.el-switch'), save]) {
        await expect(control).toBeInViewport({ ratio: 0.99 })
      }
      await expect.poll(() => row.evaluate(el => {
        const wrap = el.closest('.el-scrollbar__wrap')
        return Math.max(wrap.scrollWidth - wrap.clientWidth, document.documentElement.scrollWidth - innerWidth)
      })).toBeLessThanOrEqual(1)
      expect(requests()).toEqual([...first, info, list])
    })
  }
}

test('键盘清除无匹配的日志筛选后可直接继续输入', async ({ page, baseURL }) => {
  const calls = await open(page, baseURL, '/worker-logs')
  const search = page.getByLabel('搜索日志...')
  await expect(page.locator('.log-line')).toHaveCount(500)
  await search.fill('no-matching-text')
  const clear = page.locator('.log-viewer .empty button')
  await expect(clear).toBeVisible()
  await clear.press('Enter')
  await expect(search).toHaveValue('')
  await expect(search).toBeFocused()
  await page.keyboard.type('first error')
  await expect(page.locator('.log-line')).toHaveCount(1)
  expect(calls.filter(key => key === 'container/logs/history')).toHaveLength(1)
})

test('清空日志检索或还原级别时回到最新一行，无需重读', async ({ page, baseURL }) => {
  const calls = await open(page, baseURL, '/worker-logs')
  const box = page.locator('.log-box')
  const search = page.locator('.log-filters .el-input input').last()
  async function atEnd() {
    await expect(box.locator('.log-line')).toHaveCount(500)
    await expect.poll(() => box.evaluate(el => el.scrollHeight - el.clientHeight - el.scrollTop)).toBeLessThan(2)
    await expect(page.locator('.scroll-bottom-btn')).toBeHidden()
  }
  await atEnd()
  for (const [term, count] of [['absent', 0], ['first error', 1]]) {
    await search.fill(term)
    await expect(box.locator('.log-line')).toHaveCount(count)
    await search.fill('')
    await atEnd()
  }
  const level = page.locator('.log-level-select')
  await level.click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').filter({ hasText: /ERROR/ }).click()
  await expect(box.locator('.log-line')).toHaveCount(1)
  await level.click()
  await page.locator('.el-select-dropdown:visible .el-select-dropdown__item').first().click()
  await atEnd()
  expect(calls.filter(key => key === 'container/logs/history')).toHaveLength(1)
})

for (const width of [320, 768, 1440]) {
  test(`容器日志切换来源后保留容器和筛选，长行只在日志区滚动 ${width}`, async ({ page, baseURL }) => {
    await page.setViewportSize({ width, height: 840 })
    const dates = ['2026-10-10', '2026-10-09']
    const files = [{ name: 'cscan-api' }, { name: 'cscan-worker' }]
    const prefix = '2026-10-09T10:01:03.001+08:00 [stdout] '
    const sample = [
      '[INFO] Connecting to storage', '[DEBUG] request details', '[INFO] Connection established',
      '[WARN] Retry after 5 seconds', '[INFO] Background job queued',
      '[ERROR] Request timed out', '[INFO] Processing ' + 'abc'.repeat(90),
      '[INFO] Job finished'
    ].map(message => prefix + message)
    const history = []
    page.on('request', request => {
      const url = new URL(request.url())
      if (url.pathname.endsWith('/container/logs/history')) history.push(Object.fromEntries(url.searchParams))
    })
    const calls = await open(page, baseURL, '/worker-logs', 'zh-CN', key => {
      if (key === 'container/logs/dates') return { code: 0, dates }
      if (key === 'container/logs/files') return { code: 0, files }
      if (key === 'container/logs/history') return { code: 0, lines: sample, total: 203 }
    })
    const box = page.locator('.log-box')
    await expect(box.locator('.log-line')).toHaveCount(7)
    await page.screenshot({ path: test.info().outputPath('history.png'), animations: 'disabled' })
    const search = page.getByLabel('搜索日志...')
    await search.fill('TIMED')
    await expect(box.locator('mark')).toHaveText('timed')
    await expect(box.locator('.log-ln')).toHaveText('201')
    if (width <= 768) {
      await page.locator('.container-select').click()
      await page.getByRole('option', { name: 'cscan-worker' }).click()
    } else {
      await expect(page.locator('.container-select')).toBeHidden()
      await page.locator('.container-list').getByRole('button', { name: 'cscan-worker', exact: true }).click()
    }
    await page.locator('.el-select').filter({ has: page.getByRole('combobox', { name: '选择日期' }) }).click()
    await page.getByRole('option', { name: dates[1] }).click()
    await expect.poll(() => history.at(-1)).toMatchObject({ date: dates[1], name: 'cscan-worker', tail: '500' })
    await expect(box.locator('mark')).toHaveText('timed')
    await page.screenshot({ path: test.info().outputPath('history-worker.png'), animations: 'disabled' })
    const raw = page.getByRole('button', { name: '原文' })
    await raw.click()
    await expect(box.locator('.log-body')).toContainText(prefix)
    await raw.click()
    await search.fill('')
    const overflow = () => box.evaluate(el => el.scrollWidth - el.clientWidth)
    await expect.poll(overflow).toBeLessThanOrEqual(1)
    const wrap = page.getByRole('button', { name: '自动换行' })
    await wrap.click()
    await expect.poll(overflow).toBeGreaterThan(100)
    await wrap.click()
    await expect.poll(overflow).toBeLessThanOrEqual(1)
    await expect(page.locator('.show-debug')).toContainText('1')
    await page.locator('.show-debug').click()
    await expect(box.locator('.log-line')).toHaveCount(8)
    await expect(box.locator('.level-debug')).toHaveText('DEBUG')
    await page.screenshot({ path: test.info().outputPath('docker-output.png'), animations: 'disabled' })
    expect(await page.locator('.history-controls').evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
    expect(calls.filter(key => key === 'container/logs/history')).toHaveLength(3)
  })
}

test('手机当天日志在字体和行高改变后跟随底部，向上翻阅时不强制滚动', async ({ page, baseURL }) => {
  await page.setViewportSize({ width: 375, height: 820 })
  await open(page, baseURL, '/worker-logs', 'zh-CN', key => {
    if (key === 'container/logs/dates') return { code: 0, dates: ['2026-10-11'] }
    if (key === 'container/logs/files') return { code: 0, files: [{ name: 'fixture', size: 9000, modTime: '2026-10-11T11:00:00+08:00' }] }
  })
  const box = page.locator('.log-box.live')
  const gap = () => box.evaluate(el => el.scrollHeight - el.scrollTop - el.clientHeight)
  await expect(box.locator('.log-line')).toHaveCount(500)
  await expect.poll(gap).toBeLessThan(2)
  await page.addStyleTag({ content: '.log-box .log-line { line-height: 2.5 !important }' })
  await expect.poll(gap).toBeLessThan(2)
  await box.evaluate(el => { el.scrollTop = 200 })
  await expect(page.locator('.scroll-bottom-btn')).toBeVisible()
  await page.setViewportSize({ width: 320, height: 840 })
  await expect.poll(gap).toBeGreaterThan(100)
  await page.locator('.scroll-bottom-btn').click()
  await expect.poll(gap).toBeLessThan(2)
})

test('英文容器日志载入 5000 行时保留原行号，切换原文不丢失阅读位置', async ({ page, baseURL }) => {
  await page.setViewportSize({ width: 1024, height: 768 })
  const sample = Array.from({ length: 5000 }, (_, i) =>
    '2026-10-10T08:31:23Z [stdout] [INFO] row ' + i + ' ' + 'a'.repeat(73))
  let limit = 500
  await open(page, baseURL, '/worker-logs', 'en-US', key => {
    if (key === 'container/logs/history') return { code: 0, lines: sample.slice(-limit), total: 175000 }
  })
  const box = page.locator('.log-box')
  await expect(box.locator('.log-ln').first()).toHaveText('174501')
  limit = 5000
  await page.locator('.history-source .el-select').last().click()
  await page.getByRole('option', { name: '5000 lines' }).click()
  await expect(box.locator('.log-ln').first()).toHaveText('170001')
  const row = box.locator('.log-line').nth(50)
  await row.evaluate(el => el.scrollIntoView({ block: 'start' }))
  await expect(page.locator('.scroll-bottom-btn')).toBeVisible()
  await page.getByRole('button', { name: 'Raw', exact: true }).click()
  await expect(row).toBeInViewport()
  await page.locator('.scroll-bottom-btn').click()
  await expect(box).toBeFocused()
  await expect(box.locator('.log-line').last()).toBeInViewport()
})

test('Docker 日志页按需选择节点，关闭抽屉后保留容器输出和筛选', async ({ page, baseURL }) => {
  await page.setViewportSize({ width: 1440, height: 840 })
  const queries = []
  page.on('request', request => {
    if (request.url().endsWith('/worker/logs/history')) queries.push(request.postDataJSON())
  })
  const calls = await open(page, baseURL, '/worker-logs', 'zh-CN', key => {
    if (key === 'container/logs/files') return { code: 0, files: [{ name: 'cscan_worker' }] }
    if (key === 'container/logs/history') return { code: 0, lines: [
      '2026-10-10T10:02:03Z [stdout] [INFO] Starting worker',
      '2026-10-10T10:02:04Z [stdout] [DEBUG] [Task:demo] Diagnostic details'
    ], total: 2 }
  })
  const search = page.locator('.history-controls').getByLabel('搜索日志...')
  const trigger = page.locator('.open-worker-logs')
  await search.fill('Starting')
  await expect(page.locator('.log-body mark')).toHaveText('Starting')
  expect(calls).not.toContain('worker/list')
  await trigger.click()
  const drawer = page.locator('.log-panel-card')
  await expect.poll(() => calls.filter(key => key === 'worker/list')).toHaveLength(1)
  await expect(drawer.locator('.choose-note')).toContainText('容器名与节点名可能不同')
  await page.screenshot({ path: test.info().outputPath('choose-node.png'), animations: 'disabled' })
  await drawer.locator('.worker-select').click()
  const target = page.getByRole('option', { name: 'example-1', exact: true })
  await expect(target).toBeVisible()
  expect(queries).toEqual([])
  await target.click()
  await drawer.getByRole('button', { name: '暂停自动刷新' }).click()
  await expect(drawer.locator('.log-body')).toHaveText('fixture log')
  expect(queries.map(q => q.worker)).toEqual(['example-1'])
  await drawer.locator('.close-logs').click()
  await expect(drawer).toBeHidden()
  await expect(trigger).toBeFocused()
  await expect(search).toHaveValue('Starting')
  await expect(page.locator('.log-body mark')).toHaveText('Starting')
  expect(calls.filter(key => key === 'container/logs/history')).toHaveLength(1)
})

test('手机上节点日志全宽展示，长行不撑宽抽屉并可转到 Docker 归档', async ({ page, baseURL }) => {
  await page.setViewportSize({ width: 320, height: 760 })
  await open(page, baseURL, '/worker', 'en-US', key => {
    if (key === 'worker/logs/history') {
      return { code: 0, list: [{ level: 'ERROR', msg: 'System event ' + 'detail'.repeat(70) }] }
    }
  })
  await page.getByRole('button', { name: 'View Logs', exact: true }).first().click()
  const drawer = page.locator('.log-panel-card')
  await expect(drawer.locator('.log-panel-title')).toBeFocused()
  await expect(drawer.locator('.log-body')).toBeVisible()
  await expect(drawer.locator('.expand-logs')).toBeHidden()
  await expect(drawer.locator('.close-logs')).toBeInViewport()
  expect(await drawer.evaluate(el => el.clientWidth)).toBeGreaterThanOrEqual(318)
  for (const selector of ['.drawer-header', '.drawer-content', '.log-box']) {
    expect(await drawer.locator(selector).evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
  }
  await page.screenshot({ path: test.info().outputPath('worker-mobile.png'), animations: 'disabled' })
  await drawer.locator('.log-scope button').click()
  await expect(page).toHaveURL(/\/worker-logs$/)
  await expect(page.locator('.output-identity')).toContainText('Docker output')
})

test('仅有节点管理权限时不提供日志入口', async ({ page, baseURL }) => {
  const calls = await open(page, baseURL, '/worker', 'zh-CN', key => {
    if (key === 'role/menus/sync') {
      return { code: 0, isAdmin: true, allPaths: ['/worker', '/worker-logs'], menuPaths: ['/worker'] }
    }
  })
  await expect(page.locator('.worker-table .worker-name').first()).toHaveText('example-0')
  await expect(page.getByRole('button', { name: '查看日志', exact: true })).toHaveCount(0)
  expect(calls).not.toContain('worker/logs/history')
})

test('节点日志每三秒更新，暂停时保留当前内容，恢复后读取最新记录', async ({ page, baseURL }) => {
  await page.clock.install()
  let reads = 0
  await open(page, baseURL, '/worker', 'zh-CN', key => {
    if (key === 'worker/logs/history') return { code: 0, list: [{ level: 'INFO', msg: '记录 ' + ++reads }] }
  })
  await page.getByRole('button', { name: '查看日志', exact: true }).first().click()
  const drawer = page.locator('.log-panel-card')
  const log = drawer.locator('.log-body')
  await expect(log).toHaveText('记录 1')
  await page.clock.fastForward(3100)
  await expect(log).toHaveText('记录 2')
  await drawer.getByRole('button', { name: '暂停自动刷新' }).click()
  await page.clock.fastForward(6100)
  await expect(log).toHaveText('记录 2')
  expect(reads).toBe(2)
  await drawer.getByRole('button', { name: '恢复自动刷新' }).click()
  await expect(log).toHaveText('记录 3')
})

test('长列表中的节点日志抽屉支持切换节点、刷新、全屏及键盘关闭', async ({ page, baseURL }) => {
  await page.setViewportSize({ width: 1366, height: 768 })
  const queries = []
  page.on('request', request => {
    if (request.url().endsWith('/worker/logs/history')) queries.push(request.postDataJSON().worker)
  })
  await open(page, baseURL, '/worker')
  const trigger = page.getByRole('button', { name: '查看日志', exact: true }).first()
  await trigger.click()
  const drawer = page.locator('.log-panel-card')
  await expect(page.locator('.log-panel-title')).toBeFocused()
  await expect(page.locator('.log-panel-title')).toBeInViewport({ ratio: 0.95 })
  await drawer.getByRole('button', { name: '暂停自动刷新' }).click()
  await expect(page.getByText('fixture log', { exact: true })).toBeInViewport()
  await drawer.locator('.worker-select').click()
  await page.getByRole('option', { name: 'example-1', exact: true }).click()
  await expect(drawer.locator('.worker-select')).toContainText('example-1')
  await expect(page.locator('.log-panel-title')).toBeInViewport({ ratio: 0.95 })
  await expect(page.getByText('fixture log', { exact: true })).toBeInViewport()
  await drawer.locator('.refresh-logs').click()
  await expect.poll(() => queries).toEqual(['example-0', 'example-1', 'example-1'])
  const left = () => drawer.evaluate(el => el.getBoundingClientRect().left)
  await expect.poll(left).toBeGreaterThan(1)
  await drawer.locator('.expand-logs').click()
  await expect.poll(left).toBeLessThanOrEqual(1)
  await drawer.locator('.expand-logs').click()
  await expect.poll(left).toBeGreaterThan(1)
  await page.keyboard.press('Escape')
  await expect(drawer).toBeHidden()
  await expect(trigger).toBeFocused()
})

for (const width of [1366, 360]) {
  test(`节点日志分页、异常筛选与时间范围 ${width}`, async ({ page, baseURL }) => {
    await page.setViewportSize({ width, height: 820 })
    const queries = []
    page.on('request', req => {
      if (req.url().endsWith('/worker/logs/history')) queries.push(req.postDataJSON())
    })
    await open(page, baseURL, '/worker', 'zh-CN', key => {
      if (key !== 'worker/logs/history') return
      const query = queries.at(-1)
      const list = Array.from({ length: 20 }, (_, i) => ({
        worker: query.worker, id: String(i), ts: '2026-10-10T10:00:00.000+08:00',
        msg: query.before ? '较早的记录 ' + i : '节点任务已完成 ' + i, level: 'INFO'
      }))
      list.push({ worker: query.worker, id: 'crash', ts: '2026-10-10T10:01:00.000+08:00',
        level: 'ERROR', incident: 'crash', msg: '节点上次运行异常退出：进程中断' })
      const matches = query.incident ? list.filter(row => row.incident === query.incident) : list
      const more = !query.before && !query.incident
      return { code: 0, list: matches, total: matches.length, hasMore: more, nextBefore: more ? 'page-two' : '', partial: false }
    })
    await page.getByRole('button', { name: '查看日志', exact: true }).first().click()
    const drawer = page.locator('.log-panel-card')
    await expect(drawer.locator('.log-incident')).toBeInViewport()
    await expect(drawer.locator('.log-incident')).toHaveText('异常退出')
    const box = drawer.locator('.log-box')
    await box.evaluate(el => { el.scrollTop = 0 })
    await expect(drawer.getByRole('button', { name: '恢复自动刷新' })).toBeVisible()
    await drawer.locator('.scroll-bottom-btn').click()
    await expect(drawer.getByRole('button', { name: '暂停自动刷新' })).toBeVisible()
    await drawer.locator('.older').click()
    await expect(drawer.locator('.log-body').first()).toContainText('较早的记录')
    expect(queries.at(-1)).toMatchObject({ before: 'page-two', paged: true })
    await expect(drawer.locator('.log-refresh')).toHaveCount(0)
    await drawer.locator('.filter-crash').click()
    await expect(drawer.locator('.log-body')).toHaveCount(1)
    expect(queries.at(-1)).toMatchObject({ incident: 'crash', before: '' })
    await drawer.locator('.range-toggle').click()
    const range = drawer.locator('.range-form')
    await range.locator('input').first().fill('2026-10-09T10:15')
    await range.locator('input').last().fill('2026-10-11T10:15')
    await range.getByRole('button', { name: '应用' }).click()
    await expect.poll(() => queries.at(-1).endTime).toMatch(/Z$/)
    await expect(drawer.locator('.log-refresh')).toHaveCount(0)
    await expect(drawer.locator('.log-incident')).toBeInViewport()
    expect(await drawer.locator('.drawer-content').evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
    await page.screenshot({ path: test.info().outputPath('worker-filtered.png'), animations: 'disabled' })
  })
}

test('节点日志可按任务标识搜索，切换级别只读取一次并恢复打开按钮焦点', async ({ page, baseURL }) => {
  await page.setViewportSize({ width: 1366, height: 800 })
  const queries = []
  page.on('request', request => {
    if (request.url().endsWith('/worker/logs/history')) queries.push(request.postDataJSON())
  })
  const taskId = 'archive-20261010-00001'
  const ts = '2026-10-10T10:28:16.720+08:00'
  await open(page, baseURL, '/worker', 'zh-CN', key => {
    if (key !== 'worker/logs/history') return
    const list = [
      { level: 'INFO', ts, msg: '节点已连接' },
      { level: 'WARN', ts, taskId, msg: '正在重试，等待 5 秒' },
      { level: 'ERROR', ts, taskId, msg: '读取失败\n    上游服务超时' },
      { level: 'DEBUG', ts, taskId, msg: 'Request finished' }
    ]
    return { code: 0, list: list.filter(row => queries.at(-1).includeDebug || row.level !== 'DEBUG') }
  })
  const trigger = page.getByRole('button', { name: '查看日志', exact: true }).first()
  await trigger.click()
  const viewer = page.locator('.worker-log-container')
  await page.locator('.log-panel-card').getByRole('button', { name: '暂停自动刷新' }).click()
  await expect(viewer.locator('.log-line')).toHaveCount(3)
  await page.getByLabel('搜索日志...').fill('archive')
  await expect(viewer.locator('.log-line')).toHaveCount(2)
  await expect(viewer.locator('.log-context').first()).toContainText(taskId)
  await page.locator('.log-level-select').click()
  await page.getByRole('option', { name: '全部（含 DEBUG）' }).click()
  await expect(viewer.locator('.level-debug')).toHaveText('DEBUG')
  expect(queries.map(({ level, includeDebug }) => [level, includeDebug])).toEqual([['', false], ['', true]])
  await page.getByRole('button', { name: '完整信息' }).click()
  await expect(viewer).toContainText('2026-10-10 10:28:16.720+08:00')
  await page.screenshot({ path: test.info().outputPath('worker.png'), animations: 'disabled' })
  await page.locator('.close-logs').click()
  await expect(trigger).toBeFocused()
})

for (const width of [1024, 1366, 768, 390]) {
  test(`英文节点表头单词不被拆分或遮挡，行末操作可见 ${width}`, async ({ page, baseURL }) => {
    await page.setViewportSize({ width, height: 768 })
    await open(page, baseURL, '/worker', 'en-US')
    const table = page.locator('.worker-table .el-table')
    const header = table.getByRole('columnheader', { name: 'Concurrency', exact: true })
    const action = table.locator('tbody tr').first().locator('td').last()
    await expect(header).toBeAttached()
    const scroller = table.locator('.el-table__body-wrapper .el-scrollbar__wrap')
    await expect.poll(async () => {
      await scroller.evaluate(el => { el.scrollLeft = el.scrollWidth })
      return action.evaluate(td => {
        const rect = td.getBoundingClientRect()
        const edge = td.closest('.el-table').getBoundingClientRect().right
        return Math.abs(rect.right - edge)
      })
    }, { message: String(width) }).toBeLessThan(2)
    await expect.poll(() => header.evaluate(th => {
      const range = document.createRange()
      range.selectNodeContents(th.querySelector('.cell'))
      const rect = range.getBoundingClientRect()
      const bounds = th.closest('.el-table').getBoundingClientRect()
      return range.getClientRects().length === 1 && rect.left >= bounds.left && rect.right <= bounds.right &&
        rect.right <= th.nextElementSibling.getBoundingClientRect().left
    }), { message: String(width) }).toBe(true)
    await expect(action.locator('button')).toHaveCount(2)
    for (const button of await action.locator('button').all()) {
      await expect(button).toBeInViewport({ ratio: 0.95 })
    }
    await table.locator('.editable-name').first().click()
    const label = page.locator('.el-drawer:visible .el-form-item__label').filter({ hasText: 'Concurrency' })
    await expect(label).toBeVisible()
    await expect.poll(() => label.evaluate(el => {
      const range = document.createRange()
      range.selectNodeContents(el)
      return range.getClientRects().length === 1 && el.scrollWidth <= el.clientWidth + 1
    })).toBe(true)
  })
}

test('横向滚动时普通行、条纹行及悬停行的固定列均不透出底层内容', async ({ page, baseURL }) => {
  await page.setViewportSize({ width: 1024, height: 768 })
  await open(page, baseURL, '/space-engine/cron-task')
  const table = page.locator('.space-engine-cron-task .el-table')
  const body = table.locator('.el-table__body-wrapper .el-scrollbar__wrap')
  const sticky = table.locator('tbody .el-table-fixed-column--right')
  await expect(sticky).toHaveCount(2)
  await body.evaluate(el => { el.scrollLeft = 60 })
  await expect.poll(() => body.evaluate(el => el.scrollLeft)).toBeGreaterThan(0)
  async function checkOpacity() {
    await expect.poll(() => sticky.evaluateAll(cells => {
      const ctx = document.createElement('canvas').getContext('2d')
      return cells.map(cell => {
        const style = getComputedStyle(cell)
        if (style.position !== 'sticky') return 0
        ctx.clearRect(0, 0, 1, 1)
        ctx.fillStyle = style.backgroundColor
        ctx.fillRect(0, 0, 1, 1)
        return ctx.getImageData(0, 0, 1, 1).data[3]
      })
    })).toEqual([255, 255])
  }
  await checkOpacity()
  await sticky.last().hover()
  await expect(sticky.last().locator('..')).toHaveClass(/hover-row/)
  await checkOpacity()
})

for (const locale of ['zh-CN', 'en-US']) {
  test(`节点状态和最后响应不被固定操作列遮住 ${locale}`, async ({ page, baseURL }) => {
    await page.setViewportSize({ width: 1366, height: 768 })
    await open(page, baseURL, '/worker', locale)
    const row = page.locator('.worker-table .el-table__row').first()
    await expect(row).toContainText(workers[0].updateTime)
    for (const width of [1920, 1366, 1024, 768, 390]) {
      await page.setViewportSize({ width, height: 768 })
      await expect.poll(() => row.evaluate((tr, time) => {
        const table = tr.closest('.el-table').getBoundingClientRect()
        const action = tr.querySelector('.el-table-fixed-column--right')
        const right = action && getComputedStyle(action).position === 'sticky'
          ? action.getBoundingClientRect().left : table.right
        return ['.worker-summary', '.el-tag'].some(selector => {
          const text = tr.querySelector(selector)
          const date = selector === '.worker-summary' ? text : [...tr.cells].find(cell => cell.innerText.includes(time))
          return [text, date].every(el => el && el.getBoundingClientRect().width > 0 &&
            el.getBoundingClientRect().left >= table.left - 1 && el.getBoundingClientRect().right <= right + 1)
        })
      }, workers[0].updateTime), { message: String(width) }).toBe(true)
    }
  })

  test(`审计日期的起止时间完整显示到秒 ${locale}`, async ({ page, baseURL }) => {
    await open(page, baseURL, '/settings-mcp', locale)
    const title = locale === 'zh-CN' ? '调用记录' : 'Activity log'
    await page.getByRole('button', { name: title, exact: true }).click()
    await expect(page.getByRole('dialog', { name: title, exact: true })).toBeVisible()
    const inputs = page.locator('.mcp-audit .el-range-input')
    await expect(inputs).toHaveCount(2)
    for (const width of [430, 390, 320]) {
      await page.setViewportSize({ width, height: 768 })
      await expect.poll(() => inputs.evaluateAll(fields => {
        const context = document.createElement('canvas').getContext('2d')
        return fields.every(input => {
          const style = getComputedStyle(input)
          context.font = [style.fontWeight, style.fontSize, style.fontFamily].join(' ')
          const usable = input.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight)
          const rect = input.getBoundingClientRect()
          return rect.left >= 0 && rect.right <= innerWidth && usable >= context.measureText('2026-12-31 23:59:59').width
        })
      }), { message: String(width) }).toBe(true)
    }
  })
}

test('通知复选框的解释独占一行，不与最后一个选项连读', async ({ page, baseURL }) => {
  await open(page, baseURL, '/high-risk-filter')
  const group = page.locator('.high-risk-filter-page .el-checkbox-group')
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 900 })
    await expect(group).toBeVisible()
    expect(await group.evaluate(el =>
      el.nextElementSibling.getBoundingClientRect().top - el.getBoundingClientRect().bottom
    )).toBeGreaterThanOrEqual(3)
  }
})

test('编辑器只展示一份范围说明，文本框关联这份说明', async ({ page, baseURL }) => {
  await open(page, baseURL, '/blacklist', 'zh-CN', key => key === 'blacklist/config/get'
    ? { code: 0, data: { rules: '', status: 'disable', revision: 'initial' } } : undefined)
  const editor = page.locator('.rules-editor textarea')
  await expect(editor).toBeVisible()
  await expect(page.locator('.blacklist-content')).toContainText('目标 → 设置')
  expect(await page.locator('.blacklist-content').innerText().then(text => text.split('目标 → 设置').length - 1)).toBe(1)
  await expect(editor).toHaveAccessibleDescription(/目标 → 设置/)
  for (const width of [1440, 390, 320]) {
    await page.setViewportSize({ width, height: 900 })
    const examples = page.locator('.rule-example')
    await expect(examples).toHaveCount(4)
    expect(await examples.evaluateAll(nodes => nodes.every(el =>
      el.querySelector('.el-tag') && el.getClientRects().length === 1
    ))).toBe(true)
  }
})

async function openCompactEditor(page, baseURL) {
  const id = '65af3cf895caf0ea34ef75b1'
  await open(page, baseURL, '/cron-task/edit/' + id, 'zh-CN', key => {
    if (key === 'role/menus/sync') return { code: 0, isAdmin: true, allPaths: ['/cron-task'], menuPaths: ['/cron-task'] }
    if (key === 'task/cron/detail') return { code: 0, data: { id, name: '静态展示', nameRevision: 1, status: 'disable' } }
  })
}

test('从站外直达编辑页再取消时，返回站内列表', async ({ page, baseURL }) => {
  await page.goto('about:blank#outside')
  await openCompactEditor(page, baseURL)
  const cancel = page.locator('.form-actions').getByRole('button', { name: '取消' })
  await expect(cancel).toBeVisible()
  expect(await page.evaluate(() => history.length)).toBeGreaterThan(1)
  await cancel.press('Enter')
  await expect(page).toHaveURL('/cron-task')
})

test('窄屏折叠核对栏后保留说明，桌面双栏只显示一份', async ({ page, baseURL }) => {
  await openCompactEditor(page, baseURL)
  const note = page.getByText('当前的启用或停用状态保持不变', { exact: false })
  for (const width of [1440, 390, 1440]) {
    await page.setViewportSize({ width, height: 900 })
    await expect(note.filter({ visible: true })).toHaveCount(1)
    await expect(page.locator(width === 390 ? '.action-notice' : '.review-result')).toBeVisible()
  }
})

for (const locale of ['zh-CN', 'en-US']) {
  test(`窄屏多页签的文字与选中标记完整可见 ${locale}`, async ({ page, baseURL }) => {
    await open(page, baseURL, '/poc', locale)
    const header = page.locator('.flex-grow-tabs > .el-tabs__header')
    const tabs = header.getByRole('tab')
    await expect(tabs).toHaveCount(7)
    for (const width of [390, 320, 761, 1280, 1440]) {
      await page.setViewportSize({ width, height: 900 })
      await expect.poll(() => tabs.evaluateAll(items => items.every(item => {
        const view = item.closest('.el-tabs__nav-scroll').getBoundingClientRect()
        const box = item.getBoundingClientRect()
        return box.left >= view.left - 1 && box.right <= view.right + 1 &&
          box.top >= view.top - 1 && box.bottom <= view.bottom + 1 && item.scrollWidth <= item.clientWidth + 1
      }))).toBe(true)
      const selected = header.locator('[role="tab"][aria-selected="true"]')
      await expect(selected).toHaveCount(1)
      await expect(selected).toHaveCSS('border-bottom-width', '2px')
    }
  })
}

test('英文通知筛选标签换行后与下一节标题留有间隔', async ({ page, baseURL }) => {
  await open(page, baseURL, '/high-risk-filter', 'en-US')
  const switches = page.locator('.high-risk-filter-page .el-form-item').filter({ has: page.locator('.el-switch') })
  await expect(switches).toHaveCount(4)
  for (const width of [1920, 1366, 1024]) {
    await page.setViewportSize({ width, height: 768 })
    await expect.poll(() => switches.evaluateAll(items => items.every(item => {
      const title = item.nextElementSibling.querySelector('.el-divider__text')
      const label = item.querySelector('.el-form-item__label')
      const range = document.createRange()
      range.selectNodeContents(label)
      return title && range.getBoundingClientRect().bottom < title.getBoundingClientRect().top
    })), { message: String(width) }).toBe(true)
  }
})
