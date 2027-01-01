import { beforeEach, describe, expect, test, vi } from 'vitest'
import router from '@/router'
import { loginDestination } from '@/utils/loginDestination'

// 使用真实路由匹配与守卫，但不挂载页面或请求服务。
vi.mock('vue-router', async importOriginal => {
  const vueRouter = await importOriginal()
  return { ...vueRouter, createWebHistory: vueRouter.createMemoryHistory }
})
const user = vi.hoisted(() => ({
  token: 'local',
  checkAdminEntry: vi.fn(),
  menuPaths: [],
  denied: [],
  canAccess(path) {
    return path === '/profile' || (this.menuPaths.includes(path) && !this.denied.includes(path))
  }
}))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('@/layouts/MainLayout.vue', () => ({ default: {} }))
vi.mock('@/views/Login.vue', () => ({ default: {} }))
vi.mock('@/views/Dashboard.vue', () => ({ default: {} }))
vi.mock('@/views/settings/UserManagement.vue', () => ({ default: {} }))
vi.mock('@/views/Task.vue', () => ({ default: {} }))
vi.mock('@/views/TaskCreate.vue', () => ({ default: {} }))
vi.mock('@/views/Profile.vue', () => ({ default: {} }))

const id = '65af3cf895caf0ea34ef75b1'
const createPath = '/task/create'
const editPath = '/task/edit/:id'
const legacy = createPath + '?id=' + id
const edit = '/task/edit/' + id

beforeEach(async () => {
  user.token = 'local'
  user.role = 'reviewer'
  user.isAdmin = false
  user.denied = []
  user.menuPaths = ['/task', createPath, editPath]
  await router.push('/profile')
})

test.each([
  ['/task', '/task'], ['/user', '/dashboard'], ['/profile', '/profile'],
  ['//example.invalid', '/dashboard'], ['https://example.invalid', '/dashboard'],
  ['/login', '/dashboard'], ['/unknown', '/dashboard'], ['/task?search=private', '/dashboard']
])('登录后只返回有权限的站内页面 %s', async (redirect, expected) => {
  user.token = ''
  await router.push({ name: 'Login', query: { redirect } })
  user.token = 'fixture'
  user.menuPaths = ['/task', '/dashboard']
  await router.replace(loginDestination(router))
  expect(router.currentRoute.value.fullPath).toBe(expected)
})

test('站内入口经登录保留页面，排除上次输入的检索文本', async () => {
  user.token = ''
  await router.push('/task?search=secret')
  expect(router.currentRoute.value.query).toEqual({ redirect: '/task' })
  user.token = 'fixture'
  await router.replace(loginDestination(router))
  expect(router.currentRoute.value.path).toBe('/task')
})

describe('无权限时的导航落点', () => {
  test.each([
    ['普通账号只分配了管理员页', '/user', ['/user'], 'Profile'],
    ['工作台与管理员页均不可访问', '/dashboard', ['/user'], 'Profile'],
    ['无菜单账号', '/dashboard', [], 'Profile'],
    ['无菜单账号再次访问登录页', '/login', [], 'Profile'],
    ['从已拒绝的角色页面跳到下一个菜单', '/user', ['/user', '/task'], 'Task'],
    ['从工作台跳过不匹配当前角色的菜单', '/dashboard', ['/user', '/task'], 'Task'],
    ['已登录跳过公共登录页和失效旧菜单', '/login', ['/login', '/old-page', '/task'], 'Task'],
    ['优先可访问的工作台', '/user', ['/task', '/dashboard'], 'Dashboard']
  ])('%s', async (_, url, paths, expected) => {
    user.menuPaths = paths
    await router.push(url)
    expect(router.currentRoute.value.name).toBe(expected)
  })

  test('跳过重定向、未匹配、缺少参数、已撤销和非规范菜单路径', async () => {
    user.menuPaths = [
      null, '/', '/asset-management', '/unknown', '/login', '/task/detail', editPath, edit,
      '/cron-task/edit/:id', '/cron-task/edit/' + id, '/task/create?id=' + id, '/task/create', '/task'
    ]
    user.denied = [createPath]
    await router.push('/dashboard?search=private#tab')
    expect(router.currentRoute.value.fullPath).toBe('/task')
  })

  test.each([
    ['admin', true],
    ['custom', true]
  ])('保留 %s 的角色或管理员授权，同时尊重撤销的菜单', async (role, isAdmin) => {
    user.role = role
    user.isAdmin = isAdmin
    user.menuPaths = ['/user', '/task']
    await router.push('/dashboard')
    expect(router.currentRoute.value.name).toBe('User')
    user.denied = ['/user']
    await router.push('/dashboard')
    expect(router.currentRoute.value.name).toBe('Task')
  })
})

