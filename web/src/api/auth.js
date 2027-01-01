import request from './request'
import { useUserStore } from '@/stores/user'

export function login(data) {
  return request.post('/login', data)
}

export function register(data) {
  return request.post('/register', data)
}

export function getUserList(data, options) {
  return request.post('/user/list', data, options)
}

export function createUser(data) {
  return request.post('/user/create', data, { silentError: true })
}

export function updateUser(data) {
  return request.post('/user/update', data, { silentError: true })
}

export function deleteUser(data) {
  return request.post('/user/delete', data, { silentError: true })
}

export function resetUserPassword(data) {
  return request.post('/user/resetPassword', data, { silentError: true })
}

// ==================== 注册配置 ====================
export function getRegistrationConfig(options) {
  return request.post('/registration/config/get', undefined, options)
}

export function saveRegistrationConfig(data) {
  return request.post('/registration/config/save', data, { silentError: true })
}

// ==================== 用户审核 ====================
export function approveUser(data) {
  return request.post('/user/approve', data, { silentError: true })
}

// 用户头像上传（multipart）
export function uploadUserAvatar(file) {
  const formData = new FormData()
  formData.append('file', file)
  return request.post('/user/avatar/upload', formData, {
    silentError: true,
    headers: { 'Content-Type': 'multipart/form-data' }
  })
}

// ==================== 个人中心 ====================
// 布局和个人中心同时挂载时只合并同一登录中的在途读取，不缓存返回值。
const pendingProfiles = new WeakMap()
function profileSessionError() {
  return Object.assign(new Error('Login session changed'), { code: 401 })
}

export function getUserProfile({ fresh = false } = {}) {
  const user = useUserStore()
  const previous = pendingProfiles.get(user)
  if (!fresh && previous?.current()) return previous.promise

  const { loginSessionId, loginRevision, userId, role } = user
  const current = () => user.loginSessionId === loginSessionId && user.loginRevision === loginRevision &&
    user.userId === userId && user.role === role && user.isCurrentLogin?.() !== false
  if (!current()) return Promise.reject(profileSessionError())
  const read = { current }
  read.promise = request.post('/user/profile/get', undefined, { timeout: 6000, silentError: true }).then(res => {
    if (!current()) throw profileSessionError()
    if (pendingProfiles.get(user) !== read) throw new Error('Stale profile response')
    return res
  }).finally(() => {
    if (pendingProfiles.get(user) === read) pendingProfiles.delete(user)
  })
  pendingProfiles.set(user, read)
  return read.promise
}

export function updateUserProfile(data) {
  const user = useUserStore()
  if (user.isCurrentLogin?.() === false) return Promise.reject(profileSessionError())
  // 保存前发起的后台刷新不可覆盖保存后的回读，即使页面此时已卸载。
  pendingProfiles.delete(user)
  return request.post('/user/profile/update', data, { silentError: true })
}

export function changeUserPassword(data) {
  return request.post('/user/password/change', data, { silentError: true })
}

// ==================== 个人 API Token ====================
export function createUserToken(data) {
  const endpoint = data.resourceMode ? '/user/token/issue' : '/user/token/create'
  return request.post(endpoint, { ...data, kind: 'api' }, { silentError: true })
}

export function previewUserToken(data) {
  return request.post('/user/token/preview', { ...data, kind: 'api' }, { silentError: true })
}

export function listUserTokens() {
  return request.post('/user/token/list', { kind: 'api' }, { silentError: true })
}

export function setUserTokenStatus(data) {
  return request.post('/user/token/setStatus', { ...data, kind: 'api' }, { silentError: true })
}

export function getUserTokenScopes() {
  return request.post('/user/token/scopes', undefined, { silentError: true })
}

// ==================== 引导式首次体验 (T4.2) ====================
export function getOnboardingStatus() {
  return request.post('/user/onboarding/status', undefined, { silentError: true })
}

export function completeOnboarding() {
  return request.post('/user/onboarding/complete')
}

// ==================== 角色管理 ====================
export function getRoleList(data, options) {
  return request.post('/role/list', data, options)
}

export function getRoleDetail(data) {
  return request.post('/role/detail', data)
}

export function createRole(data) {
  return request.post('/role/create', data, { silentError: true })
}

export function updateRole(data) {
  return request.post('/role/update', data, { silentError: true })
}

export function deleteRole(data) {
  return request.post('/role/delete', data, { silentError: true })
}

export function syncRoleMenus() {
  return request.post('/role/menus/sync', undefined, { timeout: 6000 })
}

// 系统全部可配置菜单路径（管理员权限）
export function getRoleMenuOptions(options) {
  return request.post('/role/menus/options', undefined, options)
}
