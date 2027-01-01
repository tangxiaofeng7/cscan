import { isErrorLevel, shortLogTime, stripAnsi } from './logEntry'

const dockerHeader = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})?)\s+\[(stdout|stderr)\](?: |$)/
const timePrefix = /^((?:\d{4}[-/]\d{2}[-/]\d{2}[ T])?\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})?)(?=\s|$)/
// go-zero 用空格填充级别，分隔符后的制表符属于正文缩进。
const goLevel = /^\t *(info|error|debug|warn|slow|stat|alert|severe|fatal) *\t/i
const bracketLevel = /\[(ERROR|WARN|WARNING|INFO|DEBUG|FATAL|PANIC|TRACE|SEVERE|CRITICAL|CRIT|ALERT|EMERG|EMERGENCY|SLOW|STAT)\]/i
const postgres = /^(?:[A-Z]{2,5}|[+-]\d{2}(?::?\d{2})?) \[(\d+)\] (LOG|INFO|NOTICE|WARNING|ERROR|FATAL|PANIC|DEBUG[1-5]?):\s*/i
const redis = /^\d+:[A-Z]\s+(\d{1,2} \w{3} \d{4} \d{2}:\d{2}:\d{2}(?:\.\d+)?)\s+([*#.-])\s+/
const redisLevels = { '*': 'INFO', '#': 'WARN', '-': 'DEBUG', '.': 'DEBUG' }
// cscan_access 省略了 Nginx 默认格式中的 "- $remote_user"。
const nginxAccess = /^\S+(?:\s+-\s+\S+)?\s+\[([^\]]+)\]\s+"(\S+)\s+(\S+)\s+\S+"\s+(\d{3})(?=\s|$)/
const nginxError = /^\[(\w+)\]\s+\d+#\d+:\s*/
const goAccess = /^\[HTTP\]\s+(\d{3})\s+-\s+([A-Z]+)\s+(\S+)\s+-\s+\S+\s+-\s+.+/
const months = 'Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec'.split(' ')
const mongoLevels = { F: 'FATAL', E: 'ERROR', W: 'WARN', I: 'INFO', D: 'DEBUG' }

// 打开 API / Web 归档也会产生访问日志。只折叠已知路由的正常访问与授权通过记录。
const logReadPaths = new Set(['/api/v1/container/logs/dates', '/api/v1/container/logs/files', '/api/v1/container/logs/history'])
export function isLogRead({ level, body }) {
  if (level !== 'INFO') return false
  const match = body.match(/^\[HTTP\]\s+200\s+-\s+(GET|POST)\s+(\S+)(?:\s+-\s+|$)/) ||
    body.match(/^管理权限判定 user=\S+ method=(GET|POST) route=(\S+) allowed=true$/) ||
    body.match(/^(GET|POST) (\S+) → 200$/)
  if (!match) return false
  const path = match[2].split('?', 1)[0]
  return match[1] === 'GET' ? logReadPaths.has(path) : path === '/api/v1/worker/logs/history'
}

function shortTime(value) {
  if (typeof value !== 'string') return ''
  if (timePrefix.test(value)) return shortLogTime(value.replaceAll('/', '-'))
  const named = value.match(/^(\d{1,2})[ /](\w{3})[ /]\d{4}[: ](\d{2}:\d{2}:\d{2})/)
  if (!named) return ''
  const month = months.indexOf(named[2]) + 1
  return month ? String(month).padStart(2, '0') + '-' + named[1].padStart(2, '0') + ' ' + named[3] : ''
}

function normalizeLevel(value) {
  const level = value.toUpperCase()
  if (level === 'SLOW' || level === 'WARNING') return 'WARN'
  if (level === 'LOG' || level === 'NOTICE') return 'INFO'
  if (/^DEBUG[1-5]$/.test(level)) return 'DEBUG'
  return level
}

// 旧版 Worker 会在 go-zero 消息中再写一层时间和级别。仅移除这些前缀，保留节点和任务标识。
function parseMessage(body, level = '', time = '') {
  const prefix = body.match(timePrefix)
  if (prefix) {
    time = prefix[1]
    body = body.slice(prefix[0].length)
    const go = !level && body.match(goLevel)
    if (go) {
      // go-zero 的 caller、trace 等追加字段保留在 raw，不截断消息中的普通制表符。
      const message = body.slice(go[0].length).split(/\t(?=[\w.]+=)/, 1)[0]
      return parseMessage(message, normalizeLevel(go[1]), time)
    }
    body = body.trimStart()
    const pg = body.match(postgres)
    if (pg) return { time, level: normalizeLevel(pg[2]), body: '[' + pg[1] + '] ' + body.slice(pg[0].length) }
    const nginx = body.match(nginxError)
    if (nginx) {
      const severity = normalizeLevel(nginx[1])
      level = isErrorLevel(severity) || severity === 'WARN' || severity === 'DEBUG' ? severity : 'INFO'
      return { time, level, body: body.slice(nginx[0].length) }
    }
  }
  const tag = body.match(bracketLevel)
  if (tag?.index === 0 && (!level || prefix || level === normalizeLevel(tag[1]))) {
    level = normalizeLevel(tag[1])
    body = body.slice(tag[0].length).trimStart()
  } else if (!level && tag) {
    level = normalizeLevel(tag[1])
  }
  if (/^\[HTTP\]\s+5\d{2}\b/.test(body)) level = 'ERROR'
  else if (/^\[HTTP\]\s+4\d{2}\b/.test(body) && !isErrorLevel(level)) level = 'WARN'
  return { time, level, body }
}

function field(value) {
  if (value == null) return ''
  return typeof value === 'string' ? stripAnsi(value) : JSON.stringify(value)
}

function parseJson(raw) {
  const json = JSON.parse(raw)
  if (typeof json.level === 'string' && /^[a-z]{1,16}$/i.test(json.level.trim())) {
    const content = field(json.content ?? json.message ?? json.msg)
    const result = parseMessage(content, normalizeLevel(json.level.trim()), json.ts ?? json['@timestamp'])
    if (content) {
      const caller = json.caller ? '[' + field(json.caller) + ']' : ''
      result.body = [caller, result.body, field(json.trace), field(json.span)].filter(Boolean).join(' ')
    }
    return result
  }
  const severity = json.s ?? (json.level == null && (json.msg || json.attr) ? 'I' : '')
  if (typeof severity !== 'string' || !/^([FEWI]|D[1-5]?)$/.test(severity)) return
  const parts = []
  if (json.c) parts.push('[' + field(json.c) + ']')
  if (json.ctx) parts.push('(' + field(json.ctx) + ')')
  if (json.msg) parts.push(field(json.msg))
  const result = { level: mongoLevels[severity[0]], time: json.t?.$date }
  if (json.attr != null) {
    const attr = field(json.attr)
    if (attr.length > 200) {
      const prefix = Array.from(attr.slice(0, 401)).slice(0, 200).join('')
      if (prefix.length < attr.length) result.preview = [...parts, prefix + '…'].join(' ')
    }
    parts.push(attr)
  }
  result.body = parts.join(' ')
  return result
}

function parseContent(raw) {
  if (raw.startsWith('{')) {
    try {
      const parsed = parseJson(raw)
      if (parsed) return parsed
    } catch {
      // 截断的 JSON 也要保留原文。
    }
    return { level: '', body: raw }
  }
  const cache = raw.match(redis)
  if (cache) return { time: cache[1], level: redisLevels[cache[2]], body: raw.slice(cache[0].length) }
  const access = raw.match(nginxAccess)
  if (access) {
    const [, time, method, path, code] = access
    const level = code >= 500 ? 'ERROR' : code >= 400 ? 'WARN' : 'INFO'
    return { time, level, body: method + ' ' + path + ' → ' + code }
  }
  return parseMessage(raw)
}

export function parseHistoryLine(source, container = '') {
  const header = source.match(dockerHeader)
  const raw = stripAnsi(header ? source.slice(header[0].length) : source)
  const entry = parseContent(raw)
  // 采集器把 Docker 事件时间统一为上海时间。容器内部的时区可能不同，原文保留其应用时间。
  entry.time = shortTime(header?.[1]) || shortTime(entry.time)
  entry.body ||= raw
  const access = entry.body.match(goAccess)
  if (access) {
    const [, status, method, path] = access
    const duration = raw.match(/\tduration=([\d.]+(?:ms|s|µs|ns))(?=\s|$)/)?.[1]
    entry.preview = method + ' ' + path + ' → ' + status + (duration ? ' · ' + duration : '')
  }
  entry.stream = header?.[2] || 'stdout'
  entry.container = container
  entry.raw = raw
  if (header) entry.timestamp = header[1]
  return entry
}
