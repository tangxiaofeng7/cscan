import { createRouter, createWebHistory } from 'vue-router'
import { useUserStore } from '@/stores/user'
import { isTaskCreationPath, taskFormExit } from '@/config/taskNavigation'
import { unavailableTaskFilters } from '@/utils/taskListQuery'
import RouteLoadError from './RouteLoadError.vue'
import { matchedRoutePath, canEnterRoute } from './routeAccess'

export { canEnterRoute }

// 失败时先让路由完成导航，菜单跳转的地址此时才会写入浏览器历史。
export function lazyLoad(importFn) {
  return () => importFn().catch((err) => {
    const message = err instanceof Error ? err.message : String(err)
    if (/Failed to fetch dynamically imported module|Loading (CSS )?chunk|Unable to preload CSS|Importing a module script failed|error loading dynamically imported module/i.test(message)) {
      return RouteLoadError
    }
    throw err
  })
}

const routes = [
  {
    path: '/login',
    name: 'Login',
    component: lazyLoad(() => import('@/views/Login.vue')),
    meta: { requiresAuth: false }
  },
  {
    path: '/',
    component: lazyLoad(() => import('@/layouts/MainLayout.vue')),
    redirect: '/dashboard',
    meta: { requiresAuth: true },
    children: [
      // 菜单在 config/menu.js 中定义。记录子页用 activeMenu 指定所属列表。

      // ===== 主控台 =====
      {
        path: 'dashboard',
        name: 'Dashboard',
        component: lazyLoad(() => import('@/views/Dashboard.vue')),
        meta: { title: 'menu.Dashboard', icon: 'Odometer' }
      },

      // ===== 攻击面管理 =====
      // 单一入口提供目标视图与带分类 Tab 的全局视图；旧地址重定向到对应 Tab。
      {
        path: 'asset-management',
        redirect: '/asset-management/space-search',
        children: [
          {
            path: 'space-search',
            name: 'AssetSpaceSearch',
            component: lazyLoad(() => import('@/views/AssetSpaceSearch.vue')),
            meta: { title: 'menu.AssetSpaceSearch', icon: 'Monitor' }
          },
          {
            path: 'exposure/dir',
            redirect: to => ({ path: '/asset-management/space-search', query: { ...to.query, view: 'global', tab: 'dir' } })
          },
          {
            path: 'exposure/js',
            redirect: to => ({ path: '/asset-management/space-search', query: { ...to.query, view: 'global', tab: 'js' } })
          },
          {
            path: 'risk/sensitive-info',
            redirect: to => ({ path: '/asset-management/space-search', query: { ...to.query, view: 'global', tab: 'sensitive' } })
          },
          {
            path: 'risk/vuln',
            redirect: to => ({ path: '/asset-management/space-search', query: { ...to.query, view: 'global', tab: 'vuln' } })
          },
        ]
      },

      // ===== 扫描中心 =====
      {
        path: 'task',
        name: 'Task',
        component: lazyLoad(() => import('@/views/Task.vue')),
        meta: { title: 'menu.Task', icon: 'List' }
      },
      {
        path: 'task/create',
        name: 'TaskCreate',
        component: lazyLoad(() => import('@/views/TaskCreate.vue')),
        meta: { title: 'menu.TaskCreate', icon: 'ListPlus' }
      },
      {
        path: 'cron-task',
        name: 'CronTask',
        component: lazyLoad(() => import('@/views/CronTask.vue')),
        meta: { title: 'menu.CronTask', icon: 'Timer' }
      },
      {
        path: 'cron-task/create',
        name: 'CronTaskCreate',
        component: lazyLoad(() => import('@/views/CronTaskCreate.vue')),
        meta: { title: 'menu.CronTaskCreate', icon: 'CalendarPlus' }
      },
      {
        path: 'task/template',
        name: 'ScanTemplate',
        component: lazyLoad(() => import('@/views/ScanTemplate.vue')),
        meta: { title: 'menu.ScanTemplate', icon: 'Document' }
      },
      // 非菜单：编辑、详情按本页路径独立验权。
      {
        path: 'task/edit/:id',
        name: 'TaskEdit',
        component: lazyLoad(() => import('@/views/TaskCreate.vue')),
        meta: { title: 'menu.TaskEdit', icon: 'List', activeMenu: '/task' }
      },
      // 缺少 ID 或多出路径段的旧书签不能通过默认菜单回落到新建表单。
      {
        path: 'task/edit/:invalid(.*)*',
        redirect: () => ({ path: taskEditFallback(useUserStore()), query: {}, hash: '' })
      },
      {
        path: 'task/detail',
        name: 'TaskDetail',
        component: lazyLoad(() => import('@/views/TaskDetail.vue')),
        meta: { title: 'menu.TaskDetail', icon: 'List', requiresQueryId: true, activeMenu: '/task' }
      },
      {
        path: 'cron-task/edit/:id',
        name: 'CronTaskEdit',
        component: lazyLoad(() => import('@/views/CronTaskCreate.vue')),
        meta: { title: 'menu.CronTaskEdit', icon: 'Timer', activeMenu: '/cron-task' }
      },

      // ===== 空间引擎 =====
      {
        path: 'space-engine/online-search',
        name: 'SpaceEngineOnlineSearch',
        component: lazyLoad(() => import('@/views/OnlineSearch.vue')),
        meta: { title: 'menu.SpaceEngineOnlineSearch', icon: 'Search' }
      },
      {
        path: 'space-engine/api-config',
        name: 'SpaceEngineApiConfig',
        component: lazyLoad(() => import('@/views/space-engine/ApiConfig.vue')),
        meta: { title: 'menu.SpaceEngineApiConfig', icon: 'Key' }
      },
      {
        path: 'space-engine/cron-task',
        name: 'SpaceEngineCronTask',
        component: lazyLoad(() => import('@/views/space-engine/CronTask.vue')),
        meta: { title: 'menu.SpaceEngineCronTask', icon: 'Timer' }
      },

      // ===== 扫描配置 =====
      {
        path: 'settings-subfinder',
        name: 'SubfinderConfig',
        component: lazyLoad(() => import('@/views/settings/SubfinderConfig.vue')),
        meta: { title: 'menu.subdomainConfig', icon: 'Search' }
      },
      {
        path: 'poc',
        name: 'Poc',
        component: lazyLoad(() => import('@/views/Poc.vue')),
        meta: { title: 'menu.Poc', icon: 'Aim' }
      },
      {
        path: 'fingerprint',
        name: 'Fingerprint',
        component: lazyLoad(() => import('@/views/Fingerprint.vue')),
        meta: { title: 'menu.Fingerprint', icon: 'Stamp' }
      },
      {
        path: 'blacklist',
        name: 'Blacklist',
        component: lazyLoad(() => import('@/views/Blacklist.vue')),
        meta: { title: 'menu.Blacklist', icon: 'CircleClose' }
      },

      {
        path: 'proxy-pool',
        name: 'ProxyConfig',
        component: lazyLoad(() => import('@/views/settings/ProxyConfig.vue')),
        meta: { title: 'navigation.proxyConfig', icon: 'Globe', roles: ['admin', 'superadmin'] }
      },
      { path: 'settings-proxy', redirect: '/proxy-pool' },

      // ===== AI 配置 / Worker =====
      {
        path: 'ai-config',
        name: 'AIConfig',
        component: lazyLoad(() => import('@/views/AIConfig.vue')),
        meta: { title: 'menu.AIConfig', icon: 'MagicStick', roles: ['admin', 'superadmin'] }
      },
      {
        path: 'worker',
        name: 'Worker',
        component: lazyLoad(() => import('@/views/Worker.vue')),
        meta: { title: 'menu.Worker', icon: 'Connection', roles: ['admin', 'superadmin'] }
      },
      {
        path: 'worker-logs',
        name: 'WorkerLogs',
        component: lazyLoad(() => import('@/views/WorkerLogs.vue')),
        meta: { title: 'menu.WorkerLogs', icon: 'Document', roles: ['admin', 'superadmin'] }
      },

      // ===== 高级配置 =====
      {
        path: 'settings-notify',
        name: 'NotifyConfig',
        component: lazyLoad(() => import('@/views/settings/NotifyConfig.vue')),
        meta: { title: 'menu.notifyConfig', icon: 'Bell', roles: ['admin', 'superadmin'] }
      },
      {
        path: 'high-risk-filter',
        name: 'HighRiskFilter',
        component: lazyLoad(() => import('@/views/HighRiskFilter.vue')),
        meta: { title: 'menu.HighRiskFilter', icon: 'Warning' }
      },

      // MCP 中心保留原路径，兼容现有角色和收藏。
      {
        path: 'settings-mcp',
        name: 'MCPManagement',
        component: lazyLoad(() => import('@/views/settings/MCPManagement.vue')),
        meta: { title: 'navigation.mcpManagement', icon: 'Connection', roles: ['admin', 'superadmin'] }
      },
      // ===== 系统管理 =====
      {
        path: 'user',
        name: 'User',
        component: lazyLoad(() => import('@/views/settings/UserManagement.vue')),
        meta: { title: 'menu.User', icon: 'User', roles: ['admin', 'superadmin'] }
      },
      {
        path: 'registration-config',
        name: 'RegistrationConfig',
        component: lazyLoad(() => import('@/views/settings/RegistrationConfig.vue')),
        meta: { title: 'settings.registration.title', icon: 'UserFilled', roles: ['admin', 'superadmin'] }
      },
      {
        path: 'organization',
        name: 'Organization',
        component: lazyLoad(() => import('@/views/settings/OrganizationManagement.vue')),
        meta: { title: 'menu.Organization', icon: 'OfficeBuilding', roles: ['admin', 'superadmin'] }
      },
      {
        path: 'settings-branding',
        name: 'BrandingConfig',
        component: lazyLoad(() => import('@/views/settings/BrandingConfig.vue')),
        meta: { title: 'menu.brandingConfig', icon: 'Picture', roles: ['admin', 'superadmin'] }
      },
      {
        path: 'settings-role',
        name: 'RoleManagement',
        component: lazyLoad(() => import('@/views/settings/RoleManagement.vue')),
        meta: { title: 'menu.RoleManagement', icon: 'User', roles: ['admin', 'superadmin'] }
      },

      // ===== 报告管理 =====
      {
        path: 'report',
        name: 'Report',
        component: lazyLoad(() => import('@/views/Report.vue')),
        meta: { title: 'navigation.reportManagement', icon: 'Document' }
      },
      // profile：由顶栏用户下拉菜单跳转
      {
        path: 'profile',
        name: 'Profile',
        component: lazyLoad(() => import('@/views/Profile.vue')),
        meta: { title: 'menu.Profile', icon: 'User' }
      },
    ]
  },
  // 404 兜底路由：未匹配的路径重定向到 Dashboard
  {
    path: '/:pathMatch(.*)*',
    name: 'NotFound',
    redirect: '/dashboard'
  }
]

