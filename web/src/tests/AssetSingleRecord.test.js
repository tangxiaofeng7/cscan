import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import request from '@/api/request'
import { updateVulStatus } from '@/api/asset'
import DirScanView from '@/components/asset/DirScanView.vue'
import VulView from '@/components/asset/VulView.vue'

let user, wrapper, confirm
vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ path: '/asset-management/space-search', query: {} }),
  useRouter: () => ({ replace: vi.fn() })
}))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/api/asset', () => ({ updateVulStatus: vi.fn() }))

beforeEach(() => {
  user = reactive({
    userId: 'first', role: 'admin', isAdmin: true, loginRevision: 1,
    canAccess: (path, admin) => path === '/asset-management/space-search' && admin === true
  })
  request.post.mockReset().mockImplementation(async path => {
    if (path.endsWith('/list')) return { code: 0, total: 1, list: [{ id: 'a', status: 'open', vulName: 'A' }] }
    if (path === '/vul/stat') return { code: 0 }
    throw new Error('Unexpected request')
  })
  updateVulStatus.mockReset()
  confirm = vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  for (const method of ['success', 'info', 'warning', 'error']) vi.spyOn(feedback, method).mockImplementation(() => {})
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  vi.restoreAllMocks()
})

async function show(component = VulView) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  wrapper = mount(component, {
    props: { syncUrl: false },
    global: { plugins: [i18n, ElementPlus], stubs: {
      ElTable: true,
      AppDrawer: { props: ['modelValue'], template: '<aside v-if="modelValue"><slot/><slot name="footer"/></aside>' }
    } }
  })
  await flushPromises()
  request.post.mockClear()
  const vm = wrapper.vm
  const table = vm.proTableRef
  expect(table.queryReady).toBe(true)
  return { vm, table, row: table.tableData[0] }
}

describe.each([
  ['目录', DirScanView, '/dirscan/result/delete', { code: 0 }],
  ['风险', VulView, '/vul/delete', { code: 0, deletedCount: 1, requestedCount: 1 }]
])('%s单条删除', (_, component, path, receipt) => {
  test('无菜单权限不能删除或处置', async () => {
    user.canAccess = () => false
    const { vm, row } = await show(component)
    await vm.handleDelete(row)
    if (component === VulView) {
      await vm.handleMarkFixed(row)
      vm.handleOperation('accepted', row)
      expect(vm.decisionDialog.visible).toBe(false)
    }
    expect(confirm).not.toHaveBeenCalled()
    expect(request.post).not.toHaveBeenCalled()
    expect(updateVulStatus).not.toHaveBeenCalled()
  })

  test.each(['换行', '换页', '重新登录', '撤回后重新授权'])('确认时%s不再提交', async change => {
    const { vm, table, row } = await show(component)
    const prompt = Promise.withResolvers()
    confirm.mockReturnValueOnce(prompt.promise)
    const work = vm.handleDelete(row)
    await vm.handleDelete(row)
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(table.$props.recordBusy).toBe(true)
    if (change === '换行') row.id = 'b'
    if (change === '换页') await table.loadData()
    if (change === '重新登录') user.loginRevision++
    if (change === '撤回后重新授权') {
      user.isAdmin = false
      user.isAdmin = true
    }
    prompt.resolve('confirm')
    await work
    expect(request.post.mock.calls.map(call => call[0])).not.toContain(path)
    expect(wrapper.emitted('data-changed')).toBeUndefined()
  })

  test('只允许当前唯一行，提交期间不能再次删除，确认成功才刷新', async () => {
    const { vm, row, table } = await show(component)
    await vm.handleDelete({ ...row })
    table.tableData.push({ ...row })
    await vm.handleDelete(row)
    table.tableData.pop()
    expect(confirm).not.toHaveBeenCalled()
    const save = Promise.withResolvers()
    request.post.mockReturnValueOnce(save.promise)
    const work = vm.handleDelete(row)
    await flushPromises()
    await vm.handleDelete(row)
    expect(request.post).toHaveBeenCalledExactlyOnceWith(path, { id: 'a' }, { silentError: true })
    save.resolve(receipt)
    await work
    expect(feedback.success).toHaveBeenCalledWith(zh.common.deleteSuccess)
    expect(wrapper.emitted('data-changed')).toHaveLength(1)
  })

  test('上次登录的回执不能刷新列表或解除新请求的锁', async () => {
    const { vm, table, row } = await show(component)
    const old = Promise.withResolvers()
    request.post.mockReturnValueOnce(old.promise)
    const first = vm.handleDelete(row)
    await flushPromises()
    user.loginRevision++
    await table.loadData()
    const next = Promise.withResolvers()
    request.post.mockClear().mockReturnValueOnce(next.promise)
    const second = vm.handleDelete(table.tableData[0])
    await flushPromises()
    old.resolve(receipt)
    await first
    await vm.handleDelete(table.tableData[0])
    expect(request.post).toHaveBeenCalledExactlyOnceWith(path, { id: 'a' }, { silentError: true })
    expect(feedback.success).not.toHaveBeenCalled()
    expect(wrapper.emitted('data-changed')).toBeUndefined()
    next.resolve(receipt)
    await second
    expect(feedback.success).toHaveBeenCalledTimes(1)
  })

  test('外层成功不能覆盖内层拒绝，拒绝原因只展示本地文案', async () => {
    const { vm, row } = await show(component)
    request.post.mockResolvedValueOnce({ ...receipt, data: { code: 403, msg: 'private' } })
    await vm.handleDelete(row)
    expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.error.forbidden)
    expect(feedback.success).not.toHaveBeenCalled()
    expect(wrapper.emitted('data-changed')).toBeUndefined()
  })
})

