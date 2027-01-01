import { beforeEach, afterEach, expect, test, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useUserStore } from '@/stores/user'
import { clearTaskFilters, readTaskFilters, saveTaskFilters, taskListQuery } from '@/utils/taskListQuery'

vi.mock('@/api/auth', () => ({ login: vi.fn(), getUserList: vi.fn(), getUserProfile: vi.fn(), syncRoleMenus: vi.fn() }))

const account = { userId: 'first', token: 'token-should-never-be-stored', role: 'review', menuPaths: ['/task'] }
const filters = { name: '部门记录', orgId: 'private-org', tags: ['内部'] }
beforeEach(() => { clearTaskFilters(); setActivePinia(createPinia()) })
afterEach(() => { vi.unstubAllGlobals(); clearTaskFilters(); localStorage.clear(); vi.restoreAllMocks() })

test('只允许已定义的非敏感查询字段、正整数页码与当前支持的分页条数', () => {
  const query = { status: 'UNVERIFIED', page: '3', pageSize: '50', archived: '1', filters: 'a'.repeat(24) }
  expect(taskListQuery({ ...query, ...filters, token: account.token, returnUrl: '/not-a-page' })).toEqual(query)
  expect(taskListQuery({ status: 'success', page: ['2'], pageSize: '5000', archived: true, filters: 'invalid' })).toEqual({})
  for (const page of ['0', '-1', '1.2', '01', '1e2', '99999999999']) expect(taskListQuery({ page })).toEqual({})
})

test('一个引用只对同一登录账号、角色与菜单范围有效，原文与令牌均不出现在查询串', () => {
  const ref = saveTaskFilters(account, filters)
  expect(ref).toMatch(/^[0-9a-f]{24}$/)
  expect(readTaskFilters(account, ref)).toEqual(filters)
  expect(saveTaskFilters(account, filters)).toBe(ref)
  expect(JSON.stringify(sessionStorage)).not.toContain(account.token)
  for (const changed of [{ userId: 'another' }, { role: 'admin' }, { token: '' }, { menuPaths: [] }, { isAdmin: true }]) {
    expect(readTaskFilters({ ...account, ...changed }, ref)).toBeNull()
  }
  expect(saveTaskFilters(account, { name: '', orgId: '', tags: [] })).toBe('')
})

test.each(['role', 'token', 'menuPaths', 'logout'])('实际用户存储变动 %s 会清理历史条件', field => {
  Object.assign(localStorage, { ...account, menuPaths: JSON.stringify(account.menuPaths) })
  const user = useUserStore()
  expect(user.isCurrentLogin()).toBe(true)
  const ref = saveTaskFilters(user, filters)
  expect(readTaskFilters(user, ref)).toEqual(filters)
  if (field === 'logout') user.logout()
  else if (field === 'menuPaths') user.setMenuPaths(['/profile'])
  else user[field] = 'changed'
  expect(JSON.stringify(sessionStorage)).not.toContain(filters.orgId)
})

test('最多保留最近 12 份条件，浏览器禁用存储也能继续当前页面', () => {
  const first = saveTaskFilters(account, filters)
  for (let index = 0; index < 12; index++) saveTaskFilters(account, { ...filters, name: String(index) })
  expect(readTaskFilters(account, first)).toBeNull()
  vi.stubGlobal('sessionStorage', { getItem: () => null, setItem() { throw new Error('Storage disabled') } })
  expect(saveTaskFilters(account, filters)).toBe('')
})
