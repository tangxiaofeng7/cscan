// The normal navigation guard checks the current user's grants after sign-in.
export function loginDestination(router) {
  const redirect = router.currentRoute.value.query.redirect
  if (typeof redirect !== 'string' || !/^\/[\w/-]+(?:\?id=[a-f0-9]{24})?$/i.test(redirect)) return '/dashboard'
  const target = router.resolve(redirect)
  const record = target.matched.at(-1)
  if (!record || record.redirect || target.meta.requiresAuth === false || target.name === 'Login') return '/dashboard'
  if (target.meta.requiresQueryId && !target.query.id) return '/dashboard'
  return target.fullPath
}
