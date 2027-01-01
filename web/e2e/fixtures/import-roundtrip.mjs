// The local server supplies two synthetic rows and the real storage and receipt handlers.
import { expect } from '@playwright/test'
import { withLocalConsole } from './local-console.mjs'

const path = '/space-engine/online-search'
await withLocalConsole({
  paths: [path],
  handlers: ['onlineapi/search', 'onlineapi/import', 'onlineapi/import/progress', 'onlineapi/import/result']
}, async (page, origin) => {
  await page.goto(origin + path)
  const input = page.locator('.query-input input')
  await input.fill('fixture')
  await input.press('Enter')
  const bar = page.locator('.persistent-task-bar')
  const dialog = page.getByRole('dialog', { name: '导入结果' })
  const submit = async title => {
    await page.getByRole('button', { name: '导入当前页', exact: true }).click()
    const submission = page.waitForResponse(origin + '/api/v1/onlineapi/import')
    await page.locator('.el-message-box__btns .el-button--primary').click()
    const result = await (await submission).json()
    expect(result.code).toBe(0)
    expect(result.taskId).toBeTruthy()
    await expect(bar).toContainText(title)
    await bar.getByRole('button', { name: '查看结果' }).click()
    await expect(dialog).toContainText(title)
  }
  await submit('资产导入部分完成')
  for (const region of [bar, dialog]) {
    await expect(region).toContainText('未完成 1 条')
    await expect(region).toContainText('新增 1 条')
    await expect(region).toContainText('保存失败')
    await expect(region).not.toContainText('已完成')
    await expect(region).not.toContainText('192.0.2.11')
  }
  await dialog.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(dialog).toBeHidden()
  await submit('资产导入已完成')
  for (const region of [bar, dialog]) {
    await expect(region).toContainText('补齐 1 条')
    await expect(region).not.toContainText('保存失败')
  }
  await expect(bar).toContainText('跳过 1 条')
})
