// Run after node build.mjs. Pass the exact production origin to also verify live files.
import { strict as assert } from 'node:assert'
import { readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { setTimeout as delay } from 'node:timers/promises'

const origin = 'https://cscan-site.txf7.cn/'
const root = fileURLToPath(new URL('.', import.meta.url))
const dist = join(root, 'dist')
const args = process.argv.slice(2)
if (args.length && (args.length !== 1 || args[0] !== origin)) {
  console.error('Usage: node demo/check.mjs [' + origin + ']')
  process.exit(2)
}

function list(dir, prefix = '') {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const name = prefix + entry.name
    assert(!entry.isSymbolicLink(), 'Unexpected symlink: ' + name)
    if (entry.isDirectory()) return list(join(dir, entry.name), name + '/')
    assert(entry.isFile(), 'Unexpected entry: ' + name)
    return [name]
  })
}

const fixed = ['index.html', 'favicon.svg', 'LICENSE.txt']
const files = new Map()
for (const path of list(dist).sort()) {
  assert(
    fixed.includes(path) || /^(?:index-[\w-]+\.(?:js|css)|inter-latin-wght-normal-[\w-]+\.woff2)$/.test(path),
    'Unexpected file in dist: ' + path
  )
  const data = readFileSync(join(dist, path))
  assert(data.length, 'Empty file: ' + path)
  if (path.endsWith('.woff2')) assert.equal(data.toString('ascii', 0, 4), 'wOF2', 'Invalid font: ' + path)
  files.set(path, data)
  console.log(String(data.length).padStart(10) + ' B  ' + path)
}
for (const name of fixed) assert(files.has(name), 'Missing ' + name)

function csp(value, source) {
  const rules = value
    .split(';')
    .map((rule) => rule.trim())
    .filter((rule) => /^connect-src(?:\s|$)/i.test(rule))
  assert(rules.length === 1 && /^connect-src\s+'none'$/i.test(rules[0]), source + " must set connect-src 'none'")
}

const config = JSON.parse(readFileSync(join(root, '../vercel.json'), 'utf8'))
assert.equal(config.outputDirectory, 'demo/dist')
assert.equal(config.buildCommand, 'node demo/build.mjs')
const policies =
  config.headers
    ?.filter((rule) => rule.source === '/(.*)')
    .flatMap((rule) => rule.headers.filter((h) => h.key.toLowerCase() === 'content-security-policy')) || []
assert(policies.length > 0, 'Missing site-wide CSP in vercel.json')
for (const header of policies) csp(header.value, 'vercel.json')

const referenced = new Set()
function resource(value, source) {
  if (value.startsWith('#')) return
  assert(value && !/^(?:[a-z]+:|\/\/)|[\\\s]/i.test(value), 'Nonlocal reference in ' + source + ': ' + value)
  const url = new URL(value, new URL(source, origin))
  const path = decodeURIComponent(url.pathname.slice(1))
  assert(url.origin + '/' === origin && files.has(path), source + ' cannot load ' + value)
  referenced.add(path)
}

