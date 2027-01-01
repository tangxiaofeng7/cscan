import { managementData, managementPage, nonnegative, validID } from '../settings/mcp/managementRead'
import { hasJobTools, hasPlatformTools } from '../settings/mcp/catalog'

function validScope(grant) {
  const platform = grant.platformSummary === undefined ? false : grant.platformSummary
  return platform === hasPlatformTools(grant.mcpTools ?? []) &&
    (!grant.legacy || (!platform && !hasJobTools(grant.mcpTools)))
}

function sameSet(values, expected) {
  return Array.isArray(values) && values.length === expected.length &&
    new Set(values).size === expected.length && values.every(item => expected.includes(item))
}

export function reviewMCPGrant(response, payload) {
  const data = managementData(response)
  const { organizations, mcpTools, revision } = data
  if (!nonnegative(revision) || !sameSet(mcpTools, payload.mcpTools) ||
      !validScope(data) || !validScope(payload) ||
      !Array.isArray(organizations) || !sameSet(organizations.map(row => row.id), payload.orgIds) ||
      organizations.some(row => !validID(row.name) || row.status !== 'enable')) {
    throw new Error('MCP review mismatch')
  }
  return { organizations, payload: { ...payload, reviewedRevision: revision } }
}

export function mcpReceipt(response, payload) {
  const data = managementData(response)
  if (data.kind !== 'mcp' || !validID(data.id) || data.name !== payload.name ||
      !/^cscan_mcp_[A-Za-z0-9_-]{43}$/.test(data.token) || data.prefix !== data.token.slice(0, 12) ||
      !sameSet(data.orgIds, payload.orgIds) || !sameSet(data.mcpTools, payload.mcpTools) ||
      !validScope(data) || !validScope(payload) ||
      (data.expiresAt ?? 0) !== payload.expiresAt) throw new Error('Invalid MCP receipt')
  return data.token
}

export function mcpGrants(response, params, userId) {
  const { list, total } = managementPage(response, params.page, params.pageSize)
  const { used, limit } = managementData(response)
  if (!nonnegative(used) || !nonnegative(limit) || !limit || list.some(row =>
    !validID(row.name) || !nonnegative(row.revision) || !validID(row.userId) || typeof row.canEdit !== 'boolean' ||
    (row.userId !== userId && (!params.allOwners || row.canEdit)) ||
    !['enable', 'disable', 'revoked', 'expired'].includes(row.status) || !nonnegative(row.expiresAt) ||
    !Array.isArray(row.mcpOrgIds) || !row.mcpOrgIds.every(validID) || !Array.isArray(row.organizations) ||
    !sameSet(row.organizations.map(org => org.id), row.mcpOrgIds) ||
    (row.unverified != null && typeof row.unverified !== 'boolean') ||
    (!((row.legacy || row.unverified) && row.mcpTools == null) && (!Array.isArray(row.mcpTools) || !row.mcpTools.every(validID))) ||
    !validScope(row))) {
    throw new Error('Invalid MCP credentials')
  }
  return { list, total, used, limit }
}
