import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { nextTick, reactive, toRaw } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import zh from '@/i18n/locales/zh-CN.json'
import AssetInventoryCardView from '@/components/asset/AssetInventoryCardView.vue'
import InventoryArchiveDialog from '@/components/asset/InventoryArchiveDialog.vue'
import TargetSettingsDrawer from '@/components/asset/TargetSettingsDrawer.vue'
import GlobalAttackSurfaceView from '@/components/asset/GlobalAttackSurfaceView.vue'
import { deleteAssetTarget, getAssetStat, getAssetTargetDetail, getAssetTargetList, updateAssetTarget } from '@/api/asset'

vi.mock('@/stores/user', () => ({ useUserStore: () => user }))
vi.mock('vue-router', () => ({
  useRoute: () => route, useRouter: () => ({ replace: vi.fn() }),
  onBeforeRouteUpdate() {}, onBeforeRouteLeave() {}
}))
vi.mock('@/components/asset/AttackSurfaceInventory.vue', () => ({
  default: { template: '<div />', methods: { refresh() { refreshInventory() } } }
}))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/api/asset', () => ({
  getAssetTargetList: vi.fn(async () => ({ code: 0, list: targets, total: targets.length })),
  getAssetStat: vi.fn(),
  getAssetTargetDetail: vi.fn(), updateAssetTarget: vi.fn(),
  getAssetFilterOptions: vi.fn(async () => ({ code: 0, labels: [] })),
  deleteAssetTarget: vi.fn()
}))

const user = reactive({
  canAccess(path, adminOnly) {
    return this.menu && path === '/asset-management/space-search' && (!adminOnly || this.isAdmin)
  }
})
const targets = ['first.invalid', 'second.invalid'].map(targetValue => ({
  id: 'domain:' + targetValue, targetValue, targetType: 'domain', labels: [], archived: false
}))
const route = reactive({ query: { view: 'global', tab: 'service' } })
const refreshInventory = vi.fn()
const stats = target => ({ code: 0, data: { metrics: [], target } })
const success = { code: 0, results: { target: { state: 'success', count: 1 } } }
const partial = {
  code: 409, results: { asset: { state: 'success', count: 1 }, vul: { state: 'failed', count: 0 } }
}
const preview = {
  code: 0, sharedCount: 0, retainedEvents: 0, previewId: 'a'.repeat(64),
  results: Object.fromEntries(['asset', 'vul', 'dirscan_result', 'jsfinder'].map(key => [key, { count: 1, state: 'pending' }]))
}
const cleanupSuccess = {
  ...success, deletedCount: 1, sharedCount: 0, retainedEvents: 0,
  results: Object.fromEntries([...Object.keys(preview.results), 'target'].map(key => [key, { state: 'success', count: 1 }]))
}
let view
function render(component, props = {}) {
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  view = mount(component, { props, global: {
    plugins: [i18n, ElementPlus],
    stubs: {
      AppDrawer: { template: '<section><slot/><slot name="footer"/></section>' },
      RegistrationHistory: true, TargetSwitcher: true
    }
  } })
  return view
}
beforeEach(() => {
  vi.clearAllMocks()
  route.query.targetId = targets[0].id
  getAssetStat.mockReset().mockResolvedValue(stats(targets[0]))
  Object.assign(user, {
    isAdmin: true, menu: true, loginRevision: 1, loginSessionId: 'first-session',
    userId: 'reviewer', role: 'custom-manager'
  })
  deleteAssetTarget.mockReset().mockResolvedValue(success)
  getAssetTargetDetail.mockReset()
  updateAssetTarget.mockReset()
})
afterEach(() => {
  view?.unmount()
  view = null
  vi.restoreAllMocks()
})

test.each([
  ['只读账号', false, true],
  ['缺少台账管理菜单', true, false]
])('%s不能从列表或单项设置打开归档确认', async (_, admin, menu) => {
  Object.assign(user, { isAdmin: admin, menu })
  for (const [component, props] of [[AssetInventoryCardView, {}], [TargetSettingsDrawer, { modelValue: true, meta: targets[0] }]]) {
    render(component, props)
    await flushPromises()
    expect(view.findAll('button').some(button => button.text().startsWith('归档'))).toBe(false)
    expect(view.findComponent(InventoryArchiveDialog).exists()).toBe(false)
    view.unmount()
    view = null
  }
  render(InventoryArchiveDialog)
  view.vm.open(targets)
  await view.vm.run(false)
  expect(deleteAssetTarget).not.toHaveBeenCalled()
})

test('有菜单的自定义管理员确认归档，权限撤销后清除勾选和操作入口', async () => {
  render(AssetInventoryCardView)
  await flushPromises()
  view.vm.handleSelectionChange(targets)
  await nextTick()
  const action = () => view.get('.toolbar-right').findAll('button').find(button => button.text().startsWith('归档'))
  await action().trigger('click')
  const dialog = view.getComponent(InventoryArchiveDialog)
  expect(dialog.vm.visible).toBe(true)
  expect(deleteAssetTarget).not.toHaveBeenCalled()
  await dialog.vm.run(false)
  expect(deleteAssetTarget.mock.calls.map(([req]) => req)).toEqual(targets.map(target => ({
    targetId: target.id, restore: false, deleteAssets: false, confirm: true, preview: false
  })))
  user.menu = false
  await nextTick()
  expect(action()).toBeUndefined()
  expect(view.vm.selectedRows).toEqual([])
  expect(dialog.emitted('recheck')).toBeUndefined()
})

test('未筛选台账切换登录会话时清空旧资产并拒绝迟到的列表回执', async () => {
  render(AssetInventoryCardView)
  await flushPromises()
  const vm = view.vm
  vm.handleSelectionChange(targets)
  vm.handleBatchDelete()
  const pending = Promise.withResolvers()
  getAssetTargetList.mockReturnValueOnce(pending.promise)
  const read = vm.fetchData()
  user.loginSessionId = 'replacement'
  pending.resolve({ code: 0, total: 1, list: [{ ...targets[0], memo: '上个会话的备注' }] })
  expect(await read).toBe(false)
  expect(vm.list).toEqual([])
  expect(vm.total).toBe(0)
  expect(vm.loading).toBe(false)
  expect(vm.selectedRows).toEqual([])
  expect(view.getComponent(InventoryArchiveDialog).vm.rows).toEqual([])
})