const html = files.get('index.html').toString()
assert(html.includes('CSCAN ' + readFileSync(join(root, '../../VERSION'), 'utf8').trim()), 'Missing release version')
let metaCount = 0
for (const [tag] of html.matchAll(/<[a-z][^>]*>/gi)) {
  const attrs = Object.fromEntries(
    Array.from(tag.matchAll(/\s([\w:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/g), ([, key, a, b, c]) => [
      key.toLowerCase(),
      a ?? b ?? c
    ])
  )
  if (/^<meta\s/i.test(tag) && attrs['http-equiv']?.toLowerCase() === 'content-security-policy') {
    csp(attrs.content || '', 'index.html')
    metaCount++
  }
  for (const attr of ['src', 'href', 'poster', 'action', 'data', 'xlink:href']) {
    if (attr in attrs) resource(attrs[attr], 'index.html')
  }
  if (attrs.srcset) for (const item of attrs.srcset.split(',')) resource(item.trim().split(/\s+/)[0], 'index.html')
}
assert.equal(metaCount, 1, 'Expected one CSP meta tag in index.html')
assert(!/(?:https?:)?\/\/[a-z0-9]|<base\b/i.test(html), 'Remote reference or base tag in index.html')
assert(referenced.has('favicon.svg'), 'Missing local icon link')
for (const ext of ['.js', '.css']) {
  assert(
    [...referenced].some((name) => name.endsWith(ext)),
    'No local ' + ext + ' linked in HTML'
  )
}
for (const [path, data] of files) {
  if (!path.endsWith('.css') && path !== 'favicon.svg' && path !== 'index.html') continue
  const source = data.toString()
  assert(!/@import\b/i.test(source), 'Unexpected runtime CSS import: ' + path)
  for (const [, , value] of source.matchAll(/url\(\s*(['"]?)([^)'"]+?)\1\s*\)/gi)) resource(value, path)
}
assert(
  [...referenced].some((name) => name.endsWith('.woff2')),
  'No local WOFF2 font referenced'
)
for (const path of files.keys()) {
  if (/\.(?:js|css|woff2)$/.test(path)) assert(referenced.has(path), 'Unreferenced asset: ' + path)
  if (path.endsWith('.js')) {
    const code = files.get(path).toString()
    assert(
      !/\b(?:fetch|sendBeacon|XMLHttpRequest|WebSocket|EventSource|WebTransport)\s*\(/.test(code),
      'Network calls in ' + path
    )
  }
}

// Limit the static code checks to authored demo sources, excluding vendor bundles.
const forbidden = [
  /\b(?:fetch|sendBeacon|request|importScripts)\s*(?:\?\.)?\s*\(/,
  /\b(?:axios|XMLHttpRequest|WebSocket|EventSource|WebTransport|RTCPeerConnection|SharedWorker|serviceWorker)\b/,
  /\b(?:api|http|client)\s*\.\s*(?:get|post|put|delete|patch|request)\s*\(/i,
  /(?:^|[/"'])api(?:\/|["']?\s*\/)/im,
  /(?:from\s*|import\s*\(?\s*|require\s*\(\s*)['"](?:https?:|\/\/|@\/api\b|node:(?:net|tls|https?))/i,
  /\b(?:src|href|action)\s*=\s*['"](?:https?:)?\/\//i
]
const src = join(root, 'src')
const scripts = list(src).filter((name) => /\.(?:[cm]?[jt]sx?|vue)$/.test(name))
assert(scripts.length, 'No demo source found')
for (const name of scripts) {
  const source = readFileSync(join(src, name), 'utf8')
  for (const rule of forbidden) {
    const match = rule.exec(source)
    if (match)
      throw new Error(
        'Check network reference in src/' +
          name +
          ':' +
          source.slice(0, match.index).split('\n').length +
          ' (' +
          match[0] +
          ')'
      )
  }
}
console.log('PASS local: ' + files.size + ' files, ' + scripts.length + ' demo sources, local assets and both CSPs')

async function compare(path) {
  const url = path === 'index.html' ? origin : origin + path
  for (let attempt = 0; attempt < 3; attempt++) {
    try {
      const response = await fetch(url, { redirect: 'error', signal: AbortSignal.timeout(12000) })
      if (response.status !== 200) throw new Error('HTTP ' + response.status)
      if (path === 'index.html') csp(response.headers.get('content-security-policy') || '', url)
      const remote = Buffer.from(await response.arrayBuffer())
      if (!remote.equals(files.get(path))) throw new Error('content mismatch')
      console.log('PASS ' + url)
      return
    } catch (err) {
      if (attempt === 2) {
        process.exitCode = 1
        console.error('FAIL ' + url + ' ' + (err.cause?.message || err.message))
      } else await delay(600 * (attempt + 1))
    }
  }
}
if (args.length) {
  const paths = [...files.keys()]
  for (let i = 0; i < paths.length; i += 4) await Promise.all(paths.slice(i, i + 4).map(compare))
  if (!process.exitCode) console.log('PASS live: ' + paths.length + ' public files match byte for byte')
}
