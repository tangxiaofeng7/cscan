import { expect, test } from 'vitest'
import { matchesTaskFocus, passTaskFocus, takeTaskFocus, taskFocusOrigin } from '@/utils/taskRecordFocus'

function fixture() {
  const user = {
    userId: 'tester', loginSessionId: 'session-a', loginRevision: 3, role: 'viewer',
    token: 'private-token', menuPaths: ['/task'], canAccess: () => true, isCurrentLogin: () => true
  }
  const list = { path: '/task', query: { page: '2', filters: 'a'.repeat(24) } }
  const detail = { path: '/task/detail', query: { ...list.query, id: 'row-a', from: 'records' } }
  const origin = taskFocusOrigin(user, { ...list.query, name: 'private-search' }, 'row-a', 'detail')
  return { user, list, detail, origin }
}

test('焦点仅交给本次相邻导航一次，不改写地址，也不携带登录凭据和原始搜索词', () => {
  const { user, list, detail, origin } = fixture()
  const initial = JSON.stringify([list, detail])
  passTaskFocus(origin, user, detail, '/task/detail')
  expect(takeTaskFocus(user, { ...detail })).toBeNull()
  const back = takeTaskFocus(user, detail)
  expect(back).toMatchObject({ id: 'row-a', control: 'detail' })
  expect(takeTaskFocus(user, detail)).toBeNull()
  passTaskFocus(back, user, list, '/task')
  expect(takeTaskFocus(user, list)).toBe(origin)
  expect(JSON.stringify([list, detail])).toBe(initial)
  expect(JSON.stringify(origin)).not.toMatch(/private-token|private-search/)
})

test.each([
  { userId: 'other' }, { loginSessionId: 'session-b' }, { loginRevision: 4 }, { role: 'other' },
  { menuPaths: [] }, { isCurrentLogin: () => false }, { canAccess: path => path !== '/task' },
  { canAccess: path => path !== '/task/detail' }
])('切换身份或权限后不恢复旧会话的焦点 %#', changed => {
  const { user, list, origin } = fixture()
  passTaskFocus(origin, user, list, '/task')
  const next = { ...user, ...changed }
  expect(matchesTaskFocus(origin, next, list.query)).toBe(false)
  expect(takeTaskFocus(next, list)).toBeNull()
  expect(takeTaskFocus(user, list)).toBeNull()
})

test.each([
  { id: 'row-b' }, { from: 'report' }, { page: '1' }, { filters: 'b'.repeat(24) }, { archived: '1' }
])('不向其他记录或不同查询传递焦点 %#', changed => {
  const { user, detail, origin } = fixture()
  Object.assign(detail.query, changed)
  passTaskFocus(origin, user, detail, '/task/detail')
  expect(takeTaskFocus(user, detail)).toBeNull()
})
