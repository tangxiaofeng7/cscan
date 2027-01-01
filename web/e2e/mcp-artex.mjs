// Exercise ARTEX's own HTTP discovery and cache inside the disposable lab.
// Its public UI gateway intentionally denies all /api/mcp requests.
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'

export function artexDiscovery(container, token, source, key, tools) {
  assert.match(container, /^cscan-mcp-[a-f0-9]{12}-artex-1$/)
  assert.equal(source, 'http://cscan-api:8888/api/mcp')
  const name = 'cscanlab'
  const expected = tools.map(tool => 'mcp__' + name + '__' + tool).sort()
  const env = Object.fromEntries(Object.entries(process.env).filter(([k]) => !/^(LAB_|SUMMARY_)/i.test(k)))
  function call(method, path, data, status = 200) {
    const input = [
      'header = ' + JSON.stringify('Authorization: Bearer ' + token),
      'header = "Content-Type: application/json"',
      data ? 'data-raw = ' + JSON.stringify(JSON.stringify(data)) : '', ''
    ].join('\n')
    const result = spawnSync('docker', ['exec', '-i', container, 'curl', '-q', '-sS', '--noproxy', '*',
      '--request', method, '--max-time', '50', '--write-out', '\\n%{http_code}', '--config', '-',
      'http://127.0.0.1:8787/api/mcp' + path], { input, env, encoding: 'utf8', timeout: 55000, windowsHide: true })
    assert.equal(result.status, 0, 'ARTEX management request failed')
    const index = result.stdout.lastIndexOf('\n')
    assert.equal(Number(result.stdout.slice(index + 1)), status, 'unexpected ARTEX discovery response')
    if (status === 200) return JSON.parse(result.stdout.slice(0, index))
  }
  const { id } = call('POST', '', { name, transport: 'http', url: source, env: { 'X-API-Key': key }, enabled: true })
  assert.ok(Number.isSafeInteger(id) && id > 0)
  function check(result) {
    assert.deepEqual(result.tools.map(row => row.name).sort(), expected)
    assert.ok(result.tools.every(row => row.description?.trim()))
  }
  try {
    check(call('GET', '/' + id + '/tools'))
    check(call('POST', '/' + id + '/refresh', {}))
    console.log('PASS original ARTEX HTTP discovery and refresh, exact authorized tool names and descriptions')
  } catch (error) {
    call('DELETE', '/' + id)
    throw error
  }
  return () => {
    try {
      call('POST', '/' + id + '/refresh', {}, 502)
      console.log('PASS ARTEX cannot refresh a revoked grant')
    } finally {
      assert.equal(call('DELETE', '/' + id).deleted, id)
    }
    return { tools: expected, refreshed: true, revokedRefreshRejected: true }
  }
}
