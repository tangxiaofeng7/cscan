// Every inventory record is created through cscan's UI on a new disposable database.
// Never record video or traces containing one-time keys.
import assert from 'node:assert/strict'
import { writeFileSync } from 'node:fs'
import { isIPv4 } from 'node:net'
import { expect } from '@playwright/test'
import { launchBrowser, newLocalPage, loginSource, expectedData, sourceReader, grantFromPage, createMCPClient } from './mcp-client.mjs'
import { enterSamples } from './mcp-entry.mjs'
import { captureEvidence } from './mcp-evidence.mjs'
import { verifyManagement } from './mcp-management.mjs'
import { verifyCatalog } from './mcp-catalog.mjs'
import { verifyInsights } from './mcp-insights.mjs'

const { LAB_WEB: web, LAB_ARTEX: artex, LAB_CONTAINER: container, LAB_PASSWORD: password } = process.env
const { LAB_ARTEX_IP: artexIP, LAB_CSCAN_IP: cscanIP } = process.env
for (const base of [web, artex]) assert.match(base, /^http:\/\/127\.0\.0\.1:\d+$/)
assert.match(container, /^cscan-mcp-[a-f0-9]{12}-artex-1$/)
for (const ip of [artexIP, cscanIP]) {
  assert.ok(isIPv4(ip) && !ip.startsWith('127.') && ip !== '0.0.0.0', 'expected a non-loopback bridge IPv4 address')
}
assert.notEqual(artexIP,cscanIP,'ARTEX and cscan must use distinct container IPs')
assert.ok(password)
const browser = await launchBrowser()
const transport = { requests:0 }
const project = r => r.name + ' [cscan:' + r.id + ']'
const task = r => r.taskName + ' [cscan:' + r.taskId + ']'
try {
  const page = await newLocalPage(browser, web)
  const session = await loginSource(page, web, password)
  const samples = await enterSamples(page, web)
  console.log('PASS browser created both organizations, registered apps, saved native drafts and used manual asset import')
  const readSource = sourceReader(page, web, session, samples)
  const sourceData = (await readSource()).map(row=>row.data)
  console.log('PASS cscan inventory and bindings exactly matched submitted IPs, domains, services and applications')
  const { key, tokenRow, endpoint: servicePath } = await grantFromPage(page, web, samples, { title: '平台能力核对' })
  const source = 'http://cscan-api:8888' + servicePath
  const clientForKey = key => createMCPClient({container,source,clientIP:artexIP,serverIP:cscanIP,key,transport})
  const requestMCP = clientForKey(key)
  function rpc(name, args) {
    return requestMCP('tools/call', {name, arguments:args})
  }
  const tools = verifyCatalog(requestMCP('tools/list',{}).tools, rpc, samples)
  for (const r of samples) {
    const { structuredContent: summary } = await rpc('get_inventory_summary', { id: r.id })
    assert.deepEqual(summary, { id:r.id, assets:2, addresses:1, businessApps:1, tasks:1 })
    const { structuredContent: meta } = await rpc('get_project', { id:r.id })
    assert.equal(meta.name, project(r))
    assert.equal(meta.assetExport, true)
    const scope = meta.target.split('\n')
    assert.deepEqual(scope.sort(),[r.ip,r.rootDomain,'CSCAN-ICP-'+r.id].sort())
    for (const filter of [{ project:[r.id] }, { task:[task(r)] }]) {
      const expected = {
        asset: [{ sourceId:r.assetIds[0],url:'https://' + r.domain + '/', service:'http' },
          { sourceId:r.assetIds[1],port:String(r.port), service:'HTTPS', ip:r.ip }],
        app: [{ name:r.app, icp:'CSCAN-ICP-' + r.id }],
        subdomain: [{ host:r.domain, ip:[r.ip] }]
      }
      for (const [kind, items] of Object.entries(expected)) {
        for (let n = 0; n <= items.length; n++) {
          const response = await rpc('list_assets', { asset_type:kind, filter, pageIndex:n+1, pageSize:1 })
          assert.equal(response.structuredContent?.total, items.length, kind)
          assert.deepEqual(response.structuredContent?.list, items.slice(n,n+1), kind + ' page ' + (n+1))
          if (kind === 'asset' && filter.project && n < items.length) {
            const detail = rpc('get_asset_detail', { asset_type:kind, id:items[n].sourceId })
            assert.deepEqual(detail.structuredContent, items[n])
          }
        }
      }
    }
  }
  for (const filter of [{}, { project:samples.map(r=>r.id) }, { task:[samples[0].taskName] },
    { project:[samples[0].id], task:[task(samples[1])] }, { task:['bad [cscan:' + samples[0].taskId + ']'] }]) {
    const rejected = await rpc('list_assets', { asset_type:'app', filter, pageIndex:1, pageSize:1 })
    assert.equal(rejected.isError, true)
    assert.equal(rejected.structuredContent, undefined)
  }
  console.log('PASS standard MCP reflected UI entries, enforced exact selections and returned stable pages')
  // Exercise the native reversible archive operation on this run's new domain.
  // Never request removal of the underlying service or its history.
  const firstSample = samples[0]
  const byProject = { asset_type:'asset', filter:{project:[firstSample.id]} }
  const siteDetail = { asset_type:'asset', id:firstSample.assetIds[0] }
  async function setDomainArchive(restore) {
    const result = await page.request.post(web + '/api/v1/asset/target/delete/review', {
      headers: { Authorization:'Bearer '+session }, maxRedirects:0,
      data:{targetId:'domain:'+firstSample.rootDomain, confirm:true, deleteAssets:false, restore}
    })
    assert.ok(result.ok())
    const body = await result.json()
    assert.equal(body.code,0)
    assert.equal(body.results.target.state,'success')
  }
  await setDomainArchive(false)
  try {
    assert.deepEqual(rpc('count_assets', byProject).structuredContent,{total:1})
    assert.deepEqual(rpc('count_assets', {...byProject,asset_type:'RootDomain'}).structuredContent,{total:0})
    const active = rpc('list_assets', byProject).structuredContent
    assert.equal(active.total,1)
    assert.deepEqual(active.list.map(item=>item.sourceId),[firstSample.assetIds[1]])
    assert.equal(rpc('get_asset_detail', siteDetail).isError,true)
  } finally {
    await setDomainArchive(true)
  }
  assert.deepEqual(rpc('count_assets', byProject).structuredContent,{total:2})
  assert.equal(rpc('get_asset_detail', siteDetail).structuredContent.sourceId,siteDetail.id)
  console.log('PASS native archive hid the service from counts, pages and detail, then restored the original ID')
  const dest = await newLocalPage(browser, artex)
  dest.setDefaultTimeout(10000)
  const auth = await dest.request.post(artex + '/api/auth/login', { data: { username:'ARTEX', password } })
  assert.ok(auth.ok())
  const { token } = await auth.json()
  const discovery = await verifyManagement({ page, web, samples, requestMCP, clientForKey, container, source, token })
  const insights = await verifyInsights({ page, web, session, samples, baseline: requestMCP, clientForKey,
    artex: { container, source, token } })
  const admin = async (path, data = {}) => {
    const response = await page.request.post(web+'/api/v1/mcp/'+path, {
      data, headers: { Authorization:'Bearer '+session }
    })
    assert.ok(response.ok(),path)
    return response.json()
  }
  const readOnly = await page.request.post(web+'/api/v1/mcp/config/get',{
    data:{},headers:{Authorization:'Bearer '+key}
  })
  assert.ok([401,403].includes(readOnly.status()),'MCP grants cannot administer the service')
  const {config} = await admin('config/get')
  assert.equal(config.enabled,true)
  const stopped = await admin('config/save',{enabled:false,allowedTools:tools,revision:config.revision})
  assert.equal(stopped.code,0)
  try {
    requestMCP('tools/list',{},403)
    const stale = await admin('config/save',{enabled:true,allowedTools:tools,revision:config.revision})
    assert.equal(stale.code,409)
    assert.equal((await admin('config/get')).config.enabled,false)
  } finally {
    assert.equal((await admin('config/save',{enabled:true,allowedTools:tools,revision:stopped.config.revision})).code,0)
  }
  assert.deepEqual(requestMCP('tools/list',{}).tools.map(t=>t.name).sort(),tools)
  const log = await admin('audit/list',{action:'config',outcome:'success',page:1,pageSize:10})
  assert.equal(log.code,0)
  assert.equal(log.list[0].enabled,true)
  assert.equal(log.list[1].enabled,false)
  assert.ok(!/cscan_(?:pat|mcp)_/.test(JSON.stringify(log)))
  console.log('PASS service switch, stale revision rejection, audit and management isolation')
  await dest.context().addCookies([{ name:'artex_token', value:token, url:artex }])
  await dest.addInitScript(({ origin, token }) => {
    if (location.origin === origin) localStorage.setItem('artex_token', token)
  }, { origin: artex, token })
  async function readBack(path) {
    const response = await dest.request.get(artex + '/api/' + path, { headers: { Authorization:'Bearer '+token } })
    assert.ok(response.ok())
    return response.json()
  }
  const endpoint = dest.getByPlaceholder('http://<主机>:8082/mcp')
  async function connected() {
    await expect(endpoint).toHaveValue(source)
    const status = await readBack('sync/scopesentry/status')
    assert.equal(status.url,source)
    assert.equal(status.reachable,true)
  }
  await dest.goto(artex + '/function/sync')
  if (!(await readBack('sync/scopesentry/status')).exists) {
    await dest.getByRole('button',{name:'创建数据源'}).click()
  }
  await endpoint.fill(source)
  async function saveKey(value) {
    await dest.getByPlaceholder('ssk_...').fill(value)
    await Promise.all([
      dest.waitForResponse(r => r.url().endsWith('/scopesentry/datasource') && r.ok()),
      dest.getByRole('button',{name:'保存并启用'}).click()
    ])
    await expect(dest.getByText('已连接',{exact:true})).toBeVisible()
    await dest.reload()
    await connected()
    await expect(dest.getByPlaceholder('ssk_...')).toHaveValue('')
    for (const r of samples) await expect(dest.getByText(project(r), { exact:true })).toBeVisible()
  }
  // Never use the receiver's key for our own protocol checks. Every tool
  // invocation under this grant must come from the original ARTEX process.
  const syncTools = ['get_project', 'list_assets', 'list_projects_data', 'list_tasks']
  const syncGrant = await grantFromPage(page, web, samples, { tools: syncTools })
  assert.equal(syncGrant.endpoint, servicePath)
  await saveKey(syncGrant.key)
  await dest.screenshot({path:'output/mcp-projects.png',fullPage:true})
  const assets = async type => (await readBack('assets?type=' + type)).assets
  const syncRuns = []
  async function replay(mode, selections) {
    await dest.reload()
    await connected()
    const isProject = mode==='project'
    if (!isProject) await dest.getByRole('tab',{name:'任务维度'}).click()
    if (isProject) await expect(dest.locator('#create-company')).toBeChecked()
    else await expect(dest.locator('#create-company')).toHaveCount(0)
    for (const r of selections) await dest.getByText(isProject ? project(r) : task(r), {exact:true}).click()
    const [response] = await Promise.all([
      dest.waitForResponse(r => r.url() === artex + '/api/sync/scopesentry/sync' && r.request().method() === 'POST'),
      dest.getByRole('button',{name:'同步选中'}).click()
    ])
    const submitted = response.request().postDataJSON()
    assert.equal(submitted.dimension,mode)
    assert.equal(submitted.create_company,isProject)
    assert.deepEqual([...submitted.asset_types].sort(),['app','service','subdomain'])
    assert.deepEqual(submitted.targets,selections.map(r=>isProject?r.id:task(r)))
    // Task targets are full display names. Preserve the same ID-only output as project syncs.
    const selected = submitted.targets.map(value=>isProject?value:value.match(/\[cscan:([0-9a-f]{24})\]$/)[1])
    assert.ok(response.ok(),'ARTEX sync HTTP ' + response.status())
    const result = await response.json()
    assert.deepEqual(result.errors ?? [], [])
    assert.deepEqual(result.warnings ?? [], [])
    for (const kind of ['app','subdomain','ip']) assert.equal(result.synced[kind], selections.length, kind)
    assert.equal(result.synced.service, selections.length * 2)
    assert.deepEqual((result.companies ?? []).sort(), isProject ? selections.map(project).sort() : [])
    await expect(dest.getByText('App: ' + selections.length, {exact:true})).toBeVisible()
    const ipBadge = dest.getByText(/^\s*IP:\s*\d+\s*$/)
    await expect(ipBadge).toBeVisible()
    const match = (await ipBadge.innerText()).trim().match(/^IP:\s*(\d+)$/)
    assert.ok(match,'expected a numeric IP count in the sync result')
    const visibleIPCount = Number(match[1])
    assert.equal(visibleIPCount,result.synced.ip,'displayed IP count vs. sync response')
    const current = await readSource()
    assert.deepEqual(current.map(row=>row.data),sourceData,'cscan inventory changed after ' + mode + ' sync')
    const records = await readDestination(selections)
    const roundOwnership = selections.map(r=>{
      const sourceRow = current.find(row=>row.ownership.ipCompanyId===r.id)
      const {ip,app,received} = records.get(r.id)
      assert.deepEqual(received,sourceRow.data,'ARTEX vs. cscan in ' + mode + ' sync')
      return {
        id:r.id, taskId:r.taskId, cscan:sourceRow.ownership,
        artex:{
          ip:ip.ip, ipAssetId:ip.id, ipCompanyId:ip.company_id ?? null,
          app:app.app_name, appAssetId:app.id, appCompanyId:app.company_id ?? null
        }
      }
    })
    syncRuns.push({mode:submitted.dimension,selected,synced:result.synced,visibleIPCount,ownership:roundOwnership})
    console.log('PASS ARTEX ' + mode + ' sync displayed IP: ' + visibleIPCount)
    return records
  }
  async function readDestination(selected) {
    const result = {}
    for (const type of ['root_domain','subdomain','service','ip','app']) {
      result[type] = await assets(type)
      assert.equal(result[type].length,selected.length*(type==='service'?2:1),type)
    }
    const seen = new Set()
    return new Map(selected.map(r => {
      // The type and original form value identify each asset across backfill and replays.
      const entries = new Map()
      function locate(type, value, matches) {
        const key = type + ':' + value
        const candidates = result[type].filter(matches)
        assert.equal(candidates.length,1,'expected exactly one ' + key)
        const asset = candidates[0]
        assert.ok(asset.id,'missing asset ID for ' + key)
        const identity = type + ':' + asset.id
        assert.ok(!seen.has(identity),'asset ID reused for ' + key)
        seen.add(identity)
        entries.set(key,asset)
        return asset
      }
      locate('root_domain',r.rootDomain,a=>a.domain===r.rootDomain)
      locate('subdomain',r.domain,a=>a.domain===r.domain)
      const literal = locate('service',r.ip+':'+r.port,a=>a.ip===r.ip && a.port===r.port)
      const site = locate('service',r.domain+':443',a=>a.domain===r.domain && a.port===443)
      const ip = locate('ip',r.ip,a=>a.ip===r.ip)
      const app = locate('app',r.app,a=>a.app_name===r.app)
      if (site.ip) assert.equal(site.ip,r.ip,'IP on the domain service')
      assert.equal(site.url,'https://'+r.domain)
      assert.deepEqual(ip.bound_domains,[r.domain])
      assert.deepEqual(ip.open_ports.map(p=>p.port),[r.port])
      assert.equal(app.app_icp,'CSCAN-ICP-'+r.id)
      const received = {
        ip:literal.ip, domain:site.domain, boundIP:ip.ip, port:literal.port,
        protocol:literal.service_name.toLowerCase(),domainPort:site.port,
        domainProtocol:site.service_name.toLowerCase(),app:app.app_name
      }
      assert.deepEqual(received,expectedData(r),'ARTEX read-back vs. browser input')
      return [r.id,{entries,ip,app,received}]
    }))
  }
  async function ownership(records) {
    const companies = await readBack('companies')
    assert.equal(companies.length,samples.length)
    records ??= await readDestination(samples)
    const links = []
    const rows = samples.map((r,index) => {
      const co = companies.find(c=>c.name===project(r))
      const {entries,ip,app,received} = records.get(r.id)
      assert.ok(co?.id)
      assert.equal(co.asset_count,entries.size)
      assert.deepEqual(co.scope.map(x=>[x.kind,x.raw]).sort(),[
        ['domain',r.rootDomain],['icp','CSCAN-ICP-'+r.id],['ip',r.ip]
      ],'complete company scope for ' + project(r))
      for (const [key,asset] of entries) {
        assert.equal(asset.company_id,co.id,'company for ' + key)
        links.push([key,asset.id,asset.company_id])
      }
      assert.deepEqual(received,sourceData[index],'ARTEX vs. cscan')
      return { ...r,companyId:co.id,rows:co.asset_count,ipAssetId:ip.id,ipCompanyId:ip.company_id,
        appAssetId:app.id,appCompanyId:app.company_id,cscan:sourceData[index],artex:received }
    })
    assert.notEqual(rows[0].companyId,rows[1].companyId)
    assert.equal(links.length,rows.reduce((sum,r)=>sum+r.rows,0))
    return {rows,links}
  }
  // Import one of two identically named tasks before a company exists.
  const initialRecords = await replay('task',[samples[1]])
  // The stock API serializes its empty company slice as JSON null.
  assert.deepEqual((await readBack('companies')) ?? [], [])
  const single = initialRecords.get(samples[1].id)
  const initial = {ip:single.ip.id,app:single.app.id}
  assert.equal(single.entries.size,6)
  for (const [key,asset] of single.entries) assert.equal(asset.company_id ?? null,null,key)
  console.log('PASS only the selected task was imported; no company or ownership existed yet')
  const assignedRecords = await replay('project',samples)
  const first = await ownership(assignedRecords)
  const assigned = new Map(first.links.map(([key,id])=>[key,id]))
  for (const [key,asset] of single.entries) assert.equal(assigned.get(key),asset.id,'backfill ID for ' + key)
  await dest.screenshot({path:'output/mcp-ownership.png',fullPage:true})
  const taskReplay = await replay('task',[...samples].reverse())
  assert.deepEqual(await ownership(taskReplay),first)
  await dest.screenshot({path:'output/mcp-task-sync.png',fullPage:true})
  const projectReplay = await replay('project',[...samples].reverse())
  assert.deepEqual(await ownership(projectReplay),first)
  console.log('PASS task-first import, company backfill and two replays preserved all ' + first.links.length + ' record IDs and company IDs')
  console.log('PASS exact cross-system IP, domain, application, binding, service port and protocol equality')
  const receiverCalls = {}
  for (const action of syncTools) {
    const events = await admin('audit/list', { tokenId: syncGrant.id, action, page: 1, pageSize: 100 })
    assert.equal(events.code, 0)
    assert.ok(events.list.length > 0 && events.list.length === events.total, action)
    assert.ok(events.list.every(row => row.outcome === 'success' && row.tokenId === syncGrant.id &&
      row.ip === artexIP && row.action === action), action)
    receiverCalls[action] = events.total
  }
  console.log('PASS original ARTEX invoked all four tools under its separate sync credential')
  // Check live organization authorization using this same UI-created key.
  await page.goto(web + '/organization')
  const statusRow = page.getByRole('row').filter({hasText:samples[0].id})
  async function toggleOrganization() {
    const [response] = await Promise.all([
      page.waitForResponse(r=>r.url().endsWith('/organization/updateStatus') && r.ok()),
      statusRow.locator('.el-switch').click()
    ])
    assert.equal((await response.json()).code,0)
  }
  await toggleOrganization()
  assert.equal((await rpc('get_project',{id:samples[0].id})).isError,true)
  assert.equal((await rpc('get_project',{id:samples[1].id})).structuredContent.assetExport,true)
  await toggleOrganization()
  assert.equal((await rpc('get_project',{id:samples[0].id})).structuredContent.assetExport,true)
  await page.goto(web + '/profile?tab=token&kind=mcp')
  console.log('PASS disabling one organization blocked only its data and restoring it re-enabled the same record')
  await expect(syncGrant.tokenRow).toContainText(artexIP)
  await syncGrant.tokenRow.locator('summary').click()
  for (const tool of syncTools) await expect(syncGrant.tokenRow).toContainText(tool)
  await page.screenshot({ path: 'output/mcp-tokens.png', animations: 'disabled' })
  async function disableGrant(row) {
    await row.getByRole('button', { name: '停用凭据', exact: true }).click()
    await page.getByRole('dialog', { name: '停用凭据' }).getByRole('button', { name: '停用凭据', exact: true }).click()
    await expect(row).toContainText('已停用')
  }
  await disableGrant(syncGrant.tokenRow)
  await dest.reload()
  await expect(dest.getByText('不可达',{exact:true})).toBeVisible()
  assert.equal(requestMCP('tools/list', {}).tools.length, 9)
  await disableGrant(tokenRow)
  requestMCP('tools/list', {}, 401)
  console.log('PASS cscan revocation blocked the next request')
  let expiresAt
  if (process.env.LAB_RETAIN==='1') {
    const auth = await page.request.post(web+'/api/v1/login',{data:{username:'mcpadmin',password}})
    const login = await auth.json()
    assert.equal(login.code,0)
    expiresAt = Math.floor(Date.now()/1000)+86400
    const requestToken = async (operation, data) => {
      const result = await page.request.post(web + '/api/v1/user/token/' + operation, {
        headers: { Authorization: 'Bearer ' + login.token }, data
      })
      assert.ok(result.ok())
      return result.json()
    }
    const input = { kind: 'mcp', name: 'Local UI review', orgIds: samples.map(r => r.id), expiresAt, expiresType: 'custom',
      mcpTools: syncTools }
    const preview = await requestToken('preview', input)
    assert.equal(preview.code, 0)
    const review = await requestToken('issue', { ...input, reviewedRevision: preview.revision })
    assert.equal(review.code,0)
    assert.equal(review.expiresAt,expiresAt)
    await saveKey(review.token)
    assert.deepEqual(await ownership(),first)
    // Only the stock receiver used this new credential. Verify the peer seen by
    // the server independently of the earlier curl requests.
    const grants = await requestToken('list', { kind: 'mcp', page: 1, pageSize: 10, keyword: input.name })
    assert.equal(grants.code,0)
    const peer = grants.list.find(item=>item.id===review.id)
    assert.equal(peer?.lastUsedIp,artexIP,'cscan must see the ARTEX container as the MCP peer')
    transport.receiverIP = peer.lastUsedIp
    console.log('PASS cscan confirmed the original ARTEX client address on its own read-only grant')
    console.log('PASS retained review session connected until '+new Date(expiresAt*1000).toISOString())
  }
  await captureEvidence(dest,artex,first.rows)
  console.log('PASS original IPs and names visible in ARTEX company, IP and application tables')
  console.log('PASS ' + transport.requests + ' direct MCP checks from ARTEX ' + transport.clientIP +
    ' to cscan ' + transport.serverIP + ' via ' + source)
  writeFileSync('output/ui-ownership.json', JSON.stringify({
    checkedUtc:new Date().toISOString(), web, artex, source, transport, input:'browser', paths:['/organization','/task/create','/asset-management/space-search'], initial,
    tools, discovery, insights, receiverCalls, syncRuns, ownership:first.rows, repeatedSyncStable:true, counts:await readBack('assets/counts'), expiresAt
  },null,2)+'\n')
} finally {
  await browser.close()
}