test('撤销又恢复菜单后旧勾选不能继续归档，重新读取后可重新选择', async () => {
  render(AssetInventoryCardView)
  await flushPromises()
  const vm = view.vm
  vm.handleSelectionChange(targets)
  user.menu = false
  user.menu = true
  expect(vm.list).toEqual([])
  vm.handleSelectionChange(targets)
  vm.handleBatchDelete()
  const dialog = view.getComponent(InventoryArchiveDialog)
  expect(dialog.vm.visible).toBe(false)
  await vm.refresh()
  vm.handleSelectionChange(vm.list)
  vm.handleBatchDelete()
  expect(dialog.vm.visible).toBe(true)
  expect(deleteAssetTarget).not.toHaveBeenCalled()
})

test('切换会话时丢弃尚未发送的台账查询和关键词', async () => {
  render(AssetInventoryCardView)
  await flushPromises()
  vi.useFakeTimers()
  try {
    view.vm.searchQuery = 'old-session.invalid'
    user.loginRevision++
    await vi.advanceTimersByTimeAsync(600)
    expect(getAssetTargetList).toHaveBeenCalledOnce()
    expect(view.vm.searchQuery).toBe('')
    expect(view.vm.list).toEqual([])
    expect(view.vm.loading).toBe(false)
  } finally {
    vi.useRealTimers()
  }
})

test('只读成员失去台账菜单时清空列表，恢复后不接收撤销前的响应', async () => {
  user.isAdmin = false
  render(AssetInventoryCardView)
  await flushPromises()
  expect(view.vm.list).toEqual(targets)
  const pending = Promise.withResolvers()
  getAssetTargetList.mockReturnValueOnce(pending.promise)
  const read = view.vm.refresh()
  user.menu = false
  user.menu = true
  pending.resolve({ code: 0, list: targets, total: 2 })
  expect(await read).toBe(false)
  expect(view.vm.list).toEqual([])
  expect(await view.vm.refresh()).toBe(true)
  expect(view.vm.list).toEqual(targets)
  expect(view.findComponent(InventoryArchiveDialog).exists()).toBe(false)
})

test.each([
  [targets[0], targets[0]], [{ ...targets[0], id: ' ' }], [{ ...targets[0], id: 1 }]
])('台账响应含重复或无效编号时拒绝使用整页 %#', async (...list) => {
  getAssetTargetList.mockResolvedValueOnce({ code: 0, list, total: list.length })
  render(AssetInventoryCardView)
  await flushPromises()
  expect(view.vm.loadFailed).toBe(true)
  expect(view.vm.list).toEqual([])
})

test.each(['重复勾选', '名称变更', '编号变更', '状态混入', '同编号旧行'])('%s时整批不能进入归档确认', async scenario => {
  const list = targets.map(row => ({ ...row }))
  getAssetTargetList.mockResolvedValueOnce({ code: 0, list, total: list.length })
  render(AssetInventoryCardView)
  await flushPromises()
  const vm = view.vm
  vm.handleSelectionChange(scenario === '重复勾选' ? [list[0], list[0]] : list)
  if (scenario === '名称变更') vm.list[0].targetValue = 'changed.invalid'
  if (scenario === '编号变更') vm.list[0].id = 'changed'
  if (scenario === '状态混入') vm.list[0].archived = true
  if (scenario === '同编号旧行') {
    await vm.refresh()
    vm.handleSelectionChange(list)
  }
  vm.handleBatchDelete()
  const dialog = view.getComponent(InventoryArchiveDialog)
  expect(dialog.vm.visible).toBe(false)
  await dialog.vm.run(false)
  expect(deleteAssetTarget).not.toHaveBeenCalled()
})

test('同一查询跨页保留已核对的勾选，切换工作区使旧确认失效', async () => {
  getAssetTargetList.mockResolvedValueOnce({ code: 0, list: [targets[0]], total: 11 })
    .mockResolvedValueOnce({ code: 0, list: [targets[1]], total: 11 })
  render(AssetInventoryCardView)
  await flushPromises()
  view.vm.tableRef.toggleRowSelection(view.vm.list[0], true)
  view.vm.handlePageChange(2)
  await flushPromises()
  view.vm.tableRef.toggleRowSelection(view.vm.list[0], true)
  view.vm.handleBatchDelete()
  const dialog = view.getComponent(InventoryArchiveDialog)
  expect(dialog.vm.rows.map(row => row.id)).toEqual(targets.map(row => row.id))
  await view.setProps({ workspaceId: 'another' })
  await dialog.vm.run(false)
  expect(deleteAssetTarget).not.toHaveBeenCalled()
  expect(view.getComponent(InventoryArchiveDialog).vm.rows).toEqual([])
})

test('重读当前页时保留同一目标的勾选，名称变化则清除勾选和未提交的预览', async () => {
  render(AssetInventoryCardView)
  await flushPromises()
  const vm = view.vm
  vm.tableRef.toggleRowSelection(vm.list[0], true)
  getAssetTargetList.mockResolvedValueOnce({ code: 0, total: 2, list: targets.map(row => ({ ...row })) })
  await vm.refresh()
  await flushPromises()
  expect(vm.selectedRows[0]).toBe(vm.list[0])
  vm.handleBatchDelete()
  const dialog = view.getComponent(InventoryArchiveDialog)
  dialog.vm.cascade = true
  deleteAssetTarget.mockResolvedValueOnce(preview)
  await dialog.vm.run(true)
  expect(dialog.vm.reviewed).toBe(true)
  getAssetTargetList.mockResolvedValueOnce({ code: 0, total: 1, list: [{ ...targets[0], targetValue: 'changed.invalid' }] })
  await vm.refresh()
  await flushPromises()
  expect(vm.selectedRows).toEqual([])
  expect(vm.tableRef.getSelectionRows()).toEqual([])
  expect(dialog.vm.rows).toEqual([])
  await dialog.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledOnce()
})