const router = createRouter({
  history: createWebHistory(),
  routes
})

function taskEditFallback(user) {
  return taskFormExit(user, '/task')
}

// 新建页只在没有 id 参数时表示新建。旧编辑链接先转为正式路由，再按编辑权限检查。
function taskEditRedirect(to, user) {
  const legacy = to.name === 'TaskCreate' && Object.hasOwn(to.query, 'id')
  if (!legacy && to.name !== 'TaskEdit') return

  const id = legacy ? to.query.id : to.params.id
  const ambiguous = (!legacy && Object.hasOwn(to.query, 'id')) || Object.hasOwn(to.query, 'targetId')
  if (ambiguous || typeof id !== 'string' || !/^[0-9a-f]{24}$/i.test(id) || /^0+$/.test(id)) {
    return taskEditFallback(user)
  }
  if (legacy || id !== id.toLowerCase()) {
    const query = { ...to.query }
    delete query.id
    return { name: 'TaskEdit', params: { id: id.toLowerCase() }, query, hash: to.hash, replace: true }
  }
}

let hideProgressTimer
// 路由守卫
router.beforeEach(async (to, from, next) => {
  const userStore = useUserStore()
  // 首次直达管理员页或新建表单时，先核对服务端授权，避免误用上次缓存。
  if (userStore.token) {
    const needsCheck = !!to.meta.roles || isTaskCreationPath(matchedRoutePath(to)) ||
      (to.meta.requiresAuth !== false && !canEnterRoute(userStore, to))
    await userStore.checkAdminEntry(needsCheck)
  }
  const editRedirect = userStore.token && taskEditRedirect(to, userStore)

  // 路由切换时显示顶部加载进度条（修复 BUG #4：懒加载 chunk 首次加载空白）
  if (to.name !== from.name) {
    clearTimeout(hideProgressTimer)
    document.documentElement.classList.add('app-route-loading')
  }

  if (to.meta.requiresAuth !== false && !userStore.token) {
    // Keep only the matched internal route and an optional record ID. Search text
    // and other account-specific parameters never go into the login URL.
    const id = to.query.id
    const destination = to.path + (typeof id === 'string' && /^[a-f0-9]{24}$/i.test(id) ? '?id=' + id : '')
    next({ name: 'Login', query: { redirect: destination }, replace: true })
  } else if (to.name === 'Login' && userStore.token) {
    next(fallbackRoute(userStore, to))
  } else if (editRedirect) {
    next(editRedirect)
  } else if (userStore.token && !canEnterRoute(userStore, to)) {
    const path = matchedRoutePath(to)
    if (userStore.menuUnavailable && path === to.path && /^\/[a-z0-9/-]+$/i.test(path) &&
      !path.startsWith('//') && !to.meta.requiresQueryId && !to.matched.at(-1)?.redirect) {
      userStore.recoveryPath = path
    }
    next(to.name === 'TaskEdit' ? taskEditFallback(userStore) : fallbackRoute(userStore, to))
  } else if (to.name === 'Report' && !Object.hasOwn(to.query, 'taskId') &&
    (['periodic', 'certs'].includes(to.query.kind) || to.query.filter === 'periodic')) {
    // 旧入口统一回到任务报告，不能将周期版本号当成任务报告读取。
    next({ name: 'Report', replace: true })
  } else if (to.name === 'Report' && Object.hasOwn(to.query, 'search')) {
    // 旧报告书签可能携带上一个账号输入的检索词，不再复用或保留到页签中。
    const query = { ...to.query }
    delete query.search
    if (!Object.hasOwn(query, 'taskId') || query.kind === 'task' || query.from === 'task') {
      delete query.page
      query.reportFilters = unavailableTaskFilters
    }
    next({ name: 'Report', query, hash: to.hash, replace: true })
  } else {
    next()
  }
})

