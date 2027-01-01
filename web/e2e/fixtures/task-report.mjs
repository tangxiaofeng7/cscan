import { expect } from '@playwright/test'
import { withLocalConsole } from './local-console.mjs'

// TestTaskReportBrowserMongo supplies real report handlers with isolated fixture data.
await withLocalConsole({
  paths: ['/task', '/report'],
  handlers: ['report/history', 'report/detail', 'report/export']
}, async (page, origin) => {
  await page.goto(origin + '/report')
  const rows = page.locator('.report-index tbody tr')
  await expect(rows).toHaveCount(2)
  await expect(rows.first()).toContainText('next.invalid')
  await expect(rows.first().locator('button')).toHaveText('预览')
  const search = page.locator('.report-toolbar .el-input__inner')
  await search.fill('FIRST.invalid')
  await search.press('Enter')
  await expect(rows).toHaveCount(1)
  await expect(rows.locator('.metric')).toHaveText([/资产\s*1$/, /漏洞\s*1$/, /目录\s*1$/])
  const [file] = await Promise.all([page.waitForEvent('download'), rows.locator('.row-download').click()])
  expect(await file.failure()).toBeNull()
  const version = file.suggestedFilename().match(/_([a-f0-9]{24})\.xlsx$/)?.[1]
  expect(version).toBeTruthy()

  await rows.locator('.open-report').click()
  await expect(page.locator('.version-info')).toContainText(version)
  await expect(page.locator('.task-info .stat-number')).toHaveText(['1', '1', '1'])
  await page.locator('.vul-item.high button').click()
  await expect(page.locator('#pane-vuls .el-table__row')).toContainText('first.invalid')
  await page.locator('#tab-dirscan').click()
  await expect(page.locator('#pane-dirscan .el-table__row')).toContainText('/sample')
  await page.getByRole('button', { name: '刷新当前页', exact: true }).click()
  await expect(page.locator('.version-info')).toContainText(version)
  await page.getByRole('button', { name: '返回报告列表', exact: true }).click()
  await expect(rows).toHaveCount(1)
  await expect(search).toHaveValue('FIRST.invalid')
  await search.clear()
  await search.press('Enter')
  await expect(rows).toHaveCount(2)
})
