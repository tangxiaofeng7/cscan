import { afterEach, expect, test, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import Fingerprint from '@/views/Fingerprint.vue'
import Poc from '@/views/Poc.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ query: { tab } }),
  useRouter: () => ({ replace: vi.fn() })
}))

let page, tab
afterEach(() => {
  page?.unmount()
  vi.restoreAllMocks()
})

const cases = [
  ['自定义指纹删除失败', Fingerprint, 'custom', 'customFingerprints', 'handleDeleteFingerprint', '/fingerprint/delete'],
  ['配置列表删除失败 · 标签映射', Poc, 'tagMapping', 'tagMappings', 'handleDeleteTagMapping', '/poc/tagmapping/delete'],
  ['配置列表删除失败 · 自定义 POC', Poc, 'customPoc', 'customPocs', 'handleDeleteCustomPoc', '/poc/custom/delete']
]

test.each([
  ['dirscanDict', 'dirscanDicts', 'handleDeleteDirscanDict'],
  ['subdomainDict', 'subdomainDicts', 'handleDeleteSubdomainDict']
])('内置记录禁止单行删除 · %s', async (selected, rows, handler) => {
  tab = selected
  const items = [
    { id: 'builtin', name: 'a', isBuiltin: true },
    { id: 'unknown', name: 'b' },
    { id: 'custom', name: 'c', isBuiltin: false }
  ]
  request.post.mockReset().mockResolvedValue({ code: 0, list: items, total: items.length })
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  page = shallowMount(Poc, {
    global: { plugins: [createPinia(), ElementPlus, i18n], stubs: { RouterLink: true } }
  })
  await flushPromises()
  expect(page.vm[rows]).toEqual(items)
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  request.post.mockClear()
  for (const row of page.vm[rows].slice(0, 2)) await page.vm[handler](row)
  expect(confirm).not.toHaveBeenCalled()
  const pending = page.vm[handler](page.vm[rows][2])
  page.vm[rows] = items.map(row => ({ ...row, isBuiltin: true }))
  await pending
  expect(confirm).toHaveBeenCalledOnce()
  expect(request.post).not.toHaveBeenCalled()
  expect(page.vm[rows].map(row => row.id)).toEqual(['builtin', 'unknown', 'custom'])
  page.vm[rows] = items
  request.post.mockResolvedValueOnce({ code: 0 })
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
  await page.vm[handler](page.vm[rows][2])
  expect(request.post.mock.calls[0][1]).toEqual({ id: 'custom' })
})

for (const [title, component, selected, rows, handler, endpoint] of cases) {
  test.each([
    ['业务拒绝', 'zh-CN', { code: 500, msg: 'private-diagnostic' }, zh.common.deleteFailed],
    ['无权限', 'en-US', { code: 403, msg: 'private-diagnostic' }, en.error.forbidden],
    ['内层拒绝', 'en-US', { code: 0, data: { code: 500, msg: 'private-diagnostic' } }, en.common.deleteFailed],
    ['连接中断', 'zh-CN', null, zh.common.deleteUnconfirmed]
  ])(title + ' · %s', async (_, locale, reply, expected) => {
    tab = selected
    const row = { id: 'fixture', name: 'local' }
    request.post.mockReset().mockImplementation(async path => {
      if (path.endsWith('/list')) return { code: 0, list: [row], total: 1 }
      if (path.endsWith('/categories')) return { code: 0, categories: [] }
      throw new Error('Unexpected fixture request')
    })
    const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
    page = shallowMount(component, {
      global: { plugins: [createPinia(), ElementPlus, i18n], stubs: { RouterLink: true } }
    })
    await flushPromises()
    const showError = vi.spyOn(feedback, 'error').mockImplementation(() => {})
    const success = vi.spyOn(feedback, 'success').mockImplementation(() => {})
    vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
    expect(page.vm[rows]).toEqual([row])
    request.post.mockClear()
    if (reply) request.post.mockResolvedValueOnce(reply)
    else request.post.mockRejectedValueOnce(new Error('private-diagnostic'))
    await page.vm[handler](page.vm[rows][0])
    await flushPromises()
    expect(request.post).toHaveBeenCalledExactlyOnceWith(endpoint, { id: row.id })
    expect(showError).toHaveBeenCalledExactlyOnceWith(expected)
    expect(success).not.toHaveBeenCalled()
    expect(page.vm[rows]).toEqual([row])
  })
}
