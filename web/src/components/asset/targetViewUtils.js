/**
 * 目标视图共享工具（列表/详情/Inventory 子页）
 */

// 相对时间（dayjs fromNow 风格），接受 unix ms
export function formatRelativeTime(timestamp, locale = 'zh-CN') {
  if (!timestamp) return '-'
  const date = new Date(timestamp)
  if (isNaN(date.getTime())) return '-'
  const diff = Date.now() - date.getTime()
  const seconds = Math.floor(diff / 1000)
  if (seconds < 60) return locale.startsWith('zh') ? '刚刚' : 'Just now'
  const relative = new Intl.RelativeTimeFormat(locale, { numeric: 'always' })
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return relative.format(-minutes, 'minute')
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return relative.format(-hours, 'hour')
  const days = Math.floor(hours / 24)
  if (days < 7) return relative.format(-days, 'day')
  const weeks = Math.floor(days / 7)
  if (weeks < 4) return relative.format(-weeks, 'week')
  return date.toLocaleDateString(locale, { timeZone: 'Asia/Shanghai' })
}

const resultClock = new Intl.DateTimeFormat('sv-SE', {
  timeZone: 'Asia/Shanghai', year: 'numeric', month: '2-digit', day: '2-digit',
  hourCycle: 'h23', hour: '2-digit', minute: '2-digit', second: '2-digit'
})

// The old directory and JavaScript record serializers emitted UTC without a suffix.
export function formatResultTime(value) {
  if (typeof value !== 'string' || !value) return value
  const stamp = /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/.test(value) ? value.replace(' ', 'T') + 'Z' : value
  if (!/^\d{4}-\d{2}-\d{2}T.*(?:Z|[+-]\d\d:\d\d)$/.test(stamp)) return value
  const instant = Date.parse(stamp)
  return Number.isFinite(instant) ? resultClock.format(instant) : value
}

// 兼容旧接口同步到脚本清单的目录记录。只隐藏固定格式的附注，不改原文或响应内容。
export function formatScriptResult({ tags, result }) {
  if (!Array.isArray(tags) || !tags.includes('dirscan') || typeof result !== 'string') return result
  return /^(路径: .*? \| 状态码: \d+) \| AI研判: /s.exec(result)?.[1] ?? result
}

// HTTP 状态码 → 徽章样式类（2xx/3xx/4xx/5xx）
export function getStatusCodeClass(statusCode) {
  const code = parseInt(statusCode)
  if (code >= 200 && code < 300) return 'status-2xx'
  if (code >= 300 && code < 400) return 'status-3xx'
  if (code >= 400 && code < 500) return 'status-4xx'
  if (code >= 500) return 'status-5xx'
  return 'status-other'
}

// 状态码归一化：从原始值（可能为 "502 Bad Gateway" / "0" / "" ）提取 3 位数字。
// 无有效状态码（0/空/非 3 位数字开头）返回 ''，调用方应隐藏徽章。
export function getStatusCodeText(statusCode) {
  if (!statusCode) return ''
  const m = String(statusCode).match(/\b([1-9]\d{2})\b/)
  if (!m) return ''
  const code = parseInt(m[1])
  if (code < 100 || code > 599) return ''
  return m[1]
}

// 证书状态：valid / expiring(30天内) / expired
export function getCertStatus(notAfterMs) {
  if (!notAfterMs) return 'valid'
  const remain = notAfterMs - Date.now()
  if (remain < 0) return 'expired'
  if (remain < 30 * 24 * 3600 * 1000) return 'expiring'
  return 'valid'
}
