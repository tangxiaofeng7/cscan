import { expect, test } from 'vitest'
import { isLogRead, parseHistoryLine } from '@/utils/containerLog'

const timestamp = '2026-07-28T08:37:34.123456789+08:00'

test('Docker 与旧版节点的嵌套时间和级别仅显示一次，任务及原文可核对', () => {
  const raw = '2026-07-28 08:37:33\t info \t2026-07-28 08:37:32 [ERROR] [worker-2] [Task:abc] failed\tcaller=worker.go:24'
  expect(parseHistoryLine(timestamp + ' [stderr] ' + raw, 'node')).toEqual({
    container: 'node', timestamp, stream: 'stderr', raw,
    time: '07-28 08:37:34', level: 'ERROR', body: '[worker-2] [Task:abc] failed'
  })
})

test('go-zero 彩色纯文本只去除级别填充和分隔符，保留正文的制表符缩进', () => {
  const raw = '2026-07-28 08:37:33\t\x1b[33;1m debug \x1b[0m\t\t[Task:abc] details\tcaller=worker.go:10'
  expect(parseHistoryLine(timestamp + ' [stdout] ' + raw)).toMatchObject({
    time: '07-28 08:37:34', level: 'DEBUG', body: '\t[Task:abc] details'
  })
})

test.each([
  ['192.0.2.10', 'GET', '200', 'INFO'],
  ['::1', 'POST', '403', 'WARN'],
  ['192.0.2.11', 'GET', '502', 'ERROR']
])('Nginx cscan_access 精简格式解析时间和状态码，保留归档原文 · %s', (ip, method, code, level) => {
  const raw = ip + ' [28/Jul/2026:08:37:33 +0800] "' + method + ' /status HTTP/1.1" ' + code + ' 62'
  expect(parseHistoryLine(timestamp + ' [stdout] ' + raw, 'cscan_web')).toMatchObject({
    time: '07-28 08:37:34', level, body: method + ' /status → ' + code, timestamp, raw
  })
})

test('go-zero JSON 优先使用归档时间并保留实际输出流及结构化正文', () => {
  const raw = JSON.stringify({
    '@timestamp': '2026-07-28T08:37:33Z', level: 'slow', caller: 'worker.go:10',
    content: { message: 'retry' }, trace: 'sample', span: { id: 2 }
  })
  expect(parseHistoryLine(timestamp + ' [stderr] ' + raw)).toMatchObject({
    timestamp, stream: 'stderr', raw, time: '07-28 08:37:34', level: 'WARN',
    body: '[worker.go:10] {"message":"retry"} sample {"id":2}'
  })
})

test.each([
  ['10:00:00 [ERROR] retry', '10:00:00', 'ERROR', 'retry'],
  ['[INFO] [Worker] ready', '', 'INFO', '[Worker] ready'],
  ['2026-07-28T08:37:34Z [WARN] retry', '07-28 08:37:34', 'WARN', 'retry'],
  ['10:00:00\t\x1b[33m slow \x1b[0m\t[Task:abc] wait', '10:00:00', 'WARN', '[Task:abc] wait'],
  ['10:00:00\terror\t[DEBUG] sample\tdata\tcaller=job.go:1', '10:00:00', 'ERROR', '[DEBUG] sample\tdata'],
  ['10:00:00\tinfo\t[HTTP] 503 - GET /status', '10:00:00', 'ERROR', '[HTTP] 503 - GET /status'],
  ['1:M 28 Jul 2026 10:00:00.265 # warning', '07-28 10:00:00', 'WARN', 'warning'],
  ['2026/07/28 10:00:00 [crit] 12#4: failed', '07-28 10:00:00', 'CRIT', 'failed'],
  ['::1 - - [28/Jul/2026:10:00:00 +0800] "GET / HTTP/1.1" 404 0', '07-28 10:00:00', 'WARN', 'GET / → 404'],
  ['2026-07-28 10:00:00.011 UTC [23] LOG:  ready', '07-28 10:00:00', 'INFO', '[23] ready'],
  ['2026-07-28 10:00:00.011 UTC [23] FATAL:  failed', '07-28 10:00:00', 'FATAL', '[23] failed']
])('识别不同来源的日志，普通标签不当作 Docker 输出流 · %s', (source, time, level, body) => {
  expect(parseHistoryLine(source)).toMatchObject({ time, level, body, stream: 'stdout' })
})

