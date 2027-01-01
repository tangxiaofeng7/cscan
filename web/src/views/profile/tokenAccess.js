import { useI18n } from 'vue-i18n'
import { credentialExpired } from '@/utils/credentialLifetime'

export function tokenState(row, now) {
  if (row.status === 'revoked') return 'revoked'
  return credentialExpired(row, now) ? 'expired' : row.status
}

// Older servers may include delegated clients in the personal list.
export function personalToken(row) {
  return (row.mcpOrgIds == null || (Array.isArray(row.mcpOrgIds) && !row.mcpOrgIds.length)) &&
    (row.scopes == null || (Array.isArray(row.scopes) &&
      row.scopes.every(value => typeof value === 'string' && value !== 'mcp' && !value.startsWith('mcp:'))))
}

export function groupScopes(group) {
  return (group.actions || []).map(action => group.value + ':' + action)
}

// Some roles only see a route that needs read plus a second action.
// Older servers provide the actions without the route requirements.
export function supportsReadOnly(group) {
  return group.routes?.length
    ? group.routes.some(route => route.actions.length === 1 && route.actions[0] === 'read')
    : group.actions?.includes('read')
}

export function routeGranted(group, route, scopes) {
  return route.actions.every(action => scopes.includes(group.value + ':' + action))
}

export function organizationGroups(groups) {
  return groups.flatMap(group => {
    const routes = group.routes?.filter(route => route.orgBound === true) || []
    if (!routes.length) return []
    const actions = group.actions.filter(action => routes.some(route => route.actions.includes(action)))
    return [{ ...group, actions, routes, orgBound: true }]
  })
}

export function grantReview(response, payload, groups) {
  const data = response?.data ?? response
  const orgs = data?.organizations
  const ids = payload.orgIds || []
  const routes = data?.routes
  const expected = groups.flatMap(group => (group.routes || [])
    .filter(route => payload.scopes.includes('*') || routeGranted(group, route, payload.scopes))
    .map(route => route.method + ' ' + route.path))
  if (response?.code !== 0 || (data.code !== undefined && data.code !== 0) ||
      !Array.isArray(orgs) || orgs.length !== ids.length || new Set(orgs.map(o => o.id)).size !== ids.length ||
      orgs.some(o => !ids.includes(o.id) || o.status !== 'enable' || typeof o.name !== 'string' || !o.name) ||
      !Array.isArray(routes) || !routes.length || new Set(routes).size !== expected.length ||
      routes.length !== expected.length || routes.some(route => !expected.includes(route))) {
    throw new Error('Grant preview does not match selection')
  }
  return { payload, routes, organizations: orgs }
}

const knownAction = value => ['read', 'create', 'update', 'delete'].includes(value)
const groupID = /^[a-z][a-z0-9_-]*$/

function validGroup(group) {
  if (typeof group?.value !== 'string' || !groupID.test(group.value)) return false
  const { actions = [], routes = [] } = group
  return Array.isArray(actions) && new Set(actions).size === actions.length && actions.every(knownAction) &&
    ['label', 'description'].every(key => group[key] == null || typeof group[key] === 'string') &&
    Array.isArray(routes) && routes.every(route => typeof route?.path === 'string' && typeof route.method === 'string' &&
      Array.isArray(route.actions) && route.actions.length && route.actions.every(action => actions.includes(action)))
}

export function readScopeGroups({ groups, list = [], actions = [] }) {
  if (!Array.isArray(list) || !Array.isArray(actions)) throw new TypeError('Invalid scopes')
  if (groups !== undefined) {
    if (!Array.isArray(groups) || !groups.every(validGroup) || new Set(groups.map(group => group.value)).size !== groups.length) {
      throw new TypeError('Invalid groups')
    }
    return groups.filter(group => group.value !== 'mcp')
  }
  // Older deployments may send a flat list only. Never fill in missing
  // actions from a global CRUD list or turn explicit grants into a wildcard.
  const flat = new Map()
  for (const item of list) {
    const scope = typeof item === 'string' ? item : item?.value
    if (typeof scope !== 'string') throw new TypeError('Invalid scope')
    if (scope === '*' || scope === 'mcp' || scope.startsWith('mcp:')) continue
    const [value, action, extra] = scope.split(':')
    if (!groupID.test(value) || !knownAction(action) || extra !== undefined) throw new TypeError('Invalid scope')
    if (!flat.has(value)) flat.set(value, { value, actions: [] })
    const group = flat.get(value)
    if (!group.actions.includes(action)) group.actions.push(action)
  }
  return [...flat.values()]
}

export function useScopeLabels() {
  const { t, te } = useI18n({ useScope: 'global' })
  const actions = {
    read: 'user.tokenScopeActionRead', create: 'user.tokenScopeActionCreate',
    update: 'user.tokenScopeActionUpdate', delete: 'user.tokenScopeActionDelete'
  }
  function scopeText(group, field) {
    if (group.orgBound && field === 'description') {
      const detail = `grants.resourceDetails.${group.value}`
      return groupID.test(group.value) && te(detail) ? t(detail) : t('grants.isolated')
    }
    const key = `tokenScopeGroups.${group.value}.${field}`
    if (groupID.test(group.value) && te(key)) return t(key)
    return group[field] || (field === 'label' ? group.value : '')
  }
  function permissionLabel(group, action) {
    const resource = scopeText(group, 'label')
    if (!action) return resource
    if (!Object.hasOwn(actions, action)) return resource + '·' + action
    const key = `tokenScopeGroups.${group.value}.${action}`
    if (groupID.test(group.value) && te(key)) return t(key)
    return t(actions[action], { resource })
  }
  return { permissionLabel, scopeText }
}