test('普通归档与恢复均不接受清理预览，重复编号不能直接打开确认', async () => {
  render(InventoryArchiveDialog)
  view.vm.open([targets[0], targets[0]])
  expect(view.vm.visible).toBe(false)
  view.vm.open(targets)
  await view.vm.run(true)
  view.vm.open(targets, true)
  view.vm.cascade = true
  await view.vm.run(true)
  expect(deleteAssetTarget).not.toHaveBeenCalled()
})

test.each([
  ['显示值错行', { ...targets[0], targetValue: 'other.invalid' }, false],
  ['类型错行', { ...targets[0], targetType: 'ip' }, true],
  ['编号缺少类型', { id: 'first.invalid', targetValue: 'first.invalid' }, false],
  ['未知类型', { id: 'other:first.invalid', targetValue: 'first.invalid' }, true],
  ['域名冒号与下划线混淆', { id: 'domain:first_443', targetValue: 'first:443' }, false],
  ['IP 误标为域名', { id: 'domain:192.0.2.57', targetValue: '192.0.2.57' }, true],
  ['域名误标为 IP', { id: 'ip:first.invalid', targetValue: 'first.invalid' }, false],
  ['IPv6 地址不符', { id: 'ip:2001_db8__57', targetValue: '2001:db8::58' }, true],
  ['IPv6 编号后缀冒充原地址', { id: 'ip:2001_db8__57', targetValue: '2001_db8__57' }, false]
])('归档或恢复首次收到%s时整批拒绝，不发送任何请求', async (_, row, restore) => {
  render(InventoryArchiveDialog)
  view.vm.open([targets[1], row], restore)
  await view.vm.run(false)
  expect(deleteAssetTarget).not.toHaveBeenCalled()
  expect(view.vm.visible).toBe(false)
  expect(view.vm.rows).toEqual([])
})

test('新的归档选择标识不符时旧的清理预览也不能继续提交', async () => {
  render(InventoryArchiveDialog)
  view.vm.open([targets[0]])
  view.vm.cascade = true
  deleteAssetTarget.mockResolvedValueOnce(preview)
  await view.vm.run(true)
  expect(view.vm.reviewed).toBe(true)
  view.vm.open([{ ...targets[1], targetValue: targets[0].targetValue }])
  await view.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledOnce()
  expect(view.vm.reviewed).toBe(false)
  expect(view.vm.rows).toEqual([])
})

test.each([true, false])('归档确认显示原值并提交对应编号，兼容省略类型和 IPv6（恢复=%s）', async restore => {
  const rows = [
    { id: 'domain:legacy.invalid', targetValue: 'legacy.invalid' },
    { id: 'ip:192.0.2.57', targetValue: '192.0.2.57' },
    { id: 'ip:2001_db8__57', targetType: 'ip', targetValue: '2001:db8::57' },
    { id: 'ip:__ffff_192.0.2.57', targetType: 'ip', targetValue: '::ffff:192.0.2.57' }
  ]
  render(InventoryArchiveDialog)
  view.vm.open(rows, restore)
  await nextTick()
  expect(view.findAll('.impact strong').map(el => el.text())).toEqual(rows.map(row => row.targetValue))
  await view.vm.run(false)
  expect(deleteAssetTarget.mock.calls.map(([req]) => req.targetId)).toEqual(rows.map(row => row.id))
})

test('手动添加仅对有台账菜单的管理员可见，撤销后立即隐藏', async () => {
  render(AssetInventoryCardView)
  await flushPromises()
  const add = () => view.get('.toolbar-right').findAll('button').find(b => b.text() === zh.asset.manualAddAsset)
  await add().trigger('click')
  expect(view.emitted('create-target')).toHaveLength(1)
  user.isAdmin = false
  await nextTick()
  expect(add()).toBeUndefined()
  Object.assign(user, { isAdmin: true, menu: false })
  await nextTick()
  expect(add()).toBeUndefined()
})

test.each([
  ['清理部分失败', () => Promise.resolve(partial), 'failed'],
  ['清理单项未完成但已移除部分记录', () => Promise.resolve({
    code: 409, results: { asset: { state: 'failed', count: 1 } }
  }), 'failed'],
  ['状态未确认', () => Promise.resolve({ code: 409, results: { target: { state: 'unconfirmed' } } }), 'unconfirmed'],
  ['提交后连接中断', () => Promise.reject(new Error('timeout')), 'unconfirmed']
])('%s时在保留回执的同时强制刷新列表', async (_, result, state) => {
  render(AssetInventoryCardView)
  await flushPromises()
  const dialog = view.getComponent(InventoryArchiveDialog)
  dialog.vm.open([targets[0]])
  dialog.vm.cascade = true
  deleteAssetTarget.mockResolvedValueOnce(preview).mockImplementationOnce(result)
  await dialog.vm.run(true)
  expect(getAssetTargetList).toHaveBeenCalledOnce()
  getAssetTargetList.mockResolvedValueOnce({ code: 0, list: [targets[1]], total: 1 })
  await dialog.vm.run(false)
  await flushPromises()
  expect(getAssetTargetList).toHaveBeenCalledTimes(2)
  expect(getAssetTargetList).toHaveBeenLastCalledWith(expect.objectContaining({ refresh: true }))
  expect(view.vm.list).toEqual([targets[1]])
  expect(dialog.vm.visible).toBe(true)
  expect(dialog.vm.rows[0].state).toBe(state)
  expect(dialog.emitted('done')).toBeUndefined()
})

test('只读预览失败或提交前被拒时不触发重读', async () => {
  render(InventoryArchiveDialog)
  view.vm.open([targets[0]])
  view.vm.cascade = true
  deleteAssetTarget.mockRejectedValueOnce(new Error('timeout'))
    .mockResolvedValueOnce(preview).mockResolvedValueOnce({ code: 409, reason: 'history_pending' })
  await view.vm.run(true)
  await view.vm.run(true)
  await view.vm.run(false)
  expect(view.emitted('recheck')).toBeUndefined()
})

