import assert from 'node:assert/strict'
import { randomBytes, randomInt } from 'node:crypto'
import { expect } from '@playwright/test'

const suffix = () => randomBytes(5).toString('hex')

async function closeDialog(dialog) {
  await dialog.getByRole('button', { name: '关闭', exact: true }).last().click()
  await expect(dialog).toBeHidden()
}

const objectId = /^[0-9a-f]{24}$/

async function observeSubmit(page, path, action, expectedBody) {
  const [response] = await Promise.all([
    page.waitForResponse(r => r.request().method() === 'POST' && new URL(r.url()).pathname === '/api/v1' + path),
    action()
  ])
  if (expectedBody) assert.deepEqual(response.request().postDataJSON(), expectedBody)
  assert.ok(response.ok(), path + ' HTTP ' + response.status())
  const data = await response.json()
  assert.equal(data.code, 0, path + ' ' + data.msg)
  return data
}

async function selectOption(page, select, key) {
  await select.click()
  await page.getByRole('option').filter({ hasText: key }).click()
  await expect(select).toContainText(key)
}

export async function createDraft(page, web, { id, name, taskName, targets }, capture) {
  // Wait for restoration of the last form before replacing its values.
  await observeSubmit(page, '/user/scanConfig/get', () => page.goto(web + '/task/create'))
  const form = page.locator('.task-create-page .task-form')
  const org = form.locator('.el-form-item').filter({ has: page.getByText('所属组织', { exact: true }) })
  await selectOption(page, org.locator('.el-select'), name)
  const title = form.getByPlaceholder('请输入任务名称')
  const target = form.locator('textarea[placeholder^="每行一个目标"]')
  await title.fill(taskName)
  await target.fill(targets)
  await expect(title).toHaveValue(taskName)
  await expect(target).toHaveValue(targets)

  // Fail closed if a UI change removes draft mode or substitutes stored targets.
  const createPath = web + '/api/v1/task/create'
  const checkDraft = async route => {
    const request = route.request()
    const body = request.postDataJSON()
    if (request.method() === 'POST' && body?.saveAsDraft === true && body.orgId === id &&
        body.name === taskName && body.target === targets && !body.workers?.length) {
      return route.fallback()
    }
    await route.abort('blockedbyclient')
    assert.fail('Blocked a non-draft or unexpected task submission')
  }
  await page.route(createPath, checkDraft)
  try {
    const { id: taskId } = await observeSubmit(page, '/task/create', () =>
      form.getByRole('button', { name: '创建任务', exact: true }).click())
    assert.match(taskId, objectId)
    const draft = page.locator('.el-message-box').getByRole('button', { name: /^(?:保)?存为草稿$/ })
    const { list } = await observeSubmit(page, '/task/list', () => draft.click())
    const saved = list.find(item => item.id === taskId)
    assert.equal(saved?.status, 'CREATED')
    assert.equal(saved.name, taskName)
    assert.equal(saved.target, targets)
    const row = page.getByRole('row').filter({ hasText: taskName }).filter({ hasText: targets.split('\n')[0] })
    await expect(row).toContainText('待启动')
    if (capture) await page.screenshot({ path: 'output/mcp-draft.png', animations: 'disabled' })
    return taskId
  } finally {
    await page.unroute(createPath, checkDraft)
  }
}

async function importAssets(page, web, { id, taskId, app, targets, ip }, capture) {
  await page.goto(web + '/asset-management/space-search')
  await page.getByRole('button', { name: '手动添加资产' }).click()
  const entry = page.getByRole('dialog', { name: '手动添加资产' })
  await selectOption(page, entry.getByTestId('import-org'), id)
  await selectOption(page, entry.getByTestId('import-task'), taskId)
  await selectOption(page, entry.getByTestId('import-app'), app)
  const [domainUrl, ipUrl] = targets.split('\n')
  const input = domainUrl + ' ' + ip + '\n' + ipUrl
  await entry.locator('textarea').fill(input)
  await expect(entry.locator('textarea')).toHaveValue(input)
  if (capture) await entry.screenshot({ path: 'output/mcp-entry.png', animations: 'disabled' })
  const expectedBody = {
    orgId: id,
    taskId,
    businessApp: app,
    targets: [domainUrl, ipUrl],
    addressBindings: [{ target: domainUrl, ip }]
  }
  const { newCount, assetIds } = await observeSubmit(page, '/asset/import', () =>
    entry.getByRole('button', { name: '确认', exact: true }).click(), expectedBody)
  assert.equal(newCount, 2)
  assert.equal(assetIds.length, 2)
  for (const assetId of assetIds) assert.match(assetId, objectId)
  assert.notEqual(assetIds[0], assetIds[1])
  await expect(entry).toBeHidden()
  return assetIds
}

