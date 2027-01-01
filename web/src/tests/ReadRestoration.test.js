import { beforeEach, afterEach, expect, test, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import SubfinderConfig from '@/views/settings/SubfinderConfig.vue'
import ProTable from '@/components/common/ProTable.vue'
import request from '@/api/request'
import { fetchAllPages } from '@/utils/pagedRequest'

vi.mock('@/stores/user', () => ({ useUserStore: () => ({
  isAdmin: true, canAccess: path => path === '/settings-subfinder', isCurrentLogin: () => true
}) }))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }), useRouter: () => ({}) }))
const catalog = { code: 0, list: [{ provider: 'fixture', name: '合成记录' }] }
const state = { provider: 'fixture', keys: ['****'], status: 'disable', revision: 'original' }
const normal = { code: 0, list: [state] }
const old = { id: 'sample', name: '旧记录' }
const page = { code: 0, list: [old], total: 1 }
const invalid = [
  ['业务失败', { ...page, code: 500 }], ['内层失败', { ...page, data: { ...page, code: 500 } }],
  ['记录缺失', { code: 0 }], ['空记录', { code: 0, list: [null], total: 1 }],
  ['错误总数', { ...page, total: 0 }]
]
let wrapper
async function render(component, props = {}) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  wrapper = mount(component, { props, global: { plugins: [ElementPlus, i18n] } })
  await flushPromises()
  return wrapper.vm
}
beforeEach(() => { request.post.mockReset() })
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  document.body.innerHTML = ''
})

test.each([
  ['次级失败', { code: 503 }], ['嵌套拒绝', { ...normal, data: { ...normal, code: 403 } }],
  ['列表缺失', { code: 0 }], ['状态不明', { code: 0, list: [{ ...state, status: 'other' }] }],
  ['重复记录', { code: 0, list: [state, state] }], ['未读完', { ...normal, hasMore: true }],
  ['缺少版本号', { code: 0, list: [{ ...state, revision: undefined }] }],
  ['空密钥记录缺少版本号', { code: 0, list: [{ ...state, revision: ' ', keys: [] }] }],
  ['包含未脱敏值', { code: 0, list: [{ ...state, keys: ['unmasked-sample'] }] }]
])('配置列表%s时不回填默认值，重试后才恢复编辑', async (_, response) => {
  request.post.mockResolvedValueOnce(catalog).mockResolvedValueOnce(response)
    .mockResolvedValueOnce(catalog).mockResolvedValueOnce(normal)
  const vm = await render(SubfinderConfig)
  expect(wrapper.find('table').exists()).toBe(false)
  expect(wrapper.html()).not.toContain('unmasked-sample')
  await vm.saveSubfinderProvider({ ...state, configured: true })
  expect(request.post).toHaveBeenCalledTimes(2)
  await wrapper.get('.read-failure button').trigger('click')
  await flushPromises()
  expect(wrapper.get('.el-table__row').text()).toContain('合成记录')
  expect(wrapper.find('.read-failure').exists()).toBe(false)
  expect(request.post.mock.calls.map(([path])=>path)).toEqual(['info','list','info','list'].map(op=>'/subfinder/provider/'+op))
})

test('配置目录失败时不读第二项，重试时等到两次读取均完成才恢复', async () => {
  const gate = Promise.withResolvers()
  request.post.mockResolvedValueOnce({ ...catalog, data: { code: 500, list: [] } })
    .mockResolvedValueOnce(catalog).mockReturnValueOnce(gate.promise)
  await render(SubfinderConfig)
  expect(request.post).toHaveBeenCalledOnce()
  await wrapper.get('.read-failure button').trigger('click')
  await flushPromises()
  expect(wrapper.find('.el-table').exists()).toBe(false)
  gate.resolve({ code: 0, list: [] })
  await flushPromises()
  expect(wrapper.get('.el-table__row').text()).toContain('合成记录')
})

const props = { api:'/fixture/list',columns:[{label:'记录',prop:'name'}], syncUrl:false }
test.each(invalid)('列表%s后隐藏旧行、禁止导出且可以原地重试', async (_, response) => {
  request.post.mockResolvedValueOnce(page).mockResolvedValueOnce(response)
    .mockResolvedValueOnce({ code: 0, data: page })
  const vm = await render(ProTable, props)
  expect(vm.queryReady).toBe(true)
  await vm.loadData()
  await flushPromises()
  expect(vm.queryReady).toBe(false)
  expect(vm.tableData).toEqual([])
  expect(wrapper.text()).not.toContain('旧记录')
  expect(wrapper.find('.el-table__empty-block').exists()).toBe(false)
  expect(await vm.fetchAllExportRows()).toBe(null)
  await wrapper.get('.table-request-state button').trigger('click')
  await flushPromises()
  expect(vm.queryReady).toBe(true)
  expect(wrapper.text()).toContain('旧记录')
})
test('嵌套失权会清除行并隐藏操作', async () => {
  request.post.mockResolvedValueOnce({ ...page, data: { ...page, code: 403 } })
  const vm = await render(ProTable, props)
  expect(vm.queryReady).toBe(false)
  expect(wrapper.find('.table-request-state button').exists()).toBe(false)
  expect(wrapper.text()).not.toContain('旧记录')
})
test.each([...invalid, ['页码不符',{ ...page, page: 1 }], ['总数变更', { ...page, total: 3 }]])(
  '跨页读取%s不允许交付部分内容', async (_, response) => {
    request.post.mockResolvedValueOnce({ ...page, total: 2 })
      .mockResolvedValueOnce({ ...response, total:response.total===1 ? 2 : response.total })
    await expect(fetchAllPages('/fixture/list', n=>({page:n}), 1)).rejects.toThrow()
    expect(request.post).toHaveBeenCalledTimes(2)
  })
