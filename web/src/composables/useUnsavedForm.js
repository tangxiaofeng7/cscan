import { computed, inject, onBeforeUnmount, onMounted, provide, shallowRef, watch } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'

const registerRefreshGuard = Symbol('registerRefreshGuard')

// 顶部刷新不经过路由守卫。只向当前布局下已挂载的表单请求确认。
export function provideFormRefreshGuard() {
  const guards = new Set()
  provide(registerRefreshGuard, guard => {
    guards.add(guard)
    return () => guards.delete(guard)
  })
  return async () => {
    const original = [...guards]
    for (const guard of original) {
      if (!guards.has(guard) || !(await guard())) return false
    }
    return guards.size === original.length && original.every(guard => guards.has(guard))
  }
}

// snapshot 仅返回可序列化的表单字段。首次回填和保存成功后由调用者标记基线。
export function useUnsavedForm({ snapshot, enabled = () => true, blocked = () => false, reviewFields = [], normalizeName = false, askDiscard }) {
  const { t } = useI18n()
  const baseline = shallowRef(null)
  const current = computed(() => snapshot())
  const serialized = computed(() => JSON.stringify(current.value))
  const original = computed(() => baseline.value === null ? null : JSON.parse(baseline.value))
  // 回填的名称保留原文，包括旧数据中的空格。用户改名后才按提交时的名称判断是否有变化。
  const submittedValue = computed(() => {
    const name = current.value?.name
    if (!normalizeName || typeof name !== 'string' || name === original.value?.name) return serialized.value
    const trimmed = name.trim()
    return name === trimmed ? serialized.value : JSON.stringify({ ...current.value, name: trimmed })
  })
  const dirty = computed(() => enabled() && baseline.value !== null && submittedValue.value !== baseline.value)
  const leavePending = shallowRef(false)
  const approval = shallowRef(null)
  let disposed = false
  let baselineRevision = 0
  let inputRevision = 0

  // 勾选只授权当前一次输入。取消后再次勾选不能让先前等待中的提交恢复有效。
  const overwriteApproved = computed({
    get: () => approval.value !== null,
    set(checked) {
      if (checked !== true || disposed || leavePending.value || !dirty.value) approval.value = null
      else if (!approval.value) approval.value = Symbol()
    }
  })
  // 同一轮内改动后恢复原文也要撤销许可。尚未回填或已禁用时无需序列化整份表单。
  watch(() => baseline.value !== null && enabled() ? serialized.value : null, () => {
    inputRevision++
    approval.value = null
  }, { flush: 'sync' })

  // 摘要只接收允许展示的字段名。名称改动时可额外核对原名，不传出完整基线。
  const changes = computed(() => {
    if (!dirty.value || !reviewFields.length) return []
    const before = original.value
    const after = JSON.parse(submittedValue.value)
    const keys = new Set([...Object.keys(before), ...Object.keys(after)])
    const changed = new Set()
    for (const key of keys) {
      if (JSON.stringify(before[key]) === JSON.stringify(after[key])) continue
      changed.add(reviewFields.includes(key) ? key : 'other')
    }
    return [...changed]
  })
  function replaceBaseline(value) {
    baselineRevision++
    approval.value = null
    baseline.value = value
  }
  function markClean() {
    replaceBaseline(serialized.value)
  }
  const originalName = computed(() => changes.value.includes('name') && typeof original.value?.name === 'string'
    ? original.value.name : undefined)
  // 校验和回执等待期间按输入原文核对。保存成功后以这次实际提交的内容为基线。
  function captureForm() {
    const input = serialized.value
    const saved = submittedValue.value
    const revision = inputRevision
    const permit = approval.value
    let origin = baselineRevision
    const unchanged = () => !disposed && origin === baselineRevision && revision === inputRevision && serialized.value === input
    return {
      unchanged,
      overwriteValid: () => permit !== null && permit === approval.value && unchanged() && dirty.value && !leavePending.value,
      markSaved() {
        if (disposed || origin !== baselineRevision) return false
        replaceBaseline(saved)
        // 保存者自身仍可处理回执，其他请求即使表单文字相同也已过期。
        origin = baselineRevision
        return unchanged()
      }
    }
  }

  let pending
  async function askToDiscard() {
    const snapshot = captureForm()
    try {
      const content = () => ({
        message: t('common.unsavedChanges'),
        confirmText: t('common.discardChanges'),
        cancelText: t('common.keepEditing')
      })
      if (askDiscard) {
        const accepted = await askDiscard(content)
        return !dirty.value || (accepted && snapshot.unchanged())
      }
      const { message, confirmText, cancelText } = content()
      const action = await ElMessageBox.confirm(message, {
        type: 'warning', confirmButtonText: confirmText, cancelButtonText: cancelText, autofocus: false
      })
      return !dirty.value || (action === 'confirm' && snapshot.unchanged())
    } catch {
      return !dirty.value
    }
  }
  function confirmLeave(to) {
    approval.value = null
    if (to?.name === 'Login') return true
    if (blocked()) return false
    if (!dirty.value) return true
    if (!pending) {
      leavePending.value = true
      pending = askToDiscard().finally(() => {
        pending = null
        leavePending.value = false
      })
    }
    return pending
  }
  function beforeUnload(event) {
    approval.value = null
    if (!dirty.value && !blocked()) return
    event.preventDefault()
    event.returnValue = true
  }

  onBeforeRouteLeave(confirmLeave)
  onBeforeRouteUpdate((to, from) => to.path === from.path || confirmLeave(to))
  const register = inject(registerRefreshGuard, null)
  let unregister
  onMounted(() => {
    unregister = register?.(confirmLeave)
    window.addEventListener('beforeunload', beforeUnload)
  })
  onBeforeUnmount(() => {
    disposed = true
    approval.value = null
    leavePending.value = false
    unregister?.()
    window.removeEventListener('beforeunload', beforeUnload)
  })
  return { dirty, markClean, confirmLeave, changes, captureForm, originalName, leavePending, overwriteApproved }
}