export async function enterSamples(page, web) {
  assert.match(web, /^http:\/\/127\.0\.0\.1:\d+$/)
  // Verify that the UI never attempts to start a saved draft.
  let startAttempts = 0
  await page.route(/\/task\/start(?:[/?#]|$)/, route => {
    startAttempts++
    return route.abort('blockedbyclient')
  })
  await page.goto(web + '/organization')
  const create = page.getByRole('dialog', { name: '新建组织' })
  const editor = page.getByRole('dialog', { name: '编辑组织' })
  const report = page.getByRole('dialog', { name: '核对归属' })
  const samples = []
  // A shared display name exercises task disambiguation between organizations.
  const taskName = '资产核对' + suffix()
  // Use fresh private addresses and unrelated DNS namespaces in each run.
  const examples = [
    { ip: [10,randomInt(256),randomInt(256),randomInt(1,255)].join('.'), zone:'test', depth:1 },
    { ip: [172,randomInt(16,32),randomInt(256),randomInt(1,255)].join('.'), zone:'example', depth:2 }
  ]
  for (const {ip, zone, depth} of examples) {
    const name = '测试组织' + suffix()
    const app = '业务应用' + suffix()
    const port = randomInt(49152, 65536)
    const rootDomain = 's' + suffix() + '.' + zone
    const labels = Array.from({length:depth},()=> 'h' + suffix().slice(0,5))
    const domain = [...labels,rootDomain].join('.')
    const targets = 'https://' + domain + '\nhttps://' + ip + ':' + port
    const capture = samples.length === 1

    await page.getByRole('button', { name: '新建组织' }).click()
    await create.getByPlaceholder('请输入组织名称').fill(name)
    await create.getByTestId('business-apps').locator('textarea').fill(app)
    await create.getByRole('button', { name: '确认' }).click()
    await expect(create).toBeHidden()
    const row = page.getByRole('row').filter({ hasText: name })
    await expect(row).toHaveCount(1)
    const id = (await row.locator('code.org-id').innerText()).trim()
    assert.match(id, objectId)
    await page.reload()
    await expect(row.locator('code.org-id')).toHaveText(id)
    await row.getByRole('button', { name: '编辑' }).click()
    await expect(editor.getByPlaceholder('请输入组织名称')).toHaveValue(name)
    await expect(editor.getByTestId('business-apps').locator('textarea')).toHaveValue(app)
    if (capture) await editor.screenshot({ path: 'output/mcp-apps.png', animations: 'disabled' })
    await editor.getByRole('button', { name: '取消' }).click()
    await expect(editor).toBeHidden()

    const taskId = await createDraft(page, web, { id, name, taskName, targets }, capture)
    assert.equal(startAttempts, 0, 'Unexpected task start attempt')
    const assetIds = await importAssets(page, web, { id, taskId, app, targets, ip }, capture)

    await page.goto(web + '/organization')
    await expect(row.locator('code.org-id')).toHaveText(id)
    await row.getByRole('button', { name: '核对归属' }).click()
    const metrics = { id, name, businessApps: 1, addresses: 1, assigned: 1, conflicting: 0, incomplete: 0 }
    for (const [key, value] of Object.entries(metrics)) {
      await expect(report.getByTestId('ownership-' + key)).toHaveText(String(value))
    }
    if (capture) await report.screenshot({ path: 'output/mcp-reconciliation.png', animations: 'disabled' })
    await closeDialog(report)
    samples.push({ id, name, taskId, taskName, assetId: assetIds[1], assetIds, ip, port, app, rootDomain, domain })
  }
  assert.equal(startAttempts, 0, 'Unexpected task start attempt')
  assert.equal(new Set(samples.flatMap(s => s.assetIds)).size, 4)
  for (const key of ['id', 'name', 'taskId', 'assetId', 'ip', 'app', 'rootDomain', 'domain']) {
    assert.notEqual(samples[0][key], samples[1][key], 'expected distinct ' + key)
  }
  return samples
}
