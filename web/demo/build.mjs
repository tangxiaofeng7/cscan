import { readFileSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { build, normalizePath } from 'vite'
import vue from '@vitejs/plugin-vue'

const root = fileURLToPath(new URL('.', import.meta.url))
const path = (name) => normalizePath(resolve(root, name))
const read = (name) => readFileSync(path(name), 'utf8').trim()
const version = read('../../VERSION')
if (!/^v?\d+(?:\.\d+)+(?:[-+][\w.-]+)?$/i.test(version)) throw new Error('Invalid VERSION')

// Use the product translations without bundling the rest of the application.
const messages = {}
const keys = [
  'resources',
  'online',
  'offline',
  'updated',
  'assetArchiveHint',
  'unavailable',
  'riskOpen',
  'critical',
  'high',
  'medium',
  'low',
  'info',
  'unknown',
  'completed',
  'partiallyCompleted',
  'failed'
]
for (const locale of ['zh-CN', 'en-US']) {
  const { dashboard } = JSON.parse(read('../src/i18n/locales/' + locale + '.json'))
  messages[locale] = { dashboard: {} }
  for (const key of keys) {
    if (!dashboard[key]) throw new Error('Missing ' + locale + ' dashboard.' + key)
    messages[locale].dashboard[key] = dashboard[key]
  }
}

const components = new Set(
  [
    'common/BrandWordmark',
    'dashboard/MetricCard',
    'dashboard/CountValue',
    'dashboard/SystemResources',
    'dashboard/ResourceGauges',
    'dashboard/DashboardChart',
    'dashboard/SeverityRing'
  ].map((name) => path('../src/components/' + name + '.vue'))
)
const demoModel = path('src/model.js')
const offline = {
  name: 'cscan-offline-demo',
  enforce: 'pre',
  resolveId(source, importer) {
    if (source === '@/stores/theme' || source === '@/stores/branding') return demoModel
    if (source === './useSystemResources' && importer === path('../src/components/dashboard/SystemResources.vue'))
      return demoModel
  },
  load(id) {
    const file = id.split('?')[0]
    if (file.startsWith(path('../src') + '/') && !components.has(file)) {
      this.error('Only approved display components may be shared with the demo: ' + file)
    }
  }
}

await build({
  root,
  configFile: false,
  envDir: false,
  publicDir: false,
  base: './',
  plugins: [offline, vue()],
  define: {
    __APP_VERSION__: JSON.stringify(version),
    'import.meta.env.VITE_BOOT_VERSION': JSON.stringify(version),
    __DEMO_MESSAGES__: JSON.stringify(messages),
    __VUE_I18N_LEGACY_API__: false,
    __INTLIFY_PROD_DEVTOOLS__: false,
    __INTLIFY_JIT_COMPILATION__: true
  },
  build: {
    license: { fileName: 'LICENSE.txt' },
    modulePreload: false,
    chunkSizeWarningLimit: 1200,
    assetsInlineLimit: 0,
    rollupOptions: {
      output: {
        assetFileNames: (asset) => (asset.names.includes('logo.svg') ? 'favicon.svg' : '[name]-[hash][extname]'),
        entryFileNames: '[name]-[hash].js'
      }
    }
  }
})

// Vite collects the JS package licenses. Include the project, font and required notice too.
writeFileSync(
  path('dist/LICENSE.txt'),
  [
    read('../../LICENSE'),
    read('dist/LICENSE.txt'),
    read('../node_modules/echarts/NOTICE'),
    read('../node_modules/@fontsource-variable/inter/LICENSE')
  ].join('\n\n') + '\n'
)
await import('./check.mjs')
