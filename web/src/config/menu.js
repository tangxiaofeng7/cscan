/**
 * 导航、搜索和角色权限共用的页面清单。actionFor 仅描述行内操作的归属，不授予列表权限。
 * index 即路由路径，需与后端 model.MenuPathList() 保持同步。
 */
import {
  Settings2 as Setting, Layers as Monitor, ListChecks as List, ListPlus, CalendarPlus, Search, Scan as Aim,
  LayoutDashboard as Odometer, Fingerprint as Stamp, Network as Connection,
  KeyRound as Key, Building2 as OfficeBuilding, Bell, Users as User, UserRoundPlus as UserFilled,
  SquareTerminal as Document, Ban as CircleClose, TriangleAlert as Warning, Timer, LayoutTemplate,
  Palette as Picture, Sparkles as MagicStick, SlidersHorizontal as Operation, Globe, ShieldCheck, Blocks, Files, Cable
} from 'lucide-vue-next'
import { taskCreationPaths } from './taskNavigation'

export function buildCreationMenu(t) {
  return [
    { index: taskCreationPaths.task, icon: ListPlus, label: t('menu.TaskCreate'), mode: t('navigation.singleTask') },
    { index: taskCreationPaths.plan, icon: CalendarPlus, label: t('menu.CronTaskCreate'), mode: t('navigation.scheduledPlan') }
  ]
}

// buildMenu 构造菜单树，t 为 vue-i18n 的翻译函数（在 computed 中调用以响应语言切换）
export function buildMenu(t) {
  const tasks = { key: 'tasks', label: t('navigation.scanGroup') }
  const [newTask, newPlan] = buildCreationMenu(t)
  const listWithAction = (index, icon, label, action) => [
    { type: 'item', index, icon, label, roleGroup: tasks },
    { type: 'item', ...action, actionFor: index, roleGroup: tasks }
  ]
  return [
    { type: 'item', index: '/dashboard', icon: Odometer, label: t('navigation.dashboard') },
    { type: 'item', index: '/asset-management/space-search', icon: Monitor, label: t('navigation.assetManagement') },
    { type: 'divider' },
    ...listWithAction('/task', List, t('navigation.taskManagement'), newTask),
    ...listWithAction('/cron-task', Timer, t('navigation.cronTask'), newPlan),
    { type: 'item', index: '/task/template', icon: LayoutTemplate, label: t('menu.ScanTemplate'), roleGroup: tasks },
    { type: 'submenu', index: 'space-engine-menu', icon: Globe, label: t('navigation.spaceEngine'), items: [
      { index: '/space-engine/online-search', icon: Search, label: t('navigation.onlineSearch') },
      { index: '/space-engine/api-config', icon: Key, label: t('navigation.spaceEngineApiConfig') },
      { index: '/space-engine/cron-task', icon: Timer, label: t('navigation.spaceEngineCronTask') },
    ]},
    { type: 'submenu', index: 'scan-config-menu', icon: Operation, label: t('navigation.scanConfig'), items: [
      { index: '/settings-subfinder', icon: Search, label: t('navigation.subdomainConfig') },
      { index: '/poc', icon: Aim, label: t('navigation.pocManagement') },
      { index: '/fingerprint', icon: Stamp, label: t('navigation.fingerprintManagement') },
      { index: '/blacklist', icon: CircleClose, label: t('navigation.blacklist') },
      { index: '/proxy-pool', icon: Globe, label: t('navigation.proxyConfig'), adminOnly: true },
    ]},
    { type: 'divider' },
    { type: 'item', index: '/report', icon: Files, label: t('navigation.reportManagement') },
    { type: 'divider' },
    { type: 'item', index: '/ai-config', icon: MagicStick, label: t('navigation.aiConfig'), adminOnly: true },
    { type: 'item', index: '/settings-mcp', icon: Cable, label: t('navigation.mcpManagement'), adminOnly: true },
    { type: 'item', index: '/worker', icon: Connection, label: t('navigation.workerNodes'), adminOnly: true },
    { type: 'item', index: '/worker-logs', icon: Document, label: t('navigation.workerLogs'), adminOnly: true },
    { type: 'submenu', index: 'advanced-config-menu', icon: Blocks, label: t('navigation.advancedConfig'), items: [
      { index: '/settings-notify', icon: Bell, label: t('navigation.notifyConfig'), adminOnly: true },
      { index: '/high-risk-filter', icon: Warning, label: t('navigation.highRiskFilter') },
    ]},
    { type: 'submenu', index: 'system-management', icon: Setting, label: t('navigation.systemManagement'), items: [
      { index: '/user', icon: User, label: t('navigation.userManagement'), adminOnly: true },
      { index: '/registration-config', icon: UserFilled, label: t('settings.registration.title'), adminOnly: true },
      { index: '/organization', icon: OfficeBuilding, label: t('navigation.organizationManagement'), adminOnly: true },
      { index: '/settings-branding', icon: Picture, label: t('navigation.brandingConfig'), adminOnly: true },
      { index: '/settings-role', icon: ShieldCheck, label: t('navigation.roleManagement'), adminOnly: true },
    ]},
  ]
}

/**
 * buildMenuGroups 将菜单树摊平为「分组 → 菜单项」两级结构，供角色权限配置的树形选择使用。
 * allowedPaths 为后端返回的可配置路径白名单，用于过滤掉菜单里尚未纳管的路由。
 */
export function buildMenuGroups(t, allowedPaths) {
  const allowed = Array.isArray(allowedPaths) ? new Set(allowedPaths) : null
  const pick = path => !allowed || allowed.has(path)

  const groups = []
  const general = { key: 'standalone', label: t('roleManagement.generalMenus') }
  const standalone = new Map()

  for (const group of buildMenu(t)) {
    if (group.type === 'divider') continue
    if (group.type === 'item') {
      if (!pick(group.index)) continue
      const category = group.roleGroup || general
      if (!standalone.has(category.key)) {
        const section = { ...category, children: [] }
        standalone.set(category.key, section)
        groups.push(section)
      }
      standalone.get(category.key).children.push({ path: group.index, label: group.label })
      continue
    }
    const children = group.items.filter(item => pick(item.index)).map(item => ({ path: item.index, label: item.label }))
    if (children.length > 0) {
      groups.push({ key: group.index, label: group.label, children })
    }
  }

  // 只有需要记录上下文的子页保留在额外授权组。
  const extraLabelKeys = {
    '/task/edit/:id': 'menu.TaskEdit',
    '/task/detail': 'menu.TaskDetail',
    '/cron-task/edit/:id': 'menu.CronTaskEdit'
  }
  const grouped = new Set(groups.flatMap(g => g.children.map(c => c.path)))
  const extras = Array.from(allowed || []).filter(p => !grouped.has(p))
  if (extras.length > 0) {
    groups.push({
      key: 'extra',
      label: t('roleManagement.subPageMenus'),
      children: extras.map(path => ({
        path,
        label: extraLabelKeys[path] ? t(extraLabelKeys[path]) : path
      }))
    })
  }

  return groups
}
