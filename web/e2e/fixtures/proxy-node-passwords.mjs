import { expect } from '@playwright/test'
import { withLocalConsole } from './local-console.mjs'

await withLocalConsole({
  paths: ['/proxy-pool'],
  handlers: ['proxy/config/get', 'proxy/config/save', 'proxy/config/history', 'proxy/import'],
  fixtures: { 'proxy/status/get': { data: { list: [] } } }
}, async (page, origin) => {
  const drawer = page.getByRole('dialog')
  const rows = page.locator('.node-list > li')
  const password = drawer.locator('input[type=password]')
  const save = drawer.getByRole('button', { name: '保存', exact: true })
  const importLines = async content => {
    await page.getByRole('button', { name: '批量导入' }).click()
    await expect(drawer).not.toContainText('CSCAN_PROXY_KEY')
    await drawer.getByRole('textbox').fill(content)
    await drawer.getByRole('button', { name: '确认导入' }).click()
    await expect(drawer).toHaveCount(0)
  }
  await page.goto(origin + '/proxy-pool')
  await page.getByRole('button', { name: '添加代理' }).click()
  await expect(drawer).not.toContainText('CSCAN_PROXY_KEY')
  await drawer.getByLabel('名称').fill('手动节点')
  await drawer.getByLabel('主机名或 IP 地址').fill('manual.example')
  await drawer.getByLabel('用户名（可选）').fill('operator')
  await password.fill('fixture-private-manual')
  await save.click()
  await expect(rows).toHaveCount(1)

  await importLines('operator@manual.example:8080\nhttps://editor:fixture-private-first@import.example:443')
  await expect(rows).toHaveCount(2)
  await importLines('https://editor:fixture-private-updated@import.example:443')
  await page.reload()
  await expect(rows).toHaveCount(2)
  await expect(page.locator('.proxy-page')).not.toContainText(/fixture-private|CSCAN_PROXY_KEY/)
  await rows.first().getByRole('button', { name: '编辑', exact: true }).click()
  await expect(password).toHaveValue('')
  await expect(password).toHaveAttribute('placeholder', '已有密码，留空保留')
  await drawer.getByLabel('名称').fill('手动节点改名')
  await save.click()
  await expect(rows.first()).toContainText('手动节点改名')
  await page.getByRole('button', { name: '变更历史' }).click()
  await expect(drawer).toContainText('手动节点改名')
  await expect(drawer).not.toContainText(/fixture-private|CSCAN_PROXY_KEY/)
})
