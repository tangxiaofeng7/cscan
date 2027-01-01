import { managementData, nonnegative, validID } from './managementRead'
import { hasPlatformTools, personalGroups, personalTools, platformTools } from './catalog'

const names = values => Array.isArray(values) && values.every(validID) && new Set(values).size === values.length

export function publicEndpoint(raw) {
  if (typeof raw !== 'string' || !raw || /[?#\\\s]/.test(raw)) return ''
  try {
    const url = new URL(raw)
    if (url.protocol !== 'https:' || url.username || url.password || url.pathname !== '/api/mcp' ||
      !/^https:\/\/[^/@]+\/api\/mcp$/i.test(raw)) return ''
    return raw
  } catch { return '' }
}

export function selection(values) {
  return values.filter(tool => tool !== 'get_asset_detail' || values.includes('list_assets'))
}

export function providerData(response, local = false) {
  const data = managementData(response)
  const { config, tools, toolGroups, grantableTools } = data
  if (typeof config?.enabled !== 'boolean' || !nonnegative(config.revision) || typeof data.canConfigure !== 'boolean' ||
    typeof data.provider !== 'boolean' || typeof data.detailTransport !== 'boolean' || !names(tools) ||
    !names(config.allowedTools) || config.allowedTools.some(tool => !tools.includes(tool)) ||
    selection(config.allowedTools).length !== config.allowedTools.length || !Array.isArray(toolGroups) ||
    !names(toolGroups.map(group => group?.id)) || toolGroups.some(group => !names(group.tools) ||
      (group.platform !== undefined && typeof group.platform !== 'boolean') ||
      (group.personal !== undefined && typeof group.personal !== 'boolean') ||
      (group.platform === true) !== (group.id === 'platform') ||
      (group.personal === true) !== personalGroups.includes(group.id) ||
      group.tools.some(name => platformTools.includes(name) !== (group.platform === true) ||
        personalTools.includes(name) !== (group.personal === true))) ||
    !names(grantableTools) || grantableTools.some(tool => !config.allowedTools.includes(tool)) ||
    (!data.canConfigure && hasPlatformTools(grantableTools)) ||
    !nonnegative(data.orgLimit) || data.orgLimit < 1) throw new Error('Invalid MCP policy')
  const catalog = toolGroups.flatMap(group => group.tools)
  if (!names(catalog) || catalog.length !== tools.length || catalog.some(tool => !tools.includes(tool))) {
    throw new Error('Invalid MCP catalog')
  }
  const provider = !local && data.provider
  const enabled = provider && config.enabled
  const available = enabled ? selection(config.allowedTools.filter(tool =>
    data.detailTransport || !['get_asset_detail', 'list_assets'].includes(tool))) : []
  return {
    config: { ...config, enabled }, provider, available, tools, toolGroups,
    publicEndpoint: provider ? publicEndpoint(data.publicEndpoint) : '',
    canConfigure: provider && data.canConfigure, detailTransport: provider && data.detailTransport,
    grantableTools: selection(grantableTools.filter(tool => available.includes(tool))),
    orgLimit: Math.min(data.orgLimit, 100)
  }
}

export function toolStatus(state, group) {
  if (!state.provider) return 'previewOnly'
  if (!state.config.enabled) return 'off'
  const count = group.tools.filter(tool => state.available.includes(tool)).length
  if (!count) return group.tools.some(tool => state.config.allowedTools.includes(tool)) ? 'limited' : 'closed'
  return count === group.tools.length ? 'available' : 'partial'
}

export function networkMessage(state) {
  if (!state.provider) return 'preview'
  if (!state.config.enabled) return 'paused'
  if (!state.available.length) return 'toolEmpty'
  if (!state.detailTransport) return 'limitedHint'
  if (!state.available.includes('list_assets')) return 'noAssets'
  if (!state.available.includes('get_project')) return 'noScope'
  return 'internal'
}
