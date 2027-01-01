import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createPinia, setActivePinia } from 'pinia'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import { fetchModels, testConnection } from '@/utils/aiClient'
import { useUserStore } from '@/stores/user'
import { useBrandingStore } from '@/stores/branding'
import BrandingConfig from '@/views/settings/BrandingConfig.vue'
import SubfinderConfig from '@/views/settings/SubfinderConfig.vue'
import HighRiskFilter from '@/views/HighRiskFilter.vue'
import AIConfig from '@/views/AIConfig.vue'
import Blacklist from '@/views/Blacklist.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/utils/aiClient', async importOriginal => ({
  ...await importOriginal(), fetchModels: vi.fn(), testConnection: vi.fn()
}))

const getBrand = '/branding/config/get'
const saveBrand = '/branding/config/save'
const getFilter = '/notify/highrisk/config/get'
const saveFilter = '/notify/highrisk/config/save'
const initial = { title: 'Example', logoData: 'data:image/png;base64,AA==' }
const updated = { title: 'Changed', logoData: 'data:image/png;base64,AQ==' }
const aiId = '1234567890abcdef12345678'
const aiVersion = '111111111111111111111111'
const aiNext = '222222222222222222222222'
const aiSettings = (patch = {}) => ({ data: {
  id: aiId, revision: 'initial', status: 'enable',
  protocol: 'openai', baseUrl: 'https://local.invalid', apiKey: '', hasApiKey: false, model: 'current', ...patch
} })
const aiReceipt = (revision = aiVersion) => ({ msg: 'success', revision })
let page, pinia, replies
const calls = path => request.post.mock.calls.filter(([url]) => url === path).map(([, data]) => data)

function allowBranding() {
  const user = useUserStore()
  user.token = 'branding-fixture'
  localStorage.setItem('token', user.token)
  user.setAdminFlag(true)
  user.managedPaths = ['/settings-branding']
  user.menuPaths = ['/settings-branding']
}

function grantAI() {
  const user = useUserStore()
  user.token = 'ai-fixture'
  localStorage.setItem('token', user.token)
  user.setAdminFlag(true)
  user.managedPaths = ['/ai-config']
  user.menuPaths = ['/ai-config']
  return user
}

function openAI(locale) {
  grantAI()
  return open(AIConfig, locale)
}

async function open(component, locale = 'zh-CN') {
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(component, { global: { plugins: [pinia, ElementPlus, i18n] } })
  await flushPromises()
  return page.vm
}

beforeEach(() => {
  vi.clearAllMocks()
  pinia = createPinia()
  setActivePinia(pinia)
  useUserStore().role = 'admin'
  useUserStore().setAdminFlag(true)
  for (const method of ['success', 'error', 'banner']) vi.spyOn(feedback, method).mockImplementation(() => {})
  replies = {
    [getBrand]: { config: initial },
    [saveBrand]: config => ({ config }),
    [getFilter]: { data: { code: 0, config: {
      enabled: false, newAssetNotify: false, highRiskFingerprints: [], highRiskPorts: [], highRiskPocSeverities: []
    } } },
    '/asset/fingerprints/list': { list: [] },
    '/asset/ports/stats': { list: [] },
    '/fingerprint/list': { list: [] },
    '/ai/config/get': aiSettings()
  }
  request.post.mockImplementation(async (path, data) => {
    const reply = replies[path]
    if (!reply) throw new Error('Unexpected fixture request ' + path)
    return { code: 0, ...await (typeof reply === 'function' ? reply(data) : reply) }
  })
})

afterEach(() => {
  page?.unmount()
  localStorage.removeItem('token')
  page = null
  vi.unstubAllGlobals()
  document.title = ''
  document.body.innerHTML = ''
})

