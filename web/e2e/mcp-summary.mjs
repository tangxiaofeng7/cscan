// A fresh cscan installation on a bridge with a default route. No receiver or worker.
import assert from 'node:assert/strict'
import { copyFileSync, writeFileSync } from 'node:fs'
import { isIPv4 } from 'node:net'
import { launchBrowser, newLocalPage, loginSource, sourceReader, grantFromPage, createMCPClient } from './mcp-client.mjs'
import { createDraft, enterSamples } from './mcp-entry.mjs'
import { verifyCatalog } from './mcp-catalog.mjs'
import { verifyInsights } from './mcp-insights.mjs'

const { SUMMARY_WEB:web, SUMMARY_CONTAINER:container, SUMMARY_API_IP:serverIP,
  SUMMARY_CLIENT_IP:clientIP, LAB_PASSWORD:password } = process.env
assert.match(container, /^cscan-mcp-[0-9a-f]{12}-summary-web-1$/)
for (const ip of [clientIP, serverIP]) {
  assert.ok(isIPv4(ip) && !ip.startsWith('127.') && ip !== '0.0.0.0')
}
assert.notEqual(clientIP,serverIP)
assert.ok(password)
const transport = {requests:0}
const browser = await launchBrowser()
try {
  const page = await newLocalPage(browser, web)
  const registration = await page.request.post(web + '/api/v1/register', {
    data:{username:'mcpadmin',password}, maxRedirects:0
  })
  assert.equal((await registration.json()).code,0,'initial cscan registration')
  const session = await loginSource(page, web, password)
  const samples = await enterSamples(page, web)
  copyFileSync('output/mcp-entry.png','output/default-entry.png')
  const first = samples[0]
  // Same organization, same form values, no associated assets. Scope must follow the task ID.
  const empty = await createDraft(page, web, {
    ...first,taskName:'空草稿' + first.id.slice(-8),
    targets:'https://' + first.domain + '\nhttps://' + first.ip + ':' + first.port
  }, false)
  const inventory = await sourceReader(page, web, session, samples)()
  const { key, endpoint } = await grantFromPage(page, web, samples, { details: false, title: '报表平台' })
  const source = 'http://' + serverIP + ':8888' + endpoint
  const request = createMCPClient({container,source,clientIP,serverIP,key,transport})
  const call = (name,args) => request('tools/call',{name,arguments:args})
  function checkDenied(name,args) {
    const result = call(name,args)
    assert.equal(result.isError,true,name)
    assert.equal(result.structuredContent,undefined,name)
  }
  const descriptors = request('tools/list',{}).tools
  const schema = descriptors.find(t=>t.name==='get_inventory_summary').inputSchema
  assert.equal(schema.properties.taskId.type,'string')
  assert.deepEqual(schema.required,['id'])
  const tools = verifyCatalog(descriptors, call, samples, empty, false)
  const projects = call('list_projects_data',{}).structuredContent.result.All
  const tasks = call('list_tasks',{}).structuredContent.list
  assert.equal(projects.length,samples.length)
  assert.equal(tasks.length,samples.length+1)
  assert.equal(tasks.find(t=>t.id===empty)?.project,first.id)
  for (const task of tasks) assert.ok(!('target' in task))
  const rows = samples.map((sample,i)=>{
    const {id,taskId,name,taskName} = sample
    const project = projects.find(p=>p.id===id)
    assert.deepEqual(project,{id,name:name+' [cscan:'+id+']',tag:'cscan',AssetCount:2})
    const task = tasks.find(t=>t.id===taskId)
    assert.equal(task?.project,id)
    assert.equal(task.name,taskName+' [cscan:'+taskId+']')
    const organization = call('get_inventory_summary',{id}).structuredContent
    const scoped = call('get_inventory_summary',{id,taskId}).structuredContent
    assert.deepEqual(organization,{id,assets:2,tasks:i===0?2:1,addresses:1,businessApps:1})
    assert.deepEqual(scoped,{id,taskId,assets:2,tasks:1,addresses:1,businessApps:1})
    assert.deepEqual(call('get_project',{id}).structuredContent,{project,assetExport:false})
    checkDenied('get_asset_detail',{asset_type:'asset',id:sample.assetIds[0]})
    for (const filter of [{project:[id]},{task:[task.name]}]) {
      checkDenied('list_assets',{asset_type:'asset',filter,pageIndex:1,pageSize:1})
    }
    return {input:sample,cscan:inventory[i],organization,task:scoped}
  })
  const emptyTask = call('get_inventory_summary',{id:first.id,taskId:empty}).structuredContent
  assert.deepEqual(emptyTask,{id:first.id,taskId:empty,assets:0,tasks:1,addresses:0,businessApps:0})
  checkDenied('get_inventory_summary',{id:first.id,taskId:samples[1].taskId})
  // Use the organization's own ID as a well-formed but nonexistent task ID.
  for (const taskId of [null,'',first.id]) {
    checkDenied('get_inventory_summary',{id:first.id,taskId})
  }
  const insights = await verifyInsights({ page, web, session, samples, baseline: request,
    clientForKey: key => createMCPClient({container,source,clientIP,serverIP,key,transport}) })
  writeFileSync('output/default-summary.json',JSON.stringify({
    checkedUtc:new Date().toISOString(),network:process.env.SUMMARY_NETWORK,transport,tools,input:'browser',
    projects:projects.length,tasks:tasks.length,rows,emptyTask,crossOrganizationDenied:true,insights,
    invalidTasksDenied:['null','empty','nonexistent'],assetExport:false
  },null,2)+'\n')
} finally {
  await browser.close()
}
