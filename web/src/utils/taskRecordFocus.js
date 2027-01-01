import { taskFilterScope, taskListQuery } from './taskListQuery'

// 仅在相邻页面之间传递焦点。由路由对象本身作键，刷新、重登或重开同一地址不会命中。
const arrivals = new WeakMap()

function scope(user) {
  if (!user.userId || !user.isCurrentLogin?.() || !user.canAccess('/task') || !user.canAccess('/task/detail')) return null
  return JSON.stringify([user.loginRevision, taskFilterScope(user)])
}

export function taskFocusOrigin(user, query, id, control) {
  const owner = scope(user)
  return owner && { owner, query: JSON.stringify(taskListQuery(query)), id, control }
}

export function matchesTaskFocus(origin, user, query) {
  return !!origin && origin.owner === scope(user) && origin.query === JSON.stringify(taskListQuery(query))
}

export function passTaskFocus(origin, user, route, destination) {
  if (route?.path !== destination || !matchesTaskFocus(origin, user, route.query)) return
  if (destination === '/task/detail' && (route.query.from !== 'records' || route.query.id !== origin.id)) return
  arrivals.set(route, origin)
}

export function takeTaskFocus(user, route) {
  const origin = arrivals.get(route)
  arrivals.delete(route)
  return origin && matchesTaskFocus(origin, user, route.query) ? origin : null
}
