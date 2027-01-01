export const tools = ['list_projects', 'list_projects_data', 'get_project', 'list_tasks', 'get_task',
  'get_inventory_summary', 'count_assets', 'list_assets', 'get_asset_detail']
export const policy = {
  code: 0, provider: true, publicEndpoint: 'https://provider.example/api/mcp', detailTransport: true,
  config: { enabled: true, allowedTools: tools, revision: 0 }, tools, canConfigure: true, orgLimit: 100,
  toolGroups: [
    { id: 'projects', tools: tools.slice(0, 3) }, { id: 'tasks', tools: tools.slice(3, 5) },
    { id: 'statistics', tools: tools.slice(5, 7) }, { id: 'inventory', tools: tools.slice(7) }
  ],
  grantableTools: tools
}
export const orgs = ['杭州', '上海'].map((name, index) => ({ name, id: String(index + 1).padStart(24, '0'), status: 'enable' }))
export const grant = {
  id: 'id', name: 'ARTEX', prefix: 'cscan_mcp_XX', status: 'enable', owner: 'Alex', userId: 'a',
  canEdit: true, revision: 0, mcpOrgIds: orgs.map(row => row.id), organizations: orgs, expiresAt: 0,
  mcpTools: ['list_projects', 'list_tasks']
}
export const page = (list = [grant]) => ({ code: 0, used: 1, limit: 10, total: list.length, list })
export const receipt = payload => ({
  ...payload, code: 0, id: 'issued', token: 'cscan_mcp_' + 'X'.repeat(43), prefix: 'cscan_mcp_XX'
})
export const stubs = {
  RouterLink: { template: '<a><slot /></a>' },
  AppDrawer: { props: ['modelValue'], template: '<aside v-if="modelValue"><slot /><slot name="footer" /></aside>' }
}
