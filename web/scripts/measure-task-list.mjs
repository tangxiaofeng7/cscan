// 在 web 目录运行 node scripts/measure-task-list.mjs。只读任务列表，所有请求由本进程响应。
import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { basename, dirname, extname, join, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import { chromium } from '@playwright/test'
import JSZip from 'jszip'
import { build } from 'vite'
import playwright from '../playwright.config.js'

const web = realpathSync(fileURLToPath(new URL('../', import.meta.url)))
const baseline = 'f50ecad6de0ec9eeac03006be3e912976147a35c'
const warmup = 5
const samples = 100
const rights = ['/task', '/task/detail', '/dashboard', '/report']
const list = Array.from({ length: 20 }, (_, index) => ({
  id: (index + 1).toString(16).padStart(24, '0'), name: '复核记录 ' + (index + 1),
  target: 'sample-' + index + '.invalid', status: 'SUCCESS', statusSource: 'recorded',
  progress: 100, archived: false, archivable: true,
  createTime: '2026-06-18 12:00:16', startTime: '2026-06-18 12:00:24', endTime: '2026-06-18 12:26:02'
}))
const replies = {
  'branding/config/get': { config: { title: 'CSCAN' } },
  'theme/config/get': { config: { theme: 'light', themeStyle: 'console' } },
  'user/profile/get': { id: 'sample', username: 'Taylor', status: 'enable', role: 'reviewer' },
  'role/menus/sync': { allPaths: rights, menuPaths: rights },
  'user/onboarding/status': { done: true },
  'organization/list': { list: [], total: 0 },
  'worker/list': { list: [], total: 0 },
  'task/list': { list, total: 200, availableTags: [] }
}
const types = {
  '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.ico': 'image/x-icon',
  '.jpg': 'image/jpeg', '.png': 'image/png', '.svg': 'image/svg+xml', '.woff2': 'font/woff2'
}

async function compile(root) {
  const result = await build({ root, mode: 'production', build: { write: false }, logLevel: 'error' })
  const files = new Map(result.output.map(item => ['/' + item.fileName, item.code ?? item.source]))
  // 旧版首页预连接了外部字体。离线对照统一使用本机字体，不计外网延迟。
  files.set('/index.html', String(files.get('/index.html')).replace(/<link\b[^>]*href="https:\/\/fonts\.(?:googleapis|gstatic)\.com[^"]*"[^>]*>/gi, ''))
  for (const name of ['logo.png', 'logo.svg', 'default-avatar.jpg', 'favicon.ico']) {
    try { files.set('/' + name, readFileSync(join(root, 'public', name))) } catch (e) {
      if (e.code !== 'ENOENT') throw e
    }
  }
  return files
}

// 解包固定基线的前端文件，不切分支、不改 dist。两版复用工作区已安装的依赖。
async function compileBaseline() {
  const archive = execFileSync('git', ['archive', '--format=zip', baseline + ':web',
    'index.html', 'package.json', 'vite.config.js', 'src', 'public'], { cwd: dirname(web), maxBuffer: 64 * 1024 * 1024 })
  const files = await JSZip.loadAsync(archive)
  const dir = mkdtempSync(join(web, '.task-baseline-'))
  try {
    for (const item of Object.values(files.files)) {
      if (item.dir) continue
      const path = resolve(dir, item.name)
      if (!path.startsWith(dir + sep)) throw new Error('Invalid source path')
      mkdirSync(dirname(path), { recursive: true })
      writeFileSync(path, await item.async('nodebuffer'), { flag: 'wx' })
    }
    return await compile(dir)
  } finally {
    if (dirname(realpathSync(dir)) !== web || !basename(dir).startsWith('.task-baseline-')) throw new Error('Unexpected build path')
    rmSync(dir, { recursive: true })
  }
}

async function setup(browser, files) {
  const page = await browser.newPage({ viewport: { width: 1440, height: 920 }, locale: 'zh-CN',
    serviceWorkers: 'block', timezoneId: 'Asia/Shanghai' })
  const errors = []
  const responseEnds = []
  const origin = 'http://127.0.0.1:17891'
  let reads = 0
  page.on('pageerror', error => errors.push(error.message))
  await page.route('**/*', route => {
    const request = route.request()
    const url = new URL(request.url())
    const key = url.pathname.replace(/^\/api\/v1\//, '')
    if (url.origin === origin && Object.hasOwn(replies, key)) {
      if (key === 'task/list') {
        const query = request.postDataJSON()
        if (query.page !== 1 || query.pageSize !== list.length) errors.push('Different pagination')
        reads++
      }
      return route.fulfill({ json: { code: 0, ...replies[key] } })
    }
    const path = url.pathname === '/task' ? '/index.html' : url.pathname
    if (url.origin === origin && files.has(path) && request.method() === 'GET') {
      return route.fulfill({ contentType: types[extname(path)], body: files.get(path) })
    }
    errors.push('Unexpected request ' + url.pathname)
    return route.abort()
  })
  await page.addInitScript(paths => {
    Object.assign(localStorage, { token: 'fixture', userId: 'sample', username: 'Taylor', role: 'reviewer',
      managedPaths: JSON.stringify(paths), menuPaths: JSON.stringify(paths) })
    // 从文档导航开始，首行进入视口、20 行完成布局，再经过一次绘制机会。
    window.firstListFrame = new Promise(resolve => {
      function check() {
        const rows = document.querySelectorAll('.task-page .el-table__body .el-table__row')
        const box = rows[0]?.getBoundingClientRect()
        if (rows.length === 20 && rows[0].textContent.includes('复核记录 1') &&
            box.height && box.bottom > 0 && box.top < innerHeight) {
          requestAnimationFrame(() => resolve(performance.now()))
        } else if (performance.now() > 8000) resolve(null)
        else requestAnimationFrame(check)
      }
      requestAnimationFrame(check)
    })
  }, rights)
  const read = async () => {
    reads = 0
    await page.bringToFront()
    await page.goto(origin + '/task', { waitUntil: 'domcontentloaded', timeout: 15000 })
    const { elapsed, response } = await page.evaluate(async () => {
      const elapsed = await window.firstListFrame
      const entry = performance.getEntriesByType('resource').find(e => e.name.endsWith('/api/v1/task/list'))
      return { elapsed, response: entry?.responseEnd }
    })
    if (elapsed == null || reads !== 1 || errors.length) {
      throw new Error(JSON.stringify({ errors, reads, elapsed, path: new URL(page.url()).pathname }))
    }
    if (response) responseEnds.push(Math.round(response * 10) / 10)
    return Math.round(elapsed * 10) / 10
  }
  return { read, responseEnds }
}

function stats(values) {
  const sorted = [...values].sort((a, b) => a - b)
  const at = n => sorted[Math.ceil(n * sorted.length) - 1]
  const mid = (sorted.length - 1) / 2
  return { n: sorted.length, median: (sorted[Math.floor(mid)] + sorted[Math.ceil(mid)]) / 2, p95: at(0.95) }
}

const { channel } = playwright.projects.find(project => project.name === 'chromium').use
const browser = await chromium.launch({ channel })
try {
  const older = await compileBaseline()
  const current = await compile(web)
  const pages = [await setup(browser, older), await setup(browser, current)]
  const timings = [[], []]
  for (let round = -warmup; round < samples; round++) {
    for (const index of round % 2 ? [1, 0] : [0, 1]) {
      const value = await pages[index].read()
      if (round >= 0) timings[index].push(value)
    }
  }
  const [before, after] = timings.map(stats)
  const phases = pages.map(({ responseEnds }, index) => {
    if (responseEnds.length !== warmup + samples) return null
    const end = responseEnds.slice(warmup)
    return { response: stats(end), render: stats(timings[index].map((time, i) => time - end[i])) }
  })
  console.log(JSON.stringify({ baseline, chromium: browser.version(), warmup, before, after, phases,
    changePercent: (after.p95 / before.p95 - 1) * 100, timings }))
} finally {
  await browser.close()
}
