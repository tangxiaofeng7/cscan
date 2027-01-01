import { successfulResponse } from '@/composables/useReadState'
import { defineStore } from 'pinia'
import { ref, computed, watch, onScopeDispose } from 'vue'
import { getBrandingConfig, saveBrandingConfig } from '@/api/branding'
import { useUserStore } from '@/stores/user'

export const DEFAULT_LOGO = '/logo.svg'
export const DEFAULT_TITLE = 'CSCAN'

function writeRevision(value) {
  return typeof value === 'string' && /^[0-9a-f]{24}$/.test(value)
}

function readRevision(value) {
  return value === undefined || value === 'absent' || value === 'legacy' || writeRevision(value)
}

function matches(config, payload) {
  return typeof config?.logoData === 'string' && config.logoData === payload.logoData &&
    typeof config.title === 'string' && config.title === payload.title
}

export const useBrandingStore = defineStore('branding', () => {
  const logoData = ref('')
  const title = ref(DEFAULT_TITLE)
  const loaded = ref(false)

  const logoSrc = computed(() => logoData.value || DEFAULT_LOGO)
  const displayTitle = computed(() => title.value || DEFAULT_TITLE)

  const user = useUserStore()
  const sessionVersion = ref(0)
  let identityVersion = 0
  let stopLoginHook
  let pendingRead = null
  let pendingSave = null
  let disposed = false

  function isCurrentSession() {
    if (disposed) return false
    if (user.token) return user.isCurrentLogin()
    // 登录页也需加载公开品牌。另一标签已登录时，匿名请求不再属于当前页面。
    try { return !localStorage.getItem('token') } catch { return true }
  }

  const hasAccess = () => user.canAccess('/settings-branding', true)
  const canEdit = () => !!user.token && isCurrentSession() && hasAccess()

  function cancelRead() {
    const previous = pendingRead
    pendingRead = null
    previous?.controller.abort()
  }

  function detach() {
    cancelRead()
    pendingSave = null
    sessionVersion.value++
  }
  watch([() => user.token, () => user.userId, () => user.loginSessionId, () => user.loginRevision, () => user.role],
    () => { identityVersion++; detach() }, { flush: 'sync' })
  // 公开页头仍可读取。撤权时作废旧编辑器和它正在等待的写入或核对。
  watch(hasAccess, allowed => { if (!allowed) detach() }, { flush: 'sync' })
  onScopeDispose(() => {
    disposed = true
    stopLoginHook?.()
    detach()
  })

  function apply(config) {
    if (!config || typeof config.title !== 'string' ||
        (config.logoData !== undefined && typeof config.logoData !== 'string')) return false
    // 旧版公开接口可能只返回标题，只有明确的空字符串才能重置 Logo。
    if (typeof config.logoData === 'string') logoData.value = config.logoData
    title.value = config.title || DEFAULT_TITLE
    return true
  }

  // 公开首读在登录时可能被取消。新登录只从实际落点启动读取，外观页由编辑器自己加载。
  function afterLogin(router) {
    stopLoginHook?.()
    stopLoginHook = router.afterEach((to, from, failure) => {
      if (failure || to.name === 'Login') return
      stopLoginHook()
      stopLoginHook = undefined
      if (from.name === 'Login' && to.name !== 'BrandingConfig' && user.token && !loaded.value) load()
    })
  }

  async function initialize(router) {
    const identity = identityVersion
    const needsHeader = () => identity === identityVersion && isCurrentSession() &&
      !loaded.value && router.currentRoute.value.name !== 'BrandingConfig'
    try { await router.isReady() } catch { return }
    if (!needsHeader()) return
    if (!user.token && router.currentRoute.value.name === 'Login') afterLogin(router)
    const session = sessionVersion.value
    const result = await load()
    // 同一身份仅撤回编辑权限时，补读公开页头。旧账号或旧编辑器均不能借新身份重读。
    if (session !== sessionVersion.value && needsHeader()) return load()
    return result
  }

  function load(recovery) {
    if (!isCurrentSession()) return Promise.resolve({ code: 401 })
    // 用户明确选择重载草稿时，不复用可能早于冲突发生的公开请求。
    if (recovery) cancelRead()
    if (pendingRead) return pendingRead.promise
    const request = { controller: new AbortController(), recovery }
    pendingRead = request
    request.promise = read(request)
    return request.promise
  }

  async function read(request) {
    try {
      // 刷新或重新进入编辑页时，先等当前写操作结束，再读服务器最终状态。
      if (pendingSave) await pendingSave.transport.catch(() => {})
      if (request !== pendingRead || !isCurrentSession()) return { code: 401 }
      const res = await getBrandingConfig(request.controller.signal)
      if (request !== pendingRead || !isCurrentSession()) return { code: 401 }
      if (!successfulResponse(res) || !readRevision(res.revision) ||
          (res.revision !== undefined && typeof res.config?.logoData !== 'string') ||
          (res.config?.updateTime !== undefined && typeof res.config.updateTime !== 'string')) return { code: 500 }
      // 保存与重进共用回读，必须先确认回执，再更新公共页头和编辑页。
      const receipt = pendingSave?.receipt
      if (receipt && (res.revision !== receipt.revision || !matches(res.config, receipt.config) ||
          res.config.updateTime !== receipt.config.updateTime)) return { code: 500 }
      const baseline = request.recovery?.baseline
      if (baseline?.revision !== undefined && (res.revision === undefined ||
          (res.revision === baseline.revision && (request.recovery.conflict || !matches(res.config, baseline))))) {
        return { code: 500 }
      }
      return apply(res.config) ? res : { code: 500 }
    } catch {
      // The public shell may keep its last logo. Editors require an explicit read.
      return { code: 500 }
    } finally {
      if (request === pendingRead) {
        pendingRead = null
        if (isCurrentSession()) loaded.value = true
      }
    }
  }

  async function save(payload) {
    if (!canEdit()) return { code: 403 }
    if (!readRevision(payload.revision)) return { code: 409 }
    if (pendingSave) return { code: 409 }
    cancelRead()
    const write = { transport: saveBrandingConfig(payload) }
    pendingSave = write
    try {
      const res = await write.transport
      if (pendingSave !== write || !canEdit()) return { code: 401 }
      if (!successfulResponse(res)) return { code: res?.code || res?.data?.code || 500 }
      if (!matches(res.config, payload)) return { code: 500, incomplete: true }
      if (payload.revision !== undefined || res.revision !== undefined) {
        if (!writeRevision(res.revision) || res.revision === payload.revision) return { code: 500 }
        write.receipt = res
        const confirmed = await load()
        if (pendingSave !== write || !canEdit()) return { code: 401 }
        return confirmed
      }
      // 旧接口无版本，沿用完整写入回执。
      apply(res.config)
      loaded.value = true
      return res
    } catch (error) {
      const code = error?.response?.status
      if ([400, 401, 403, 409].includes(code)) return { code }
      throw error
    } finally {
      if (pendingSave === write) pendingSave = null
    }
  }

  watch(logoData, value => {
    const icon = /^data:image\/(png|jpeg|gif|webp|svg\+xml);base64,/i.test(value) ? value : ''
    for (const link of document.querySelectorAll('link[rel="icon"][data-default-icon]')) {
      link.href = icon || link.dataset.defaultIcon
      if (icon) link.type = icon.slice(5, icon.indexOf(';'))
      else if (link.dataset.defaultIcon === DEFAULT_LOGO) link.type = 'image/svg+xml'
      else link.removeAttribute('type')
    }
  }, { immediate: true })

  watch(displayTitle, (val) => {
    if (val) document.title = val
  }, { immediate: true })

  return {
    logoData,
    title,
    loaded,
    logoSrc,
    displayTitle,
    initialize,
    sessionVersion,
    isCurrentSession,
    canEdit,
    load,
    save,
  }
})
