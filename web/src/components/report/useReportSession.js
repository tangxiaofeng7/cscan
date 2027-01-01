import { onBeforeUnmount, ref, watch } from 'vue'
import { useUserStore } from '@/stores/user'
import { clearTaskFilters } from '@/utils/taskListQuery'

// 当前实例只属于打开时的登录会话。新账号必须主动进入，不自动重发旧链接。
export function useReportSession(reset) {
  const user = useUserStore()
  const detached = ref(false)
  let disposed = false

  function invalidate() {
    if (detached.value || disposed) return
    detached.value = true
    reset()
    clearTaskFilters()
  }

  function sessionValid() {
    if (disposed || detached.value) return false
    if (!user.canAccess('/report') || !user.isCurrentLogin()) invalidate()
    return !detached.value
  }

  watch([
    () => user.token, () => user.loginSessionId, () => user.loginRevision, () => user.userId,
    () => user.role, () => user.isAdmin, () => user.canAccess('/report')
  ], invalidate, { flush: 'sync' })

  sessionValid()
  onBeforeUnmount(() => { disposed = true })
  return { detached, sessionValid, invalidate }
}
