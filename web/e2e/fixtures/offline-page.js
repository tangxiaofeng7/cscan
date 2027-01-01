import { test as base } from '@playwright/test'

export { expect } from '@playwright/test'

// A closing Firefox page can resume pending reads after its mocks are removed.
// Leave the app while the mocks are still installed. Keep failed pages for diagnostics.
export const test = base.extend({
  page: async ({ page, browserName }, use, testInfo) => {
    await use(page)
    if (browserName === 'firefox' && testInfo.status === 'passed' && !page.isClosed()) {
      await page.goto('about:blank')
    }
  }
})
