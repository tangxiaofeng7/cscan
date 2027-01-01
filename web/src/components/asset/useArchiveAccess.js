import { computed, onBeforeUnmount, watch } from 'vue'
import { useUserStore } from '@/stores/user'

// 归档、恢复和永久清理共用管理员菜单。授权在同一轮内撤销又恢复，先前的选择也要失效。
export function useArchiveAccess(onChange) {
  const user = useUserStore()
  const allowed = () => user.isAdmin === true && user.canAccess?.('/asset-management/space-search', true) === true
  const canArchive = computed(allowed)
  let revision = 0
  let disposed = false

  watch([() => user.loginRevision, () => user.loginSessionId, () => user.userId, () => user.role, canArchive], () => {
    revision++
    onChange?.()
  }, { flush: 'sync' })
  onBeforeUnmount(() => { disposed = true })

  // 每次发送前重新检查当前登录，覆盖其他标签页已切换而本页尚未刷新菜单的间隙。
  function captureArchiveAccess() {
    const atOpen = revision
    return () => !disposed && revision === atOpen && allowed()
  }

  return { canArchive, captureArchiveAccess }
}
