import { shallowRef } from 'vue'

// The app shell owns feedback. Never retain a page, a form or a retry callback here.
export const toasts = shallowRef([])
export const banner = shallowRef(null)
export const announcement = shallowRef(null)

const durations = { success: 2400, info: 3600, warning: 8000, error: 12000 }
let version = 0

function announce(message, source) {
  // A new live-region child also announces a second identical result.
  announcement.value = { message, source, version: ++version }
}

function dismiss(item) {
  if (item === banner.value) banner.value = null
  toasts.value = toasts.value.filter(entry => entry !== item)
  if (announcement.value?.source === item) announcement.value = null
}

function show({ message, type = 'info', key }) {
  if (typeof message !== 'string' || !message.trim()) return
  // Share one slot for progress and completion. An unrelated success must never
  // evict an error. A named operation can replace its own error on retry.
  const urgent = type === 'error' || type === 'warning'
  const id = key ?? (urgent ? type : 'result')
  const item = { id, type, message, urgent, duration: durations[type] }
  const remaining = toasts.value.filter(entry => entry.id !== id &&
    !(entry.type === type && entry.message === message))
  const problems = remaining.filter(entry => entry.urgent)
  const results = remaining.filter(entry => !entry.urgent)
  if (urgent) problems.unshift(item)
  else results.unshift(item)
  // A burst of warnings cannot displace a failure that the user is reading.
  problems.sort((a, b) => Number(b.type === 'error') - Number(a.type === 'error'))
  toasts.value = [...problems.slice(0, 2), ...results.slice(0, 1)]
  if (!urgent) announce(message, item)
  else if (announcement.value?.source?.id === id) announcement.value = null
}

export function hasFeedbackError(key) {
  return toasts.value.some(item => item.id === key && item.type === 'error')
}

export function clearFeedback(key) {
  const entry = toasts.value.find(item => item.id === key)
  if (entry) dismiss(entry)
  if (key !== undefined && banner.value?.id === key) dismiss(banner.value)
}

export const feedback = Object.assign(show, {
  success: (message, key) => show({ type: 'success', message, key }),
  info: (message, key) => show({ type: 'info', message, key }),
  warning: (message, key) => show({ type: 'warning', message, key }),
  error: (message, key) => show({ type: 'error', message, key }),
  banner(message, key) {
    if (key !== undefined) clearFeedback(key)
    banner.value = { message, id: key }
    announce(message, banner.value)
  },
  announce,
  dismiss,
  closeAll() {
    banner.value = null
    toasts.value = []
    announcement.value = null
  }
})