test('批次有成功也有失败时只重读一次，关闭回执前不提交成功项', async () => {
  render(InventoryArchiveDialog)
  view.vm.open(targets)
  deleteAssetTarget.mockResolvedValueOnce(success).mockResolvedValueOnce({ code: 500 })
  await view.vm.run(false)
  expect(view.emitted('recheck')).toEqual([[[targets[0].id]]])
  expect(view.emitted('done')).toBeUndefined()
  view.vm.closed()
  expect(view.emitted('done')).toEqual([[[targets[0].id]]])
})

async function openTarget() {
  render(GlobalAttackSurfaceView)
  await flushPromises()
  view.vm.openSettings(false)
  await nextTick()
  const drawer = view.getComponent(TargetSettingsDrawer)
  await drawer.vm.requestArchive()
  const dialog = drawer.getComponent(InventoryArchiveDialog)
  expect(dialog.vm.visible).toBe(true)
  return { drawer, dialog }
}

test('清理部分失败时重读详情和当前列表，保留未保存的字段且不误报成功', async () => {
  const { drawer, dialog } = await openTarget()
  drawer.vm.form.memo = '备注草稿'
  drawer.vm.registration.assetAffiliation = '归属草稿'
  dialog.vm.cascade = true
  deleteAssetTarget.mockResolvedValueOnce(preview).mockResolvedValueOnce(partial)
  getAssetStat.mockResolvedValueOnce(stats({ ...targets[0], memo: '服务端最新备注' }))
  await dialog.vm.run(true)
  expect(getAssetStat).toHaveBeenCalledOnce()
  await dialog.vm.run(false)
  await flushPromises()
  expect(getAssetStat).toHaveBeenCalledTimes(2)
  expect(getAssetStat).toHaveBeenLastCalledWith({ targetId: targets[0].id })
  expect(refreshInventory).toHaveBeenCalledOnce()
  expect(view.vm.target.memo).toBe('服务端最新备注')
  expect(dialog.vm.visible).toBe(true)
  expect(view.vm.settingsOpen).toBe(true)
  expect(drawer.vm.form.memo).toBe('备注草稿')
  expect(drawer.vm.registration.assetAffiliation).toBe('归属草稿')
  expect(drawer.vm.dirty).toBe(true)
  for (const event of ['saved', 'deleted', 'rediscovered']) expect(drawer.emitted(event)).toBeUndefined()
})

test('切换目标后丢弃晚到的重读回执', async () => {
  const { dialog } = await openTarget()
  const stale = Promise.withResolvers()
  deleteAssetTarget.mockRejectedValueOnce(new Error('timeout'))
  getAssetStat.mockReturnValueOnce(stale.promise).mockResolvedValueOnce(stats(targets[1]))
  await dialog.vm.run(false)
  expect(getAssetStat).toHaveBeenCalledTimes(2)
  route.query.targetId = targets[1].id
  await flushPromises()
  stale.resolve(stats(targets[0]))
  await flushPromises()
  expect(view.vm.target.id).toBe(targets[1].id)
  expect(view.vm.statsStatus).toBe('success')
  expect(view.findComponent(InventoryArchiveDialog).exists()).toBe(false)
})

test('详情重读失败不弹出放弃编辑提示，保留只读草稿和归档回执', async () => {
  const { drawer, dialog } = await openTarget()
  const discard = vi.spyOn(ElMessageBox, 'confirm').mockRejectedValue('cancel')
  drawer.vm.form.memo = '备注草稿'
  deleteAssetTarget.mockRejectedValueOnce(new Error('timeout'))
  getAssetStat.mockRejectedValueOnce(new Error('offline'))
  await dialog.vm.run(false)
  await flushPromises()
  expect(view.vm.statsStatus).toBe('error')
  expect(discard).not.toHaveBeenCalled()
  expect(drawer.vm.form.memo).toBe('备注草稿')
  expect(drawer.vm.recordChanged).toBe(true)
  expect(dialog.vm.visible).toBe(true)
})

test('角色更换后不展示前一个角色发起的详情重读结果', async () => {
  const { dialog } = await openTarget()
  const old = Promise.withResolvers()
  getAssetStat.mockReturnValueOnce(old.promise)
  deleteAssetTarget.mockRejectedValueOnce(new Error('timeout'))
  await dialog.vm.run(false)
  user.role = 'other-manager'
  old.resolve(stats({ ...targets[0], memo: '上一角色的回执' }))
  await flushPromises()
  expect(view.vm.target?.memo).not.toBe('上一角色的回执')
  expect(view.vm.statsStatus).not.toBe('loading')
})

test('撤销后恢复菜单不展示先前请求重读的台账列表', async () => {
  render(AssetInventoryCardView)
  await flushPromises()
  const dialog = view.getComponent(InventoryArchiveDialog)
  dialog.vm.open([targets[0]])
  const old = Promise.withResolvers()
  getAssetTargetList.mockReturnValueOnce(old.promise)
  deleteAssetTarget.mockRejectedValueOnce(new Error('timeout'))
  await dialog.vm.run(false)
  user.menu = false
  user.menu = true
  old.resolve({ code: 0, list: [{ ...targets[0], memo: '先前请求' }], total: 1 })
  await flushPromises()
  expect(view.vm.list[0]?.memo).not.toBe('先前请求')
  expect(view.vm.loading).toBe(false)
})

test('旧角色提交的迟到失败回执不得触发重读', async () => {
  const { dialog } = await openTarget()
  const old = Promise.withResolvers()
  deleteAssetTarget.mockReturnValueOnce(old.promise)
  const running = dialog.vm.run(false)
  user.role = 'other-manager'
  old.resolve(partial)
  await running
  expect(getAssetStat).toHaveBeenCalledOnce()
  expect(refreshInventory).not.toHaveBeenCalled()
})

test('有管理权限的用户可从设置恢复已归档目标，恢复不清理资产', async () => {
  render(TargetSettingsDrawer, { modelValue: true, meta: { ...targets[0], archived: true } })
  await flushPromises()
  await view.findAll('button').find(button => button.text() === '恢复').trigger('click')
  await flushPromises()
  const dialog = view.getComponent(InventoryArchiveDialog)
  expect(dialog.vm.visible).toBe(true)
  await dialog.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledOnce()
  expect(deleteAssetTarget.mock.calls[0][0]).toEqual({
    targetId: targets[0].id, restore: true, deleteAssets: false, preview: false, confirm: true
  })
})

