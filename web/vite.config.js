import { defineConfig, normalizePath } from 'vite'
import vue from '@vitejs/plugin-vue'
import fs from 'fs'
import path from 'path'
import { stripVTControlCharacters } from 'node:util'
import installDefaults from './src/config/application-defaults.json' with { type: 'json' }

const versionFile = path.resolve(__dirname, '../VERSION')
// A standalone web build may only receive APP_VERSION. In a checkout the
// repository file is authoritative, just as in the browser acceptance tests.
const repositoryVersion = fs.existsSync(versionFile) ? fs.readFileSync(versionFile, 'utf8').trim() : null
if (repositoryVersion === '') throw new Error('VERSION must not be empty')
if (repositoryVersion !== null && process.env.APP_VERSION && process.env.APP_VERSION !== repositoryVersion) {
  throw new Error('APP_VERSION must match the repository VERSION')
}
const appVersion = repositoryVersion || process.env.APP_VERSION || 'unknown'

// Vitest matches loaded files against absolute paths using substring globs.
// Anchor coverage to this source tree even when the checkout is under src/.
const coverageRoot = normalizePath(path.resolve(__dirname, 'src')).replace(/[?*[\]{}()!+@]/g, '\\$&')

// Vite logs proxy errors after the proxy's own handlers, including the raw URL.
// Redact only those diagnostics, keeping the original request intact.
const privateProxyErrors = {
  name: 'cscan-private-proxy-errors',
  configureServer({ config: { logger } }) {
    const report = logger.error.bind(logger)
    logger.error = (message, options) => {
      const kind = /^(http|ws) proxy (?:socket |bypass )?error:/.exec(stripVTControlCharacters(message))
      if (!kind) return report(message, options)
      const refused = options?.error?.code === 'ECONNREFUSED'
      report(`${kind[1]} proxy error: ${refused ? 'backend connection refused' : 'backend unavailable'}`, { timestamp: true })
    }
  }
}

export default defineConfig({
  plugins: [vue(), privateProxyErrors],
  define: {
    __APP_VERSION__: JSON.stringify(appVersion),
    'import.meta.env.VITE_BOOT_VERSION': JSON.stringify(appVersion),
    'import.meta.env.VITE_DEFAULT_THEME': JSON.stringify(installDefaults.theme)
  },
  resolve: {
    alias: {
      '@': path.resolve(__dirname, 'src')
    }
  },
  test: {
    allowOnly: false,
    include: ['src/**/*.{test,spec}.{js,mjs,ts,jsx,tsx}'],
    globals: true,
    expect: { requireAssertions: true },
    maxWorkers: 6,
    environment: 'happy-dom',
    setupFiles: ['./src/tests/setup.js'],
    coverage: {
      provider: 'v8',
      include: [`${coverageRoot}/**/*.{vue,js,mjs,jsx,ts,tsx}`],
      exclude: [`${coverageRoot}/tests/**`, `${coverageRoot}/**/*.{test,spec}.*`],
      reporter: ['text', 'json', 'html']
    }
  },
  css: {
    preprocessorOptions: {
      scss: {
        api: 'modern-compiler'
      }
    }
  },
  build: {
    // WebKit may retain a failed preloaded module across same-tab reloads.
    // Keep code splitting and let the module loader fetch JS dependencies.
    modulePreload: false,
    // 代码分割优化
    rollupOptions: {
      output: {
        // 手动分割代码块
        manualChunks: {
          // 将 Vue 核心库单独打包
          'vue-vendor': ['vue', 'vue-router', 'pinia'],
          // Element Plus 单独打包
          'element-plus': ['element-plus', '@element-plus/icons-vue'],
          // 其他第三方库
          // 图表仅在工作台使用，跟随路由按需加载。
          'vendor': ['axios', 'dayjs']
        },
        // 优化 chunk 文件名
        chunkFileNames: 'js/[name]-[hash].js',
        entryFileNames: 'js/[name]-[hash].js',
        assetFileNames: '[ext]/[name]-[hash].[ext]'
      }
    },
    // 启用 CSS 代码分割
    cssCodeSplit: true,
    // 设置 chunk 大小警告限制
    chunkSizeWarningLimit: 1000,
    // 压缩选项
    minify: 'terser',
    terserOptions: {
      compress: {
        // 生产环境移除 console
        drop_console: true,
        drop_debugger: true
      }
    }
  },
  preview: { proxy: {} },
  server: {
    host: true,
    port: 7777,
    proxy: {
      '/api/': {
        target: 'http://127.0.0.1:8888',
        changeOrigin: true,
        ws: true, // 启用 WebSocket 代理
        configure: (proxy, options) => {
          proxy.on('error', (err, req, res) => {
            // WebSocket failures pass a socket here. Vite closes it itself.
            if (err.code === 'ECONNREFUSED' && typeof res?.writeHead === 'function' && !res.headersSent && !res.writableEnded) {
              res.writeHead(502, { 'Content-Type': 'application/json' })
              res.end(JSON.stringify({ code: 502, msg: '后端网络未连接或服务未启动' }))
            }
          })
          proxy.on('proxyReq', (proxyReq, req, res) => {
            // SSE请求需要禁用缓冲
            if (req.url.includes('/worker/logs/stream')) {
              proxyReq.setHeader('Cache-Control', 'no-cache')
              proxyReq.setHeader('Connection', 'keep-alive')
            }
          })
        }
      },
      '/static/': {
        target: 'http://127.0.0.1:8888',
        changeOrigin: true
      }
    }
  }
})
