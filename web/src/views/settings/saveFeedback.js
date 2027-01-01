import { defineComponent, h, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElButton, ElDialog } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { focusFirstInvalidField } from '@/utils/formFocus'

export function responseCode(res) {
  return Number(res?.response?.status ?? (res?.code === 0 ? res.data?.code : res?.code))
}

// Account and settings save APIs delegate errors to their editors.
// Session expiry still belongs to the global interceptor, including business 401s.
export function showSaveError(t, error, { reloading = false, fallback, operation } = {}) {
  const code = responseCode(error)
  if (code === 401 || error?.message === 'Unauthorized' || error?.message === 'No authentication token' ||
      error?.code === 'ERR_CANCELED') return
  let key
  if (code === 403) key = 'error.forbidden'
  else if (code === 429) key = 'error.throttled'
  else if ([408, 504].includes(code) || ['ECONNABORTED', 'ETIMEDOUT'].includes(error?.code)) key = 'error.requestTimeout'
  else if (code >= 500 && code < 600) key = 'error.serviceUnavailable'
  else if (error?.response) key = 'error.requestRejected'
  else if (error?.isAxiosError || error?.code === 'ERR_NETWORK') key = 'error.networkError'
  if (!key && reloading && !code) {
    const message = t('accountFeedback.checkWrite')
    return operation ? feedback.warning(message, operation) : feedback.warning(message)
  }
  const message = t(key || fallback || 'common.saveFailed')
  if (operation) feedback.error(message, operation)
  else feedback.error(message)
}

// 弹层属于打开它的页面。卸载直接移除传送到 body 的内容，其他页面的提示不受影响。
export const AdminPrompt = defineComponent({
  name: 'AdminPrompt',
  props: { pending: Object },
  setup(props) {
    const { t } = useI18n()
    return () => {
      const item = props.pending
      if (!item) return null
      const { title, message, confirmText, cancelText, type } = item.content()
      const cancel = () => item.finish(false)
      return h(ElDialog, {
        key: item.key,
        class: 'admin-prompt',
        title: title || t('common.tip'),
        width: 'min(440px, calc(100vw - 32px))',
        style: { overflowWrap: 'anywhere' },
        modelValue: true,
        appendToBody: true,
        beforeClose: cancel
      }, {
        default: () => h('p', { style: { margin: 0 } }, message),
        footer: () => [
          h(ElButton, { onClick: cancel }, () => cancelText || t('common.cancel')),
          h(ElButton, { type: type || 'primary', onClick: () => item.finish(true) },
            () => confirmText || t('common.confirm'))
        ]
      })
    }
  }
})

// 管理页拒绝访问时，旧读取和未完成的编辑同时失效。
export function useAdminAccess(user, path, clear) {
  const denied = ref(false)
  let generation = 0
  let detached = false
  const allowed = () => user.canAccess(path, true) && user.isCurrentLogin?.() !== false

  const prompt = shallowRef(null)
  function ask(content) {
    if (!active() || prompt.value) return Promise.resolve(false)
    return new Promise(resolve => {
      const item = {
        key: Symbol(), content,
        finish(accepted) {
          if (prompt.value !== item) return
          prompt.value = null
          resolve(accepted === true)
        }
      }
      prompt.value = item
    })
  }

  function revoke() {
    ++generation
    denied.value = true
    prompt.value?.finish(false)
    clear()
  }

  function detach() {
    detached = true
    revoke()
  }

  watch([() => user.loginRevision, () => user.loginSessionId, () => user.userId, () => user.role],
    detach, { flush: 'sync' })
  watch(allowed, ok => { if (!ok) revoke() }, { flush: 'sync' })
  onScopeDispose(detach)

  function active() {
    if (detached || denied.value) return false
    if (allowed()) return true
    revoke()
    return false
  }

  function resume() {
    if (detached) return false
    denied.value = false
    return active()
  }

  // 重新获权不能让旧操作恢复有效。临时网络错误只禁止提交，保留可恢复的草稿。
  function capture() {
    const version = generation
    return () => version === generation && active()
  }

  function read(run, fetch, apply, reset) {
    if (!active()) return false
    let lostAccess = false
    return run(async () => {
      const res = await fetch().catch(error => ({ code: responseCode(error) }))
      lostAccess = [401, 403].includes(responseCode(res))
      return res
    }, res => {
      if (active()) apply(res)
    }, () => {
      if (lostAccess) revoke()
      else reset()
    })
  }

  return {
    denied, active, resume, capture, read, revoke, prompt,
    confirm: ask
  }
}

// 每份管理表单只接受一次在途校验。字段或实例变化后立即允许重新校验，
// 无需保留密码副本。旧校验结束时不能释放另一份表单的锁。
export function useAdminValidation(formRef, model) {
  let pending
  const invalidate = () => { pending = undefined }
  watch(model, invalidate, { deep: true, flush: 'sync' })
  watch(formRef, invalidate, { flush: 'sync' })
  onScopeDispose(invalidate)

  return async function validate(submit) {
    if (pending || !formRef.value) return
    const attempt = {}
    pending = attempt
    let valid = false
    try {
      valid = await formRef.value.validate()
    } catch {
      // 表单控件负责展示校验错误。
    }
    if (pending !== attempt) return
    pending = undefined
    if (valid) return submit()
    await focusFirstInvalidField(formRef.value)
  }
}
