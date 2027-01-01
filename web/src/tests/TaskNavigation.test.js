import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { effectScope, nextTick, reactive } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { useRoute } from 'vue-router'
import { useUserStore } from '@/stores/user'
import { buildMenuGroups } from '@/config/menu'
import { taskFormExit } from '@/config/taskNavigation'
import { useConsoleNavigation } from '@/layouts/useConsoleNavigation'
import router from '@/router'
import scanCenter from './fixtures/scanCenterMenus.json'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: key => key }) }))
vi.mock('@/stores/user', () => ({ useUserStore: vi.fn() }))
vi.mock('vue-router', async importOriginal => ({
  ...await importOriginal(),
  useRoute: vi.fn(),
  useRouter: () => router
}))

const tasks = scanCenter.rows.flat()
const paths = [...tasks, '/space-engine/cron-task', '/report', ...scanCenter.recordPages]
const starsKey = 'cscan:stars:navigation-test'
const labels = key => key
const indexes = items => items.map(item => item.index)
let scope, user, route

beforeEach(() => {
  setActivePinia(createPinia())
  scope = effectScope()
  user = reactive({
    userId: 'navigation-test', paths: [...paths],
    canAccess(path) { return this.paths.includes(path) }
  })
  route = reactive(router.resolve('/task/template'))
  useUserStore.mockReturnValue(user)
  useRoute.mockReturnValue(route)
})
afterEach(() => {
  scope.stop()
  localStorage.removeItem(starsKey)
  localStorage.removeItem('cscan:tabs:navigation-test')
})

