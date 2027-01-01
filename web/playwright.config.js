import { chromium, defineConfig, devices } from '@playwright/test'
import { existsSync } from 'node:fs'
import { releaseVersion } from './e2e/fixtures/version.js'

if (!releaseVersion || (process.env.APP_VERSION && process.env.APP_VERSION !== releaseVersion)) {
  throw new Error('APP_VERSION must match the repository VERSION for browser acceptance tests')
}

const localChrome = !existsSync(chromium.executablePath()) &&
  existsSync('C:/Program Files/Google/Chrome/Application/chrome.exe')

const defaultPort = 17777
const port = Number(process.env.CSCAN_E2E_PORT || defaultPort)
if (!Number.isInteger(port) || port < 1 || port > 65535) throw new Error('Invalid CSCAN_E2E_PORT')
const baseURL = `http://127.0.0.1:${port}`
// Vite and Playwright empty their output directories. Keep the default
// build path used by Go fixtures, and isolate every other preview server.
const isolated = port !== defaultPort
const root = `test-results-${port}`
const dist = isolated ? `${root}/dist` : '.e2e-dist'

export default defineConfig({
  testDir: './e2e',
  outputDir: isolated ? `${root}/artifacts` : 'test-results',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  workers: process.env.CI ? 1 : 2,
  reporter: [
    ['html', { outputFolder: isolated ? `${root}/report` : 'playwright-report' }],
    ['list'],
  ],
  use: {
    baseURL,
    serviceWorkers: 'block',
    trace: 'on-first-retry',
    screenshot: 'only-on-failure',
    video: 'retain-on-failure',
  },
  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'], ...(localChrome && { channel: 'chrome' }) },
    },
  ],
  webServer: {
    command: `npm run build -- --outDir ${dist} && npm run preview -- --outDir ${dist} --host 127.0.0.1 --port ${port} --strictPort`,
    url: baseURL,
    reuseExistingServer: false,
    timeout: 120000,
  },
})
