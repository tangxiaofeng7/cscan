import { computed, onScopeDispose, ref, watch } from 'vue'
import { credentialExpired } from '@/utils/credentialLifetime'

// The server counts all of the current account's active credentials. Each
// view sees only a subset, and the MCP list may include other owners.
export function useCredentialQuota(rows, owned = () => true) {
  const clock = ref(Date.now())
  const quota = ref(null)
  const expired = row => credentialExpired(row, clock.value)
  const count = computed(() => rows.value.filter(row => owned(row) && row.status === 'enable' && !expired(row)).length)
  const usedCount = computed(() => count.value + (quota.value?.other || 0))
  const quotaFull = computed(() => !!quota.value && usedCount.value >= quota.value.limit)
  function setQuota({ used, limit }) {
    quota.value = Number.isSafeInteger(used) && used >= 0 && Number.isSafeInteger(limit) && limit > 0
      ? { limit, other: Math.max(0, used - count.value) } : null
  }

  // Wake only when a displayed credential expires. No polling or list requests.
  let timer
  function scheduleExpiry() {
    clearTimeout(timer)
    clock.value = Date.now()
    let next = Infinity
    for (const row of rows.value) {
      const time = row.expiresAt * 1000
      if (time > clock.value && !['expired', 'revoked'].includes(row.status)) next = Math.min(time, next)
    }
    if (Number.isFinite(next)) timer = setTimeout(scheduleExpiry, Math.min(next - clock.value, 2147483647))
  }
  watch(rows, () => {
    quota.value = null
    scheduleExpiry()
  }, { flush: 'sync', immediate: true })
  onScopeDispose(() => clearTimeout(timer))
  return { clock, expired, quota, usedCount, quotaFull, setQuota }
}

export function quotaRejected(error) {
  const result = error?.response?.data ?? error?.data ?? error
  return result?.code === 400 && /^每个用户最多 \d+ 个有效 Token$/.test(result.msg)
}
