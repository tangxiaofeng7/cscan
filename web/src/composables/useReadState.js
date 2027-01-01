import { computed, onScopeDispose, ref } from 'vue'

// Some endpoints wrap the business result inside another success envelope.
export function successfulResponse(res) {
  return res?.code === 0 && (res.data?.code === undefined || res.data.code === 0)
}

// Only a successful read of the current query grants write access. The caller
// supplies synchronous validation and applies the snapshot as one operation.
export function useReadState() {
  const status = ref('idle')
  let generation = 0
  let disposed = false
  function invalidate() {
    ++generation
    status.value = 'idle'
  }
  onScopeDispose(() => {
    disposed = true
    invalidate()
  })
  async function run(fetchFn, applyFn, resetFn) {
    if (disposed) return false
    const request = ++generation
    status.value = 'loading'
    try {
      const res = await fetchFn()
      if (request !== generation) return false
      if (!successfulResponse(res)) throw new Error('Read failed')
      applyFn(res)
      if (request !== generation) return false
      status.value = 'ready'
      return true
    } catch {
      if (request !== generation) return false
      status.value = 'failed'
      resetFn?.()
      return false
    }
  }
  return {
    loading: computed(() => status.value === 'loading'),
    ready: computed(() => status.value === 'ready'),
    failed: computed(() => status.value === 'failed'),
    run,
    invalidate
  }
}

export function readList(response) {
  const data = response?.data ?? response
  if (!Array.isArray(data?.list) || data.list.some(value => value == null)) throw new TypeError('Invalid list')
  return data.list
}

export function readConfig(value) {
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new TypeError('Invalid configuration')
  return value
}

export function useTableRead(rows, pagination) {
  const state = useReadState()
  function reset() {
    rows.value = []
    if (pagination) pagination.total = 0
  }
  function load(fetchFn, applyExtra) {
    return state.run(fetchFn, res => {
      const payload = res.data ?? res
      const list = readList(res)
      if (pagination) {
        if (!Number.isSafeInteger(payload.total) || payload.total < list.length) throw new TypeError('Invalid total')
        pagination.total = payload.total
      }
      rows.value = list
      applyExtra?.(payload)
    }, reset)
  }
  return { ...state, load }
}
