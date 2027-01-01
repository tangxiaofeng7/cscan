import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import ProTable from '@/components/common/ProTable.vue'
import request from '@/api/request'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'

vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace: vi.fn() }) }))
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

const path = '/asset-management/space-search'
const list = '/vul/list'
const batch = '/vul/batchDelete'
const clear = '/vul/clear/review'
const preview = { code: 0, count: 2, deletedCount: 0, retainedEvents: 3, previewId: 'a'.repeat(64) }
const calls = url => request.post.mock.calls.filter(([key]) => key === url)
const batchButton = '.pro-table-batch-toolbar .el-button--danger'
const globalButton = '.global-clear'
let wrapper, user, route, confirm

beforeEach(() => {
  route = reactive({ path, fullPath: path + '?view=global&tab=vuln', query: { view: 'global', tab: 'vuln' } })
  user = reactive({
    isAdmin: true, granted: true, userId: 'owner', loginRevision: 1,
    canAccess: (menu, adminOnly) => user.granted && menu === path && adminOnly === true
  })
  request.post.mockReset().mockImplementation(async url => {
    if (url === list) return { code: 0, list: [{ id: 'first' }, { id: 'second' }], total: 2 }
    throw new Error('Unexpected request')
  })
  confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  for (const method of ['success', 'error', 'warning', 'info']) vi.spyOn(feedback, method).mockImplementation(() => {})
})

afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  vi.restoreAllMocks()
})

async function show(selected = false, locale = 'zh-CN') {
  const i18n = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
  wrapper = mount(ProTable, {
    props: { api: list, batchDeleteApi: batch, globalClearApi: clear, recordLabel: 'Risk', selection: true, syncUrl: false },
    global: { plugins: [i18n, ElementPlus], stubs: { ElTable: true } }
  })
  await flushPromises()
  if (selected) wrapper.vm.selectedRows = [...wrapper.vm.tableData]
  await wrapper.vm.$nextTick()
  return wrapper.vm
}

async function click(selector) {
  await wrapper.get(selector).trigger('click')
  await flushPromises()
}

function expectSilent() {
  for (const method of ['success', 'error', 'warning', 'info']) expect(feedback[method]).not.toHaveBeenCalled()
}

test.each(['isAdmin', 'granted'])('缺少管理权限时隐藏删除与全局清理且无法捕获可操作记录 %s', async field => {
  user[field] = false
  const vm = await show()
  expect(wrapper.find(batchButton).exists()).toBe(false)
  expect(wrapper.find(globalButton).exists()).toBe(false)
  expect(vm.captureRecord(vm.tableData[0]).current()).toBe(false)
  expect(request.post).toHaveBeenCalledOnce()
})

test('单条删除操作仅接受当前页唯一且未替换的记录，重读后原确认失效', async () => {
  const vm = await show()
  const a = vm.captureRecord(vm.tableData[0])
  expect(a.current()).toBe(true)
  expect(vm.captureRecord({ id: a.id }).current()).toBe(false)
  vm.tableData[1].id = a.id
  expect(a.current()).toBe(false)
  await vm.loadData()
  expect(a.current()).toBe(false)
  expect(vm.captureRecord(vm.tableData[0]).current()).toBe(true)
})

test.each(['权限撤回又恢复', '更换账号', '重新登录', '同编号行替换', '筛选变化'])('批量删除确认期间%s不提交', async action => {
  const vm = await show(true)
  const gate = Promise.withResolvers()
  confirm.mockReturnValueOnce(gate.promise)
  await click(batchButton)
  expect(confirm).toHaveBeenCalledOnce()
  if (action === '权限撤回又恢复') {
    user.granted = false
    user.granted = true
  }
  if (action === '更换账号') user.userId = 'next'
  if (action === '重新登录') user.loginRevision++
  if (action === '同编号行替换') vm.tableData[0] = { id: 'first' }
  if (action === '筛选变化') vm.searchForm.keyword = 'other'
  gate.resolve('confirm')
  await flushPromises()
  expect(calls(batch)).toEqual([])
  expect(wrapper.emitted('data-changed')).toBeUndefined()
  expect(feedback.success).not.toHaveBeenCalled()
  if (action === '更换账号' || action === '重新登录' || action === '权限撤回又恢复') {
    expect(vm.tableData).toEqual([])
    expect(vm.queryReady).toBe(false)
    expectSilent()
  }
})