test('批量删除和单条操作互斥，取消后恢复操作', async () => {
  const { vm, row, table } = await show()
  table.selectedRows = [row]
  await flushPromises()
  const batch = wrapper.get('.batch-left button.el-button--danger')
  const prompt = Promise.withResolvers()
  confirm.mockReturnValueOnce(prompt.promise)
  await batch.trigger('click')
  expect(table.bulkBusy).toBe(true)
  await vm.handleDelete(row)
  await vm.handleMarkFixed(row)
  vm.handleOperation('false_positive', row)
  expect(vm.decisionDialog.visible).toBe(false)
  expect(updateVulStatus).not.toHaveBeenCalled()
  expect(confirm).toHaveBeenCalledTimes(1)
  prompt.reject('cancel')
  await flushPromises()
  expect(table.bulkBusy).toBe(false)
  vm.handleOperation('false_positive', row)
  await flushPromises()
  expect(vm.decisionDialog.visible).toBe(true)
  expect(batch.element.disabled).toBe(true)
  await batch.trigger('click')
  expect(confirm).toHaveBeenCalledTimes(1)
  expect(request.post).not.toHaveBeenCalled()
})

test.each(['id', 'status'])('弹窗打开后原记录 %s 变化，立即清空表单', async field => {
  const { vm, row } = await show()
  vm.handleOperation('false_positive', row)
  await flushPromises()
  await wrapper.get('textarea').setValue('old-reason')
  const form = wrapper.get('form')
  row[field] = 'changed'
  await form.trigger('submit')
  expect(wrapper.find('textarea').exists()).toBe(false)
  expect(updateVulStatus).not.toHaveBeenCalled()
})

test.each([
  { code: 0 }, { code: 0, deletedCount: 1, requestedCount: 2 }, { code: 500, msg: 'private' }
])('风险删除数量不明确只提示核对 %#', async receipt => {
  const { vm, row } = await show()
  request.post.mockResolvedValueOnce(receipt)
  await vm.handleDelete(row)
  expect(feedback.warning).toHaveBeenCalledWith(zh.common.deleteUnconfirmed)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(request.post.mock.calls.filter(([path]) => path === '/vul/delete')).toHaveLength(1)
})

