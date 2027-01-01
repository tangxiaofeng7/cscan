import { onBeforeUnmount, onMounted } from 'vue'
import { usePageRefresh } from '@/composables/usePageRefresh'

export function useDashboardPolling(refresh) {
  let timer
  function syncVisibility() {
    clearInterval(timer)
    if (document.hidden) return
    refresh(true)
    timer = setInterval(refresh, 10000)
  }

  usePageRefresh(() => refresh(true))
  onMounted(() => {
    document.addEventListener('visibilitychange', syncVisibility)
    syncVisibility()
  })
  onBeforeUnmount(() => {
    clearInterval(timer)
    document.removeEventListener('visibilitychange', syncVisibility)
  })
}
