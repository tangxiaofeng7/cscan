// Shared helpers for the in-browser demo backend. Everything here is deterministic
// per page load so lists, dashboards and detail pages agree with each other.

const pad = (n, width = 2) => String(n).padStart(width, '0')

let counter = 0
/** ObjectId-shaped id: exactly 24 hex chars (8 time + 6 fixed + 6 counter + 4 fixed), as route guards require. */
export function oid() {
  counter = (counter + 1) % 0xffffff
  const time = Math.floor(Date.now() / 1000).toString(16).padStart(8, '0')
  return time + '6a5e2c' + pad(counter.toString(16), 6) + 'd4f0'
}

export function uuid() {
  return crypto.randomUUID()
}

export function pick(list, index) {
  return list[index % list.length]
}

export function minutesAgo(minutes) {
  return Date.now() - minutes * 60000
}

/** Backend formats task times with Go's "2006-01-02 15:04:05" in local time. */
export function fmtTime(ms) {
  if (!ms) return ''
  const d = new Date(ms)
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

export function fmtDate(ms) {
  return fmtTime(ms).slice(0, 10)
}

/** Flat success envelope: business fields sit next to code/msg, as the Go API does. */
export function ok(extra = {}) {
  return { code: 0, msg: 'success', ...extra }
}

export function fail(code, msg) {
  return { code, msg }
}

export function paginate(list, query = {}, { pageKey = 'page', sizeKey = 'pageSize', max = 200 } = {}) {
  const page = Math.max(1, Number(query[pageKey]) || 1)
  const pageSize = Math.min(max, Math.max(1, Number(query[sizeKey]) || 20))
  const start = (page - 1) * pageSize
  return { page, pageSize, total: list.length, list: list.slice(start, start + pageSize) }
}

export function text(value) {
  return typeof value === 'string' ? value.trim().toLowerCase() : ''
}

export function includes(haystack, needle) {
  return !needle || text(haystack).includes(text(needle))
}

export function randomBetween(min, max) {
  return min + Math.random() * (max - min)
}

export function jitter(base, ratio = 0.08) {
  return Math.round(base * (1 + (Math.random() * 2 - 1) * ratio))
}
