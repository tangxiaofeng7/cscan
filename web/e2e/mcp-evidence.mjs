import assert from 'node:assert/strict'
import { expect } from '@playwright/test'

export async function captureEvidence(dest, artex, rows) {
  assert.match(artex, /^http:\/\/127\.0\.0\.1:\d+$/)
  assert.equal(rows.length, 2)
  assert.notEqual(rows[0].companyId, rows[1].companyId)
  for (const row of rows) {
    assert.equal(row.cscan.ip, row.ip)
    assert.equal(row.cscan.domain, row.domain)
    assert.deepEqual(row.artex, row.cscan)
    assert.ok(Number.isInteger(row.port) && row.port > 0 && row.port <= 65535)
  }

  await dest.goto(artex + '/function/assets')
  assert.equal(new URL(dest.url()).origin, artex)
  const findRow = text => dest.getByRole('row').filter({ has: dest.getByText(text, { exact: true }) })
  async function captureTab(label, key, check) {
    const tab = dest.getByRole('tab').filter({ hasText: new RegExp('^' + label + '\\s*' + rows.length + '$') })
    await tab.click()
    await expect(tab).toHaveAttribute('aria-selected', 'true')
    for (const row of rows) await check(row)
    await dest.screenshot({ path: 'output/mcp-assets-' + key + '.png', fullPage: true, animations: 'disabled' })
  }

  await captureTab('企业', 'company', async row => {
    const company = findRow(row.name + ' [cscan:' + row.id + ']')
    await expect(company).toBeVisible()
    const cells = company.getByRole('cell')
    await expect(cells.nth(1)).toHaveText(String(row.rows))
    for (const value of [row.ip, row.rootDomain, 'CSCAN-ICP-' + row.id]) {
      await expect(cells.nth(2).getByText(value, { exact: true })).toBeVisible()
    }
  })

  await captureTab('IP', 'ip', async row => {
    const cells = findRow(row.ip).getByRole('cell')
    await expect(cells.nth(1)).toHaveText(row.ip)
    await expect(cells.nth(3).getByText(row.domain, { exact: true })).toBeVisible()
    // ARTEX displays either the port alone or a port/service badge.
    const port = new RegExp('^' + row.port + '(?:/\\S+)?$')
    await expect(cells.nth(4).getByText(port)).toBeVisible()
  })

  await captureTab('应用', 'app', async row => {
    const cells = findRow(row.app).getByRole('cell')
    await expect(cells.nth(1)).toHaveText(row.app)
    await expect(cells.nth(4)).toHaveText('CSCAN-ICP-' + row.id)
  })
}