describe('任务编辑权限', () => {
  test.each([
    ['只读', ['/task'], 'Task'],
    ['仅工作台', ['/dashboard'], 'Dashboard'],
    ['仅创建', [createPath], 'Profile'],
    ['仅编辑', [editPath], 'TaskEdit'],
    ['兼有权限', [createPath, editPath], 'TaskEdit']
  ])('%s用户访问新旧链接得到相同结果', async (_, paths, expected) => {
    user.menuPaths = paths
    for (const url of [legacy, edit]) {
      await router.push(url)
      expect(router.currentRoute.value.name).toBe(expected)
      if (expected === 'TaskEdit') {
        expect(router.currentRoute.value.fullPath).toBe(edit)
        expect(router.currentRoute.value.params.id).toBe(id)
      }
      await router.push('/profile')
    }
  })

  test('统一路径 ID 的大小写并保留无关查询和锚点', async () => {
    await router.push(createPath + '?id=' + id.toUpperCase() + '&from=list#note')
    expect(router.currentRoute.value.fullPath).toBe(edit + '?from=list#note')
  })

  test.each([
    createPath + '?id',
    createPath + '?id=',
    createPath + '?id=123',
    createPath + '?id=' + '0'.repeat(24),
    legacy + '&id=' + id,
    legacy + '&targetId=other',
    edit + '?id=' + id,
    edit + '?id=' + '1'.repeat(24),
    edit + '?targetId=other',
    '/task/edit/' + 'x'.repeat(24),
    '/task/edit/',
    edit + '/other'
  ])('拒绝无效或重复标识 %s', async url => {
    await router.push(url)
    expect(['Task', 'Profile']).toContain(router.currentRoute.value.name)
  })

  test('仅创建用户打开缺失 ID 的编辑页也不回落到新建', async () => {
    user.menuPaths = [createPath]
    await router.push('/task/edit')
    expect(router.currentRoute.value.name).toBe('Profile')
  })

  test('普通新建与带 targetId 的新建保留原语义', async () => {
    user.menuPaths = [createPath]
    await router.push(createPath)
    expect(router.currentRoute.value.name).toBe('TaskCreate')
    await router.push({ path: createPath, query: { targetId: 'a,b' } })
    expect(router.currentRoute.value.name).toBe('TaskCreate')
    expect(router.currentRoute.value.query).toEqual({ targetId: 'a,b' })
  })

  test('未登录时编辑链接仍受登录保护', async () => {
    user.token = ''
    await router.push(legacy)
    expect(router.currentRoute.value.name).toBe('Login')
  })
})

vi.mock('@/views/AssetSpaceSearch.vue', () => ({ default: {} }))

test('从资产子页进入父路径仍返回台账，保留本次查询和锚点', async () => {
  const inventory = '/asset-management/space-search'
  user.menuPaths = [inventory, '/dashboard']
  await router.push(inventory + '?view=global&tab=dir')
  expect(router.currentRoute.value.path).toBe(inventory)
  await router.push('/asset-management?tab=service#section')
  expect(router.currentRoute.value.fullPath).toBe(inventory + '?tab=service#section')
})
