import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { RouterView } from 'vue-router'
import { createI18n } from 'vue-i18n'
import router, { lazyLoad } from '@/router'
import zh from '@/i18n/locales/zh-CN.json'

vi.mock('@/stores/user', () => ({
  useUserStore: () => ({ token: 'local', checkAdminEntry: async () => {}, canAccess: () => true })
}))

const loaded = { template: '<main>ready</main>' }
const target = '/fixture/report?page=2#entry'
const reloads = []
let view, remove
beforeEach(() => {
  sessionStorage.clear()
  reloads.length = 0
  vi.spyOn(window.location, 'reload').mockImplementation(() => {
    const { pathname, search, hash } = window.location
    reloads.push(pathname + search + hash)
  })
})
afterEach(() => {
  vi.unstubAllGlobals()
  view?.unmount()
  view = undefined
  remove?.()
  sessionStorage.clear()
  document.documentElement.classList.remove('app-route-loading')
})

// 每轮重建路由记录模拟刷新后的分包缓存，保留当前标签的会话状态。
async function visit(message, fromMenu = false) {
  remove?.()
  remove = router.addRoute({
    path: '/fixture',
    component: lazyLoad(async () => RouterView),
    children: [
      { path: 'task', name: 'FixtureTask', component: loaded },
      { path: 'report', name: 'FixtureReport', component: lazyLoad(async () => {
        if (message) throw new Error(message)
        return loaded
      }) }
    ]
  })
  if (fromMenu) await router.push('/fixture/task')
  const pending = router.push({ ...router.resolve(target), force: true }).catch(error => error)
  await flushPromises()
  if (message) expect(document.documentElement.classList.contains('app-route-loading')).toBe(false)
  expect(await pending).toBeUndefined()
  expect(router.currentRoute.value.fullPath).toBe(target)
}

function display() {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  view = mount(RouterView, { global: { plugins: [router, i18n] } })
  return view
}

test('独立登录页的脚本持续失败时只刷新一次，其他路由有独立的重试机会', async () => {
  const path = '/fixture-login'
  const message = 'Importing a module script failed.'
  for (let i = 0; i < 2; i++) {
    remove?.()
    remove = router.addRoute({
      path, name: 'FixtureLogin', meta: { requiresAuth: false },
      component: lazyLoad(async () => { throw new Error(message) })
    })
    await router.push({ path, force: true })
  }
  expect(reloads).toEqual([path])
  expect(display().get('[role="alert"]').text()).toContain(zh.common.loadFailed)
  await visit(message)
  expect(reloads).toEqual([path, target])
})

test('会话存储禁用时直接显示手动重试，避免无限自动刷新', async () => {
  vi.stubGlobal('sessionStorage', {
    getItem: () => null,
    setItem() { throw new Error('blocked') }
  })
  await visit('Unable to preload CSS for /css/Report-x.css')
  expect(reloads).toEqual([])
  await display().get('[role="alert"] button').trigger('click')
  expect(reloads).toEqual([target])
})

test('模块内部异常保持原始错误，不触发资源重试', async () => {
  const error = new TypeError('invalid configuration')
  const load = lazyLoad(async () => { throw error })
  await expect(load()).rejects.toBe(error)
  expect(reloads).toEqual([])
})

for (const [kind, message] of [
  ['脚本', 'Failed to fetch dynamically imported module: /js/Report-x.js'],
  ['样式', 'Unable to preload CSS for /css/Report-x.css']
]) {
  for (const fromMenu of [false, true]) {
    const entry = fromMenu ? '菜单跳转' : '直接访问'
    test(`${kind}分包持续失败，${entry}只刷新目标一次并提供重试`, async () => {
      await visit(message, fromMenu)
      await visit(message)
      expect(reloads).toEqual([target])
      const alert = display().get('[role="alert"]')
      expect(alert.text()).toContain(zh.common.loadFailed)
      expect(alert.text()).not.toContain('Report-x')
      await alert.get('button').trigger('click')
      expect(reloads).toEqual([target, target])
    })

    test(`${kind}分包短暂失败，${entry}恢复后可重新处理下次故障`, async () => {
      await visit(message, fromMenu)
      expect(reloads).toEqual([target])
      await visit()
      expect(display().text()).toContain('ready')
      await visit(message)
      expect(reloads).toEqual([target, target])
    })
  }
}
