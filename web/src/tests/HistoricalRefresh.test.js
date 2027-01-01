import { afterEach, expect, test, vi } from 'vitest'
import { h, reactive, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { providePageRefresh } from '@/composables/usePageRefresh'
import zh from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import { getReportDetail } from '@/api/report'
import { policy as config, stubs } from './mcpFixtures'

const user = reactive({
  loginRevision: 1, token: 'fixture', userId: 'a', loginSessionId: 'first',
  role: 'admin', canAccess: () => true, isCurrentLogin: () => true
})
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/api/report', () => ({ getReportDetail: vi.fn() }))
vi.mock('vue-router', () => ({
  onBeforeRouteLeave: vi.fn(), useRouter: () => ({ push: vi.fn() }),
  useRoute: () => ({ query: { kind: 'task', taskId: 'scan', versionId: 'saved' } })
}))

let page
const global = {
  plugins: [ElementPlus, createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })],
  stubs: { ElDatePicker: true, ...stubs }
}
afterEach(() => {
  page?.unmount()
  page = undefined
  vi.resetAllMocks()
})

test('6879e7d 配置读取中断后重试，恢复已应用的审计筛选和页码', async () => {
  const { default: Management } = await import('@/views/settings/MCPManagement.vue')
  const { default: Records } = await import('@/views/settings/mcp/MCPRecords.vue')
  const row = { id: 'fixture', at: 1700000000, action: 'auth', outcome: 'denied', actor: 'example' }
  let offline = false
  request.post.mockImplementation(async path => {
    if (path === '/mcp/config/get') return offline ? { code: 500 } : config
    if (path === '/mcp/audit/list') return { code: 0, total: 11, list: [row] }
    throw new Error('unexpected request')
  })
  page = mount(Management, { global })
  await flushPromises()
  page.vm.audit = true
  await flushPromises()
  const records = page.getComponent(Records).vm
  records.query = { outcome: 'denied' }
  records.search()
  await flushPromises()
  await records.load(2)
  const applied = ['/mcp/audit/list', { outcome: 'denied', page: 2, pageSize: 10 }]
  expect(request.post.mock.lastCall).toEqual(applied)
  records.query.outcome = 'error'
  offline = true
  await page.vm.refresh()
  await flushPromises()
  expect(page.findComponent(Records).exists()).toBe(false)
  offline = false
  await page.vm.refresh()
  await flushPromises()
  expect(request.post.mock.lastCall).toEqual(applied)
  expect(page.getComponent(Records).vm.query.outcome).toBe('denied')
})

test('从布局刷新已保存的任务报告时必须重读原版本', async () => {
  const { default: Report } = await import('@/views/Report.vue')
  const data = {
    kind: 'task', source: 'current', versionId: 'saved', taskId: 'scan', status: 'SUCCESS',
    taskName: '复核', vulCount: 0, assetCount: 0, dirScanCount: 0
  }
  getReportDetail.mockResolvedValue({ code: 0, data })
  // Use the real layout provider. As in MainLayout, pages without a reader
  // are remounted on refresh. Assert the resulting reads, not hook registration.
  let refresh
  page = mount({
    setup() {
      const key = ref(0)
      const read = providePageRefresh()
      refresh = async () => { if (!await read()) key.value++ }
      return () => h(Report, { key: key.value })
    }
  }, { global })
  await flushPromises()
  expect(page.get('.version-info').text()).toContain('saved')
  await refresh()
  await flushPromises()
  expect(getReportDetail.mock.calls).toEqual(Array(2).fill([{ taskId: 'scan', versionId: 'saved' }]))
  expect(page.get('.version-info').text()).toContain('saved')
})
