// Builds the real console (web/src) for the Vercel demo with the in-browser backend from
// demo/server. The production vite.config.js is reused as-is, so the bundle matches a normal
// `npm run build`; the only difference is one injected adapter assignment.
//   node demo/console.mjs         build to web/dist
//   node demo/console.mjs --dev   serve with the demo backend on port 7778
import { build, createServer, loadConfigFromFile, normalizePath } from 'vite'
import { resolve, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

const web = normalizePath(resolve(dirname(fileURLToPath(import.meta.url)), '..'))
const dev = process.argv.includes('--dev')
const REQUEST_JS = normalizePath(resolve(web, 'src/api/request.js'))
const SERVER = normalizePath(resolve(web, 'demo/server/index.js'))
const TECH_SHIM = normalizePath(resolve(web, 'demo/server/shims/tech.js'))
const MARKER = 'request.interceptors.request.use('

function demoBackend() {
  return {
    name: 'cscan-demo-backend',
    enforce: 'pre',
    // <img> requests bypass fetch/axios, so tech icons must not target the backend endpoint.
    resolveId(source) {
      if (source === '@/utils/tech') return TECH_SHIM
      return null
    },
    transform(code, id) {
      if (normalizePath(id.split('?')[0]) !== REQUEST_JS) return null
      const at = code.indexOf(MARKER)
      // Fail the build loudly if request.js is restructured instead of shipping a demo that leaks to the network.
      if (at < 0) throw new Error(`[cscan-demo] expected "${MARKER}" in src/api/request.js`)
      return `import { demoAdapter } from ${JSON.stringify(SERVER)}\n${code.slice(0, at)}request.defaults.adapter = demoAdapter\n${code.slice(at)}`
    }
  }
}

const loaded = await loadConfigFromFile({ command: dev ? 'serve' : 'build', mode: 'production' }, resolve(web, 'vite.config.js'), web)
if (!loaded) throw new Error('[cscan-demo] could not load vite.config.js')

const config = {
  ...loaded.config,
  root: web,
  configFile: false,
  envDir: false,
  plugins: [demoBackend(), ...(loaded.config.plugins || [])]
}

if (dev) {
  const server = await createServer({ ...config, server: { ...config.server, port: 7778, proxy: undefined } })
  await server.listen()
  server.printUrls()
} else {
  await build({ ...config, build: { ...loaded.config.build, outDir: resolve(web, 'dist'), emptyOutDir: true } })
}
