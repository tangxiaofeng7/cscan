// Browser and read-only checks shared by the two independent Docker runs.
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { existsSync } from 'node:fs'
import { chromium, expect } from '@playwright/test'

export function launchBrowser() {
  return chromium.launch({ channel: existsSync(chromium.executablePath()) ? 'chromium' : 'chrome', headless: true })
}

export async function newLocalPage(browser, origin) {
  assert.match(origin, /^http:\/\/127\.0\.0\.1:\d+$/)
  const options = { locale: 'zh-CN', viewport: { width: 1440, height: 1000 } }
  const page = await browser.newPage(options)
  await page.context().route('**/*', route =>
    new URL(route.request().url()).origin === origin ? route.continue() : route.abort('blockedbyclient'))
  return page
}

export async function loginSource(page, web, password) {
  page.setDefaultTimeout(10000)
  await page.goto(web + '/login')
  await page.locator('.login-form input[type=text]').fill('mcpadmin')
  await page.locator('.login-form input[type=password]').fill(password)
  const [signIn] = await Promise.all([
    page.waitForResponse(r => new URL(r.url()).pathname === '/api/v1/login' && r.request().method() === 'POST'),
    page.locator('.login-btn').click()
  ])
  const session = (await signIn.json()).token
  assert.ok(session)
  await page.waitForURL(url => url.pathname !== '/login')
  await page.addLocatorHandler(page.locator('.og-skip'), async skip => skip.click())
  return session
}

// The submitted form is the independent baseline. Never use an MCP return
// value as the expected IP, host or application for the receiving side.
export const expectedData = r => ({
  ip:r.ip, domain:r.domain, boundIP:r.ip, port:r.port, protocol:'https',
  domainPort:443, domainProtocol:'https', app:r.app
})

export function sourceReader(page, web, session, samples) {
  async function sourceList(path, count) {
    const response = await page.request.post(web+'/api/v1/'+path, {
      headers:{Authorization:'Bearer '+session}, data:{page:1,pageSize:20}
    })
    assert.ok(response.ok())
    const body = await response.json()
    assert.equal(body.code,0,path)
    assert.equal(body.total,count,path)
    assert.equal(body.list.length,count,path)
    return body.list
  }
  async function readSource() {
    const ips = await sourceList('asset/ip/list',samples.length)
    const services = await sourceList('asset/list',samples.length*2)
    const orgs = await sourceList('organization/list',samples.length)
    return samples.map(r => {
      const org = orgs.find(o=>o.id===r.id)
      const ip = ips.find(row=>row.ip===r.ip)
      const site = services.find(row=>row.id===r.assetIds[0])
      const literal = services.find(row=>row.id===r.assetIds[1])
      assert.equal(org?.name,r.name)
      assert.deepEqual(org.businessApps,[r.app])
      for (const row of [ip,site,literal]) {
        assert.equal(row?.orgId,r.id)
        assert.equal(row.orgName,r.name)
      }
      assert.deepEqual(ip.ports.map(v=>v.port).sort((a,b)=>a-b),[443,r.port])
      assert.deepEqual(site.ip.ipv4.map(v=>v.ip),[r.ip])
      const data = {ip:literal.host, domain:site.host, boundIP:site.ip.ipv4[0].ip, port:literal.port,
        protocol:literal.service, domainPort:site.port, domainProtocol:site.service, app:org.businessApps[0]}
      assert.deepEqual(data,expectedData(r),'cscan read-back vs. browser input')
      // The aggregate IP row may use either linked service as its representative.
      // Business applications are names embedded in the organization, with no separate ID.
      assert.ok(r.assetIds.includes(ip.id),'unexpected cscan IP aggregate ID')
      const ownership = {
        ip:ip.ip, ipAssetId:literal.id, ipListId:ip.id, ipCompanyId:ip.orgId,
        app:org.businessApps[0], appAssetId:null, appCompanyId:org.id,
        appRecordKey:[org.id,org.businessApps[0]]
      }
      return {data,ownership}
    })
  }
  return readSource
}