test('普通用户只读高危过滤配置，不请求可选的资产端口和指纹数据，直接调用保存也不写入', async () => {
  const user = useUserStore()
  user.role = 'user'
  user.setAdminFlag(false)
  expect(user.isAdmin).toBe(false)
  replies[getFilter].data.config.enabled = true
  const vm = await open(HighRiskFilter)
  expect(vm.ready).toBe(true)
  expect(vm.filterConfig.enabled).toBe(true)
  expect(page.text()).toContain(zh.common.adminReadOnly)
  expect(page.text()).not.toContain(zh.highRiskFilter.saveConfig)
  expect(page.get('.el-switch input').element.disabled).toBe(true)
  expect(request.post.mock.calls.map(([path]) => path)).toEqual([getFilter])
  vm.filterConfig.newAssetNotify = true
  await vm.saveConfig()
  expect(request.post).toHaveBeenCalledOnce()
  expect(calls(saveFilter)).toHaveLength(0)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('普通用户能查看黑名单，规则、开关和保存均不可操作', async () => {
  useUserStore().role = 'user'
  useUserStore().setAdminFlag(false)
  replies['/blacklist/config/get'] = { data: { rules: 'fixture', status: 'disable' } }
  const vm = await open(Blacklist)
  expect(vm.ready).toBe(true)
  expect(page.text()).toContain(zh.common.adminReadOnly)
  expect(page.text()).not.toContain(zh.blacklist.saveRules)
  expect(page.get('textarea').element.value).toBe('fixture')
  expect(page.get('textarea').element.disabled).toBe(true)
  expect(page.get('.el-switch input').attributes('aria-label')).toBe(zh.blacklist.globalBlacklist)
  expect(page.get('.el-switch input').element.disabled).toBe(true)
  vm.blacklistRules = 'changed'
  await vm.saveBlacklist()
  expect(request.post.mock.calls.map(([path]) => path)).toEqual(['/blacklist/config/get'])
  expect(feedback.success).not.toHaveBeenCalled()
})

test('普通用户只读数据源目录和脱敏状态，传入实际表格行也不能保存', async () => {
  useUserStore().token = 'provider-fixture'
  localStorage.setItem('token', useUserStore().token)
  useUserStore().managedPaths = ['/settings-subfinder']
  useUserStore().menuPaths = ['/settings-subfinder']
  useUserStore().role = 'user'
  useUserStore().setAdminFlag(false)
  replies['/subfinder/provider/info'] = { list: [{ provider: 'fixture', name: '合成记录' }] }
  replies['/subfinder/provider/list'] = { list: [{ provider: 'fixture', keys: ['****'], status: 'enable', revision: 'original' }] }
  const vm = await open(SubfinderConfig)
  expect(vm.ready).toBe(true)
  expect(page.text()).toContain(zh.common.adminReadOnly)
  expect(page.get('input[type="password"]').element.disabled).toBe(true)
  expect(page.get('.el-switch input').element.disabled).toBe(true)
  const row = vm.subfinderProviders[0]
  expect(row).toMatchObject({ configured: true, keyInput: '', maskedKey: '****' })
  row.enabled = false
  await vm.saveSubfinderProvider(row)
  expect(request.post.mock.calls.map(([path]) => path)).toEqual(['/subfinder/provider/info', '/subfinder/provider/list'])
  expect(feedback.success).not.toHaveBeenCalled()
})

test('内层失败回执不能替换品牌或触发保存成功提示', async () => {
  allowBranding()
  const store = useBrandingStore()
  await store.load()
  replies[saveBrand] = { data: { code: 500 }, config: updated }
  expect((await store.save(updated)).code).not.toBe(0)
  replies[getBrand] = { data: { code: 500 }, config: updated }
  expect((await store.load()).code).not.toBe(0)
  expect(store.title).toBe(initial.title)
  expect(store.logoData).toBe(initial.logoData)
  expect(calls(saveBrand)).toHaveLength(1)
})

test('黑名单连续保存使用上次确认的版本，冲突保留本地草稿并停止重试', async () => {
  const save = '/blacklist/config/save'
  replies['/blacklist/config/get'] = { data: { rules: '', status: 'enable', revision: 'initial' } }
  replies[save] = { data: { revision: 'new:2' } }
  const vm = await open(Blacklist)
  vm.blacklistRules = 'saved.invalid'
  await vm.saveBlacklist()
  expect(page.get('.actions .inline-feedback').text()).toMatch(/已保存于 \d+:\d+:\d+/)
  replies[save] = { code: 409, msg: 'private' }
  vm.blacklistRules = 'draft.invalid'
  vm.blacklistEnabled = false
  await vm.saveBlacklist()
  await vm.saveBlacklist()
  await flushPromises()
  expect(calls(save)).toEqual([
    { rules: 'saved.invalid', status: 'enable', revision: 'initial' },
    { rules: 'draft.invalid', status: 'disable', revision: 'new:2' }
  ])
  expect(page.get('textarea').element.value).toBe('draft.invalid')
  expect(vm.blacklistEnabled).toBe(false)
  expect(page.get('#blacklist-conflict').text()).toContain('黑名单已变更')
  expect(page.text()).not.toContain('private')
  expect(feedback.success).not.toHaveBeenCalled()
  expect(page.find('.actions .inline-feedback').exists()).toBe(false)
})

test.each([null, '', ' ', false, [], {}])('黑名单显式损坏版本拒绝编辑 %#', async revision => {
  replies['/blacklist/config/get'] = { data: { rules: 'saved.invalid', status: 'enable', revision } }
  const vm = await open(Blacklist)
  expect(vm.failed).toBe(true)
  await vm.saveBlacklist()
  expect(calls('/blacklist/config/save')).toHaveLength(0)
})

test.each([undefined, '', false, 'old:1', 'initial'])('黑名单回执无有效新版本不得报成功 %#', async revision => {
  replies['/blacklist/config/get'] = { data: { rules: '', status: 'enable', revision: 'old:1' } }
  replies['/blacklist/config/save'] = { data: { revision } }
  const vm = await open(Blacklist)
  vm.blacklistRules = 'draft.invalid'
  await vm.saveBlacklist()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(page.get('.inline-feedback[role=alert]').text()).toBe(zh.feedback.notConfirmed)
  expect(vm.blacklistRules).toBe('draft.invalid')
})

test('黑名单保存内层失败回执不触发成功提示', async () => {
  replies['/blacklist/config/get'] = { data: { rules: '', status: 'enable' } }
  replies['/blacklist/config/save'] = { data: { code: 500 } }
  const vm = await open(Blacklist)
  await vm.saveBlacklist()
  expect(page.get('.inline-feedback[role=alert]').text()).toBe(zh.feedback.failed)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('黑名单保留未保存内容和开关，提示原始行号，编辑后清除错误并可重试', async () => {
  const save = '/blacklist/config/save'
  replies['/blacklist/config/get'] = { data: { rules: '', status: 'disable' } }
  replies[save] = { code: 400, msg: 'private', data: { errors: [
    { line: 2, reason: 'invalid' }, { line: 4, reason: 'duplicate' }
  ] } }
  const vm = await open(Blacklist)
  const rules = '# comment\n10.0.0.0/33\n*.example.test\n*.example.test'
  const field = page.get('textarea')
  await field.setValue(rules)
  await vm.saveBlacklist()
  await flushPromises()
  expect(page.get('#blacklist-errors').text()).toContain('第 2 行格式错误')
  expect(page.get('#blacklist-errors').text()).toContain('第 4 行与前面的规则重复')
  expect(page.text()).not.toContain('private')
  expect(field.attributes('aria-invalid')).toBe('true')
  expect(field.element.value).toBe(rules)
  expect(vm.blacklistEnabled).toBe(false)
  expect(feedback.success).not.toHaveBeenCalled()
  await field.setValue('')
  expect(page.find('#blacklist-errors').exists()).toBe(false)
  replies[save] = { code: 0 }
  await vm.saveBlacklist()
  expect(calls(save)).toEqual([{ rules, status: 'disable' }, { rules: '', status: 'disable' }])
  expect(page.get('.actions .inline-feedback').text()).toMatch(/已保存于 \d+:\d+:\d+/)
})

test.each([
  { line: 1, reason: 'private' }, { line: '1', reason: 'duplicate' },
  { line: 0, reason: 'invalid' }, { line: 2, reason: 'invalid' }, null
])('黑名单错误明细不可信时只显示通用提示 %#', async issue => {
  replies['/blacklist/config/get'] = { data: { rules: 'one', status: 'enable' } }
  replies['/blacklist/config/save'] = { code: 400, msg: 'private', data: { errors: [issue] } }
  const vm = await open(Blacklist)
  await vm.saveBlacklist()
  await flushPromises()
  expect(page.find('#blacklist-errors').exists()).toBe(false)
  expect(page.get('.inline-feedback[role=alert]').text()).toBe(zh.feedback.failed)
  expect(page.text()).not.toContain('private')
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each([false, true])('黑名单网络失败只提示一次，会话过期不重复提示 %s', async sessionExpiredHandled => {
  replies['/blacklist/config/get'] = { data: { rules: 'one', status: 'enable' } }
  const vm = await open(Blacklist)
  request.post.mockRejectedValueOnce({ sessionExpiredHandled })
  await vm.saveBlacklist()
  expect(request.post).toHaveBeenLastCalledWith('/blacklist/config/save', expect.anything(), { silentError: true })
  expect(feedback.error).not.toHaveBeenCalled()
  expect(page.findAll('.inline-feedback[role=alert]')).toHaveLength(sessionExpiredHandled ? 0 : 1)
})

test.each(['saved', 'unchanged', 'conflict'])('黑名单核对 %s 只读回规则，不重复提交或覆盖草稿', async outcome => {
  const get = '/blacklist/config/get'
  const save = '/blacklist/config/save'
  replies[get] = { data: { rules: 'original.invalid', status: 'enable', revision: 'old' } }
  const vm = await open(Blacklist)
  vm.blacklistRules = 'draft.invalid'
  request.post.mockRejectedValueOnce(new Error('private-fixture'))
  await vm.saveBlacklist()
  await vm.saveBlacklist()
  const check = page.get('.actions button.el-button')
  expect(check.text()).toBe(zh.feedback.verify)
  request.post.mockRejectedValueOnce(new Error('private-fixture'))
  await check.trigger('click')
  await flushPromises()
  expect(page.get('.inline-feedback[role=alert]').text()).toBe(zh.feedback.verifyFailed)
  expect(page.text()).not.toContain('private-fixture')
  if (outcome !== 'unchanged') {
    replies[get] = { data: { rules: outcome === 'saved' ? 'draft.invalid' : 'recent.invalid', status: 'enable', revision: 'new' } }
  }
  await check.trigger('click')
  await flushPromises()
  expect(calls(save)).toHaveLength(1)
  expect(calls(get)).toHaveLength(3)
  expect(page.get('textarea').element.value).toBe('draft.invalid')
  if (outcome === 'saved') expect(page.get('.inline-feedback').text()).toMatch(/^已保存于 /)
  else if (outcome === 'conflict') expect(page.get('#blacklist-conflict').text()).toContain('黑名单已变更')
  else {
    expect(page.get('.inline-feedback').text()).toBe(zh.feedback.notApplied)
    expect(page.get('.actions button.el-button').text()).toBe(zh.feedback.saveAgain)
  }
})

test('AI 保存与重新读取都要成功才确认', async () => {
  const vm = await openAI()
  replies['/ai/config/save'] = { data: { code: 500 } }
  await vm.handleSave()
  expect(calls('/ai/config/get')).toHaveLength(1)
  expect(vm.ready).toBe(true)
  replies['/ai/config/save'] = aiReceipt()
  replies['/ai/config/get'] = { code: 500 }
  await vm.handleSave()
  expect(vm.failed).toBe(true)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('高危通知内层写入失败保留编辑内容，重试成功才回读', async () => {
  const vm = await open(HighRiskFilter)
  expect(vm.ready).toBe(true)
  expect(vm.filterConfig.newRiskNotify).toBe(true)
  vm.filterConfig.newAssetNotify = true
  replies[saveFilter] = { msg: 'success', data: { code: 500, msg: 'write failed' } }
  await vm.saveConfig()
  expect(page.get('.inline-feedback[role=alert]').text()).toBe(zh.feedback.failed)
  expect(page.text()).toContain(zh.feedback.saveAgain)
  expect(page.text()).not.toContain('write failed')
  expect(feedback.error).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(calls(getFilter)).toHaveLength(1)
  expect(vm.filterConfig.newAssetNotify).toBe(true)
  replies[saveFilter] = config => {
    replies[getFilter] = { data: { code: 0, config } }
    return replies[getFilter]
  }
  await vm.saveConfig()
  expect(calls(getFilter)).toHaveLength(2)
  expect(page.get('.inline-feedback').text()).toBe(zh.feedback.filter)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(vm.filterConfig.newAssetNotify).toBe(true)
})

test('高危通知内层读取失败，即使附带旧配置也不能编辑或提交', async () => {
  const valid = replies[getFilter]
  replies[getFilter] = { data: { ...valid.data, code: 500 } }
  const vm = await open(HighRiskFilter)
  expect(page.find('.read-failure').exists()).toBe(true)
  await vm.saveConfig()
  expect(calls(saveFilter)).toHaveLength(0)
  replies[getFilter] = valid
  await vm.loadFilterConfig()
  expect(vm.ready).toBe(true)
  replies[saveFilter] = { data: { code: 0 } }
  replies[getFilter] = { data: { code: 500 } }
  await vm.saveConfig()
  expect(vm.failed).toBe(true)
  expect(feedback.banner).not.toHaveBeenCalled()
})

test('品牌旧版只有标题的响应可更新页头，保留标志并禁止以残缺配置提交', async () => {
  allowBranding()
  const store = useBrandingStore()
  await store.load()
  replies[getBrand] = { config: { title: 'Legacy' } }
  const vm = await open(BrandingConfig)
  expect(store.title).toBe('Legacy')
  expect(store.logoData).toBe(initial.logoData)
  expect(page.find('.read-failure').exists()).toBe(true)
  await vm.handleBrandingSave()
  expect(calls(saveBrand)).toHaveLength(0)
  replies[getBrand] = { config: initial }
  await vm.loadBrandingConfig()
  vm.resetBrandingLogo()
  replies[saveBrand] = { config: { title: initial.title } }
  await vm.handleBrandingSave()
  expect(store.logoData).toBe(initial.logoData)
  expect(feedback.banner).not.toHaveBeenCalled()
  replies[saveBrand] = config => ({ config })
  await vm.handleBrandingSave()
  expect(store.logoData).toBe('')
  expect(feedback.banner).toHaveBeenCalledOnce()
})

test('品牌文件读取时禁止保存，重选、撤销或失败后旧回执无法替换标志', async () => {
  allowBranding()
  const vm = await open(BrandingConfig)
  const readers = []
  vi.stubGlobal('FileReader', class {
    readAsDataURL() { readers.push(this) }
  })
  const choose = () => vm.handleBrandingLogoSelect({ file: new File(['data'], 'test.png') })
  choose()
  choose()
  readers[0].onerror()
  expect(feedback.error).not.toHaveBeenCalled()
  await vm.handleBrandingSave()
  expect(calls(saveBrand)).toHaveLength(0)
  expect(page.get('button[type="submit"]').element.disabled).toBe(true)
  readers[1].result = updated.logoData
  readers[1].onload()
  await vm.handleBrandingSave()
  expect(calls(saveBrand)).toEqual([{ title: initial.title, logoData: updated.logoData }])
  choose()
  vm.restoreSaved()
  readers[2].result = initial.logoData
  readers[2].onload()
  expect(vm.brandingForm.logoData).toBe(updated.logoData)
  choose()
  readers[3].onerror()
  expect(feedback.error).toHaveBeenCalledOnce()
  expect(vm.logoReading).toBe(false)
  expect(vm.brandingForm.logoData).toBe(updated.logoData)
})

test('品牌更新丢弃旧读取，保存中重新进入时等待写入结束再读取', async () => {
  allowBranding()
  const store = useBrandingStore()
  const stale = Promise.withResolvers()
  const write = Promise.withResolvers()
  replies[getBrand] = () => stale.promise
  const prior = store.load()
  replies[saveBrand] = () => write.promise
  const save = store.save(updated)
  replies[getBrand] = { config: updated }
  const reopen = store.load()
  expect(calls(getBrand)).toHaveLength(1)
  expect((await store.save(initial)).code).not.toBe(0)
  expect(calls(saveBrand)).toHaveLength(1)
  write.resolve({ config: updated })
  expect((await save).code).toBe(0)
  expect((await reopen).code).toBe(0)
  expect(calls(getBrand)).toHaveLength(2)
  stale.resolve({ config: initial })
  await prior
  expect(store.logoData).toBe(updated.logoData)
  expect(store.title).toBe(updated.title)
})

test('品牌写入中断也能释放保存锁，重新进入时以最新读取为准', async () => {
  allowBranding()
  const vm = await open(BrandingConfig)
  const write = Promise.withResolvers()
  replies[saveBrand] = () => write.promise
  vm.brandingForm.title = updated.title
  const save = vm.handleBrandingSave()
  await flushPromises()
  expect(page.get('.branding-logo-actions button.is-text').element.disabled).toBe(true)
  vm.resetBrandingLogo()
  expect(vm.brandingForm.logoData).toBe(initial.logoData)
  page.unmount()
  page = null
  replies[getBrand] = { config: updated }
  const reopened = await open(BrandingConfig)
  expect(reopened.ready).toBe(false)
  expect(calls(getBrand)).toHaveLength(1)
  write.reject(new Error('interrupted'))
  await save
  await flushPromises()
  expect(reopened.brandingForm).toMatchObject(updated)
  expect(reopened.ready).toBe(true)
  expect(feedback.error).not.toHaveBeenCalled()
  replies[saveBrand] = config => ({ config })
  reopened.brandingForm.title = initial.title
  await reopened.handleBrandingSave()
  expect(calls(saveBrand)).toHaveLength(2)
  expect(feedback.banner).toHaveBeenCalledOnce()
})

test('协议单选按钮按 value 绑定并保留可读标签', async () => {
  const vm = await openAI()
  const options = page.findAll('input[type="radio"]')
  expect(options.map(input => input.element.value)).toEqual(['openai', 'anthropic'])
  expect(options[0].element.checked).toBe(true)
  await options[1].setValue(true)
  expect(vm.form.protocol).toBe('anthropic')
  expect(page.get('.el-radio-button.is-active').text()).toBe('Anthropic')
})

test('智谱 Anthropic 配置点击获取模型时只使用本次输入的密钥，保留原模型但不把它计入返回数量', async () => {
  Object.assign(replies['/ai/config/get'].data, {
    protocol: 'anthropic', baseUrl: 'https://open.bigmodel.cn/api/anthropic', hasApiKey: true
  })
  const client = await vi.importActual('@/utils/aiClient')
  fetchModels.mockImplementationOnce(client.fetchModels)
  const get = vi.fn().mockResolvedValue({ ok: true, json: async () => ({ data: [{ id: 'glm-example' }] }) })
  vi.stubGlobal('fetch', get)
  const vm = await openAI()
  await page.get('input[autocomplete="new-password"]').setValue('fixture-key')
  await page.findAll('button').find(button => button.text() === zh.aiConfig.getModels).trigger('click')
  await flushPromises()
  expect(get).toHaveBeenCalledExactlyOnceWith('https://open.bigmodel.cn/api/paas/v4/models',
    expect.objectContaining({ headers: { Authorization: 'Bearer fixture-key' } }))
  expect(vm.availableModels).toEqual(['current', 'glm-example'])
  expect(feedback.success).toHaveBeenCalledExactlyOnceWith('已获取 1 个模型')
  expect(calls('/ai/config/save')).toEqual([])
})

test('保存密钥后可直接获取模型并测试新选择的模型，管理请求中不包含密钥', async () => {
  const vm = await openAI()
  vm.form.apiKey = 'fixture-key'
  replies['/ai/config/save'] = aiReceipt()
  replies['/ai/config/get'] = aiSettings({ revision: aiVersion, hasApiKey: true })
  await vm.handleSave()
  expect(vm.form.apiKey).toBe('')
  expect(page.text()).toContain(zh.aiConfig.useSavedKey)
  replies['/ai/config/models'] = { models: ['next'] }
  replies['/ai/config/test'] = {}
  const click = label => page.findAll('button').find(button => button.text() === label).trigger('click')
  await click(zh.aiConfig.getModels)
  await flushPromises()
  expect(vm.availableModels).toEqual(['current', 'next'])
  vm.form.model = 'next'
  await click(zh.aiConfig.testConnection)
  await flushPromises()
  const target = { id: aiId, revision: aiVersion, protocol: 'openai', baseUrl: 'https://local.invalid' }
  expect(calls('/ai/config/models')).toEqual([{ ...target, model: 'current' }])
  expect(calls('/ai/config/test')).toEqual([{ ...target, model: 'next' }])
  expect(calls('/ai/config/save')).toHaveLength(1)
  expect(fetchModels).not.toHaveBeenCalled()
  expect(testConnection).not.toHaveBeenCalled()
  expect(feedback.success).toHaveBeenLastCalledWith(zh.aiConfig.connectionSuccess)
})

test('复用密钥时可先获取列表，但需选择模型后才能测试', async () => {
  vi.spyOn(feedback, 'warning').mockImplementation(() => {})
  Object.assign(replies['/ai/config/get'].data, { hasApiKey: true, model: '' })
  replies['/ai/config/models'] = { models: ['next'] }
  const vm = await openAI()
  await vm.handleFetchModels()
  await vm.handleTest()
  expect(vm.availableModels).toEqual(['next'])
  expect(calls('/ai/config/test')).toEqual([])
  const target = { id: aiId, revision: 'initial', protocol: 'openai', baseUrl: 'https://local.invalid' }
  expect(calls('/ai/config/models')).toEqual([{ ...target, model: '' }])
  expect(feedback.warning).toHaveBeenCalledExactlyOnceWith(zh.aiConfig.modelRequired)
  replies['/ai/config/test'] = {}
  vm.form.model = 'next'
  await vm.handleTest()
  expect(calls('/ai/config/test')).toEqual([{ ...target, model: 'next' }])
})

test.each([['protocol', 'anthropic'], ['baseUrl', 'https://other.invalid']])(
  '修改 %s 后不能将已保存的密钥用于新目标', async (field, value) => {
    vi.spyOn(feedback, 'warning').mockImplementation(() => {})
    replies['/ai/config/get'].data.hasApiKey = true
    const vm = await openAI()
    vm.form[field] = value
    await vm.handleFetchModels()
    await vm.handleTest()
    expect(feedback.warning).toHaveBeenCalledWith(zh.aiConfig.targetChanged)
    expect(request.post).toHaveBeenCalledOnce()
    expect(fetchModels).not.toHaveBeenCalled()
    expect(testConnection).not.toHaveBeenCalled()
  })

test.each(['replace', 'clear'])('密钥操作 %s 时两个按钮都不复用已保存的密钥', async operation => {
  replies['/ai/config/get'].data.hasApiKey = true
  const vm = await openAI()
  if (operation === 'replace') vm.form.apiKey = 'fixture-key'
  else vm.form.clearApiKey = true
  fetchModels.mockResolvedValueOnce(['next'])
  testConnection.mockResolvedValueOnce('ok')
  await vm.handleFetchModels()
  await vm.handleTest()
  expect(request.post).toHaveBeenCalledOnce()
  expect(fetchModels).toHaveBeenCalledOnce()
  expect(testConnection).toHaveBeenCalledOnce()
})

test.each([
  ['models', { code: 502, reason: 'HTTP', status: 401 }, 'modelsDenied'],
  ['test', { code: 502, reason: 'HTTP', status: 403 }, 'connectionDenied'],
  ['models', { code: 400, reason: 'BLOCKED_TARGET' }, 'blockedTarget'],
  ['test', { code: 502, reason: 'NETWORK' }, 'serverCannotConnect']
])('服务端 %s 失败 %o 保留控制台会话且不展示响应正文', async (action, reply, key) => {
  replies['/ai/config/get'].data.hasApiKey = true
  replies['/ai/config/' + action] = { ...reply, msg: 'private fixture' }
  const vm = await openAI()
  await (action === 'models' ? vm.handleFetchModels() : vm.handleTest())
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.aiConfig[key])
  expect(vm.ready).toBe(true)
  expect(vm.testing || vm.fetchingModels).toBe(false)
})

test.each(['models', 'test'])('控制台拒绝 %s 操作后清空配置并禁用操作', async action => {
  replies['/ai/config/get'].data.hasApiKey = true
  replies['/ai/config/' + action] = { code: 403 }
  const vm = await openAI()
  await (action === 'models' ? vm.handleFetchModels() : vm.handleTest())
  expect(vm.ready).toBe(false)
  expect(vm.form.baseUrl).toBe('')
  expect(page.text()).toContain(zh.error.forbidden)
  expect(feedback.error).not.toHaveBeenCalled()
})

test.each([['models', 'business'], ['test', 'nested'], ['test', 'http']])(
  'AI 已保存配置的 %s 收到 %s 版本冲突后清空表单，重新读取旧版本仍不可用', async (action, kind) => {
    const changed = { code: 409, reason: 'CHANGED', msg: 'private-notice' }
    replies['/ai/config/get'] = aiSettings({ hasApiKey: true })
    replies['/ai/config/' + action] = kind === 'http'
      ? () => { throw Object.assign(new Error(changed.msg), { response: { status: 409 } }) }
      : kind === 'nested' ? { data: changed } : changed
    const vm = await openAI()
    await (action === 'models' ? vm.handleFetchModels() : vm.handleTest())
    expect(vm.ready || vm.testing || vm.fetchingModels).toBe(false)
    expect(vm.form).toMatchObject({ apiKey: '', baseUrl: '', model: '' })
    expect(vm.saved).toMatchObject({ id: '', revision: '', hasKey: false })
    expect(vm.availableModels).toEqual([])
    expect(page.text()).toContain(zh.aiConfig.savedConfigChanged)
    expect(page.text()).not.toContain(changed.msg)
    await vm.handleSave()
    await vm.handleTest()
    await vm.handleFetchModels()
    expect(request.post).toHaveBeenCalledTimes(2)
    await vm.loadConfig()
    expect(vm.ready).toBe(false)
    replies['/ai/config/get'] = aiSettings({ revision: aiVersion, hasApiKey: true })
    await vm.loadConfig()
    expect(vm.ready).toBe(true)
    expect(vm.saved.revision).toBe(aiVersion)
    expect(feedback.success).not.toHaveBeenCalled()
  })

test.each(['id', 'revision'])('AI 已保存凭据的 %s 缺失时不发送模型请求', async field => {
  replies['/ai/config/get'] = aiSettings({ hasApiKey: true })
  const vm = await openAI()
  vm.saved[field] = ''
  await vm.handleFetchModels()
  expect(calls('/ai/config/models')).toHaveLength(0)
  expect(vm.ready).toBe(false)
  expect(vm.reloadMessage).toBe('aiConfig.savedConfigChanged')
})

test.each(['models', 'test'])('AI 控制台 %s 拒绝回执晚于草稿变化时仍清除新输入', async action => {
  const denied = Promise.withResolvers()
  replies['/ai/config/get'] = aiSettings({ hasApiKey: true })
  replies['/ai/config/' + action] = denied.promise
  const vm = await openAI()
  const pending = action === 'models' ? vm.handleFetchModels() : vm.handleTest()
  vm.form.apiKey = 'private-key'
  denied.resolve({ code: 403, msg: 'private-notice' })
  await pending
  expect(vm.ready).toBe(false)
  expect(vm.form.apiKey).toBe('')
  expect(vm.availableModels).toEqual([])
  expect(page.text()).toContain(zh.error.forbidden)
  expect(page.text()).not.toContain('private-')
  expect(feedback.error).not.toHaveBeenCalled()
})

test('AI 新版本已回读后，旧配置的冲突回执不能清除当前设置', async () => {
  const stale = Promise.withResolvers()
  replies['/ai/config/get'] = aiSettings({ hasApiKey: true })
  replies['/ai/config/models'] = stale.promise
  const vm = await openAI()
  const pending = vm.handleFetchModels()
  replies['/ai/config/save'] = aiReceipt()
  replies['/ai/config/get'] = aiSettings({ revision: aiVersion, hasApiKey: true })
  await vm.handleSave()
  stale.resolve({ code: 409, reason: 'CHANGED' })
  await pending
  expect(vm.ready).toBe(true)
  expect(vm.saved.revision).toBe(aiVersion)
  expect(feedback.error).not.toHaveBeenCalled()
})

test.each(['protocol', 'baseUrl', 'apiKey', 'clearApiKey'])('AI 修改 %s 后清除旧模型候选，保留当前选择', async field => {
  replies['/ai/config/get'] = aiSettings({ hasApiKey: true })
  replies['/ai/config/models'] = { models: ['selected', 'previous'] }
  const vm = await openAI()
  await vm.handleFetchModels()
  vm.form.model = 'selected'
  expect(vm.availableModels).toContain('previous')
  vm.form[field] = { protocol: 'anthropic', baseUrl: 'https://new.invalid', apiKey: 'new-value', clearApiKey: true }[field]
  expect(vm.availableModels).toEqual(['selected'])
})

test.each([
  'private-draft', 'private%2Ddraft', 'private%252Ddraft', 'apiKey%3Dprivate', 'apiKey%253Dprivate',
  'Authorization: Bearer private-echo', '<b>private-markup</b>'
])(
  'AI 模型列表不能包含密钥回显或上游诊断文本 %#', async value => {
    const vm = await openAI()
    vm.form.apiKey = 'private-draft'
    fetchModels.mockResolvedValueOnce(['ok', value])
    await vm.handleFetchModels()
    expect(vm.availableModels).toEqual(['current'])
    expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.aiConfig.modelsUnavailable)
    expect(feedback.success).not.toHaveBeenCalled()
  })

test.each([
  ['models', { reason: 'HTTP', models: ['valid'] }],
  ['models', { data: { success: false }, models: ['valid'] }],
  ['test', { status: 403 }],
  ['test', { success: false }],
  ['test', { error: 'private-diagnostic' }],
  ['test', { data: { code: 0, valid: false } }]
])('AI 已保存配置的 %s 成功码夹带错误字段时不显示成功或上游正文 %#', async (action, extra) => {
  replies['/ai/config/get'] = aiSettings({ hasApiKey: true })
  replies['/ai/config/' + action] = { code: 0, msg: 'private-diagnostic', ...extra }
  const vm = await openAI()
  await (action === 'models' ? vm.handleFetchModels() : vm.handleTest())
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(action === 'models' ? zh.aiConfig.modelsUnavailable : zh.aiConfig.connectionFailed)
  expect(vm.availableModels).toEqual(['current'])
  expect(vm.ready).toBe(true)
  expect(page.text()).not.toContain('private-diagnostic')
})

test.each([
  { models: 'unexpected' }, { models: ['valid', 7] }, { models: ['valid', ''] },
  { models: ['duplicate', 'duplicate'] }, { models: ['bad|value'] }, { models: ['[redacted]'] }
])('AI 已保存配置的模型列表含错误类型、空值、重复或非法标识时不替换菜单 %#', async reply => {
  replies['/ai/config/get'] = aiSettings({ hasApiKey: true })
  replies['/ai/config/models'] = reply
  const vm = await openAI()
  await vm.handleFetchModels()
  expect(vm.availableModels).toEqual(['current'])
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.aiConfig.modelsUnavailable)
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each([
  '****', 'abcd****wxyz', '%252A%252A%252A%252A', '%255Bredacted%255D', 'model%250Aname',
  'model%', 'model%25G1', 'model%25FF', 'model%25252Dname', 'model%2525'
])('AI 模型标识含掩码、控制字符、损坏或超过两层的编码时拒绝显示 %#', async value => {
  replies['/ai/config/get'] = aiSettings({ hasApiKey: true })
  replies['/ai/config/models'] = { models: ['normal', value] }
  const vm = await openAI()
  await vm.handleFetchModels()
  expect(vm.availableModels).toEqual(['current'])
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.aiConfig.modelsUnavailable)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('AI 模型标识通过两层解码检查后仍保留原值供选择', async () => {
  const vm = await openAI()
  fetchModels.mockResolvedValueOnce(['model%2Da', 'model%252Db'])
  await vm.handleFetchModels()
  expect(vm.availableModels).toEqual(['current', 'model%2Da', 'model%252Db'])
  expect(feedback.error).not.toHaveBeenCalled()
})

test.each(['key\u0000part', 'key\npart', 'key\u0085part', '\tkey', 'key\r'])(
  'AI 密钥含控制字符时禁止临时使用和保存 %#', async apiKey => {
    vi.spyOn(feedback, 'warning').mockImplementation(() => {})
    replies['/ai/config/get'] = aiSettings({ hasApiKey: true })
    const vm = await openAI()
    vm.form.apiKey = apiKey
    await vm.handleFetchModels()
    await vm.handleTest()
    await vm.handleSave()
    expect(request.post).toHaveBeenCalledOnce()
    expect(fetchModels).not.toHaveBeenCalled()
    expect(testConnection).not.toHaveBeenCalled()
    expect(feedback.warning.mock.calls).toEqual(Array(3).fill([zh.aiConfig.invalidKeyInput]))
  })

test.each(['   ', '****', 'abcd****wxyz', '[redacted]', '[redacted] placeholder', '[redacted] sensitive log omitted'])(
  'AI 临时密钥为无效占位时阻止模型读取和连接测试 %#', async apiKey => {
    vi.spyOn(feedback, 'warning').mockImplementation(() => {})
    replies['/ai/config/get'] = aiSettings({ hasApiKey: true })
    const vm = await openAI()
    vm.form.apiKey = apiKey
    await vm.handleFetchModels()
    await vm.handleTest()
    expect(request.post).toHaveBeenCalledOnce()
    expect(fetchModels).not.toHaveBeenCalled()
    expect(testConnection).not.toHaveBeenCalled()
    expect(feedback.warning).toHaveBeenCalledWith(zh.aiConfig.invalidKeyInput)
  })

test('修改模型后忽略服务端旧列表和旧测试结果', async () => {
  const models = Promise.withResolvers()
  const test = Promise.withResolvers()
  replies['/ai/config/get'].data.hasApiKey = true
  replies['/ai/config/models'] = models.promise
  replies['/ai/config/test'] = test.promise
  const vm = await openAI()
  const jobs = [vm.handleFetchModels(), vm.handleTest()]
  vm.form.model = 'next'
  models.resolve({ models: ['old'] })
  test.resolve({ code: 502, reason: 'NETWORK' })
  await Promise.all(jobs)
  expect(vm.availableModels).toEqual(['current'])
  expect(feedback.error).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each([
  ['NETWORK', undefined, 'cannotConnect'],
  ['HTTP', 401, 'modelsDenied'],
  ['HTTP', 404, 'modelsUnavailable'],
  ['INVALID_RESPONSE', undefined, 'modelsUnavailable'],
  ['INVALID_URL', undefined, 'invalidServiceUrl'],
  ['EMPTY', undefined, 'noModels']
])('获取模型错误 %s %s 显示对应提示并保留控制台会话', async (code, status, key) => {
  const vm = await openAI()
  fetchModels.mockRejectedValueOnce(Object.assign(new Error('private fixture'), { code, status }))
  await vm.handleFetchModels()
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.aiConfig[key])
  expect(vm.ready).toBe(true)
  expect(vm.fetchingModels).toBe(false)
})

test('模型和连接测试只展示当前配置回执，旧请求不会解除新请求的等待状态', async () => {
  const vm = await openAI()
  const stale = Promise.withResolvers()
  const recent = Promise.withResolvers()
  const connection = Promise.withResolvers()
  fetchModels.mockReturnValueOnce(stale.promise).mockReturnValueOnce(recent.promise)
  testConnection.mockReturnValueOnce(connection.promise)
  const first = vm.handleFetchModels()
  const test = vm.handleTest()
  vm.form.baseUrl = 'https://new.invalid'
  const second = vm.handleFetchModels()
  stale.resolve(['stale'])
  connection.reject(new Error('old request'))
  await Promise.all([first, test])
  expect(vm.availableModels).toEqual(['current'])
  expect(vm.fetchingModels).toBe(true)
  expect(feedback.error).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
  recent.resolve(['current', 'new'])
  await second
  expect(vm.availableModels).toEqual(['current', 'new'])
  expect(feedback.success).toHaveBeenCalledOnce()
})

test('保存重读或离开 AI 配置页后丢弃迟到的显示结果', async () => {
  const vm = await openAI()
  const stale = Promise.withResolvers()
  fetchModels.mockReturnValueOnce(stale.promise)
  const first = vm.handleFetchModels()
  replies['/ai/config/save'] = aiReceipt()
  replies['/ai/config/get'] = aiSettings({ revision: aiVersion })
  await vm.handleSave()
  stale.resolve(['stale'])
  await first
  expect(vm.availableModels).toEqual(['current'])
  expect(feedback.success).toHaveBeenCalledOnce()
  const late = Promise.withResolvers()
  testConnection.mockReturnValueOnce(late.promise)
  const test = vm.handleTest()
  page.unmount()
  page = null
  late.resolve()
  await test
  expect(feedback.success).toHaveBeenCalledOnce()
})

test('AI 凭据不回填，修改地址清空临时输入并要求重新输入或明确清除', async () => {
  vi.spyOn(feedback, 'warning').mockImplementation(() => {})
  Object.assign(replies['/ai/config/get'].data, { hasApiKey: true, apiKey: 'fixture-from-old-api' })
  replies['/ai/config/save'] = aiReceipt()
  const vm = await openAI()
  expect(vm.form.apiKey).toBe('')
  expect(page.html()).not.toContain('fixture-from-old-api')
  vm.form.model = 'next'
  replies['/ai/config/get'] = aiSettings({ revision: aiVersion, model: 'next', hasApiKey: true })
  await vm.handleSave()
  expect(calls('/ai/config/save')[0]).toEqual({
    id: aiId, revision: 'initial', baseUrl: 'https://local.invalid', protocol: 'openai',
    apiKey: '', clearApiKey: false, model: 'next'
  })
  vm.form.apiKey = 'fixture-typed'
  vm.form.baseUrl = 'https://other.invalid'
  expect(vm.form.apiKey).toBe('')
  await vm.handleSave()
  expect(calls('/ai/config/save')).toHaveLength(1)
  vm.form.clearApiKey = true
  const changed = { baseUrl: vm.form.baseUrl, model: 'next' }
  replies['/ai/config/save'] = aiReceipt(aiNext)
  replies['/ai/config/get'] = aiSettings({ ...changed, revision: aiNext })
  await vm.handleSave()
  expect(calls('/ai/config/save')[1]).toMatchObject({ id: aiId, revision: aiVersion, apiKey: '', clearApiKey: true })
  vm.form.apiKey = 'fixture-replacement'
  const last = '333333333333333333333333'
  replies['/ai/config/save'] = aiReceipt(last)
  replies['/ai/config/get'] = aiSettings({ ...changed, revision: last, hasApiKey: true })
  await vm.handleSave()
  expect(calls('/ai/config/save')[2]).toMatchObject({ id: aiId, revision: aiNext, apiKey: 'fixture-replacement', clearApiKey: false })
  expect(vm.form.apiKey).toBe('')
  expect(feedback.success).toHaveBeenCalledTimes(3)
  expect(fetchModels).not.toHaveBeenCalled()
  expect(testConnection).not.toHaveBeenCalled()
})

test.each([
  ['zh-CN', 'AI 配置已停用'], ['en-US', 'AI configuration is disabled']
])('AI 配置停用时清空所有字段并禁用操作 · %s', async (locale, message) => {
  replies['/ai/config/get'] = { data: { id: '', revision: '', status: 'disable' } }
  const vm = await openAI(locale)
  expect(vm.ready).toBe(false)
  expect(page.text()).toContain(message)
  expect(page.find('form').exists()).toBe(false)
  expect(page.findAll('.heading-actions button')).toHaveLength(3)
  expect(page.findAll('.heading-actions button').every(button => button.element.disabled)).toBe(true)
  await vm.handleSave()
  await vm.handleFetchModels()
  await vm.handleTest()
  expect(request.post).toHaveBeenCalledOnce()
  expect(fetchModels).not.toHaveBeenCalled()
  expect(testConnection).not.toHaveBeenCalled()
})

test.each([
  { id: '' }, { id: aiId.toUpperCase() }, { id: 'short' }, { revision: '' },
  { revision: undefined }, { revision: aiId.toUpperCase() }, { revision: 'stale' },
  { status: undefined }, { status: 'unknown' }, { hasApiKey: 'false' }
])('AI 初始配置的标识、版本或状态无效时拒绝操作 · %#', async patch => {
  replies['/ai/config/get'] = aiSettings(patch)
  const vm = await openAI()
  expect(vm.ready).toBe(false)
  expect(page.find('.read-failure').exists()).toBe(true)
  await vm.handleSave()
  expect(calls('/ai/config/save')).toHaveLength(0)
})

test.each(['   ', '\t\n', '****', '  **** ', 'abcd****wxyz', ' !#$%****&()* ', '[redacted]', '[redacted] sensitive log omitted'])(
  'AI 密钥为纯空白或显示掩码时不提交 · %#', async value => {
    vi.spyOn(feedback, 'warning').mockImplementation(() => {})
    const vm = await openAI()
    vm.form.apiKey = value
    await vm.handleSave()
    expect(feedback.warning).toHaveBeenCalledExactlyOnceWith(zh.aiConfig.invalidKeyInput)
    expect(calls('/ai/config/save')).toHaveLength(0)
    expect(vm.ready).toBe(true)
    expect(feedback.success).not.toHaveBeenCalled()
  })

test('AI 密钥同时清除和替换时阻止提交且不回显输入', async () => {
  vi.spyOn(feedback, 'warning').mockImplementation(() => {})
  replies['/ai/config/get'] = aiSettings({ hasApiKey: true })
  const vm = await openAI()
  Object.assign(vm.form, { apiKey: 'fixture-replacement', clearApiKey: true })
  await vm.handleSave()
  expect(feedback.warning).toHaveBeenCalledExactlyOnceWith(zh.aiConfig.keyChoiceConflict)
  expect(request.post).toHaveBeenCalledOnce()
  expect(page.text()).not.toContain('fixture-replacement')
})

test('AI 新建提交空标识与版本，回读新记录后使用服务器版本', async () => {
  replies['/ai/config/get'] = aiSettings({ id: '', revision: '', baseUrl: '', model: '' })
  const vm = await openAI()
  Object.assign(vm.form, { baseUrl: 'https://local.invalid', model: 'current', apiKey: 'synthetic-key' })
  replies['/ai/config/save'] = aiReceipt()
  replies['/ai/config/get'] = aiSettings({ revision: aiVersion, hasApiKey: true })
  await vm.handleSave()
  expect(calls('/ai/config/save')[0]).toEqual({
    id: '', revision: '', protocol: 'openai', baseUrl: 'https://local.invalid',
    model: 'current', apiKey: 'synthetic-key', clearApiKey: false
  })
  expect(feedback.success).toHaveBeenCalledExactlyOnceWith(zh.aiConfig.saveSuccess, 'ai-settings')
  expect(vm.form.apiKey).toBe('')
  replies['/ai/config/save'] = aiReceipt(aiNext)
  replies['/ai/config/get'] = aiSettings({ revision: aiNext, hasApiKey: true })
  await vm.handleSave()
  expect(calls('/ai/config/save')[1]).toMatchObject({ id: aiId, revision: aiVersion, apiKey: '' })
  expect(feedback.success).toHaveBeenCalledTimes(2)
})

test.each(['', 'unexpected', aiId.toUpperCase()])('AI 新建回读缺少有效编号时不报告成功 · %#', async id => {
  replies['/ai/config/get'] = aiSettings({ id: '', revision: '', baseUrl: '', model: '' })
  const vm = await openAI()
  Object.assign(vm.form, { baseUrl: 'https://local.invalid', model: 'current' })
  replies['/ai/config/save'] = aiReceipt()
  replies['/ai/config/get'] = aiSettings({ id, revision: aiVersion })
  await vm.handleSave()
  expect(page.text()).toContain(zh.aiConfig.saveUnconfirmed)
  expect(vm.ready).toBe(false)
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each([
  {}, { revision: 'initial' }, { revision: aiVersion }, { revision: aiId.toUpperCase() },
  { revision: aiNext, data: { code: 0 } }, { revision: aiNext, msg: {} }
])('AI 保存成功回执缺少有效新版本或结构异常时不允许重复提交 · %#', async receipt => {
  replies['/ai/config/get'] = aiSettings({ revision: aiVersion })
  const vm = await openAI()
  vm.form.apiKey = 'synthetic-draft'
  replies['/ai/config/save'] = { msg: 'internal response marker', ...receipt }
  await vm.handleSave()
  expect(vm.form.apiKey).toBe('')
  expect(vm.ready).toBe(false)
  expect(page.text()).toContain(zh.aiConfig.saveUnconfirmed)
  expect(page.text()).not.toContain('internal response marker')
  await vm.handleSave()
  expect(calls('/ai/config/save')).toHaveLength(1)
  expect(calls('/ai/config/get')).toHaveLength(1)
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each([
  { id: aiNext }, { id: '' }, { revision: 'initial' }, { revision: aiNext }, { status: 'disable' },
  { protocol: 'anthropic' }, { baseUrl: 'https://other.invalid' }, { model: 'previous' },
  { hasApiKey: false }, { apiKey: 'private response marker' }
])('AI 回读不符合保存回执或表单时不确认成功 · %#', async patch => {
  const vm = await openAI()
  vm.form.apiKey = 'synthetic-draft'
  replies['/ai/config/save'] = aiReceipt()
  replies['/ai/config/get'] = aiSettings({ revision: aiVersion, hasApiKey: true, ...patch })
  await vm.handleSave()
  expect(vm.form.apiKey).toBe('')
  expect(vm.ready).toBe(false)
  expect(page.text()).not.toContain('private response marker')
  expect(page.text()).toContain(patch.status === 'disable' ? zh.aiConfig.disabled : zh.aiConfig.saveUnconfirmed)
  await vm.handleSave()
  expect(calls('/ai/config/save')).toHaveLength(1)
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each(['business', 'nested', 'http'])('AI 冲突后只重新读取，旧版本不能解除保护 · %s', async kind => {
  const vm = await openAI()
  vm.form.apiKey = 'synthetic-draft'
  const failure = { code: 409, msg: 'internal response marker' }
  replies['/ai/config/save'] = kind === 'http'
    ? () => { throw Object.assign(new Error(failure.msg), { response: { status: 409 } }) }
    : kind === 'nested' ? { data: failure } : failure
  await vm.handleSave()
  expect(vm.ready).toBe(false)
  expect(vm.form.apiKey).toBe('')
  expect(page.text()).toContain(zh.aiConfig.saveConflict)
  expect(page.text()).not.toContain(failure.msg)
  expect(calls('/ai/config/get')).toHaveLength(1)
  const reread = async () => {
    await page.get('.read-failure button').trigger('click')
    await flushPromises()
  }
  await reread()
  expect(vm.ready).toBe(false)
  await vm.handleSave()
  expect(calls('/ai/config/save')).toHaveLength(1)
  replies['/ai/config/get'] = aiSettings({ revision: aiVersion })
  await reread()
  expect(vm.ready).toBe(true)
  expect(feedback.success).not.toHaveBeenCalled()
  replies['/ai/config/save'] = aiReceipt(aiNext)
  replies['/ai/config/get'] = aiSettings({ revision: aiNext })
  await vm.handleSave()
  expect(calls('/ai/config/save')[1]).toMatchObject({ id: aiId, revision: aiVersion, apiKey: '' })
  expect(feedback.success).toHaveBeenCalledExactlyOnceWith(zh.aiConfig.saveSuccess, 'ai-settings')
})

test.each(['admin', 'menu', 'scope', 'session'])('AI 设置缺少 %s 授权时不读取或写入', async condition => {
  const user = grantAI()
  if (condition === 'admin') user.setAdminFlag(false)
  if (condition === 'menu') user.menuPaths = []
  if (condition === 'scope') user.managedPaths = []
  if (condition === 'session') localStorage.removeItem('token')
  const vm = await open(AIConfig)
  await vm.handleSave()
  await vm.handleTest()
  await vm.handleFetchModels()
  expect(request.post).not.toHaveBeenCalled()
  expect(testConnection).not.toHaveBeenCalled()
  expect(fetchModels).not.toHaveBeenCalled()
  expect(page.find('form').exists()).toBe(false)
  expect(page.text()).toContain(zh.error.forbidden)
})

test.each(['menu', 'admin', 'role', 'session', 'other tab', 'unmount'])(
  'AI 配置在 %s 变化后清空密钥、地址与旧回执', async change => {
    const vm = await openAI()
    const user = useUserStore()
    const models = Promise.withResolvers()
    const connection = Promise.withResolvers()
    fetchModels.mockReturnValueOnce(models.promise)
    testConnection.mockReturnValueOnce(connection.promise)
    vm.form.apiKey = 'synthetic-secret'
    const jobs = [vm.handleFetchModels(), vm.handleTest()]
    if (change === 'menu') user.menuPaths = []
    if (change === 'admin') user.setAdminFlag(false)
    if (change === 'role') user.role = 'user'
    if (change === 'session') user.loginRevision++
    if (change === 'other tab') localStorage.setItem('token', 'different')
    if (change === 'unmount') {
      page.unmount()
      page = null
    }
    models.resolve(['late'])
    connection.reject(new Error('private fixture'))
    await Promise.all(jobs)
    expect(vm.form).toMatchObject({ apiKey: '', baseUrl: '', model: '', clearApiKey: false })
    expect(vm.saved).toMatchObject({ hasKey: false, baseUrl: '', protocol: '' })
    expect(vm.availableModels).toEqual([])
    expect(vm.ready || vm.testing || vm.fetchingModels).toBe(false)
    await vm.handleSave()
    expect(calls('/ai/config/save')).toEqual([])
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.error).not.toHaveBeenCalled()
  })

test.each(['get', 'save', 'readback'])('AI 配置 %s 等待期间撤权再恢复不接受原回执', async kind => {
  const delay = Promise.withResolvers()
  const snapshot = replies['/ai/config/get']
  if (kind === 'get') replies['/ai/config/get'] = delay.promise
  const vm = await openAI()
  let pending
  if (kind !== 'get') {
    vm.form.apiKey = 'fixture-only'
    replies['/ai/config/save'] = kind === 'save' ? delay.promise : aiReceipt()
    if (kind === 'readback') replies['/ai/config/get'] = delay.promise
    pending = vm.handleSave()
    await flushPromises()
  }
  expect(calls('/ai/config/get')).toHaveLength(kind === 'readback' ? 2 : 1)
  const user = useUserStore()
  user.menuPaths = []
  user.menuPaths = ['/ai-config']
  delay.resolve(kind === 'save' ? aiReceipt() : kind === 'get' ? snapshot : aiSettings({ revision: aiVersion, hasApiKey: true }))
  await pending
  await flushPromises()
  expect(vm.ready || vm.saving || vm.loading).toBe(false)
  expect(vm.form.apiKey).toBe('')
  expect(calls('/ai/config/get')).toHaveLength(kind === 'readback' ? 2 : 1)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(page.text()).toContain(zh.error.forbidden)
})

test.each([401, 403])('AI 配置管理接口的业务拒绝 %i 不保留密钥草稿', async code => {
  const vm = await openAI()
  vm.form.apiKey = 'private fixture'
  replies['/ai/config/save'] = { data: { code } }
  await vm.handleSave()
  await vm.handleSave()
  expect(calls('/ai/config/save')).toHaveLength(1)
  expect(vm.form.apiKey).toBe('')
  expect(page.text()).toContain(zh.error.forbidden)
  expect(feedback.error).not.toHaveBeenCalled()
})

test.each(['get', 'save'])('AI 配置 HTTP 拒绝仅显示权限提示，%s 不回显技术错误', async operation => {
  replies['/ai/config/' + operation] = () => {
    throw Object.assign(new Error('private fixture'), { response: { status: 403 } })
  }
  const vm = await openAI()
  if (operation === 'save') {
    vm.form.apiKey = 'private fixture'
    await vm.handleSave()
  }
  expect(vm.ready).toBe(false)
  expect(vm.form.apiKey).toBe('')
  expect(page.text()).toContain(zh.error.forbidden)
  expect(page.text()).not.toContain('private fixture')
  expect(feedback.error).not.toHaveBeenCalled()
})

test.each([
  ['fetch', 'fetchModelsFailed'], ['test', 'connectionFailed'], ['save', 'saveFailed']
])('AI 配置 %s 失败仅使用本地化提示，不回显错误正文', async (action, key) => {
  const vm = await openAI()
  const error = new Error('private fixture')
  vm.form.apiKey = 'synthetic-draft'
  if (action === 'fetch') {
    fetchModels.mockRejectedValueOnce(error)
    await vm.handleFetchModels()
  } else if (action === 'test') {
    testConnection.mockRejectedValueOnce(error)
    await vm.handleTest()
  } else {
    replies['/ai/config/save'] = () => { throw error }
    await vm.handleSave()
  }
  if (action === 'save') expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.aiConfig[key], 'ai-settings')
  else expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.aiConfig[key])
  expect(vm.ready).toBe(true)
  expect(vm.form.apiKey).toBe('synthetic-draft')
})

test.each(['成功', '冲突', '失败'])('AI 保存回执返回前锁定密钥和清除选项，按结果处理草稿 · %s', async outcome => {
  replies['/ai/config/get'] = aiSettings({ hasApiKey: true })
  const vm = await openAI()
  const field = () => page.get('input[autocomplete="new-password"]')
  const clear = () => page.get('input[type="checkbox"]')
  await field().setValue('synthetic-draft')
  const delay = Promise.withResolvers()
  replies['/ai/config/save'] = delay.promise
  replies['/ai/config/get'] = aiSettings({ revision: aiVersion, hasApiKey: true })
  const pending = vm.handleSave()
  await flushPromises()
  expect(vm.saving).toBe(true)
  expect(field().element.disabled).toBe(true)
  expect(clear().element.disabled).toBe(true)
  await vm.handleSave()
  expect(calls('/ai/config/save')).toHaveLength(1)
  delay.resolve(outcome === '成功' ? aiReceipt() : { code: outcome === '冲突' ? 409 : 500 })
  await pending
  await flushPromises()
  expect(vm.saving).toBe(false)
  expect(calls('/ai/config/get')).toHaveLength(outcome === '成功' ? 2 : 1)
  expect(feedback.success).toHaveBeenCalledTimes(outcome === '成功' ? 1 : 0)
  expect(vm.form.apiKey).toBe(outcome === '失败' ? 'synthetic-draft' : '')
  if (outcome === '冲突') {
    expect(vm.ready).toBe(false)
    expect(page.find('form').exists()).toBe(false)
    expect(page.text()).toContain(zh.aiConfig.saveConflict)
  } else {
    expect(vm.ready).toBe(true)
    expect(field().element.disabled).toBe(false)
    expect(clear().element.disabled).toBe(false)
  }
})

test('AI 保存成功后不等待回读即清空输入密钥', async () => {
  const vm = await openAI()
  const readback = Promise.withResolvers()
  replies['/ai/config/save'] = aiReceipt()
  replies['/ai/config/get'] = readback.promise
  vm.form.apiKey = 'synthetic-draft'
  const job = vm.handleSave()
  await flushPromises()
  expect(vm.loading).toBe(true)
  expect(vm.form.apiKey).toBe('')
  await vm.handleSave()
  expect(calls('/ai/config/save')).toHaveLength(1)
  expect(feedback.success).not.toHaveBeenCalled()
  readback.resolve({ code: 403 })
  await job
  expect(page.text()).toContain(zh.error.forbidden)
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each(['地址', '协议', '清除后撤销'])('AI 设置切换%s后下一份密钥不沿用显示状态', async kind => {
  replies['/ai/config/get'].data.hasApiKey = true
  const vm = await openAI()
  const field = () => page.get('input[autocomplete="new-password"]')
  expect(field().element.type).toBe('password')
  await field().setValue('fixture-local')
  await page.get('.el-input__password').trigger('click')
  expect(field().element.type).toBe('text')
  if (kind === '清除后撤销') {
    const clear = page.get('input[type="checkbox"]')
    await clear.setValue(true)
    expect(field().element.disabled).toBe(true)
    await clear.setValue(false)
  } else if (kind === '地址') vm.form.baseUrl = 'https://other.invalid'
  else vm.form.protocol = 'anthropic'
  await flushPromises()
  expect(vm.form.apiKey).toBe('')
  await field().setValue('fixture-next')
  expect(field().element.type).toBe('password')
  expect(calls('/ai/config/save')).toEqual([])
  expect(fetchModels).not.toHaveBeenCalled()
  expect(testConnection).not.toHaveBeenCalled()
})