test.each([
  ['同账号重新登录', () => { user.loginRevision++ }],
  ['切换会话', () => { user.loginSessionId = 'other-session' }],
  ['切换账号', () => { user.userId = 'new-member' }],
  ['撤销管理员', () => { user.isAdmin = false }],
  ['同一轮撤销后重新授权', () => {
    user.menu = false
    user.menu = true
  }],
  ['页面卸载', () => {
    view.unmount()
    view = null
  }]
])('%s时不发送下一条归档请求，也不将旧回执交给新页面', async (_, change) => {
  const dialog = render(InventoryArchiveDialog)
  const first = Promise.withResolvers()
  deleteAssetTarget.mockReturnValueOnce(first.promise)
  dialog.vm.open(targets)
  const running = dialog.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledOnce()
  change()
  first.resolve(success)
  await running
  expect(deleteAssetTarget).toHaveBeenCalledOnce()
  if (view) {
    expect(dialog.vm.visible).toBe(false)
    dialog.vm.closed()
    expect(dialog.emitted('done')).toBeUndefined()
  }
})

test('清理预览只供发起会话确认，切换账号后不能复用', async () => {
  render(InventoryArchiveDialog)
  view.vm.open(targets)
  view.vm.cascade = true
  deleteAssetTarget.mockResolvedValueOnce(preview).mockResolvedValueOnce(preview)
  await view.vm.run(true)
  expect(view.vm.reviewed).toBe(true)
  user.loginRevision++
  await view.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledTimes(2)
  expect(view.vm.reviewed).toBe(false)
  expect(view.vm.rows).toEqual([])
})

test('旧会话回执晚到时不释放新批次的锁，也不混入成功项', async () => {
  render(InventoryArchiveDialog)
  const previous = Promise.withResolvers()
  const next = Promise.withResolvers()
  deleteAssetTarget.mockReturnValueOnce(previous.promise).mockReturnValueOnce(next.promise)
  view.vm.open(targets)
  const oldBatch = view.vm.run(false)
  user.loginRevision++
  view.vm.open([targets[1]])
  const newBatch = view.vm.run(false)
  previous.resolve(success)
  await oldBatch
  expect(view.vm.busy).toBe(true)
  expect(view.vm.finished).toBe(false)
  next.resolve(success)
  await newBatch
  view.vm.closed()
  expect(deleteAssetTarget).toHaveBeenCalledTimes(2)
  expect(view.emitted('done')).toEqual([[[targets[1].id]]])
})

test('清理中途失去权限时保留已确认项，不展示剩余项的预览数为实际结果', async () => {
  render(InventoryArchiveDialog)
  const selected = [...targets, { id: 'domain:third.invalid', targetValue: 'third.invalid' }]
  view.vm.open(selected)
  view.vm.cascade = true
  for (const _ of selected) deleteAssetTarget.mockResolvedValueOnce(preview)
  await view.vm.run(true)
  deleteAssetTarget.mockResolvedValueOnce(cleanupSuccess).mockRejectedValueOnce({ response: { status: 403 } })
  await view.vm.run(false)
  await nextTick()
  expect(deleteAssetTarget).toHaveBeenCalledTimes(5)
  expect(view.text()).toContain(zh.error.forbidden)
  expect(view.findAll('.impact section .counts')).toHaveLength(1)
  expect(view.vm.reviewed).toBe(false)
  view.vm.closed()
  expect(view.emitted('done')).toEqual([[[targets[0].id]]])
})

test.each([
  ['权限拒绝', () => Promise.reject({ response: { status: 403 } })],
  ['会话失效', () => Promise.reject({ code: 401 })],
  ['业务拒绝权限', () => Promise.resolve({ code: 403 })]
])('%s后停止当前批次，禁止继续发送', async (_, deny) => {
  render(InventoryArchiveDialog)
  view.vm.open(targets)
  deleteAssetTarget.mockImplementationOnce(deny)
  await view.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledOnce()
  await view.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledOnce()
})

const detail = patch => ({ code: 0, data: { meta: { ...targets[0], memo: '', colorTag: '', ...patch } } })
const rebuilt = { code: 0, data: { ...detail({}).data, missing: true } }

test('工作台首次读取缺失目标时不自动打开资料编辑器', async () => {
  getAssetStat.mockResolvedValueOnce(stats({ ...targets[0], missing: true }))
  render(GlobalAttackSurfaceView, { autoOpenSettings: true })
  await flushPromises()
  expect(view.vm.statsStatus).toBe('missing')
  expect(view.vm.target).toBeNull()
  expect(view.vm.settingsOpen).toBe(false)
  expect(view.emitted('settings-opened')).toBeUndefined()
  expect(updateAssetTarget).not.toHaveBeenCalled()
})

test.each([true, false])('临时重建的默认归档状态不能作为核对结果（恢复=%s）', async restore => {
  render(InventoryArchiveDialog)
  view.vm.open([{ ...targets[0], archived: restore }], restore)
  deleteAssetTarget.mockRejectedValueOnce(new Error('timeout'))
  await view.vm.run(false)
  getAssetTargetDetail.mockResolvedValueOnce(rebuilt).mockResolvedValueOnce(detail({ archived: !restore }))
  await view.vm.retry()
  expect(view.vm.rows[0].state).toBe('unconfirmed')
  await view.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledOnce()
  await view.vm.retry()
  expect(view.vm.rows[0].state).toBe('matched')
  expect(getAssetTargetDetail).toHaveBeenCalledTimes(2)
  view.vm.closed()
  expect(view.emitted('done')).toEqual([[[]]])
})