export async function grantFromPage(page, web, samples, {
  details = true, title = 'ARTEX 资产同步', tools, expanded = false, jobsOnly = false
} = {}) {
  await page.goto(web + '/settings-mcp')
  const panel = page.locator('.mcp-page')
  // Neither test gateway publishes the MCP service. No guessed public URL.
  await expect(panel.locator('.endpoint')).toContainText('未配置对外地址')
  await expect(panel.locator('.endpoint button')).toBeDisabled()
  await expect(panel.locator('.capability')).toHaveCount(14)
  const available = (details ? 9 : 7) + (expanded ? 47 : 0)
  await expect(panel.locator('.capability-card')).toContainText(available + ' / 56')
  await panel.locator('.profile-link').click()
  await page.waitForURL(web + '/profile?tab=token&kind=mcp')
  await page.getByRole('button', { name: '新建 MCP 凭据' }).click()
  const form = page.getByRole('dialog', { name: '新建 MCP 凭据' })
  await form.getByPlaceholder('例如 ARTEX 资产同步').fill(title)
  for (const r of samples) await form.locator('.org-grid label[title="' + r.id + '"]').click()
  const options = form.locator('.tool-picker label')
  await expect(options).toHaveCount(available)
  const selected = tools ?? await form.locator('.tool-picker code').allTextContents()
  if (tools) {
    for (const tool of selected) await form.getByText(tool, { exact: true }).click()
  } else {
    await form.getByText('全选工具', { exact: true }).click()
    await expect(form.locator('.tool-picker').getByRole('checkbox', { checked: true })).toHaveCount(selected.length)
  }
  if (jobsOnly) {
    await expect(form.locator('.platform-confirm')).toHaveCount(0)
    await expect(form.getByRole('button', { name: '预览授权' })).toBeEnabled()
  } else if (expanded) {
    const consent = form.locator('.platform-confirm label')
    const preview = form.getByRole('button', { name: '预览授权' })
    await expect(form.locator('.platform-confirm')).toContainText('不受所选组织限制')
    await expect(preview).toBeDisabled()
    await consent.click()
    await expect(preview).toBeEnabled()
    const option = form.getByText('get_policy_status', { exact: true })
    await option.click()
    await expect(preview).toBeDisabled()
    await option.click()
    await consent.click()
    await expect(preview).toBeEnabled()
  }
  await form.getByRole('button', { name: '预览授权' }).click()
  const review = page.getByRole('dialog', { name: '确认 MCP 授权' })
  for (const r of samples) await expect(review).toContainText(r.id)
  await expect(review.locator('.entry')).toHaveCount(samples.length + selected.length)
  if (expanded) {
    await expect(review.getByText('全平台', { exact: true })).toHaveCount(jobsOnly ? 0 : 10)
    await expect(review.getByText('仅限本人', { exact: true })).toHaveCount(5)
    await expect(review.locator('.grant-form .el-alert')).toBeInViewport()
    await expect(review).toContainText('所选组织不决定作业归属')
    await expect(review).toContainText('第三方账号额度')
    if (jobsOnly) {
      await expect(review).not.toContainText('平台级授权')
    } else {
      await expect(review.locator('.grant-form .el-alert')).toContainText('不受所选组织限制')
      await expect(review.locator('.review-meta')).toContainText('10 项工具')
    }
    if (details) {
      await page.setViewportSize({ width: 1440, height: jobsOnly ? 800 : 2250 })
      const path = jobsOnly ? 'output/mcp-jobs-review.png' : 'output/mcp-expanded-review.png'
      await expect(review.locator('.entry').last()).toBeInViewport()
      await review.screenshot({ path, animations: 'disabled' })
      if (jobsOnly) {
        await page.setViewportSize({ width: 375, height: 812 })
        await expect.poll(() => review.evaluate(el => Math.max(el.getBoundingClientRect().width - innerWidth,
          ...[...el.querySelectorAll('.grant-form, .entry, .el-drawer__body')].map(node => node.scrollWidth - node.clientWidth)
        ))).toBeLessThanOrEqual(1)
      }
      await page.setViewportSize({ width: 1440, height: 1000 })
    }
  }
  if (!tools) await review.screenshot({ path: 'output/mcp-grant.png', animations: 'disabled' })
  const [issued] = await Promise.all([
    page.waitForResponse(r => r.url() === web + '/api/v1/user/token/issue' && r.request().method() === 'POST'),
    review.getByRole('button', { name: '签发密钥' }).click()
  ])
  assert.equal(issued.status(), 200)
  const grant = issued.request().postDataJSON()
  assert.equal(grant.kind, 'mcp')
  assert.equal(grant.platformSummary === true, expanded && !jobsOnly)
  assert.ok(Number.isInteger(grant.reviewedRevision))
  assert.deepEqual(grant.orgIds.slice().sort(), samples.map(r => r.id).sort())
  assert.deepEqual(grant.mcpTools.slice().sort(), selected.slice().sort())
  const reveal = page.getByRole('dialog', { name: 'MCP 凭据已签发' })
  const key = await reveal.locator('input[readonly]').inputValue()
  assert.ok(key.startsWith('cscan_mcp_'))
  await reveal.getByRole('button', { name: '已妥善保存' }).click()
  await expect(reveal).toBeHidden()
  await expect(page.locator('.mcp-reveal input')).toHaveCount(0)
  const tokenRow = page.locator('.mcp-tokens .grant').filter({ has: page.getByText(title, { exact: true }) })
  await expect(tokenRow).toContainText('已启用')
  if (expanded && !jobsOnly) await expect(tokenRow).toContainText('平台级授权')
  if (jobsOnly) {
    await expect(tokenRow).not.toContainText('平台级授权')
    await expect(tokenRow).toContainText('本人作业')
    await tokenRow.locator('summary').click()
    await expect(tokenRow.locator('details .tool')).toHaveCount(5)
    await expect(tokenRow.locator('details')).toContainText('所选组织不决定作业归属')
    await expect(tokenRow.locator('details')).toContainText('第三方账号额度')
    await expect(tokenRow.getByText('仅限本人', { exact: true })).toHaveCount(5)
    await tokenRow.locator('summary').click()
  }
  for (const r of samples) await expect(tokenRow).toContainText(r.name)
  const { id } = await issued.json()
  assert.match(id, /^[a-f0-9]{24}$/)
  return { key, id, tokenRow, endpoint: '/api/mcp' }
}

