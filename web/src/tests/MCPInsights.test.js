import { describe, expect, test } from 'vitest'
import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import Picker from '@/views/settings/mcp/MCPToolPicker.vue'
import messages from '@/views/settings/mcp/messages'
import { filterGroups, hasJobTools, hasReconTools, jobTools, personalTools, platformTools, reconTools } from '@/views/settings/mcp/catalog'
import { providerData } from '@/views/settings/mcp/provider'
import { reviewMCPGrant, mcpReceipt, mcpGrants } from '@/views/profile/mcpGrant'
import { grant, policy, receipt, orgs, page } from './mcpFixtures'

const certs = ['list_certificate_validity', 'get_certificate_validity', 'get_certificate_alerts']
const surface = ['list_surface_services', 'list_surface_directories', 'list_surface_js',
  'list_surface_sensitive_info', 'list_surface_vulnerabilities']
const groups = [...policy.toolGroups, { id: 'surface', tools: surface }, { id: 'certificates', tools: certs },
  { id: 'platform', platform: true, tools: platformTools }, { id: 'jobs', personal: true, tools: jobTools },
  { id: 'recon', personal: true, tools: reconTools }]
const tools = groups.flatMap(group => group.tools)
const expanded = { ...policy, toolGroups: groups, tools, grantableTools: tools, config: { ...policy.config, allowedTools: tools } }

