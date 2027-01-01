export const taskCreationPaths = {
  task: '/task/create',
  plan: '/cron-task/create'
}

export function isTaskCreationPath(path) {
  return path === taskCreationPaths.task || path === taskCreationPaths.plan
}

// 只有列表能接收筛选条件或新记录标识。单独授予表单时，不要再跳回新建页。
export function taskFormExit(user, listPath, query) {
  if (user.canAccess(listPath)) return query ? { path: listPath, query } : listPath
  return user.canAccess('/dashboard') ? '/dashboard' : '/profile'
}
