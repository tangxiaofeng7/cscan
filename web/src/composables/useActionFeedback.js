import { onScopeDispose, reactive } from 'vue'
import { feedback } from '@/utils/feedback'

// IDs are local to this form. Never use the copied text, password or token as an ID.
export function useActionFeedback() {
  const completed = reactive(new Set())
  const timers = new Map()
  let disposed = false

  function reset(id) {
    clearTimeout(timers.get(id))
    timers.delete(id)
    completed.delete(id)
  }

  function done(id, message) {
    if (disposed) return
    reset(id)
    completed.add(id)
    feedback.announce(message)
    timers.set(id, setTimeout(() => reset(id), 1600))
  }

  function clear() {
    for (const id of timers.keys()) reset(id)
  }

  onScopeDispose(() => {
    disposed = true
    clear()
  })
  return { done, reset, clear, has: id => completed.has(id) }
}