describe('MCP 目录和授权边界', () => {
  test('与服务端的 56 项工具、英文和中文翻译及三类范围一致', () => {
    const source = readFileSync(resolve(process.cwd(), '../internal/model/mcp_control.go'), 'utf8')
    const catalog = source.split('func MCPToolGroups()')[1].split('func MCPJobTools()')[0]
    const names = [...catalog.matchAll(/"((?:get|list|compare|count|search|preview)_[a-z_]+)"/g)].map(([, name]) => name)
    expect(names).toHaveLength(56)
    expect(new Set(names).size).toBe(names.length)
    expect(names.filter(name => name.startsWith('list_surface_'))).toEqual(surface)
    expect(names.slice(-15, -5)).toEqual(platformTools)
    expect(names.slice(-5, -2)).toEqual(jobTools)
    expect(names.slice(-2)).toEqual(reconTools)
    expect(names.slice(-5)).toEqual(personalTools)
    expect(names.some(name => name.endsWith('_usage'))).toBe(false)
    expect(names).not.toContain('get_fingerprint_batch_receipt')
    expect(names).not.toContain('get_validation_receipt')
    const groupNames = [...catalog.matchAll(/ID: "([a-z]+)"/g)].map(([, id]) => id)
    expect(groupNames).toHaveLength(14)
    for (const locale of ['zh-CN', 'en-US']) {
      for (const name of [...names, ...groupNames, ...[...groupNames, ...personalTools, ...surface].map(id => id + 'Hint'),
        'surfaceGuide', 'surfaceNotice', 'jobsNotice', 'jobsGuide', 'jobsReview', 'reconNotice', 'reconGuide', 'reconReview', 'ownerScope']) {
        expect(messages[locale][name], name).toBeTruthy()
      }
    }
  })

  test('攻击面按组织授权，普通网络可单独选择敏感信息，不扩大原资产明细权限', () => {
    const { available, grantableTools } = providerData({ ...expanded, detailTransport: false })
    expect(grantableTools).toEqual(expect.arrayContaining(surface))
    expect(available).not.toContain('list_assets')
    expect(available).not.toContain('get_asset_detail')
    const payload = { kind: 'mcp', orgIds: grant.mcpOrgIds, mcpTools: ['list_surface_sensitive_info'], name: 'Review', expiresAt: 0 }
    const preview = { ...payload, code: 0, revision: 8, organizations: orgs }
    expect(reviewMCPGrant(preview, payload).payload).toEqual({ ...payload, reviewedRevision: 8 })
    expect(mcpReceipt(receipt(payload), payload)).toBe(receipt(payload).token)
    expect(() => reviewMCPGrant({ ...preview, mcpTools: surface }, payload)).toThrow()
  })

  test('平台标记、目录归属和管理员身份不一致时拒绝签发页面数据', () => {
    expect(providerData(expanded).grantableTools).toEqual(tools)
    for (const platform of [false, null, undefined, 'true']) {
      expect(() => providerData({ ...expanded, toolGroups: groups.map(g => g.platform ? { ...g, platform } : g) })).toThrow()
    }
    expect(() => providerData({ ...expanded, canConfigure: false })).toThrow()
    expect(providerData({ ...expanded, canConfigure: false, grantableTools: certs }).grantableTools).toEqual(certs)
    const mixed = groups.map(group => group.id === 'platform' ? { ...group, tools: certs } :
      group.id === 'certificates' ? { ...group, tools: platformTools } : group)
    expect(() => providerData({ ...expanded, toolGroups: mixed })).toThrow()
  })

  test('本人作业独立授权，拒绝错配、平台标志和旧凭据', () => {
    expect(hasJobTools(platformTools)).toBe(false)
    expect(hasJobTools(jobTools)).toBe(true)
    expect(hasJobTools(reconTools)).toBe(false)
    expect(hasReconTools(reconTools)).toBe(true)
    expect(hasReconTools(jobTools)).toBe(false)
    expect(providerData(expanded).grantableTools).toEqual(tools)
    // A recon tool may not be placed in the jobs group or marked as an organization tool.
    for (const swapped of [
      groups.map(group => group.id === 'jobs' ? { ...group, tools: reconTools } : group),
      groups.map(group => group.id === 'recon' ? { ...group, personal: false } : group),
      groups.map(group => group.id === 'certificates' ? { ...group, tools: reconTools } : group)
    ]) expect(() => providerData({ ...expanded, toolGroups: swapped })).toThrow()
    for (const personal of [false, null, undefined, 'true']) {
      expect(() => providerData({ ...expanded, toolGroups: groups.map(g => g.personal ? { ...g, personal } : g) })).toThrow()
    }
    const moved = groups.map(group => group.id === 'certificates' ? { ...group, tools: jobTools } :
      group.id === 'jobs' ? { ...group, tools: certs } : group)
    expect(() => providerData({ ...expanded, toolGroups: moved })).toThrow()
    expect(providerData({ ...expanded, canConfigure: false, grantableTools: jobTools }).grantableTools).toEqual(jobTools)
    expect(providerData({ ...expanded, config: policy.config, grantableTools: policy.tools }).grantableTools).toEqual(policy.tools)
    const payload = { kind: 'mcp', orgIds: grant.mcpOrgIds, mcpTools: [jobTools[0]], name: 'Jobs', expiresAt: 0 }
    const data = { ...payload, code: 0, revision: 3, organizations: orgs }
    expect(reviewMCPGrant(data, payload).payload.reviewedRevision).toBe(3)
    expect(mcpReceipt(receipt(payload), payload)).toBe(receipt(payload).token)
    expect(() => reviewMCPGrant({ ...data, platformSummary: true }, { ...payload, platformSummary: true })).toThrow()
    expect(() => mcpGrants(page([{ ...grant, legacy: true, mcpTools: jobTools }]), { page: 1, pageSize: 10 }, 'a')).toThrow()
  })

  test('组织和平台标记在预览、回执和凭据列表中不可错配', () => {
    const payload = { kind: 'mcp', orgIds: grant.mcpOrgIds, mcpTools: [platformTools[0]], platformSummary: true,
      name: 'ARTEX', expiresAt: 0 }
    const preview = { ...payload, code: 0, revision: 8, organizations: orgs }
    expect(reviewMCPGrant(preview, payload).payload.reviewedRevision).toBe(8)
    expect(mcpReceipt(receipt(payload), payload)).toBe(receipt(payload).token)
    const entry = { ...grant, platformSummary: true, mcpTools: payload.mcpTools }
    const params = { page: 1, pageSize: 10 }
    expect(mcpGrants(page([entry]), params, 'a').list).toEqual([entry])
    for (const platformSummary of [undefined, false, 'true', 1]) {
      expect(() => reviewMCPGrant({ ...preview, platformSummary }, payload)).toThrow()
      expect(() => mcpReceipt({ ...receipt(payload), platformSummary }, payload)).toThrow()
      expect(() => mcpGrants(page([{ ...entry, platformSummary }]), params, 'a')).toThrow()
    }
    expect(() => mcpGrants(page([{ ...entry, legacy: true }]), params, 'a')).toThrow()
    expect(() => mcpGrants(page([{ ...grant, platformSummary: true }]), params, 'a')).toThrow()
  })

  test('按名称、业务分组和工具名查询，切换过滤不修改原选择', async () => {
    const i18n = createI18n({ legacy: false, locale: 'zh-CN' })
    const wrapper = mount(Picker, { props: { groups, modelValue: ['list_projects'], allowed: tools },
      global: { plugins: [ElementPlus, i18n] } })
    try {
      const input = wrapper.get('.picker-search input')
      await input.setValue('攻击面管理')
      expect(wrapper.findAll('code').map(item => item.text())).toEqual(surface)
      expect(wrapper.text()).toContain('已授权组织的业务原值')
      await input.setValue('敏感信息')
      expect(wrapper.findAll('code').map(item => item.text())).toEqual(['list_surface_sensitive_info'])
      await input.setValue('证书有效期')
      expect(wrapper.findAll('code')).toHaveLength(3)
      expect(wrapper.get('.group-heading .el-checkbox').text()).toContain('证书有效期')
      await input.setValue('GET_CERTIFICATE_AlertS')
      expect(wrapper.findAll('code').map(item => item.text())).toEqual(['get_certificate_alerts'])
      await input.setValue('本人作业')
      expect(wrapper.findAll('code').map(item => item.text())).toEqual(jobTools)
      expect(wrapper.text()).toContain('仅限凭据签发人')
      expect(wrapper.text()).toContain('24 小时')
      expect(wrapper.get('.group-heading .el-checkbox').text()).toContain('本人作业')
      await input.setValue('batchId')
      expect(wrapper.findAll('code').map(item => item.text())).toEqual(['get_validation_result'])
      await input.setValue('taskId')
      expect(wrapper.findAll('code').map(item => item.text())).toEqual(jobTools)
      await input.setValue('本人检索与规划')
      expect(wrapper.findAll('code').map(item => item.text())).toEqual(reconTools)
      expect(wrapper.text()).toContain('第三方账号及其额度')
      expect(wrapper.get('.group-heading .el-checkbox').text()).toContain('本人检索与规划')
      await input.setValue('pageSize')
      expect(wrapper.findAll('code').map(item => item.text())).toEqual(['search_external_assets'])
      await input.setValue('nothing')
      expect(wrapper.text()).toContain('没有匹配的工具')
      expect(wrapper.get('.select-all input').element.disabled).toBe(true)
      await input.setValue('')
      expect(wrapper.emitted('update:modelValue')).toBeUndefined()
      expect(wrapper.findAll('.tool-group')).toHaveLength(groups.length)
      expect(filterGroups(groups, ' EXPIRATION ', key => messages['en-US'][key] ?? key)).toEqual([])
      expect(filterGroups(groups, '  SeLf-SIGNING ', key => messages['en-US'][key] ?? key)[0].tools).toEqual(['get_certificate_validity'])
    } finally {
      wrapper.unmount()
    }
  })

  test('全选和分组勾选支持半选，工具按授权顺序返回且不包含无权项', async () => {
    const allowed = tools.filter(name => name !== platformTools[0]).reverse()
    const wrapper = mount(Picker, { props: { groups, modelValue: ['list_projects'], allowed,
      'onUpdate:modelValue': modelValue => wrapper.setProps({ modelValue }) },
      global: { plugins: [ElementPlus, createI18n({ legacy: false, locale: 'en-US' })] } })
    try {
      const all = wrapper.get('.select-all input')
      expect(wrapper.get('.select-all').text()).toBe('Select all tools')
      expect(wrapper.find('.select-all .is-indeterminate').exists()).toBe(true)
      expect(wrapper.findAll('.group-heading .is-indeterminate')).toHaveLength(1)
      await all.setValue(true)
      expect(wrapper.props('modelValue')).toEqual(allowed)
      expect(wrapper.findAll('.tool-picker input:checked')).toHaveLength(allowed.length)
      await all.setValue(false)
      expect(wrapper.props('modelValue')).toEqual([])
      for (const [index, group] of groups.entries()) {
        const checkbox = wrapper.findAll('.group-heading input')[index]
        await checkbox.setValue(true)
        expect(wrapper.props('modelValue')).toEqual(allowed.filter(tool => group.tools.includes(tool)))
        await checkbox.setValue(false)
        expect(wrapper.props('modelValue')).toEqual([])
      }
      await wrapper.setProps({ disabled: true, modelValue: allowed })
      expect(wrapper.findAll('input[type="checkbox"]').every(input => input.element.disabled)).toBe(true)
      expect(wrapper.get('.picker-actions button').element.disabled).toBe(true)
      expect(wrapper.props('modelValue')).toEqual(allowed)
    } finally {
      wrapper.unmount()
    }
  })

  test('筛选后只全选或清空匹配项，隐藏的资产列表不自动勾选，取消列表时联动取消详情', async () => {
    const initial = ['list_projects', certs[2]]
    const wrapper = mount(Picker, { props: { groups, modelValue: initial, allowed: tools,
      'onUpdate:modelValue': modelValue => wrapper.setProps({ modelValue }) },
      global: { plugins: [ElementPlus, createI18n({ legacy: false, locale: 'zh-CN' })] } })
    try {
      const search = wrapper.get('.picker-search input')
      const all = wrapper.get('.select-all input')
      await search.setValue('certificate_validity')
      expect(wrapper.get('.select-all').text()).toBe('全选匹配项')
      await wrapper.get('.group-heading input').setValue(true)
      expect(wrapper.props('modelValue')).toEqual(['list_projects', ...certs])
      await wrapper.get('.picker-actions button').trigger('click')
      expect(wrapper.props('modelValue')).toEqual(initial)
      await search.setValue('get_asset_detail')
      expect(all.element.disabled).toBe(true)
      await search.setValue('资产明细')
      await all.setValue(true)
      expect(wrapper.props('modelValue')).toEqual(['list_projects', 'list_assets', 'get_asset_detail', certs[2]])
      await search.setValue('list_assets')
      await all.setValue(false)
      expect(wrapper.props('modelValue')).toEqual(initial)
      await search.setValue('')
      await wrapper.get('.picker-actions button').trigger('click')
      expect(wrapper.props('modelValue')).toEqual([])
    } finally {
      wrapper.unmount()
    }
  })
})