test.each([{ code: 0, updated: '1' }, { code: 0, updated: 2 }, { code: 500, msg: 'private' }])(
  '处置异常回执不显示原始错误、不误报成功、不发起零条回读 %#', async result => {
    const { vm, row } = await show()
    updateVulStatus.mockResolvedValueOnce(result)
    await vm.handleMarkFixed(row)
    expect(feedback.success).not.toHaveBeenCalled()
    expect(feedback.warning).toHaveBeenCalledWith(zh.vul.statusUnconfirmed)
    expect(request.post.mock.calls.map(call => call[0])).not.toContain('/vul/detail')
  })

test.each(['保存中', '回读中'])('快捷处置%s切换登录丢弃旧结果', async stage => {
  const { vm, row } = await show()
  const save = Promise.withResolvers()
  if (stage === '保存中') updateVulStatus.mockReturnValueOnce(save.promise)
  else {
    updateVulStatus.mockResolvedValueOnce({ code: 0, updated: 0 })
    request.post.mockReturnValueOnce(save.promise)
  }
  const work = vm.handleMarkFixed(row)
  await flushPromises()
  if (stage === '回读中') expect(request.post).toHaveBeenCalledExactlyOnceWith('/vul/detail', { id: 'a' }, { silentError: true })
  request.post.mockClear()
  user.userId = 'second'
  save.resolve(stage === '保存中' ? { code: 0, updated: 0 } : { code: 0, data: { id: 'a', status: 'fixed' } })
  await work
  expect(request.post).not.toHaveBeenCalled()
  expect(feedback.info).not.toHaveBeenCalled()
  expect(feedback.warning).not.toHaveBeenCalled()
  expect(wrapper.emitted('data-changed')).toBeUndefined()
})

test('处置弹窗重复提交和换人后迟到的成功回执不能写入新表单', async () => {
  const { vm, table, row } = await show()
  vm.handleOperation('false_positive', row)
  await flushPromises()
  await wrapper.get('textarea').setValue('old-reason')
  const save = Promise.withResolvers()
  updateVulStatus.mockReturnValueOnce(save.promise)
  await wrapper.get('form').trigger('submit')
  await wrapper.get('form').trigger('submit')
  await vm.handleDelete(row)
  await vm.handleMarkFixed(row)
  expect(updateVulStatus).toHaveBeenCalledTimes(1)
  expect(confirm).not.toHaveBeenCalled()
  user.loginRevision++
  await flushPromises()
  expect(wrapper.find('textarea').exists()).toBe(false)
  await table.loadData()
  vm.handleOperation('false_positive', table.tableData[0])
  await flushPromises()
  expect(wrapper.get('textarea').element.value).toBe('')
  await wrapper.get('textarea').setValue('new-reason')
  save.resolve({ code: 0, updated: 1 })
  await flushPromises()
  expect(wrapper.get('textarea').element.value).toBe('new-reason')
  expect(feedback.success).not.toHaveBeenCalled()
  expect(wrapper.emitted('data-changed')).toBeUndefined()
})

test.each(['current', 'other'])('处置弹窗拒绝回执脱敏，零条回读校验处置依据 %s', async remark => {
  const { vm, row } = await show()
  vm.handleOperation('false_positive', row)
  await flushPromises()
  await wrapper.get('textarea').setValue('current')
  updateVulStatus.mockResolvedValueOnce({ code: 0, data: { code: 400, msg: 'private' } })
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.vul.statusUpdateFailed)
  expect(wrapper.get('textarea').element.value).toBe('current')
  updateVulStatus.mockResolvedValueOnce({ code: 0, updated: 0 })
  request.post.mockResolvedValueOnce({ code: 0, data: { id: 'a', status: 'false_positive', disposition: { remark } } })
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  if (remark === 'current') expect(feedback.info).toHaveBeenCalledTimes(1)
  else expect(feedback.warning).toHaveBeenCalledWith(zh.vul.statusUnconfirmed)
  expect(feedback.success).not.toHaveBeenCalled()
})
