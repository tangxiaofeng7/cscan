import { defineStore } from 'pinia'
import { ref, computed, watch } from 'vue'
import { isTaskCreationPath } from '@/config/taskNavigation'
import { localAvatarSrc } from '@/utils/avatar'
import { clearTaskFilters, taskFilterScope } from '@/utils/taskListQuery'
import { clearPrivateCache } from '@/utils/sessionPrivacy'
import { clearMCPJobs } from '@/utils/mcpJobReferences'
import { login as loginApi, getUserProfile, syncRoleMenus } from '@/api/auth'
import { successfulResponse } from '@/composables/useReadState'

// 默认头像路径
export const DEFAULT_AVATAR = '/default-avatar.jpg'

// 只用于区分登录批次，不参与身份认证，也不包含令牌内容。
const loginSessionKey = 'cscan:login-session'
function loginSession(renew = false) {
  try {
    const saved = !renew && localStorage.getItem(loginSessionKey)
    if (saved) return saved
    const id = Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, '0')).join('')
    localStorage.setItem(loginSessionKey, id)
    return id
  } catch {
    try { localStorage.removeItem(loginSessionKey) } catch { /* 筛选缓存不可用 */ }
    return ''
  }
}

const ATTACK_SURFACE_PATH = '/asset-management/space-search'
const LEGACY_ATTACK_SURFACE_PATHS = [
  '/asset-management/exposure/dir',
  '/asset-management/exposure/js',
  '/asset-management/risk/sensitive-info',
  '/asset-management/risk/vuln'
]

function cachedPaths(key) {
  try {
    const paths = JSON.parse(localStorage.getItem(key))
    if (Array.isArray(paths)) return paths.filter(path => typeof path === 'string')
  } catch { /* 旧版或损坏的菜单缓存不能阻止权限同步 */ }
  return []
}