// 与直接访问共用角色及菜单判断。落点必须是无需上下文即可打开的页面。
function fallbackRoute(user, denied) {
  const paths = Array.isArray(user.menuPaths) ? user.menuPaths : []
  if (!paths.length) return '/profile'
  const rejected = matchedRoutePath(denied)
  for (const path of ['/dashboard', ...paths]) {
    if (typeof path !== 'string' || !path.startsWith('/') || path.startsWith('//') ||
        path === rejected || path.includes(':')) continue
    const target = router.resolve(path)
    const record = target.matched.at(-1)
    if (!record || record.path !== path || record.redirect || target.meta.requiresAuth === false ||
        target.meta.requiresQueryId) continue
    if (canEnterRoute(user, target)) return path
  }
  return '/profile'
}

// 不在单个分包完成时重置标记，外壳和页面可能同时加载。仅保存路由模式，不保存查询内容。
router.afterEach((to, from, failure) => {
  const failed = to.matched.some(record => record.components?.default === RouteLoadError)
  const hideProgress = () => document.documentElement.classList.remove('app-route-loading')
  if (failure || failed) hideProgress()
  else hideProgressTimer = setTimeout(hideProgress, 300)
  if (failure) return
  if (to.path !== '/profile') {
    const user = useUserStore()
    if (user.recoveryPath) user.recoveryPath = ''
  }
  const key = 'cscan:chunk-reload:' + matchedRoutePath(to)
  try {
    if (!failed) {
      sessionStorage.removeItem(key)
      return
    }
    if (sessionStorage.getItem(key)) return
    sessionStorage.setItem(key, '1')
  } catch {
    // 无法持久化重试次数时只提供手动入口，避免死循环。
    return
  }
  window.location.reload()
})

export default router
