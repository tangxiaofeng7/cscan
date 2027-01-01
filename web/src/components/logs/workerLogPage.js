import dayjs from 'dayjs'
import request from '@/api/request'
import { checkedLogResponse } from '@/composables/useLogRefresh'
import { stripAnsi } from '@/utils/logEntry'

// Older servers only return a tail. Never treat that as a complete filtered export.
export function decodePage(response, query, exporting = false) {
  const data = checkedLogResponse(response)
  const rows = exporting ? data.logs : data.list
  const { nextBefore, hasMore, partial } = data
  const legacy = hasMore === undefined && nextBefore === undefined && partial === undefined
  if (!Array.isArray(rows) || rows.length > query.limit ||
      (legacy && (exporting || query.before || query.incident || query.startTime || query.endTime || query.search)) ||
      (!legacy && (typeof hasMore !== 'boolean' || typeof partial !== 'boolean' ||
        typeof nextBefore !== 'string' || hasMore !== !!nextBefore || (partial && !hasMore) ||
        (hasMore && nextBefore === query.before) || data.total !== rows.length))) {
    throw new TypeError('Invalid log page')
  }
  const lines = rows.map((item, index) => {
    if (typeof item?.msg !== 'string' || typeof (item.level ?? '') !== 'string' ||
        typeof (item.taskId ?? '') !== 'string' || (item.worker && item.worker !== query.worker) ||
        (!legacy && (item.worker !== query.worker || !item.id || typeof item.id !== 'string' ||
          typeof item.ts !== 'string' || !Number.isFinite(Date.parse(item.ts)))) ||
        !['', 'crash', 'gap'].includes(item.incident ?? '') || (query.incident && query.incident !== item.incident)) {
      throw new TypeError('Invalid log entry')
    }
    return {
      id: item.id, incident: item.incident, number: index + 1,
      level: (item.level || '').trim().toUpperCase(),
      ts: item.ts,
      time: legacy ? String(item.ts || '').replace(/^(\d{4}-\d{2}-\d{2})T/, '$1 ')
        : dayjs(item.ts).format('YYYY-MM-DD HH:mm:ss.SSSZ'),
      taskId: item.taskId || '',
      body: stripAnsi(item.msg)
    }
  })
  return { lines, legacy, nextBefore, partial }
}

// Sparse searches can reach the server's scan budget before the first match.
// Bound background work and keep the continuation available in the UI.
export async function readPage(query, signal) {
  for (let i = 0; ; i++) {
    const res = await request.post('/worker/logs/history', query, { silentError: true, signal })
    const page = decodePage(res, query)
    if (page.lines.length || !page.partial || i >= 2 || signal?.aborted) return { code: 0, page }
    query = { ...query, before: page.nextBefore }
  }
}

function download(blob, extension) {
  const url = URL.createObjectURL(blob)
  try {
    const a = document.createElement('a')
    a.href = url
    a.download = 'worker-logs-' + Date.now() + '.' + extension
    a.click()
  } finally {
    URL.revokeObjectURL(url)
  }
}

export function downloadText(worker, lines) {
  const text = lines.map(row =>
    [row.time, '[' + row.level + ']', '[' + worker + ']', row.taskId && '[' + row.taskId + ']',
      row.incident && '[' + row.incident + ']', row.body]
      .filter(Boolean).join(' ')).join('\n')
  download(new Blob([text], { type: 'text/plain;charset=utf-8' }), 'txt')
}

export async function exportMatches(filters, signal) {
  const limit = 10000
  let query = { ...filters, format: 'json', limit }
  let count = 0
  let bytes = 0
  const chunks = []
  // The server returns ascending slices, starting with the newest slice. Fetch
  // older windows serially, capping both the download and sparse scan work.
  for (let i = 0; ; i++) {
    const res = await request.post('/worker/logs/export', query, { silentError: true, signal })
    signal.throwIfAborted()
    const { lines, nextBefore } = decodePage(res, query, true)
    const kept = lines.slice(-Math.min(limit - count, lines.length))
    const json = kept.map(row => JSON.stringify({
      id: row.id, ts: row.ts, worker: filters.worker, level: row.level,
      taskId: row.taskId, incident: row.incident, msg: row.body
    }))
    if (json.length) {
      const chunk = new Blob([json.join(',')])
      chunks.unshift(chunk)
      bytes += chunk.size
      count += json.length
    }
    if (!nextBefore || count >= limit || bytes >= 16 * 1024 * 1024 || i >= 7) {
      if (count) download(new Blob(['[', ...chunks.flatMap((chunk, j) => j ? [',', chunk] : [chunk]), ']'],
        { type: 'application/json' }), 'json')
      return { count, truncated: !!nextBefore || kept.length < lines.length }
    }
    query = { ...query, before: nextBefore }
  }
}