test.each([
  [{ code: 0 }, 'warning', zh.common.deleteUnconfirmed],
  [{ code: 0, deletedCount: 1, requestedCount: 2 }, 'warning', zh.common.deleteUnconfirmed],
  [{ code: 0, deletedCount: 2, requestedCount: 3 }, 'warning', zh.common.deleteUnconfirmed],
  [{ code: 0, deletedCount: 2, requestedCount: 2, data: { code: 403 } }, 'error', zh.error.forbidden],
  [{ code: 207, msg: 'private 1/2' }, 'warning', zh.common.deleteUnconfirmed],
  [{ code: 207, msg: '已确认删除 1/2 条，请核对' }, 'warning', '已确认删除 1/2 条'],
  [{ code: 500, deletedCount: 1, requestedCount: 2 }, 'warning', '已确认删除 1/2 条'],
  [{ code: 0, deletedCount: 2, requestedCount: 2 }, 'success', zh.common.deleteSuccess]
])('批量删除仅按核实过的数量反馈并重读一次 %#', async (receipt, kind, message) => {
  await show(true)
  request.post.mockResolvedValueOnce(receipt)
  await click(batchButton)
  expect(calls(batch)).toEqual([[batch, { ids: ['first', 'second'] }, { silentError: true }]])
  expect(feedback[kind]).toHaveBeenCalledWith(expect.stringContaining(message))
  expect(feedback.success).toHaveBeenCalledTimes(kind === 'success' ? 1 : 0)
  expect(calls(list)).toHaveLength(2)
  expect(wrapper.emitted('data-changed')).toHaveLength(1)
})

test.each([
  { ...preview, data: { code: 403 } }, { ...preview, count: -1 }, { ...preview, retainedEvents: -1 },
  { ...preview, deletedCount: 2 }, { ...preview, previewId: 'invalid' }, { code: 500, msg: 'private' }
])('全局清理拒绝无效预览，不泄露错误正文或提交确认 %#', async receipt => {
  await show()
  request.post.mockResolvedValueOnce(receipt)
  await click(globalButton)
  expect(calls(clear)).toHaveLength(1)
  expect(confirm).not.toHaveBeenCalled()
  expect(feedback.error).toHaveBeenCalledOnce()
  expect(feedback.error.mock.calls[0][0]).not.toContain('private')
  expect(wrapper.emitted('data-changed')).toBeUndefined()
})

test.each(['预览', '确认', '回执'])('全局清理%s期间权限失效后不追加请求、反馈或通知', async step => {
  await show()
  const gate = Promise.withResolvers()
  if (step === '预览') request.post.mockReturnValueOnce(gate.promise)
  else request.post.mockResolvedValueOnce(preview)
  if (step === '确认') confirm.mockReturnValueOnce(gate.promise)
  if (step === '回执') request.post.mockReturnValueOnce(gate.promise)
  await click(globalButton)
  const before = request.post.mock.calls.length
  user.granted = false
  user.granted = true
  if (step === '回执') gate.reject({ response: { status: 403 }, message: 'private' })
  else gate.resolve(step === '预览' ? preview : 'confirm')
  await flushPromises()
  expect(request.post).toHaveBeenCalledTimes(before)
  expect(calls(clear)).toHaveLength(step === '回执' ? 2 : 1)
  expect(wrapper.emitted('data-changed')).toBeUndefined()
  expectSilent()
})

