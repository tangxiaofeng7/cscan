import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import JSFinderView from '@/components/asset/JSFinderView.vue'
import VulView from '@/components/asset/VulView.vue'
import request from '@/api/request'
import { updateVulStatus } from '@/api/asset'

vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/fixture', query: { view: 'global', tab: 'vuln' } }),
  useRouter: () => ({ replace: vi.fn().mockResolvedValue(undefined) })
}))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/stores/user', () => ({ useUserStore: () => ({
  isAdmin: true, canAccess: (path, adminOnly) => path === '/asset-management/space-search' && adminOnly === true
}) }))
vi.mock('@/api/asset', () => ({ updateVulStatus: vi.fn() }))

let wrapper, i18n
beforeEach(() => {
  request.post.mockReset().mockResolvedValue({ code: 0, total: 1, list: [{ id: 'a' }] })
  updateVulStatus.mockReset()
  for (const method of ['error', 'success', 'warning', 'info']) {
    vi.spyOn(feedback, method).mockImplementation(() => {})
  }
})
afterEach(() => {
  wrapper?.unmount()
  vi.restoreAllMocks()
})

async function show(component, props = {}, locale = 'zh-CN') {
  i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  wrapper = mount(component, {
    props: { syncUrl: false, ...props },
    global: {
      plugins: [i18n, ElementPlus],
      stubs: {
        ElTable: true,
        ElDrawer: { props: ['modelValue'], template: '<aside v-if="modelValue"><slot /></aside>' }
      }
    }
  })
  await flushPromises()
  request.post.mockClear()
  return wrapper.vm
}

test('风险详情修复提示 · 仅显示返回的纯文本和截断提醒，切换语言无需重新请求', async () => {
  const vm = await show(VulView)
  const remediation = '请安装维护更新。\n<b>核对版本</b>'
  request.post.mockResolvedValueOnce({ code: 0, data: {
    id: 'a', remediation, evidence: { responseTruncated: true }
  } })
  await vm.showDetail({ id: 'a' })
  const drawer = wrapper.get('aside')
  expect(drawer.text()).toContain('修复建议')
  expect(drawer.get('.remediation').element.textContent).toBe(remediation)
  expect(drawer.get('.remediation').find('b').exists()).toBe(false)
  expect(drawer.get('[role="alert"]').text()).toContain('响应内容已截断')
  i18n.global.locale.value = 'en-US'
  await flushPromises()
  expect(drawer.text()).toContain('Remediation')
  expect(drawer.get('[role="alert"]').text()).toContain('response was truncated')
  expect(request.post).toHaveBeenCalledExactlyOnceWith('/vul/detail', { id: 'a' })
})

test.each([
  ['字段为空', { code: 0, data: { id: 'b', remediation: '  ', evidence: { responseTruncated: false } } }],
  ['类型异常', { code: 0, data: { id: 'b', remediation: { note: 'private' }, evidence: { responseTruncated: 'true' } } }],
  ['原记录已切换', { code: 0, data: { id: 'a', remediation: 'private' } }],
  ['读取失败', { code: 500, data: { id: 'b', remediation: 'private' } }],
  ['访问被拒绝', { code: 403, data: { id: 'b', remediation: 'private' } }]
])('风险详情修复提示 · %s 时不沿用上一条或列表摘要', async (_, result) => {
  const vm = await show(VulView)
  request.post.mockResolvedValueOnce({ code: 0, data: {
    id: 'a', remediation: 'first', evidence: { responseTruncated: true }
  } }).mockResolvedValueOnce(result)
  await vm.showDetail({ id: 'a' })
  expect(wrapper.get('aside').text()).toContain('first')
  await vm.showDetail({ id: 'b', remediation: 'summary', evidence: { responseTruncated: true } })
  await flushPromises()
  expect(wrapper.find('.remediation').exists()).toBe(false)
  expect(wrapper.text()).not.toMatch(/修复建议|响应内容已截断|private|summary|first/)
})

test.each(['js', 'sensitive'])('证据详情只显示最后选择，关闭后丢弃迟到响应 %s', async mode => {
  const vm = await show(JSFinderView, { mode })
  const first = Promise.withResolvers()
  request.post.mockReturnValueOnce(first.promise).mockResolvedValueOnce({ code: 0, data: { id: 'b', response: 'new' } })
  const old = vm.showDetail({ id: 'a' })
  await vm.showDetail({ id: 'b' })
  first.resolve({ code: 0, data: { id: 'a', response: 'stale' } })
  await old
  expect(vm.currentVul.id).toBe('b')
  expect(wrapper.get('aside').text()).toContain('new')
  const reply = Promise.withResolvers()
  request.post.mockReturnValueOnce(reply.promise)
  const late = vm.showDetail({ id: 'c' })
  vm.detailVisible = false
  reply.resolve({ code: 0, data: { id: 'c' } })
  await late
  expect(vm.detailVisible).toBe(false)
})

