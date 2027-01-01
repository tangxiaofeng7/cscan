import { inject, onBeforeUnmount, onMounted, provide } from 'vue'

const pageReaders = Symbol('pageReaders')

// Each layout owns its readers. A page and its active panels can reload together.
export function providePageRefresh() {
  const readers = new Set()
  provide(pageReaders, readers)
  return async () => {
    if (!readers.size) return false
    const results = await Promise.allSettled([...readers].map(async read => read()))
    const failure = results.find(result => result.status === 'rejected')
    if (failure) throw failure.reason
    return true
  }
}

export function usePageRefresh(read) {
  const readers = inject(pageReaders, null)
  if (!readers) return
  onMounted(() => { readers.add(read) })
  onBeforeUnmount(() => { readers.delete(read) })
}
