import { ref } from 'vue'

const legacyKeys = {
  form: 'cscan_online_search_form',
  onlineImport: 'cscan_online_import_task',
  poc: 'cscan_poc_global_batch_task',
  fingerprint: 'cscan_fingerprint_batch_task',
  dirScan: 'cscan_dirscan_batch_task',
  jsFinder: 'cscan_jsfinder_batch_task'
}
const prefix = 'cscan:private:v1:'
const revision = ref(0)

export function privateCacheRevision() {
  return revision.value
}

function currentScope() {
  try {
    const login = localStorage.getItem('cscan:login-session')
    const user = localStorage.getItem('userId')
    return login && user && localStorage.getItem('token') ? prefix + JSON.stringify([user, login]) + ':' : ''
  } catch { return '' }
}

function purge(keepScope) {
  // 旧版数据无法确认归属，不能直接迁给正在登录的账号。
  for (const key of Object.values(legacyKeys)) {
    try { localStorage.removeItem(key) } catch { /* 存储不可用 */ }
  }
  try {
    for (let i = sessionStorage.length - 1; i >= 0; i--) {
      const key = sessionStorage.key(i)
      if (key?.startsWith(prefix) && !(keepScope && key.startsWith(keepScope))) {
        sessionStorage.removeItem(key)
      }
    }
  } catch { /* 禁用存储时仅清理内存 */ }
}

// 刷新时只保留当前登录批次的数据，包括标签页休眠期间发生过换号的情况。
purge(currentScope())

export function clearPrivateCache() {
  revision.value++
  purge('')
}

// 在组件建立时固定归属，防止旧请求完成后覆盖或移除下一次登录的记录。
export function sessionCache(name) {
  const scope = currentScope()
  const generation = revision.value
  const key = scope + name
  const isCurrent = () => generation === revision.value && scope === currentScope()
  return {
    isCurrent,
    get() {
      if (!scope || !isCurrent()) return null
      try { return sessionStorage.getItem(key) } catch { return null }
    },
    set(value) {
      if (!scope || !isCurrent()) return
      try { sessionStorage.setItem(key, value) } catch { /* 配额不足时不写入其他存储 */ }
    },
    remove() {
      if (!scope || !isCurrent()) return
      try { sessionStorage.removeItem(key) } catch { /* 存储不可用 */ }
    }
  }
}