test.each([500, 403, 'offline', 'wrong-id'])('证据详情获取失败提示并重试原记录 %s', async error => {
  const vm = await show(JSFinderView)
  if (error === 'offline') request.post.mockRejectedValueOnce(new Error('offline'))
  else if (error === 'wrong-id') request.post.mockResolvedValueOnce({ code: 0, data: { id: 'b', result: 'foreign' } })
  else request.post.mockRejectedValueOnce({ response: { status: error } })
  await vm.showDetail({ id: 'a', vulName: 'summary' })
  const drawer = wrapper.get('aside')
  expect(drawer.text()).not.toContain('foreign')
  if (error === 403) {
    expect(drawer.text()).not.toContain('summary')
    expect(drawer.text()).toContain(zh.asset.attackSurface.dataForbidden)
  } else expect(drawer.text()).toContain('详情读取失败')
  request.post.mockResolvedValueOnce({ code: 0, data: { id: 'a', result: 'confirmed' } })
  await drawer.get('button').trigger('click')
  await flushPromises()
  expect(request.post.mock.calls.at(-1).slice(0, 2)).toEqual(['/jsfinder/detail', { id: 'a' }])
  expect(drawer.text()).toContain('confirmed')
  expect(drawer.find('.el-alert').exists()).toBe(false)
})

test.each([['风险', VulView], ['JS', JSFinderView]])('匹配规则标签随语言切换且仅出现一次 %s', async (_, component) => {
  const vm = await show(component)
  request.post.mockResolvedValueOnce({ code: 0, data: { id: 'a', source: 'jsfinder', matcherName: 'JS Email Regex' } })
  await vm.showDetail({ id: 'a' })
  for (const [locale, messages] of [['en-US', en], ['zh-CN', zh]]) {
    i18n.global.locale.value = locale
    await flushPromises()
    const text = wrapper.get('.matcher-description').text()
    expect(text.split(messages.vul.matcherDetailRegex + ':')).toHaveLength(2)
    if (locale === 'en-US') expect(text).not.toContain('正则')
  }
})

test.each(['handleMarkFixed', 'handleReopen'])('人工处置同一记录连点仅提交一次，其他记录可独立保存 %s', async action => {
  request.post.mockImplementation(async () => ({ code: 0, total: 2, list: [{ id: 'a' }, { id: 'b' }] }))
  const vm = await show(VulView)
  const save = Promise.withResolvers()
  updateVulStatus.mockReturnValue(save.promise)
  const [a, b] = vm.proTableRef.tableData
  const calls = Array.from({ length: 5 }, () => vm[action](a))
  calls.push(vm[action](b))
  expect(updateVulStatus.mock.calls.map(([data]) => data.ids)).toEqual([['a'], ['b']])
  save.resolve({ code: 0, updated: 1 })
  await Promise.all(calls)
  expect(feedback.success).toHaveBeenCalledTimes(2)
  await flushPromises()
  await vm[action](vm.proTableRef.tableData[0])
  expect(updateVulStatus).toHaveBeenCalledTimes(3)
})

test.each(['fixed', 'open', 'missing'])('人工处置未改动时核实最新状态再反馈 %s', async status => {
  const vm = await show(VulView)
  updateVulStatus.mockResolvedValue({ code: 0, updated: 0 })
  request.post.mockResolvedValueOnce(status === 'missing' ? { code: 404 } : { code: 0, data: { id: 'a', status } })
  await vm.handleMarkFixed(vm.proTableRef.tableData[0])
  expect(request.post.mock.calls[0].slice(0, 2)).toEqual(['/vul/detail', { id: 'a' }])
  expect(request.post).toHaveBeenCalledWith('/vul/list', expect.any(Object))
  if (status === 'fixed') {
    expect(feedback.info).toHaveBeenCalledWith(i18n.global.t('vul.statusAlready', { status: zh.vul.statusFixed }))
  } else expect(feedback.warning).toHaveBeenCalledWith(zh.vul.statusUnconfirmed)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
})

test.each([['zh-CN', zh], ['en-US', en]])('风险导出确认只显示本地化筛选名称 %s', async (locale, messages) => {
  const vm = await show(VulView, { initialStatus: 'openHigh', appliedFilters: { reverifyStatus: 'still_vuln' } }, locale)
  const confirm = vi.spyOn(ElMessageBox, 'confirm').mockRejectedValue('cancel')
  await vm.handleExport('csv')
  const prompt = confirm.mock.calls[0][0]
  expect(prompt).toContain(messages.dashboard.criticalRisks)
  expect(prompt).toContain(messages.vul.statusOpen)
  expect(prompt).toContain(messages.vul.reverifyStatus)
  expect(prompt).toContain(messages.vul.reverifyConclusionStillVuln)
  expect(prompt).not.toMatch(/criticalOrHigh|status =|true|still_vuln|reverifyStatus/)
  expect(request.post).not.toHaveBeenCalled()
})
