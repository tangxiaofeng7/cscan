// Local production bundle with real blacklist handlers, no worker or original service.
import { expect } from '@playwright/test'
import { withLocalConsole } from './local-console.mjs'

const path = '/blacklist'
await withLocalConsole({
  paths: [path],
  handlers: ['blacklist/config/get', 'blacklist/config/save', 'blacklist/save']
}, async (page, origin) => {
  await page.goto(origin + path)
  const field = page.getByRole('textbox', { name: '黑名单规则', exact: true })
  const save = page.getByRole('button', { name: '保存规则', exact: true })
  await expect(field).toBeEditable()
  const post = (endpoint, data) => page.evaluate(async ([suffix, body]) => {
    const response = await fetch('/api/v1/blacklist/' + suffix, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body)
    })
    return response.json()
  }, [endpoint, data])
  const rules = '# before\nalias.example.test'
  expect((await post('save', { rules, status: 'enable' })).code).toBe(0)
  expect((await post('save', { rules })).code).toBe(0)
  const draft = 'draft.invalid'
  await field.fill(draft)
  await save.click()
  await expect(page.locator('#blacklist-conflict')).toContainText('黑名单已变更')
  await expect(field).toHaveValue(draft)
  await expect(save).toBeDisabled()
  expect((await post('config/get', {})).data).toMatchObject({ status: 'enable', rules })
  expect((await post('save', { status: 'enable' })).code).toBe(400)
  for (const data of [{ rules, status: 'qa-bad' }, { rules, status: '' }, { rules: ['a'], status: 'enable' }]) {
    expect((await post('config/save', data)).code).toBe(400)
  }
  await page.reload()
  await expect(field).toHaveValue(rules)
  const bad = ['999.999.999.999', '10.0.0.0/33', '192.168.1.1/', 'not a domain !!',
    'http://qa-m12.example.test/path?x=1', '*.example.test', '*.example.test', '', '   ',
    '# comment', '  203.0.113.7  ', '2001:db8::/129'].join('\n')
  await field.fill(bad)
  await save.click()
  const messages = page.locator('#blacklist-errors')
  await expect(messages).toContainText('第 1, 2, 3, 4, 5, 12 行格式错误')
  await expect(messages).toContainText('第 7 行与前面的规则重复')
  await expect(field).toHaveValue(bad)
  expect((await post('config/get', {})).data).toMatchObject({ status: 'enable', rules })
  const edited = '# edited\n*.example.test\n  192.0.2.1  '
  await field.fill(edited)
  await expect(messages).toHaveCount(0)
  await save.click()
  await expect(page.locator('.actions .inline-feedback.success')).toBeVisible()
  await page.reload()
  await expect(field).toHaveValue(edited)
})
