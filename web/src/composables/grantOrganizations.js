import request from '@/api/request'
import { managementPage, validID } from '@/views/settings/mcp/managementRead'

// Read a consistent directory before enabling selection. A changed total or
// repeated row means pagination shifted while the form was open.
export async function loadGrantOrganizations(current) {
  const rows = new Map()
  let total
  for (let page = 1; ; page++) {
    const response = await request.post('/organization/list', { page, pageSize: 100 }, { silentError: true })
    if (!current()) return []
    const data = managementPage(response, page, 100)
    if (page === 1) total = data.total
    if (total !== data.total) throw new Error('Organization count changed')
    for (const { id, name, status } of data.list) {
      if (rows.has(id) || !validID(name)) throw new Error('Invalid organization directory')
      rows.set(id, { id, name, status })
    }
    if (rows.size === total) return [...rows.values()].filter(row => row.status === 'enable')
  }
}