test.each([true, 'false', null])('临时重建或标记异常的空资料不能证明清空已生效（missing=%s）', async missing => {
  const initial = { ...targets[0], labels: ['原标签'], memo: '原备注', colorTag: '#112233' }
  render(TargetSettingsDrawer, { modelValue: true, meta: initial })
  const vm = view.vm
  const cleared = { labels: [], memo: '', colorTag: '' }
  Object.assign(vm.form, cleared)
  updateAssetTarget.mockResolvedValueOnce({ code: 409 }).mockResolvedValueOnce({ code: 0 })
  await vm.handleSave()
  const persisted = { labels: ['并发标签'], memo: '并发备注', colorTag: '#8899aa' }
  getAssetTargetDetail.mockResolvedValueOnce({ code: 0, data: { ...rebuilt.data, missing } })
    .mockResolvedValueOnce(detail(persisted))
  await vm.verifyDetails()
  expect(vm.detailReview?.notice).toBe('detailsCheckFailed')
  expect(vm.form).toEqual(cleared)
  expect(vm.detailsChanged).toBe(true)
  expect(view.emitted('recheck')).toBeUndefined()
  expect(view.emitted('saved')).toBeUndefined()
  vm.reviewDetails(false)
  await vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledOnce()
  await vm.verifyDetails()
  expect(vm.detailReview.latest).toEqual(persisted)
  vm.reviewDetails(false)
  await vm.handleSave()
  expect(updateAssetTarget).toHaveBeenLastCalledWith({ targetId: initial.id, ...cleared, expected: persisted })
  expect(updateAssetTarget).toHaveBeenCalledTimes(2)
})

test('只有当前查询成功应用的台账快照可以用于核对导入', async () => {
  render(AssetInventoryCardView)
  await flushPromises()
  const pending = Promise.withResolvers()
  getAssetTargetList.mockReturnValueOnce(pending.promise).mockResolvedValueOnce({ code: 500 })
  const previous = view.vm.refresh()
  expect(await view.vm.refresh()).toBe(false)
  pending.resolve({ code: 0, list: targets, total: targets.length })
  expect(await previous).toBe(false)
  expect(await view.vm.refresh()).toBe(true)
})

test.each([true, false])('归档状态不明时先按编号核对，已达到目标状态不重发也不报成功（恢复=%s）', async restore => {
  render(InventoryArchiveDialog)
  view.vm.open([targets[0]], restore)
  deleteAssetTarget.mockRejectedValueOnce(new Error('timeout'))
  await view.vm.run(false)
  const pending = Promise.withResolvers()
  getAssetTargetDetail.mockReturnValueOnce(pending.promise)
  const check = view.vm.retry()
  await view.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledOnce()
  expect(getAssetTargetDetail).toHaveBeenCalledWith({ targetId: targets[0].id })
  pending.resolve(detail({ archived: !restore }))
  await check
  expect(view.vm.rows[0].state).toBe('matched')
  await view.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledOnce()
  view.vm.closed()
  expect(view.emitted('done')).toEqual([[[]]])
})

test.each([
  detail({ id: targets[1].id }), detail({ targetValue: targets[1].targetValue }), detail({ targetType: 'ip' }),
  detail({ archived: undefined }), { code: 500 }, null
])(
  '核对缺失、错行或失败时不开放二次写入，重新核对原状态后可再次确认 %#', async result => {
    render(InventoryArchiveDialog)
    view.vm.open([targets[0]])
    deleteAssetTarget.mockResolvedValueOnce({ code: 409, results: { target: { state: 'unconfirmed' } } })
    await view.vm.run(false)
    getAssetTargetDetail.mockResolvedValueOnce(result).mockResolvedValueOnce(detail({ archived: false }))
    await view.vm.retry()
    await view.vm.run(false)
    expect(deleteAssetTarget).toHaveBeenCalledOnce()
    await view.vm.retry()
    expect(getAssetTargetDetail).toHaveBeenCalledTimes(2)
    expect(deleteAssetTarget).toHaveBeenCalledOnce()
    await view.vm.run(false)
    expect(deleteAssetTarget).toHaveBeenCalledTimes(2)
  })

test('归档核对中途换身份禁用旧批次，并且不再核对第二条', async () => {
  render(InventoryArchiveDialog)
  view.vm.open(targets)
  deleteAssetTarget.mockRejectedValue(new Error('timeout'))
  await view.vm.run(false)
  const pending = Promise.withResolvers()
  getAssetTargetDetail.mockReturnValueOnce(pending.promise)
  const check = view.vm.retry()
  user.loginRevision++
  pending.resolve(detail({ archived: false }))
  await check
  expect(getAssetTargetDetail).toHaveBeenCalledOnce()
  expect(view.vm.rows).toEqual([])
  await view.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledTimes(2)
})

test('同批次回读结果不同，仅再次确认状态未变的目标', async () => {
  render(InventoryArchiveDialog)
  view.vm.open(targets)
  deleteAssetTarget.mockRejectedValueOnce(new Error('timeout')).mockResolvedValueOnce({ code: 409 })
  await view.vm.run(false)
  getAssetTargetDetail.mockResolvedValueOnce(detail({ archived: true }))
    .mockRejectedValueOnce(new Error('timeout')).mockResolvedValueOnce(detail(targets[1]))
  await view.vm.retry()
  await view.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledTimes(2)
  await view.vm.retry()
  expect(getAssetTargetDetail).toHaveBeenCalledTimes(3)
  await view.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledTimes(3)
  expect(deleteAssetTarget.mock.calls[2][0].targetId).toBe(targets[1].id)
  view.vm.closed()
  expect(view.emitted('done')).toEqual([[[targets[1].id]]])
})

test('归档成功回执数量不符仍需核对，无权限时停止', async () => {
  render(InventoryArchiveDialog)
  view.vm.open([targets[0]])
  deleteAssetTarget.mockResolvedValueOnce({ code: 0, results: { target: { state: 'success', count: 0 } } })
  await view.vm.run(false)
  expect(view.vm.rows[0].state).toBe('unconfirmed')
  getAssetTargetDetail.mockResolvedValueOnce({ code: 0, data: { code: 403 } })
  await view.vm.retry()
  await view.vm.retry()
  await view.vm.run(false)
  expect(getAssetTargetDetail).toHaveBeenCalledOnce()
  expect(deleteAssetTarget).toHaveBeenCalledOnce()
  expect(view.text()).toContain(zh.error.forbidden)
})

