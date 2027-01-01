// No task mutation endpoints are available on the temporary server.
import { expect } from '@playwright/test'
import { withLocalConsole } from './local-console.mjs'

await withLocalConsole({
  paths: ['/task', '/task/detail'],
  handlers: ['task/list', 'task/detail'],
  fixtures: {
    'asset/target/registrationAdvice': { registrations: [], missing: 0, serverTime: Date.now() },
    'organization/list': { list: [], total: 0 }
  }
}, async (page, origin) => {
  for (const [name, width] of [['本次收尾记录', 1440], ['历史冲突记录', 320]]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto(origin + '/task')
    const row = page.locator('.el-table__row').filter({ hasText: name })
    await expect(row.locator('.task-status')).toHaveText('部分完成')
    await expect(row.locator('.assessment-note')).toHaveText('部分评估')
    await expect(row.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '100')
    await row.locator('.record-name').press('Enter')
    await expect(page.locator('.task-title')).toHaveText(name)
    await expect(page.locator('.detail-toolbar .el-tag')).toHaveText('部分完成')
    await expect(page.locator('.assessment-note')).toHaveText('部分评估')
    const hint = page.locator('.partial-hint')
    await expect(hint).toContainText('超时')
    await expect(hint).toContainText('解析失败')
    await expect(hint).not.toContainText('private-detail')
    await expect.poll(() => hint.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1)
  }
})