// Credentials travel over stdin only. Check the observed TCP endpoints of every call.
export function createMCPClient({container,source,clientIP:expectedClient,serverIP:expectedServer,key,transport}) {
  const dockerEnv = Object.fromEntries(Object.entries(process.env).filter(([name])=>!/^(LAB_|SUMMARY_)/i.test(name)))
  function requestMCP(method, params, expectedStatus = 200) {
    const body = JSON.stringify({ jsonrpc:'2.0', method, id:1, params })
    const input = [
      'header = ' + JSON.stringify('X-API-Key: ' + key),
      'header = "Content-Type: application/json"',
      'header = "Accept: application/json, text/event-stream"',
      'header = "MCP-Protocol-Version: 2025-06-18"',
      'data-raw = ' + JSON.stringify(body), ''
    ].join('\n')
    const res = spawnSync('docker',['exec','-i',container,'curl','-q','-sS','--noproxy','*','--max-time','15',
      '--write-out','\\n%{local_ip} %{remote_ip} %{http_code}','--config','-',source],
      {input,env:dockerEnv,encoding:'utf8',windowsHide:true,timeout:20000})
    assert.equal(res.status,0, 'local MCP HTTP request failed for ' + method)
    const split = res.stdout.lastIndexOf('\n')
    assert.ok(split>0,'missing curl connection details')
    const [clientIP,serverIP,status] = res.stdout.slice(split+1).trim().split(' ')
    assert.equal(clientIP,expectedClient,'unexpected MCP client')
    assert.equal(serverIP,expectedServer,'MCP server must be cscan')
    assert.notEqual(clientIP,serverIP,'MCP request must cross the bridge')
    assert.equal(status,String(expectedStatus),'unexpected MCP response status')
    Object.assign(transport,{clientIP,serverIP,requests:transport.requests+1})
    if (expectedStatus !== 200) return
    const { result } = JSON.parse(res.stdout.slice(0,split))
    assert.ok(result, method)
    return result
  }
  return requestMCP
}
