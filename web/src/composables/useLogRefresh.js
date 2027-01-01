import { onScopeDispose, reactive, ref, watch } from 'vue'
import { successfulResponse } from './useReadState'
import { responseCode } from '@/views/settings/saveFeedback'

const interval = 3000
const stamp = () => new Date().toTimeString().slice(0, 8)

export function checkedLogResponse(res) {
  if (!successfulResponse(res)) {
    throw Object.assign(new Error('Log request failed'), { code: responseCode(res) })
  }
  return res.data ?? res
}

// Only the current reader may commit a complete snapshot. The delay starts after
// the preceding read finishes so even slow archive reads never pile up.
export function useLogRefresh(ready, pull, { active, revoke }, covered = () => false) {
  const state = reactive({ paused: false, stale: false, checked: '', interval: interval / 1000, retryIn: 0 })
  const hidden = ref(document.hidden)
  const visibility = () => { hidden.value = document.hidden }
  document.addEventListener('visibilitychange', visibility)
  onScopeDispose(() => document.removeEventListener('visibilitychange', visibility))

  watch([ready, () => state.paused, () => hidden.value || !!covered()], ([enabled, paused, background], old, onCleanup) => {
    if (!enabled) {
      state.checked = ''
      state.stale = false
      return
    }
    if (enabled !== old[0]) {
      state.checked = stamp()
      state.stale = false
    }
    if (paused || background) return
    let timer
    let delay = interval
    const controller = new AbortController()
    const { signal } = controller
    onCleanup(() => {
      clearTimeout(timer)
      controller.abort()
    })

    async function check() {
      if (signal.aborted || !active()) return
      try {
        const apply = await pull(signal)
        if (signal.aborted || !active()) return
        apply?.()
        state.checked = stamp()
        state.stale = false
        delay = interval
      } catch (error) {
        if (signal.aborted || !active()) return
        if ([401, 403].includes(responseCode(error))) return revoke()
        state.stale = true
        delay = Math.min(delay * 2, 30000)
        state.retryIn = delay / 1000
      }
      if (!signal.aborted) timer = setTimeout(check, delay)
    }

    timer = setTimeout(check, old[0] && (old[1] || old[2]) ? 0 : interval)
  }, { immediate: true, flush: 'sync' })
  return state
}
