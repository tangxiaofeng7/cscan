import { computed, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { House } from 'lucide-vue-next'
import { useUserStore } from '@/stores/user'
import { useAppearanceStore } from '@/stores/appearance'
import { buildMenu } from '@/config/menu'

const groups = [
  { id: 'assets', title: 'overviewGroup' },
  { id: 'tasks', title: 'scanGroup' },
  { id: 'reports', title: 'reportManagement' },
  { id: 'operations', title: 'manageGroup' }
]

export function useConsoleNavigation() {
  const { t } = useI18n()
  const user = useUserStore()
  const { options, saved } = useAppearanceStore()
  const route = useRoute()
  const router = useRouter()
  const owner = user.userId || user.username
  const storageKey = 'cscan:stars:' + owner
  const tabKey = 'cscan:tabs:' + owner
  function readFavorites() {
    try {
      const stored = JSON.parse(localStorage.getItem(storageKey))
      if (Array.isArray(stored)) return [...new Set(stored.filter(path => typeof path === 'string'))]
    } catch { /* 忽略无效的本地收藏记录 */ }
    return []
  }
  const favorites = ref(readFavorites())
  function syncFavorites(event) {
    if (event.key === storageKey || event.key === null) favorites.value = readFavorites()
  }
  window.addEventListener('storage', syncFavorites)
  onScopeDispose(() => window.removeEventListener('storage', syncFavorites))

  // 按路径独立验权。只有列表也可见时，才把新建入口收到对应行尾。
  const visibleSections = computed(() => {
    const result = groups.map(group => ({ ...group, items: [] }))
    let index = 0
    const allowed = item => (!item.adminOnly || user.isAdmin) && user.canAccess(item.index, item.adminOnly)
    for (const item of buildMenu(t)) {
      if (item.type === 'divider') {
        index += 1
      } else if (item.type === 'submenu') {
        const items = item.items.filter(allowed)
        if (items.length) result[index].items.push({ ...item, items })
      } else if (allowed(item)) {
        const rows = result[index].items
        const owner = item.actionFor && rows.find(row => row.index === item.actionFor)
        if (owner) owner.action = item
        else rows.push(item)
      }
    }
    return result.filter(group => group.items.length)
  })
  // 搜索、收藏、页签仍以页面为单位，只有导航高亮跟随列表。
  const entries = computed(() => visibleSections.value.flatMap(group => group.items.flatMap(item => {
    if (item.items) return item.items.map(child => ({ ...child, parent: item.label }))
    if (!item.action) return item
    return [item, { ...item.action, parent: item.label, section: item.roleGroup.label, activeMenu: item.index }]
  })).map(item => ({ ...item, starred: favorites.value.includes(item.index) })))
  const current = computed(() => entries.value.find(item => item.index === route.path))
  const activePath = computed(() => route.meta.activeMenu || current.value?.activeMenu || route.path)
  const starred = computed(() => favorites.value.includes(route.path))
  function toggleFavorite() {
    if (!current.value || !owner) return
    const path = route.path
    const remove = starred.value
    function persist() {
      if (owner !== (user.userId || user.username)) return
      const latest = new Set(readFavorites())
      if (remove) latest.delete(path)
      else latest.add(path)
      favorites.value = [...latest]
      try {
        localStorage.setItem(storageKey, JSON.stringify(favorites.value))
      } catch { /* 存储不可写时保留当前页状态 */ }
    }
    // Two tabs can both read before either storage event arrives.
    if (navigator.locks?.request) return navigator.locks.request(storageKey, persist).catch(persist)
    persist()
  }

  // 仅记忆有权限的菜单和个人中心。查询条件、锚点、详情和编辑记录 ID 只留在内存中。
  const home = { path: '/dashboard', fullPath: '/dashboard', title: 'menu.Dashboard', icon: House }
  const restorable = computed(() => {
    const paths = new Set(entries.value.map(item => item.index))
    paths.add('/profile')
    if (saved.homePinned) paths.delete(home.path)
    return paths
  })
  function pageTab(target) {
    const { path, hash, matched, meta } = target
    let fullPath = target.fullPath
    if (target.query.preview === 'fantastic') {
      const query = { ...target.query }
      delete query.preview
      fullPath = router.resolve({ path, query, hash }).fullPath
    }
    return { path, fullPath, pattern: matched.at(-1)?.path, title: meta.title, roles: meta.roles }
  }
  const visited = shallowRef([])
  if (owner && saved.rememberTabs) {
    try {
      const paths = JSON.parse(localStorage.getItem(tabKey))
      if (Array.isArray(paths)) {
        visited.value = [...new Set(paths)].filter(path => restorable.value.has(path))
          .map(path => pageTab(router.resolve(path)))
      }
    } catch { /* 忽略过期的本地记录 */ }
  }
  const tabs = computed(() => {
    const pages = visited.value.filter(tab =>
      (!options.homePinned || tab.path !== home.path) && user.canAccess(tab.pattern, !!tab.roles?.includes('admin')) &&
      (!tab.roles || (tab.roles.includes('admin') ? user.isAdmin : tab.roles.includes(user.role)))
    )
    if (options.homePinned && user.canAccess(home.path)) pages.unshift(home)
    return pages.map(tab => {
      const entry = entries.value.find(item => item.index === tab.path)
      const isHome = tab.path === home.path
      const label = (isHome && options.homeTitle.trim()) || entry?.label || t(tab.title)
      return { ...tab, label, icon: isHome ? home.icon : entry?.icon, pinned: isHome && options.homePinned }
    })
  })
  watch(() => route.fullPath, () => {
    if (!route.meta.title) return
    const tab = pageTab(route)
    const pages = [...visited.value]
    const index = pages.findIndex(item => item.path === tab.path)
    if (index === -1) pages.push(tab)
    else pages[index] = tab
    visited.value = pages
  }, { immediate: true })
  watch([visited, () => saved.rememberTabs, () => saved.homePinned], ([pages, remember]) => {
    if (!owner || route.query.preview === 'fantastic' || owner !== (user.userId || user.username)) return
    try {
      if (!remember) localStorage.removeItem(tabKey)
      else localStorage.setItem(tabKey, JSON.stringify(pages.map(tab => tab.path).filter(path => restorable.value.has(path))))
    } catch { /* 存储不可用时仍可使用本次访问的标签 */ }
  }, { immediate: saved.rememberTabs })
  function closeOthers() {
    visited.value = visited.value.filter(tab => tab.path === route.path)
  }
  async function closeTab(path) {
    if (path === route.path) {
      const index = tabs.value.findIndex(tab => tab.path === path)
      const next = tabs.value[index - 1] || tabs.value[index + 1]
      if (!next || await router.push(next.fullPath)) return
    }
    visited.value = visited.value.filter(tab => tab.path !== path)
  }
  return { visibleSections, entries, activePath, current, starred, toggleFavorite, tabs, closeOthers, closeTab }
}
