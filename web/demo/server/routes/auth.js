// Authentication, profile, roles, users and organizations.
// Any non-empty username/password is accepted; the demo identity is always an administrator
// so every page is reachable. The username is encoded into the token so a refresh restores it.
import { ok, fail, paginate, oid, text } from '../util.js'
import { USERS, ROLES, ORG } from '../seed.js'

// Must mirror internal/model/role.go MenuPathList().
export const ALL_PATHS = [
  '/dashboard',
  '/asset-management/space-search',
  '/task', '/task/create',
  '/cron-task', '/cron-task/create',
  '/task/template',
  '/report',
  '/task/detail',
  '/task/edit/:id',
  '/cron-task/edit/:id',
  '/space-engine/online-search', '/space-engine/api-config', '/space-engine/cron-task',
  '/settings-subfinder', '/poc', '/fingerprint', '/blacklist', '/proxy-pool',
  '/ai-config', '/settings-mcp', '/worker', '/worker-logs', '/settings-notify', '/high-risk-filter',
  '/user', '/registration-config', '/organization', '/settings-branding', '/settings-role'
]
export const MENU_PATHS = ALL_PATHS

const DEMO_USER_ID = '6a5e2c0d4f0a1b2c3d4e5f61'
const b64url = (s) => btoa(unescape(encodeURIComponent(s))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
const unb64url = (s) => { try { return decodeURIComponent(escape(atob(s.replace(/-/g, '+').replace(/_/g, '/')))) } catch { return '' } }

export function issueToken(username) {
  return `demo.${b64url(username)}.${Array.from(crypto.getRandomValues(new Uint8Array(8)), (b) => b.toString(16).padStart(2, '0')).join('')}`
}

/** Accepts any demo token; a non-demo token (e.g. from a previous real deployment) is rejected. */
export function userFromToken(token) {
  if (typeof token !== 'string' || !token.startsWith('demo.')) return null
  const username = unb64url(token.split('.')[1] || '')
  return username ? { id: DEMO_USER_ID, username, role: 'admin' } : null
}

export function profileFor(user) {
  const seed = USERS.find((u) => u.username === user.username) || USERS[1]
  return {
    id: user.id,
    username: user.username,
    nickname: seed.nickname === '管理员' ? user.username : seed.nickname,
    email: `${user.username}@example.com`,
    phone: seed.phone || '',
    avatar: '',
    role: 'admin',
    status: 'enable',
    lastLoginTime: Math.floor(Date.now() / 1000) - 120,
    createTime: Math.floor(Date.now() / 1000) - 90 * 86400
  }
}

const userView = (u, i) => ({
  id: u.id, username: u.username, nickname: u.nickname, role: u.role, status: u.status, email: u.email, phone: u.phone,
  organizationId: u.organizationId, organizationName: u.organizationName, avatar: '',
  createTime: u.createTime, lastLoginTime: u.lastLoginTime, managedOrganizations: i < 2 ? [ORG.id] : []
})

const roleView = (r, i) => ({
  id: r.id, name: r.name, displayName: r.label, label: r.label, description: r.description, isBuiltin: r.isBuiltin, isBuiltIn: r.isBuiltin,
  isSuperadmin: r.name === 'superadmin', userCount: r.userCount, revision: '6a5e2c0d4f0a1b2c3d4e5f7' + String(i).padStart(2, '0'),
  menuPaths: r.name === 'superadmin' || r.name === 'admin' ? ALL_PATHS : ['/dashboard', '/asset-management/space-search', '/task', '/task/create', '/task/detail', '/report'],
  createTime: '2026-03-12 09:00:00', updateTime: '2026-12-20 14:22:08'
})

const REV1 = '6a5e2c0d4f0a1b2c3d4e5f70'
const REV2 = '6a5e2c0d4f0a1b2c3d4e5f71'
// Only booleans and strings survive RegistrationConfig.vue readSnapshot(); revisions are 24-hex.
const registrationConfig = {
  enabled: true,
  requireApproval: false,
  updateTime: new Date(Date.now() - 86400000 * 30).toISOString().slice(0, 19).replace('T', ' ')
}

export default {
  '/login': ({ data }) => {
    const username = typeof data.username === 'string' ? data.username.trim() : ''
    const password = typeof data.password === 'string' ? data.password : ''
    if (!username || !password) return fail(400, '请输入用户名和密码')
    return ok({
      token: issueToken(username), userId: DEMO_USER_ID, username, role: 'admin',
      menuPaths: MENU_PATHS, isAdmin: true, allPaths: ALL_PATHS
    })
  },
  '/register': ({ data }) => {
    const username = typeof data.username === 'string' ? data.username.trim() : ''
    if (!username || !data.password) return fail(400, '请输入用户名和密码')
    return ok({ id: oid(), username, role: 'user', status: 'enable' })
  },
  '/system/status': () => ok({ hasUsers: true, isFirstDeploy: false, registerEnabled: true }),
  '/registration/config/get': () => ok({ revision: REV1, configured: true, config: registrationConfig }),
  '/registration/config/save': ({ data }) => ok({ revision: REV2, configured: true, config: { ...registrationConfig, enabled: data?.config?.enabled ?? data?.enabled ?? true, requireApproval: !!data?.config?.requireApproval } }),
  '/user/profile/get': ({ user }) => ok(profileFor(user)),
  '/user/profile/update': ({ user, data }) => ok({ ...profileFor(user), ...(data?.username ? { username: String(data.username) } : {}) }),
  '/user/password/change': () => ok(),
  '/role/menus/sync': ({ user }) => ok({ menuPaths: MENU_PATHS, isAdmin: true, allPaths: ALL_PATHS }),
  '/user/onboarding/status': () => ok({ done: true }),
  '/user/onboarding/complete': () => ok({ done: true }),
  '/user/avatar/upload': () => ok({ url: '' }),
  '/user/list': ({ data }) => {
    let list = USERS
    const q = text(data?.keyword || data?.username)
    if (q) list = list.filter((u) => text(u.username).includes(q) || text(u.nickname).includes(q))
    if (data?.role) list = list.filter((u) => u.role === data.role)
    if (data?.status) list = list.filter((u) => u.status === data.status)
    return ok(paginate(list.map(userView), data))
  },
  '/user/create': ({ data }) => ok({ id: oid(), username: data?.username || 'new-user', status: 'enable' }),
  '/user/update': () => ok(),
  '/user/delete': () => ok(),
  '/user/approve': () => ok(),
  '/user/resetPassword': () => ok(),
  '/user/token/list': () => ok({ list: [] }),
  '/user/token/scopes': () => ok({ list: [] }),
  '/user/token/preview': () => ok({ token: 'cscan_demo_token_preview' }),
  '/user/token/setStatus': () => ok(),
  '/role/list': () => ok({ list: ROLES.map(roleView), total: ROLES.length }),
  '/role/detail': ({ data }) => ok({ ...(ROLES.map(roleView).find((r) => r.id === String(data?.id || data?.roleId)) || ROLES.map(roleView)[1]) }),
  '/role/menus/options': () => ok({ menuPaths: ALL_PATHS }),
  '/role/create': () => ok({ id: oid() }),
  '/role/update': () => ok(),
  '/role/delete': () => ok(),
  '/organization/list': ({ data }) => {
    const q = text(data?.keyword)
    const orgs = [
      { id: ORG.id, name: ORG.name, nameEn: ORG.nameEn, description: '集团总部安全团队，负责全网资产巡检与漏洞治理', parentId: '', memberCount: 6, businessApps: ['客户门户', '电商平台', '支付服务', '开放 API', '统一认证'], addresses: 18, assigned: 18, status: 'enable', revision: '6a5e2c0d4f0a1b2c3d4e5f80', createTime: '2026-03-12 09:00:00', updateTime: '2026-12-20 14:22:08' },
      { id: '6a5e2c0d4f0a1b2c3d4e5f71', name: '研发中心', nameEn: 'Engineering', description: '研发与测试环境资产', parentId: ORG.id, memberCount: 3, businessApps: ['代码托管', '文档站点', '研发联调'], addresses: 14, assigned: 14, status: 'enable', revision: '6a5e2c0d4f0a1b2c3d4e5f81', createTime: '2026-04-02 10:30:00', updateTime: '2026-12-18 11:05:42' },
      { id: '6a5e2c0d4f0a1b2c3d4e5f72', name: '分支机构', nameEn: 'Branch offices', description: '各地分支出口与办公网段', parentId: '', memberCount: 2, businessApps: [], addresses: 6, assigned: 4, status: 'disable', revision: '6a5e2c0d4f0a1b2c3d4e5f82', createTime: '2026-06-18 15:05:00', updateTime: '2026-11-30 09:48:10' }
    ]
    const list = q ? orgs.filter((o) => includes(o.name, q) || includes(o.nameEn, q)) : orgs
    return ok({ ...paginate(list, data), total: list.length })
  },
  '/organization/ownership': ({ data }) => ok({ id: data?.id, businessApps: 5, addresses: 18, assigned: 18, conflicting: 0, incomplete: 0 }),
  '/organization/updateStatus': () => ok({ code: 0 }),
  '/organization/update': () => ok({ code: 0 }),
  '/organization/create': () => ok({ id: oid() }),
  '/organization/delete': () => ok({ code: 0 }),
}