test.each([
  '1:M 28 Jul 2026 00:37:34.123 * ready',
  '{"t":{"$date":"2026-07-28T00:37:34Z"},"s":"I","msg":"ready"}'
])('Redis 和 MongoDB 的内部 UTC 时间不覆盖归档时间 · %s', raw => {
  expect(parseHistoryLine(timestamp + ' [stdout] ' + raw)).toMatchObject({ time: '07-28 08:37:34', raw })
  expect(parseHistoryLine(raw).time).toBe('07-28 00:37:34')
})

test('API 访问预览展示方法、路径、状态与耗时，全文仍可检索', () => {
  const body = '[HTTP]  403  -  GET  /api/v1/container/logs/files - 127.0.0.1:12345 - Browser/123'
  const raw = '2026-07-28 08:37:33\t info \t' + body + '\tduration=4.5ms\tcaller=handler.go:10'
  expect(parseHistoryLine(raw)).toMatchObject({
    preview: 'GET /api/v1/container/logs/files → 403 · 4.5ms', level: 'WARN', body, raw
  })
})

test.each([
  ['[INFO] [HTTP]  200  -  GET  /api/v1/container/logs/dates - 127.0.0.1', true],
  ['[INFO] [HTTP] 200 - POST /api/v1/worker/logs/history', true],
  ['[INFO] 管理权限判定 user=u method=GET route=/api/v1/container/logs/files allowed=true', true],
  ['127.0.0.1 [28/Jul/2026:08:37:33 +0800] "GET /api/v1/container/logs/history?tail=200 HTTP/1.1" 200 62', true],
  ['[INFO] 管理权限判定 user=u method=GET route=/api/v1/container/logs/files allowed=false', false],
  ['[INFO] [HTTP] 503 - POST /api/v1/worker/logs/history', false],
  ['[INFO] [HTTP] 200 - GET /api/v1/container/logs/history/detail', false],
  ['[INFO] [HTTP] 200 - GET /api/v1/worker/logs/history', false],
  ['[WARN] [HTTP] 200 - GET /api/v1/container/logs/history', false],
  ['[ERROR] [HTTP] 200 - POST /api/v1/worker/logs/history', false]
])('仅折叠指定接口的正常查询 · %s', (raw, fold) => {
  expect(isLogRead(parseHistoryLine(raw))).toBe(fold)
})

test('MongoDB 多字节内容只缩短预览，保留完整内容和原始属性', () => {
  const attr = '🧪'.repeat(200) + '末'
  const raw = JSON.stringify({ t: { $date: timestamp }, s: 'W', c: 'NETWORK', ctx: 'conn1', msg: 'event', attr })
  const message = '[NETWORK] (conn1) event '
  expect(parseHistoryLine(raw)).toMatchObject({
    time: '07-28 08:37:34', level: 'WARN', raw, body: message + attr,
    preview: message + '🧪'.repeat(200) + '…'
  })
})

test.each(['{"level":', '{"s":{},"msg":"x"}', '{"level":5,"message":"x"}', '  stack frame', ''])(
  '格式异常时保留原文和 Docker 时间 · %s', raw => {
    expect(parseHistoryLine(timestamp + ' [stdout] ' + raw)).toMatchObject({
      timestamp, time: '07-28 08:37:34', body: raw, raw, level: ''
    })
  }
)

test.each([
  ['2001:db8::1 [01/Aug/2026:09:12:07 +0800] "POST /api/v1/login HTTP/1.1" 503 21',
    'ERROR', '08-01 09:12:07', 'POST /api/v1/login → 503'],
  ['192.0.2.1 - - [31/Dec/2026:23:59:59 +0800] "GET /old HTTP/1.1" 404 11 "-" "browser"',
    'WARN', '12-31 23:59:59', 'GET /old → 404']
])('无采集时间时从新旧代理日志恢复时间和状态 · %s', (raw, level, time, body) => {
  expect(parseHistoryLine(raw)).toMatchObject({ raw, level, time, body })
})