test('明确参数拒绝的归档可以直接重新确认', async () => {
  render(InventoryArchiveDialog)
  view.vm.open([targets[0]])
  deleteAssetTarget.mockResolvedValueOnce({ code: 400 })
  await view.vm.run(false)
  await view.vm.retry()
  await view.vm.run(false)
  expect(getAssetTargetDetail).not.toHaveBeenCalled()
  expect(deleteAssetTarget).toHaveBeenCalledTimes(2)
})

test.each([
  { ...preview, data: { code: 500 } },
  { ...preview, deletedCount: 1 },
  { ...preview, reason: 'history_pending' },
  { ...preview, results: { ...preview.results, asset: null } },
  { ...preview, results: { ...preview.results, asset: { state: 'failed', count: 1 } } }
])('预览内层失败、明细为空或状态有误时不能确认清理 %#', async result => {
  render(InventoryArchiveDialog)
  view.vm.open([targets[0]])
  view.vm.cascade = true
  deleteAssetTarget.mockResolvedValueOnce(result)
  await view.vm.run(true)
  expect(view.vm.reviewed).toBe(false)
  expect(view.vm.rows[0].details).toBeFalsy()
  await view.vm.run(false)
  expect(deleteAssetTarget).toHaveBeenCalledOnce()
})

test.each([
  { ...cleanupSuccess, data: { code: 500 } },
  { ...cleanupSuccess, reason: 'history_pending' },
  { ...cleanupSuccess, results: { ...cleanupSuccess.results, asset: null } },
  { ...cleanupSuccess, results: { ...cleanupSuccess.results, asset: { state: 'success', count: 2 } } },
  success
])('清理确认回执内层失败、明细缺失或与预览不符时不得报成功 %#', async result => {
  render(InventoryArchiveDialog)
  view.vm.open([targets[0]])
  view.vm.cascade = true
  deleteAssetTarget.mockResolvedValueOnce(preview).mockResolvedValueOnce(result)
  await view.vm.run(true)
  await view.vm.run(false)
  expect(view.vm.rows[0].state).toBe('unconfirmed')
  expect(view.vm.rows[0].details).toBeFalsy()
  view.vm.closed()
  expect(view.emitted('done')).toEqual([[[]]])
})

test.each([{ deletedCount: 1 }, { sharedCount: 1 }, { reason: 'history_pending' }])(
  '普通归档回执与操作矛盾时先核对，不报告成功 %#', async extra => {
    render(InventoryArchiveDialog)
    view.vm.open([targets[0]])
    deleteAssetTarget.mockResolvedValueOnce({ ...success, ...extra })
    await view.vm.run(false)
    expect(view.vm.rows[0].state).toBe('unconfirmed')
    expect(view.emitted('recheck')).toEqual([[[targets[0].id]]])
    view.vm.closed()
    expect(view.emitted('done')).toEqual([[[]]])
  })

test.each(['timeout', '500', '409', 'malformed'])('备注结果 %s 必须先核对，匹配时不再重发且不宣称原请求成功', async fault => {
  render(TargetSettingsDrawer, { modelValue: true, meta: targets[0] })
  view.vm.form.memo = '草稿'
  if (fault === 'timeout') updateAssetTarget.mockRejectedValueOnce(new Error('timeout'))
  else updateAssetTarget.mockResolvedValueOnce({ code: Number(fault) || undefined })
  await view.vm.handleSave()
  await view.vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledOnce()
  getAssetTargetDetail.mockResolvedValueOnce(detail({ memo: '草稿' }))
  await view.vm.verifyDetails()
  await view.vm.handleSave()
  expect(view.vm.detailsChanged).toBe(false)
  expect(view.vm.form.memo).toBe('草稿')
  expect(updateAssetTarget).toHaveBeenCalledOnce()
  expect(view.emitted('saved')).toBeUndefined()
})

test('备注核对失败或值不符保留草稿，显式核对后只提交变更字段', async () => {
  render(TargetSettingsDrawer, { modelValue: true, meta: targets[0] })
  view.vm.form.memo = '草稿'
  view.vm.registration.assetAffiliation = '另一项编辑'
  updateAssetTarget.mockRejectedValueOnce(new Error('timeout')).mockResolvedValueOnce({ code: 0 })
  await view.vm.handleSave()
  await view.vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledOnce()
  getAssetTargetDetail.mockResolvedValueOnce(detail({ id: targets[1].id }))
    .mockResolvedValueOnce(detail({ memo: '他人更新', colorTag: '#ffeecc' }))
  await view.vm.verifyDetails()
  await view.vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledOnce()
  await view.vm.verifyDetails()
  await view.vm.handleSave()
  expect(view.text()).toContain('他人更新')
  expect(view.vm.form.memo).toBe('草稿')
  expect(updateAssetTarget).toHaveBeenCalledOnce()
  view.vm.reviewDetails(false)
  await view.vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledTimes(2)
  expect(updateAssetTarget).toHaveBeenLastCalledWith({
    targetId: targets[0].id, memo: '草稿', expected: { memo: '他人更新' }
  })
  expect(view.vm.registration.assetAffiliation).toBe('另一项编辑')
})

test('标签和颜色均须有可信值才可采用最新内容，保留登记编辑', async () => {
  render(TargetSettingsDrawer, { modelValue: true, meta: targets[0] })
  view.vm.form.labels = ['新标签']
  view.vm.form.colorTag = '#ffeecc'
  view.vm.registration.assetAffiliation = '另一项编辑'
  updateAssetTarget.mockResolvedValueOnce({ code: 0, data: { code: 500 } })
  await view.vm.handleSave()
  await view.vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledOnce()
  getAssetTargetDetail.mockResolvedValueOnce(detail({ labels: [null] }))
    .mockResolvedValueOnce(detail({ labels: null, colorTag: '#00aacc' }))
  await view.vm.verifyDetails()
  view.vm.reviewDetails(true)
  await view.vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledOnce()
  await view.vm.verifyDetails()
  view.vm.reviewDetails(true)
  expect(view.vm.form.labels).toEqual([])
  expect(view.vm.form.colorTag).toBe('#00aacc')
  expect(view.vm.registration.assetAffiliation).toBe('另一项编辑')
  expect(view.vm.detailsChanged).toBe(false)
  expect(view.emitted('saved')).toBeUndefined()
})