describe('任务导航与角色菜单', () => {
  test('侧栏合并行内新建，搜索与授权仍保持五个入口，空间引擎计划与报告单列', () => {
    const nav = scope.run(useConsoleNavigation)
    const groups = nav.visibleSections.value
    const items = groups.find(group => group.id === 'tasks').items
    const rows = items.filter(item => item.type === 'item')
    expect(rows.map(item => [item.index, item.action?.index].filter(Boolean))).toEqual(scanCenter.rows)
    expect(indexes(items.find(item => item.index === 'space-engine-menu').items)).toEqual(['/space-engine/cron-task'])
    expect(indexes(groups.find(group => group.id === 'reports').items)).toEqual(['/report'])
    expect(indexes(nav.entries.value)).toEqual([...tasks, '/space-engine/cron-task', '/report'])
    const roles = buildMenuGroups(labels, [...paths, ...paths])
    const roleItems = roles.find(group => group.key === 'tasks').children
    expect(roleItems).toEqual(nav.entries.value.filter(item => tasks.includes(item.index))
      .map(({ index, label }) => ({ path: index, label })))
    expect(roles.flatMap(group => group.children.map(item => item.path)).sort()).toEqual([...paths].sort())
    expect(roles.find(group => group.key === 'extra').children.map(item => item.path)).toEqual(scanCenter.recordPages)
    expect(buildMenuGroups(labels, [])).toEqual([])
  })

  test.each(Array.from({ length: 2 ** tasks.length }, (_, bits) => [tasks.filter((_, i) => bits & (1 << i))]))(
    '组合授权 %j 只合并双方均获权的入口', grants => {
      user.paths = grants
      const nav = scope.run(useConsoleNavigation)
      const rows = nav.visibleSections.value.find(section => section.id === 'tasks')?.items || []
      const expected = scanCenter.rows.map(row => row.filter(path => grants.includes(path))).filter(row => row.length)
      expect(rows.map(item => [item.index, item.action?.index].filter(Boolean))).toEqual(expected)
      expect(indexes(nav.entries.value)).toEqual(grants)
      expect(buildMenuGroups(labels, grants).flatMap(group => group.children.map(item => item.path))).toEqual(grants)
      for (const [parent, action] of expected) {
        Object.assign(route, router.resolve(action || parent))
        expect(nav.activePath.value).toBe(parent)
        expect(nav.current.value.index).toBe(action || parent)
        expect(nav.current.value.parent).toBe(action ? rows.find(item => item.index === parent).label : undefined)
      }
    }
  )

  test.each(scanCenter.rows.filter(row => row.length === 2))('撤销 %s 权限后 %s 可独立进入，收藏与当前页签不丢失', async (list, path) => {
    Object.assign(route, router.resolve(path + '?page=3'))
    const nav = scope.run(useConsoleNavigation)
    await nav.toggleFavorite()
    expect(nav.activePath.value).toBe(list)
    expect(nav.current.value.section).toBe('navigation.scanGroup')
    expect(nav.current.value.starred).toBe(true)
    user.paths = [path]
    expect(indexes(nav.entries.value)).toEqual([path])
    expect(nav.activePath.value).toBe(path)
    expect(nav.current.value.parent).toBeUndefined()
    expect(nav.current.value.starred).toBe(true)
    expect(nav.tabs.value.map(tab => tab.path)).toEqual([path])
    user.paths = [list]
    expect(nav.entries.value.some(item => item.starred)).toBe(false)
    expect(nav.tabs.value).toHaveLength(0)
  })

  test.each(['/task/create', '/cron-task/create'])('%s 独立收藏，只持久化路径，撤权后从导航和页签移除', async path => {
    user.paths = [path]
    Object.assign(route, router.resolve(path + '?from=private#note'))
    const nav = scope.run(useConsoleNavigation)
    expect(nav.current.value.index).toBe(path)
    expect(nav.current.value.label).toBe(route.meta.title)
    await nav.toggleFavorite()
    await nextTick()
    expect(JSON.parse(localStorage.getItem(starsKey))).toEqual([path])
    expect(JSON.parse(localStorage.getItem('cscan:tabs:navigation-test'))).toEqual([path])
    expect(nav.entries.value[0].starred).toBe(true)
    user.paths = ['/report']
    expect(indexes(nav.entries.value)).toEqual(['/report'])
    expect(nav.current.value).toBeUndefined()
    expect(nav.tabs.value).toEqual([])
  })

  test.each(['/task', '/cron-task'])('离开表单时仅向已授权的 %s 返回列表信息', path => {
    const query = { page: '2' }
    expect(taskFormExit(user, path, query)).toEqual({ path, query })
    user.paths = ['/dashboard', path + '/create']
    expect(taskFormExit(user, path, query)).toBe('/dashboard')
    user.paths = [path + '/create']
    expect(taskFormExit(user, path, query)).toBe('/profile')
  })

  test('模板可独立收藏，撤权后搜索、收藏和已打开页签同步隐藏', () => {
    localStorage.setItem(starsKey, JSON.stringify(['/cron-task', '/report']))
    const nav = scope.run(useConsoleNavigation)
    const saved = () => indexes(nav.entries.value.filter(item => item.starred))
    expect(saved()).toEqual(['/cron-task', '/report'])
    expect(nav.current.value.index).toBe('/task/template')
    nav.toggleFavorite()
    expect(saved()).toEqual(['/cron-task', '/task/template', '/report'])
    expect(nav.tabs.value.map(tab => tab.path)).toEqual(['/task/template'])
    user.paths = ['/task', '/report']
    expect(indexes(nav.entries.value)).toEqual(['/task', '/report'])
    expect(saved()).toEqual(['/report'])
    expect(nav.current.value).toBeUndefined()
    expect(nav.tabs.value).toEqual([])
  })

  test.each([
    ['/task/template', '/task/template'],
    ['/task/create', '/task'],
    ['/task/detail', '/task'],
    ['/task/edit/example', '/task'],
    ['/cron-task/create', '/cron-task'],
    ['/cron-task/edit/example', '/cron-task'],
    ['/space-engine/cron-task', '/space-engine/cron-task']
  ])('路径 %s 高亮 %s', (path, expected) => {
    Object.assign(route, router.resolve(path))
    const nav = scope.run(useConsoleNavigation)
    expect(nav.activePath.value).toBe(expected)
  })
})
