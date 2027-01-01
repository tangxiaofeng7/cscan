// Use the deepest route pattern so record IDs are never treated as menu paths.
export function matchedRoutePath(to) {
  return to.matched.at(-1)?.path || to.path
}

export function canEnterRoute(user, route) {
  const { roles } = route.meta
  return (!roles || (roles.includes('admin') ? user.isAdmin : roles.includes(user.role))) &&
    user.canAccess(matchedRoutePath(route), !!roles?.includes('admin'))
}