test('切换身份后不得把之前的备注回读套在新会话上', async () => {
  render(TargetSettingsDrawer, { modelValue: true, meta: targets[0] })
  view.vm.form.memo = '草稿'
  updateAssetTarget.mockRejectedValueOnce(new Error('timeout'))
  await view.vm.handleSave()
  await view.vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledOnce()
  const wait = Promise.withResolvers()
  getAssetTargetDetail.mockReturnValueOnce(wait.promise)
  const previous = view.vm.verifyDetails()
  user.loginRevision++
  await nextTick()
  view.vm.form.memo = '新草稿'
  wait.resolve(detail({ memo: '旧会话回读' }))
  await previous
  expect(view.text()).not.toContain('旧会话回读')
  expect(view.vm.form.memo).toBe('新草稿')
  expect(view.vm.detailReview).toBeNull()
})

test('明确的备注校验拒绝可修正后重试', async () => {
  render(TargetSettingsDrawer, { modelValue: true, meta: targets[0] })
  view.vm.form.memo = '原稿'
  updateAssetTarget.mockResolvedValueOnce({ code: 400 }).mockResolvedValueOnce({ code: 0 })
  await view.vm.handleSave()
  view.vm.form.memo = '修正'
  await view.vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledTimes(2)
  expect(getAssetTargetDetail).not.toHaveBeenCalled()
})

test('备注回执丢失时目标暂时不可用，切回后仍需核对', async () => {
  render(TargetSettingsDrawer, { modelValue: true, meta: targets[0] })
  view.vm.form.memo = '草稿'
  const wait = Promise.withResolvers()
  updateAssetTarget.mockReturnValueOnce(wait.promise)
  const save = view.vm.handleSave()
  await view.setProps({ meta: null })
  wait.reject(new Error('timeout'))
  await save
  await view.setProps({ meta: targets[0] })
  expect(view.vm.form.memo).toBe('草稿')
  await view.vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledOnce()
  getAssetTargetDetail.mockResolvedValueOnce(detail({ memo: '草稿' }))
  await view.vm.verifyDetails()
  expect(view.vm.detailsChanged).toBe(false)
})

test('设置页按首次读到的资料原值提交，后台刷新不能替换编辑基线，也不写未改字段', async () => {
  const original = { ...targets[0], memo: ' 原备注 ', labels: ['旧标签'], colorTag: '#112233' }
  getAssetStat.mockResolvedValueOnce(stats(original))
  render(GlobalAttackSurfaceView)
  await flushPromises()
  view.vm.openSettings(false)
  await nextTick()
  const drawer = view.getComponent(TargetSettingsDrawer)
  drawer.vm.form.memo = ''
  view.vm.target = { ...original, memo: '并发修改', labels: ['新标签'], colorTag: '#334455' }
  await nextTick()
  updateAssetTarget.mockResolvedValueOnce({ code: 409 })
  await drawer.vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledExactlyOnceWith({
    targetId: original.id, memo: '', expected: { memo: ' 原备注 ' }
  })
  expect(drawer.vm.form.memo).toBe('')
  expect(drawer.vm.detailReview.notice).toBe('detailsConflict')
  expect(drawer.emitted('saved')).toBeUndefined()
})

test('仅修改标签和颜色时保留空值语义，成功后新请求使用上次提交的独立副本', async () => {
  render(TargetSettingsDrawer, { modelValue: true, meta: { ...targets[0], labels: null, colorTag: '', memo: '保留' } })
  const vm = view.vm
  vm.form.labels.push('乙', '甲')
  vm.form.colorTag = '#abba00'
  updateAssetTarget.mockResolvedValue({ code: 0 })
  const oldLabels = toRaw(vm.savedDetails.labels)
  await vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledExactlyOnceWith({
    targetId: targets[0].id, labels: ['乙', '甲'], colorTag: '#abba00', expected: { labels: [], colorTag: '' }
  })
  const first = updateAssetTarget.mock.calls[0][0]
  expect(toRaw(first.expected.labels)).not.toBe(oldLabels)
  expect(toRaw(first.labels)).not.toBe(toRaw(vm.savedDetails.labels))
  vm.form.labels.splice(0)
  vm.form.colorTag = null
  await vm.handleSave()
  expect(updateAssetTarget).toHaveBeenLastCalledWith({
    targetId: targets[0].id, labels: [], colorTag: '', expected: { labels: ['乙', '甲'], colorTag: '#abba00' }
  })
  expect(first.labels).toEqual(['乙', '甲'])
  expect(vm.detailsChanged).toBe(false)
})

test.each(['业务冲突', 'HTTP 冲突'])('%s 核对后重试只带仍有差异的标签，再次冲突仍须核对', async mode => {
  const original = { ...targets[0], labels: ['初始'], memo: '', colorTag: '#001122' }
  render(TargetSettingsDrawer, { modelValue: true, meta: original })
  const vm = view.vm
  vm.form.labels.push('草稿')
  vm.form.memo = '双方一致'
  if (mode === '业务冲突') updateAssetTarget.mockResolvedValueOnce({ code: 409 })
  else updateAssetTarget.mockRejectedValueOnce({ response: { status: 409 } })
  updateAssetTarget.mockResolvedValueOnce({ code: 409 })
  await vm.handleSave()
  await vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledExactlyOnceWith({
    targetId: original.id, labels: ['初始', '草稿'], memo: '双方一致', expected: { labels: ['初始'], memo: '' }
  })
  const latest = detail({ labels: ['并发'], memo: '双方一致', colorTag: '#334455' })
  getAssetTargetDetail.mockResolvedValueOnce(latest)
  await vm.verifyDetails()
  latest.data.meta.labels.push('回执对象后来被修改')
  vm.reviewDetails(false)
  await vm.handleSave()
  await vm.handleSave()
  expect(updateAssetTarget).toHaveBeenCalledTimes(2)
  expect(updateAssetTarget).toHaveBeenLastCalledWith({
    targetId: original.id, labels: ['初始', '草稿'], expected: { labels: ['并发'] }
  })
  expect(vm.detailReview.notice).toBe('detailsConflict')
  expect(view.emitted('saved')).toBeUndefined()
})
