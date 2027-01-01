import { taskStatusFilters } from './taskStatus'

const storageKey = 'cscan:task-filters:v1'
const refPattern = /^[a-f0-9]{24}$/
export const unavailableTaskFilters = '000000000000000000000000'
export const taskPageSizes = [20, 50, 100]

// 列表、详情、报告之间只传递允许的参数。原始条件不进入地址、收藏或访问日志。
export function taskListQuery(query = {}) {
  const result = {}
  if (query.archived === '1') result.archived = '1'
  if (taskStatusFilters.includes(query.status)) result.status = query.status
  if (typeof query.page === 'string' && /^[1-9]\d{0,6}$/.test(query.page) && query.page !== '1') result.page = query.page
  if (taskPageSizes.slice(1).map(String).includes(query.pageSize)) result.pageSize = query.pageSize
  if (typeof query.filters === 'string' && refPattern.test(query.filters)) result.filters = query.filters
  return result
}

export function taskEditLocation(id, source) {
  const query = taskListQuery(source)
  const location = { name: 'TaskEdit', params: { id } }
  if (Object.keys(query).length) location.query = query
  return location
}

export function taskFilterScope(user) {
  return JSON.stringify([user.loginSessionId, user.userId, user.role, user.isAdmin, user.menuPaths, user.managedPaths])
}

export function clearTaskFilters() {
  try { sessionStorage.removeItem(storageKey) } catch { /* 浏览器可能禁用存储 */ }
}

function hasFilterSession(user) {
  return !!user.userId && !!user.token && (!user.isCurrentLogin || (!!user.loginSessionId && user.isCurrentLogin()))
}

function savedFilters(user) {
  if (!hasFilterSession(user)) return []
  try {
    const items = JSON.parse(sessionStorage.getItem(storageKey))
    const scope = taskFilterScope(user)
    return Array.isArray(items) ? items.filter(item => item?.scope === scope &&
      typeof item.ref === 'string' && item.ref !== unavailableTaskFilters && refPattern.test(item.ref) &&
      typeof item.name === 'string' && typeof item.orgId === 'string' &&
      Array.isArray(item.tags) && item.tags.every(tag => typeof tag === 'string')) : []
  } catch { return [] }
}

export function saveTaskFilters(user, { name, orgId, tags }) {
  if (!name && !orgId && !tags.length) return ''
  if (!hasFilterSession(user)) return ''
  const items = savedFilters(user)
  const match = items.find(item => item.name === name && item.orgId === orgId &&
    item.tags.length === tags.length && tags.every((tag, i) => tag === item.tags[i]))
  if (match) return match.ref
  try {
    const ref = Array.from(crypto.getRandomValues(new Uint8Array(12)), b => b.toString(16).padStart(2, '0')).join('')
    if (ref === unavailableTaskFilters) return ''
    items.push({ ref, scope: taskFilterScope(user), name, orgId, tags })
    sessionStorage.setItem(storageKey, JSON.stringify(items.slice(-12)))
    return ref
  } catch { return '' }
}

export function readTaskFilters(user, ref) {
  if (ref === unavailableTaskFilters) return null
  const item = ref && savedFilters(user).find(entry => entry.ref === ref)
  return item ? { name: item.name, orgId: item.orgId, tags: item.tags } : null
}
