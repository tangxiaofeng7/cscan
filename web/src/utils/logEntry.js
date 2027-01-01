const errorLevels = new Set(['ERROR', 'FATAL', 'PANIC', 'ALERT', 'SEVERE', 'CRITICAL', 'CRIT', 'EMERG', 'EMERGENCY'])

export function isErrorLevel(level) {
  return errorLevels.has(level)
}

export function levelTone(level) {
  if (isErrorLevel(level)) return 'error'
  if (['WARN', 'WARNING', 'SLOW'].includes(level)) return 'warn'
  if (['DEBUG', 'TRACE', 'STAT'].includes(level)) return 'debug'
  return level === 'INFO' ? 'info' : 'plain'
}

export function stripAnsi(text) {
  return text.replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, '')
}

export function shortLogTime(value) {
  if (typeof value !== 'string') return ''
  const match = value.match(/^(?:\d{4}-(\d\d-\d\d)[T ])?(\d\d:\d\d:\d\d)/)
  if (!match) return value
  return [match[1], match[2]].filter(Boolean).join(' ')
}

// A worker request already selected the exact level before taking its tail.
// Container history is read as a file, so only that view groups severe levels.
export function filterLogLines(lines, keyword, level, groupErrors = false) {
  const term = keyword.trim().toLowerCase()
  return lines.filter(line => {
    if (level === 'all' && line.level === 'DEBUG') return false
    if (level === 'ERROR' && groupErrors) {
      if (!isErrorLevel(line.level)) return false
    } else if (level !== 'all' && level !== 'all_debug' && line.level !== level) return false
    return !term || [line.body, line.source, line.taskId, line.time, line.timestamp, line.level]
      .some(field => field?.toLowerCase().includes(term))
  })
}
