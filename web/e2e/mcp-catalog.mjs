import assert from 'node:assert/strict'

// Shared assertions for both Docker networks. Inputs come from native UI forms.
export function verifyCatalog(descriptors, call, samples, emptyTask, detailsAvailable = true) {
  const tools = descriptors.map(t => t.name).sort()
  assert.deepEqual(tools, [
    'count_assets', 'get_asset_detail', 'get_inventory_summary', 'get_project', 'get_task',
    'list_assets', 'list_projects', 'list_projects_data', 'list_tasks'
  ].filter(name => detailsAvailable || !['list_assets', 'get_asset_detail'].includes(name)))
  for (const tool of descriptors) {
    assert.equal(tool.annotations.readOnlyHint, true, tool.name)
    assert.equal(tool.annotations.openWorldHint, false, tool.name)
  }
  const run = (name, args) => {
    const result = call(name, args)
    assert.ok(!result.isError && result.structuredContent, name + ' should succeed')
    return result.structuredContent
  }
  function denied(name, args) {
    const result = call(name, args)
    assert.equal(result.isError, true, name)
    assert.equal(result.structuredContent, undefined, name)
  }
  const children = samples.map(({ id, name }) => ({ label: name + ' [cscan:' + id + ']', value: id }))
  children.sort((a,b) => a.value.localeCompare(b.value))
  assert.deepEqual(run('list_projects', {}), {list: [{label:'cscan', value:'', children}]})
  const projects = run('list_projects_data', {pageIndex:1, pageSize:1})
  assert.deepEqual(projects.tag, {All:samples.length, cscan:samples.length})
  assert.deepEqual(projects.result.cscan, projects.result.All)
  assert.deepEqual(projects.result.All.map(row => row.id), [children[0].value])
  const last = run('list_projects_data', {search:children[1].value})
  assert.deepEqual(last.result.cscan.map(row => row.id), [children[1].value])
  assert.deepEqual(last.tag, {All:1, cscan:1})
  const tasks = run('list_tasks', {})
  assert.equal(tasks.total, samples.length + Number(Boolean(emptyTask)))
  assert.equal(tasks.list.length, tasks.total)
  assert.deepEqual(run('list_tasks', { pageSize:1, pageIndex:tasks.total+1 }), {list:[],total:tasks.total})
  const query = {search:samples[0].taskName, pageSize:1}
  const page = run('list_tasks', query)
  assert.equal(page.total, samples.filter(r => r.taskName === samples[0].taskName).length)
  assert.equal(page.list.length, 1)
  for (const {id, taskId} of samples) {
    const row = run('get_task', {id:taskId})
    assert.equal(row.project, id)
    assert.deepEqual(row, tasks.list.find(t => t.id === taskId))
    assert.ok('status' in row && !('target' in row) && !('config' in row))
    for (const filter of [{project:[id]}, {task:[row.name]}]) {
      for (const [asset_type,total] of Object.entries({asset:2, app:1, subdomain:1, IPAsset:1, RootDomain:1})) {
        assert.deepEqual(run('count_assets', {asset_type,filter}), {total}, asset_type)
      }
    }
  }
  if (emptyTask) {
    const task = tasks.list.find(t => t.id === emptyTask)
    assert.deepEqual(run('count_assets', {asset_type:'asset',filter:{task:[task.name]}}), {total:0})
  }
  denied('get_task', {id:samples[0].id})
  denied('get_asset_detail', {asset_type:'asset',id:samples[0].taskId})
  denied('get_asset_detail', {asset_type:'vulnerability',id:samples[0].assetIds[0]})
  denied('count_assets', {asset_type:'asset',filter:{task:[samples[0].taskName]}})
  denied('count_assets', {asset_type:'asset',filter:{project:samples.map(r=>r.id)}})
  denied('count_assets', {asset_type:'asset',filter:{}})
  denied('count_assets', {asset_type:'unsupported',filter:{project:[samples[0].id]}})
  console.log('PASS read-only tool catalog, authorized project groups, paginated task metadata and five manual inventory counts')
  return tools
}