test.each([
  [{ code: 0, count: 2, deletedCount: 2 }, 'success', '已清理 2 条记录'],
  [{ code: 0, count: 1, deletedCount: 2 }, 'warning', zh.common.deleteUnconfirmed],
  [{ code: 0, deletedCount: 2, data: { code: 403 } }, 'error', zh.error.forbidden],
  [{ code: 409, deletedCount: 1, msg: 'private' }, 'error', '已确认删除 1/2 条'],
  [{ code: 409, deletedCount: 3, msg: 'private' }, 'warning', zh.common.deleteUnconfirmed]
])('全局清理绑定已复核的范围和数量，异常回执不显示服务端原文 %#', async (receipt, kind, message) => {
  await show()
  request.post.mockResolvedValueOnce(preview).mockResolvedValueOnce(receipt)
  await click(globalButton)
  expect(calls(clear)).toEqual([
    [clear, { scope: 'global', preview: true }, { silentError: true }],
    [clear, { scope: 'global', confirm: true, expectedCount: 2, previewId: preview.previewId }, { silentError: true }]
  ])
  expect(confirm.mock.calls[0][0]).toContain('保留 3 条处置事件')
  expect(feedback[kind]).toHaveBeenCalledWith(expect.stringContaining(message))
  expect(feedback[kind].mock.calls[0][0]).not.toContain('private')
  expect(feedback.success).toHaveBeenCalledTimes(kind === 'success' ? 1 : 0)
  expect(calls(list)).toHaveLength(2)
})

test.each([batch, clear])('%s 单条操作与批量确认互斥，确认后再次检查', async api => {
  const vm = await show(api === batch)
  const selector = api === batch ? batchButton : globalButton
  await wrapper.setProps({ recordBusy: true })
  expect(wrapper.get(selector).element.disabled).toBe(true)
  await wrapper.setProps({ recordBusy: false })
  if (api === clear) request.post.mockResolvedValueOnce(preview)
  const gate = Promise.withResolvers()
  confirm.mockReturnValueOnce(gate.promise)
  await click(selector)
  expect(vm.bulkBusy).toBe(true)
  await wrapper.setProps({ recordBusy: true })
  gate.resolve('confirm')
  await flushPromises()
  expect(calls(api)).toHaveLength(api === batch ? 0 : 1)
  expect(vm.bulkBusy).toBe(false)
  expect(wrapper.emitted('data-changed')).toBeUndefined()
})

test.each([batch, clear])('%s 提交后修改勾选仍按原操作核对当前页，不二次提交', async api => {
  const vm = await show(api === batch)
  const gate = Promise.withResolvers()
  if (api === clear) request.post.mockResolvedValueOnce(preview)
  request.post.mockReturnValueOnce(gate.promise)
  await click(api === batch ? batchButton : globalButton)
  expect(calls(api)).toHaveLength(api === batch ? 1 : 2)
  vm.selectedRows = [vm.tableData[1]]
  gate.resolve({ code: 0, requestedCount: 2, deletedCount: 2 })
  await flushPromises()
  expect(feedback.success).toHaveBeenCalledOnce()
  expect(calls(api)).toHaveLength(api === batch ? 1 : 2)
  expect(calls(list)).toHaveLength(2)
  expect(vm.selectedRows).toEqual([])
  expect(wrapper.emitted('data-changed')).toHaveLength(1)
})

test.each([batch, clear])('%s 全局已处理登录过期时不重读或提示', async api => {
  await show(api === batch)
  if (api === clear) request.post.mockResolvedValueOnce(preview)
  request.post.mockRejectedValueOnce({ sessionExpiredHandled: true, response: { status: 401 } })
  await click(api === batch ? batchButton : globalButton)
  expectSilent()
  expect(calls(list)).toHaveLength(1)
  expect(wrapper.emitted('data-changed')).toBeUndefined()
})

test('HTTP 权限拒绝仅显示本地提示，已离开的批次不再反馈', async () => {
  await show(false, 'en-US')
  request.post.mockRejectedValueOnce({ response: { status: 403 }, message: 'private' })
  await click(globalButton)
  expect(feedback.error.mock.calls).toEqual([[en.error.forbidden]])
  const gate = Promise.withResolvers()
  wrapper.vm.selectedRows = [...wrapper.vm.tableData]
  await wrapper.vm.$nextTick()
  request.post.mockReturnValueOnce(gate.promise)
  await click(batchButton)
  expect(calls(batch)).toHaveLength(1)
  wrapper.unmount()
  wrapper = null
  gate.reject(new Error('private'))
  await flushPromises()
  expect(feedback.error).toHaveBeenCalledOnce()
  expect(feedback.warning).not.toHaveBeenCalled()
  expect(calls(list)).toHaveLength(1)
})