export const useUserStore = defineStore('user', () => {
  const token = ref(localStorage.getItem('token') || '')
  // 兼容升级时已登录的账号。刷新沿用同一标识，重新登录则轮换。
  const loginSessionId = ref(token.value ? loginSession() : '')
  // 即使存储不可用或同一用户拿到相同令牌，本标签页也能区分两次登录。
  const loginRevision = ref(0)
  const userId = ref(localStorage.getItem('userId') || '')
  const username = ref(localStorage.getItem('username') || '')
  const role = ref(localStorage.getItem('role') || '')
  const avatar = ref(localStorage.getItem('avatar') || '')
  const menuPaths = ref(cachedPaths('menuPaths'))
  // 系统全部受管控路径：用于区分「无权访问」与「不纳入权限管控」（如个人中心）
  const managedPaths = ref(cachedPaths('managedPaths'))
  // 本地标记只能提示需要同步。管理员权限由本次登录或同步的服务端回执授予。
  const adminFlag = ref(null)
  const menuUnavailable = ref(false)
  // In memory only. Never persist route parameters, search text or return URLs.
  const recoveryPath = ref('')
  const cachedAdmin = localStorage.getItem('isAdmin') === '1'
  let checkCachedAdmin = cachedAdmin
  let entryMenuCheck
  const emptyProfile = () => ({ email: '', phone: '', status: '', lastLoginTime: 0, createTime: 0 })
  const profile = ref(emptyProfile())

  const isLoggedIn = computed(() => !!token.value)
  const isAdmin = computed(() => adminFlag.value === true)
  const avatarSrc = computed(() => localAvatarSrc(avatar.value) || DEFAULT_AVATAR)

  let profileRefresh
  let loginProfileReady = false
  let loginProfileAt
  let menuRequestVersion = 0
  let loginAttempt = 0

  function isCurrentLogin() {
    if (!token.value) return false
    try {
      const storedToken = localStorage.getItem('token')
      if (storedToken !== token.value) return false
      const saved = localStorage.getItem(loginSessionKey)
      // 标识不可用时仍按原登录信息刷新权限，只有筛选持久化降级。
      return !loginSessionId.value || saved === loginSessionId.value
    } catch { return true }
  }

  function rotateLoginSession(nextToken) {
    clearPrivateCache()
    loginRevision.value++
    loginSessionId.value = nextToken ? loginSession(true) : ''
  }

  watch(token, rotateLoginSession, { flush: 'sync' })
  watch([loginRevision, loginSessionId, userId, role], () => {
    clearMCPJobs()
    profileRefresh = undefined
    loginProfileReady = false
    loginProfileAt = undefined
    menuRequestVersion++
    adminFlag.value = null
    menuUnavailable.value = false
    recoveryPath.value = ''
    checkCachedAdmin = false
    entryMenuCheck?.replace(false)
    entryMenuCheck = undefined
  }, { flush: 'sync' })
  watch([token, () => taskFilterScope({
    loginSessionId: loginSessionId.value, userId: userId.value, role: role.value, isAdmin: adminFlag.value ?? cachedAdmin,
    menuPaths: menuPaths.value, managedPaths: managedPaths.value
  })], clearTaskFilters, { flush: 'sync' })

  // 直达个人中心时子页先于布局挂载。仅标记这次登录的完整资料，不另存个人信息。
  watch([username, avatar, profile, menuPaths, managedPaths, adminFlag], () => {
    loginProfileAt = undefined
  }, { flush: 'sync' })

  function takeLoginProfile() {
    const at = loginProfileAt
    loginProfileAt = undefined
    if (!loginProfileReady || at === undefined || !isCurrentLogin()) return
    const age = Date.now() - at
    if (age < 0 || age > 6000) return
    return { code: 0, id: userId.value, role: role.value, username: username.value, avatar: avatar.value, ...profile.value }
  }

  async function login(loginForm) {
    // 两个尚未登录的标签都可能在等登录回执，先完成登录的标签持有新会话。
    const attempt = ++loginAttempt
    const storedSession = localStorage.getItem(loginSessionKey)
    const previousToken = token.value
    const rejectStale = () => { throw Object.assign(new Error('Login session changed'), { code: 401 }) }
    if ((localStorage.getItem('token') || '') !== previousToken || (previousToken && !isCurrentLogin())) rejectStale()
    const res = await loginApi(loginForm)
    if (attempt !== loginAttempt || (localStorage.getItem('token') || '') !== previousToken ||
      localStorage.getItem(loginSessionKey) !== storedSession) rejectStale()
    if (!res || typeof res.code !== 'number' || (res.code === 0 && !successfulResponse(res))) {
      throw Object.assign(new Error('Invalid login response'), { code: 'INVALID_LOGIN_RESPONSE' })
    }
    if (res.code === 0) {
      if (typeof res.token !== 'string' || !res.token.trim() ||
        typeof res.userId !== 'string' || !res.userId.trim() ||
        typeof res.username !== 'string' || !res.username.trim() ||
        typeof res.role !== 'string' || !res.role.trim()) {
        throw Object.assign(new Error('登录响应缺少有效认证信息'), { code: 'INVALID_LOGIN_RESPONSE' })
      }
      if (token.value === res.token) rotateLoginSession(res.token)
      token.value = res.token
      userId.value = res.userId
      username.value = res.username
      role.value = res.role

      localStorage.setItem('token', res.token)
      localStorage.setItem('userId', res.userId)
      localStorage.setItem('username', res.username)
      localStorage.setItem('role', res.role)
      setAvatar('')
      profile.value = emptyProfile()
      // 旧版 API 在角色没有菜单时会省略空数组。
      const validMenus = validMenuSnapshot(res)
      setMenuPaths(validMenus ? res.menuPaths : [])
      if (validPaths(res.allPaths)) setManagedPaths(res.allPaths)
      setAdminFlag(validMenus && res.isAdmin === true)

      const revision = loginRevision.value
      await refreshProfile({ duringLogin: true })
      if (attempt !== loginAttempt || revision !== loginRevision.value || !isCurrentLogin()) rejectStale()
      loginProfileReady = profile.value.status === 'enable'
    }
    return res
  }

  // refreshProfile 拉取当前用户个人信息（含头像、邮箱、电话、登录时间）
  async function refreshProfile({ syncPermissions = false, duringLogin = false, afterAccountUpdate = false } = {}) {
    if (!isCurrentLogin()) return
    if (afterAccountUpdate) {
      // 本人账号刚被修改。登录、入口和写前查询的结果都不能证明写后的权限。
      loginProfileReady = false
      syncPermissions = true
      menuRequestVersion++
      entryMenuCheck?.replace(false)
      entryMenuCheck = undefined
    } else if (profileRefresh?.afterAccountUpdate) {
      // 布局刷新等待完整的写后核验，不能在读菜单期间用普通资料回执取代它。
      await profileRefresh.done.catch(() => {})
      return
    }
    // 布局挂载或其他主动刷新后，即便稍后进入个人中心，也需重新读取。
    loginProfileAt = undefined
    if (syncPermissions && loginProfileReady) {
      loginProfileReady = false
      return syncMenus()
    }
    const owner = userId.value
    const requestRole = role.value
    let refresh
    let verified = false
    try {
      const request = afterAccountUpdate ? getUserProfile({ fresh: true }) : getUserProfile()
      // 头像刷新若加入布局的同一请求，保留布局原本要求的菜单同步。
      if (profileRefresh && profileRefresh.request === request) {
        profileRefresh.syncPermissions ||= syncPermissions
        await profileRefresh.done
        return
      }
      refresh = { request, syncPermissions, afterAccountUpdate }
      profileRefresh = refresh
      refresh.done = applyProfile()
      verified = (await refresh.done) === true
    } catch (error) {
      // 拦截器已提示过期并注销。登录页将数字 401 专用于其他标签接管的提醒。
      if (duringLogin && error?.sessionExpiredHandled === true) {
        throw Object.assign(new Error('Session expired'), { code: 'SESSION_EXPIRED' })
      }
      // 后台刷新失败时保留上次成功的显示值，个人中心自行展示读取错误。
    } finally {
      if (refresh && refresh === profileRefresh) {
        profileRefresh = undefined
        if (afterAccountUpdate && !verified && isCurrentLogin()) {
          // 写后身份或菜单不完整时撤回旧授权，保留受管路径以免放开受限页面。
          menuRequestVersion++
          setAdminFlag(false)
          setMenuPaths([])
        }
      }
    }
    if (afterAccountUpdate) return verified

    async function applyProfile() {
      const res = await refresh.request
      if (refresh !== profileRefresh || userId.value !== owner || role.value !== requestRole || !isCurrentLogin()) return
      const success = successfulResponse(res)
      if (res?.code === 401 || res?.code === 404 || (success &&
          ((res.id && res.id !== owner) || (res.role && res.role !== requestRole) ||
            ['disable', 'pending'].includes(res.status)))) {
        // 角色已变更时旧登录凭据仍携带原角色，不能据此重新同步菜单。
        logout()
        return
      }
      if (!success) return
      if (afterAccountUpdate && (res.id !== owner || res.role !== requestRole || res.status !== 'enable' ||
          typeof res.username !== 'string' || !res.username.trim())) return false
      // 兼容旧版的部分字段回执，但不能用缺失资料清空已有头像和联系方式。
      if (typeof res.username === 'string' && res.username.trim() &&
          (res.status === undefined || res.status === 'enable')) {
        setUsername(res.username)
        if (typeof res.avatar === 'string' || res.status === 'enable') setAvatar(res.avatar || '')
        if (res.status === 'enable') setProfile({
          email: res.email || '',
          phone: res.phone || '',
          status: res.status,
          lastLoginTime: res.lastLoginTime || 0,
          createTime: res.createTime || 0
        })
        if (duringLogin && res.status === 'enable' && res.id === owner && res.role === requestRole &&
            [res.email, res.phone, res.avatar].every(value => typeof value === 'string') &&
            [res.createTime, res.lastLoginTime].every(value => value === undefined || Number.isSafeInteger(value))) {
          loginProfileAt = Date.now()
        }
      }
      if (afterAccountUpdate) return readMenus()
      if (refresh.syncPermissions && res.role) {
        // 与路由并发时等入口检查结束。只有成功应用的回执可省掉布局这次读取。
        while (entryMenuCheck) {
          const check = entryMenuCheck
          const applied = await check.result
          if (refresh !== profileRefresh || !isCurrentLogin()) return
          if (check !== entryMenuCheck) continue
          entryMenuCheck = undefined
          if (applied) return
        }
        await syncMenus()
      }
    }
  }

  // 旧入口保留：仅刷新头像（向后兼容 UserManagement.vue 等调用点）
  async function refreshAvatar() {
    return refreshProfile()
  }

  function setAvatar(url) {
    if (!isCurrentLogin()) return
    avatar.value = url || ''
    if (url) {
      localStorage.setItem('avatar', url)
    } else {
      localStorage.removeItem('avatar')
    }
  }

  function setUsername(name) {
    if (!name || !isCurrentLogin()) return
    username.value = name
    localStorage.setItem('username', name)
  }

  function setProfile(partial) {
    if (isCurrentLogin()) profile.value = { ...profile.value, ...partial }
  }

  function forgetSession() {
    clearPrivateCache()
    loginAttempt++
    clearTaskFilters()
    token.value = ''
    userId.value = ''
    username.value = ''
    role.value = ''
    avatar.value = ''
    menuPaths.value = []
    managedPaths.value = []
    adminFlag.value = null
    profile.value = emptyProfile()
  }

  function logout() {
    const ownsStoredLogin = isCurrentLogin()
    forgetSession()
    // 另一个标签已重新登录时，仅清空本标签内存与筛选。
    if (!ownsStoredLogin) return
    try { localStorage.removeItem(loginSessionKey) } catch { /* 筛选缓存不可用 */ }
    localStorage.removeItem('token')
    localStorage.removeItem('userId')
    localStorage.removeItem('username')
    localStorage.removeItem('role')
    localStorage.removeItem('avatar')
    localStorage.removeItem('menuPaths')
    localStorage.removeItem('managedPaths')
    localStorage.removeItem('isAdmin')
  }

  // 重读相同权限时保留原数组，避免列表中每个权限判断都重新渲染。
  function updatePaths(key, current, paths) {
    const next = paths.filter(p => typeof p === 'string')
    if (current.value.length !== next.length || next.some((path, i) => path !== current.value[i])) current.value = next
    const json = JSON.stringify(next)
    if (localStorage.getItem(key) !== json) localStorage.setItem(key, json)
  }

  function setMenuPaths(paths) {
    updatePaths('menuPaths', menuPaths, Array.isArray(paths) ? paths : [])
  }

  function setAdminFlag(flag) {
    adminFlag.value = !!flag
    localStorage.setItem('isAdmin', adminFlag.value ? '1' : '0')
  }

  function validPaths(paths) {
    return Array.isArray(paths) && paths.every(path => typeof path === 'string' && path.startsWith('/') && path.trim() === path)
  }

  function validMenuSnapshot(res) {
    if (!successfulResponse(res) || !validPaths(res.allPaths) || !res.allPaths.length) return false
    if (res.isAdmin !== undefined && typeof res.isAdmin !== 'boolean') return false
    if (res.menuPaths === undefined) return !res.isAdmin
    if (!validPaths(res.menuPaths)) return false
    return !res.isAdmin || res.menuPaths.every(path => res.allPaths.includes(path))
  }

  // 将已经等待的路由交给同一登录中的最新核验。旧请求无论先到或超时，都不再决定路由。
  function trackEntryCheck(read) {
    let replace
    const result = new Promise(resolve => {
      replace = resolve
      read.then(resolve, () => resolve(false))
    })
    entryMenuCheck?.replace(result)
    entryMenuCheck = { result, replace }
    return result
  }

  // 进入受限页和切回窗口时等待本人写后核验，包括等待期间发起的更新核验。
  async function waitForAccountUpdate() {
    let verified = false
    while (profileRefresh?.afterAccountUpdate) {
      const check = profileRefresh
      verified = await check.done.catch(() => false)
      if (check === profileRefresh) break
    }
    if (token.value && !isCurrentLogin()) forgetSession()
    return verified === true && isCurrentLogin()
  }

  // 首次加载时先检查缓存提示或受限路由，布局仍要读取并核对用户身份。
  async function checkAdminEntry(restricted) {
    // 其他标签接管可能早于 storage 事件，也可能发生在等待权限回执时。
    if (!isCurrentLogin()) {
      if (token.value) forgetSession()
      return
    }
    if (profileRefresh?.afterAccountUpdate) return waitForAccountUpdate()
    if (!entryMenuCheck) {
      if (!(restricted && menuUnavailable.value) &&
        (adminFlag.value !== null || (!restricted && !checkCachedAdmin))) return
      checkCachedAdmin = false
      trackEntryCheck(readMenus())
    }
    const check = entryMenuCheck
    const applied = await check.result
    if (!applied && entryMenuCheck === check) entryMenuCheck = undefined
    if (profileRefresh?.afterAccountUpdate) return waitForAccountUpdate()
    if (token.value && !isCurrentLogin()) {
      forgetSession()
      return false
    }
    return applied
  }

  function setManagedPaths(paths) {
    if (!Array.isArray(paths)) return
    updatePaths('managedPaths', managedPaths, paths)
  }

  // canAccess 判定路由是否可访问。不在受管控清单内的路由（如个人中心）恒放行。
  function canAccess(routePath, adminOnly = false) {
    if (!routePath || routePath === '/profile') return true
    if (menuUnavailable.value) return false
    // Custom roles with the administrator flag cannot delegate MCP access.
    if (routePath === '/settings-mcp') {
      if (role.value !== 'superadmin' && role.value !== 'admin') return false
      adminOnly = true
    }
    if (adminOnly) return isAdmin.value && managedPaths.value.includes(routePath) &&
      menuPaths.value.includes(routePath) && isCurrentLogin()
    // 新建入口须有明确授权，旧缓存或不完整的菜单清单不能把表单当成公共页。
    if (isTaskCreationPath(routePath)) {
      return managedPaths.value.includes(routePath) && menuPaths.value.includes(routePath) && isCurrentLogin()
    }
    if (!managedPaths.value.includes(routePath)) return true
    if (!Array.isArray(menuPaths.value) || menuPaths.value.length === 0) return false
    if (routePath === ATTACK_SURFACE_PATH) {
      return menuPaths.value.includes(ATTACK_SURFACE_PATH) ||
        LEGACY_ATTACK_SURFACE_PATHS.some(path => menuPaths.value.includes(path))
    }
    return menuPaths.value.includes(routePath)
  }

  // syncMenus 重新拉取当前角色的菜单权限与管理员标记（角色配置变更后调用）
  function syncMenus() {
    if (profileRefresh?.afterAccountUpdate) return waitForAccountUpdate()
    const read = readMenus()
    // 布局尚未接收入口结果时，以更新的主动核验为准。
    if (entryMenuCheck) trackEntryCheck(read)
    return read
  }

  async function readMenus() {
    if (!isCurrentLogin()) return false
    const version = ++menuRequestVersion
    let res
    let unavailable
    try {
      res = await syncRoleMenus()
      unavailable = Number(res?.code) >= 500 || Number(res?.data?.code) >= 500
    } catch (error) {
      const status = error?.response?.status ?? error?.status
      unavailable = !status || status >= 500
    }
    if (version !== menuRequestVersion || !isCurrentLogin()) return false
    if (!validMenuSnapshot(res)) {
      // 保留受管范围，避免把原本受限的页面当作无需授权的页面。
      menuUnavailable.value = unavailable
      setAdminFlag(false)
      setMenuPaths([])
      return false
    }
    setMenuPaths(res.menuPaths)
    setManagedPaths(res.allPaths)
    setAdminFlag(res.isAdmin === true)
    menuUnavailable.value = false
    return true
  }

  return {
    token,
    loginSessionId,
    loginRevision,
    isCurrentLogin,
    userId,
    username,
    role,
    avatar,
    menuPaths,
    managedPaths,
    avatarSrc,
    profile,
    isLoggedIn,
    isAdmin,
    checkAdminEntry,
    menuUnavailable,
    recoveryPath,
    login,
    logout,
    forgetSession,
    setAvatar,
    setUsername,
    setProfile,
    setMenuPaths,
    setAdminFlag,
    setManagedPaths,
    canAccess,
    syncMenus,
    refreshProfile,
    takeLoginProfile,
    refreshAvatar
  }
})
