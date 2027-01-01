import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { mount, flushPromises, shallowMount } from '@vue/test-utils'
import { ref, reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import { useRecordOrganizations } from '@/composables/useRecordOrganizations'
import { usePlanSelection } from '@/composables/usePlanSelection'
import SpacePlans from '@/views/space-engine/CronTask.vue'
import Plans from '@/views/CronTask.vue'
import request from '@/api/request'
import * as api from '@/api/crontask'
import { useUserStore } from '@/stores/user'

vi.mock('vue-router', () => ({ useRouter: () => ({}) }))
vi.mock('@/stores/user', () => ({ useUserStore: vi.fn() }))
vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))
vi.mock('@/api/crontask', () => ({
  getCronTaskList: vi.fn(), getSpaceEngineCronTaskList: vi.fn(), getCronTaskDetail: vi.fn(),
  saveSpaceEngineCronTask: vi.fn(), updateSpacePlan: vi.fn(), toggleCronTask: vi.fn(), batchDeleteCronTask: vi.fn(),
  deleteCronTask: vi.fn(), runCronTaskNow: vi.fn(), validateCronSpec: vi.fn()
}))
const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
const options = { global: { plugins: [i18n, ElementPlus] } }
const record = { id: 'old', name: '旧名称', taskType: 'space_engine', status: 'disable',
  scheduleType: 'once', scheduleTime: '2026-01-01 09:00:00', maxResults: 17, editRevision: 'a'.repeat(64) }
function list(...ids) {
  return { code: 0, data: { list: ids.map(id => ({ id, name: id, status: 'disable' })), total: ids.length } }
}
let wrapper
beforeEach(() => {
  vi.resetAllMocks()
  useUserStore.mockReturnValue(reactive({ token: 'test', userId: 'same', loginRevision: 1, canAccess: () => true }))
  for (const kind of ['success', 'warning', 'error']) vi.spyOn(feedback, kind).mockImplementation(() => {})
})
afterEach(() => {
  wrapper?.unmount()
  vi.restoreAllMocks()
})

test('组织列表含 101 条，末页可选。二次读取失败不丢弃已选显示名', async () => {
  const data = Array.from({ length: 101 }, (_, i) => ({ id: String(i), name: 'org' + i, status: i === 0 ? 'disable' : 'enable' }))
  const first = { code: 0, list: data.slice(0, 100), total: 101 }
  request.post.mockResolvedValueOnce(first).mockResolvedValueOnce({ ...first, list: data.slice(100) })
    .mockResolvedValueOnce(first).mockResolvedValueOnce({ code: 500 })
  wrapper = mount({ setup: useRecordOrganizations, template: '<div />' })
  await wrapper.vm.loadOrganizations()
  expect(wrapper.vm.enabledOrgs).toHaveLength(100)
  expect(wrapper.vm.enabledOrgs.at(-1).name).toBe('org100')
  await wrapper.vm.loadOrganizations()
  expect(wrapper.vm.orgsUnavailable).toBe(true)
  expect(wrapper.vm.organizations.at(-1).name).toBe('org100')
})

const assets = Array.from({ length: 101 }, (_, i) => ({ id: String(i + 1), orgId: 'A' }))
const page = (list, total = 101, verifiedOrgId = 'A') => ({ code: 0, list, total, verifiedOrgId, selectionVerified: true })
const fullReceipt = () => ({ ...page(assets.slice(0, 100)), reviewedIds: assets.map(row => row.id) })
function inventory(access = ref(true), orgReady = ref(true)) {
  const form = reactive({ assetIds: [], targetMode: 'asset', orgId: 'A' })
  wrapper = mount({ setup: () => ({ form, ...usePlanSelection(form, ref(null), ref(false), () => access.value, orgReady) }),
    template: '<div />' }, options)
  return wrapper.vm
}
test.each([{ code: 500 }, page([assets[0]]), page([assets.at(-1)], 102), page([], 101), page([assets.at(-1)], 101, 'B')])(
  '全选遇到不完整的末页 %# 保持原选择，重新核对后唯一 101 条', async bad => {
    const vm = inventory()
    request.post.mockResolvedValueOnce(page(assets.slice(0,20))).mockResolvedValueOnce(page(assets.slice(0,100)))
      .mockResolvedValueOnce(bad).mockResolvedValueOnce(fullReceipt())
    await vm.loadAssetTargets()
    vm.handleAssetSelectionChange([vm.assetTargetList[0]])
    await vm.selectAllAssets()
    expect(vm.form.assetIds).toEqual(['1'])
    expect(vm.selectionReady).toBe(false)
    expect(vm.selectionIssue).toContain('1 条未确认')
    expect(feedback.success).not.toHaveBeenCalled()
    await vm.selectAllAssets()
    expect(new Set(vm.form.assetIds).size).toBe(101)
    expect(vm.selectionReady).toBe(true)
    expect(request.post.mock.calls.every(([,params]) => params.orgId === 'A')).toBe(true)
  })

test.each([assets.at(-1), { id: 'replacement', orgId: 'A' }])(
  '旧接口分页齐全或等量替换均不能拼接为全选，重新核对后可继续手选 %#', async last => {
    const vm = inventory()
    request.post.mockResolvedValueOnce(page(assets.slice(0, 20)))
      .mockResolvedValueOnce(page(assets.slice(0, 100))).mockResolvedValueOnce(page([last]))
      .mockResolvedValueOnce(page(assets.slice(0, 20)))
    await vm.loadAssetTargets()
    vm.handleAssetSelectionChange([vm.assetTargetList[0]])
    await vm.selectAllAssets()
    expect(vm.form.assetIds).toEqual(['1'])
    expect(vm.selectionIssue).toBe(zh.task.scopeNoReceipt)
    expect(vm.selectionReady).toBe(false)
    expect(feedback.success).not.toHaveBeenCalled()
    await vm.resumeManualSelection()
    expect(request.post.mock.lastCall[1].reviewIds).toEqual(['1'])
    expect(vm.selectionReady).toBe(true)
    vm.handleAssetSelectionChange(vm.assetTargetList.slice(0, 2))
    expect(vm.form.assetIds).toEqual(['1', '2'])
  })

test.each([
  { code: 0, data: { ...page(assets.slice(0, 20)), code: 500 } },
  { ...page(assets.slice(0, 20)), verifiedOrgId: undefined },
  { ...page(assets.slice(0, 20)), selectionVerified: false }
])('旧数据附内层失败或缺少组织核对，不展示为已确认 %#', async res => {
  const vm = inventory()
  request.post.mockResolvedValueOnce(res)
  await vm.loadAssetTargets()
  expect(vm.assetTargetList).toEqual([])
  expect(vm.canSelectAll).toBe(false)
  expect(vm.selectionReady).toBe(false)
  expect(vm.selectionIssue).toBe(zh.task.scopeBlocked)
})

test('完整 ID 附内层业务失败，不能以旧数据确认全选', async () => {
  const vm = inventory()
  request.post.mockResolvedValueOnce(page(assets.slice(0, 20)))
    .mockResolvedValueOnce({ code: 0, data: { ...fullReceipt(), code: 500 } })
  await vm.loadAssetTargets()
  vm.handleAssetSelectionChange([vm.assetTargetList[0]])
  await vm.selectAllAssets()
  expect(vm.form.assetIds).toEqual(['1'])
  expect(vm.selectionReady).toBe(false)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('总数不变但当前显示行被替换，必须重新读取后再确认', async () => {
  const vm = inventory()
  const previous = [{ id: 'old', orgId: 'A' }, ...assets.slice(1, 20)]
  request.post.mockResolvedValueOnce(page(previous)).mockResolvedValueOnce(fullReceipt())
  await vm.loadAssetTargets()
  await vm.selectAllAssets()
  expect(vm.selectionReady).toBe(false)
  expect(vm.form.assetIds).toEqual([])
  expect(feedback.success).not.toHaveBeenCalled()
})

test.each(['权限', '组织'])('核对期间%s失效，立即撤销并丢弃迟到回执', async kind => {
  const access = ref(true)
  const orgReady = ref(true)
  const vm = inventory(access, orgReady)
  const pending = Promise.withResolvers()
  request.post.mockResolvedValueOnce(page(assets.slice(0, 20))).mockReturnValueOnce(pending.promise)
  await vm.loadAssetTargets()
  vm.handleAssetSelectionChange([vm.assetTargetList[0]])
  const selecting = vm.selectAllAssets()
  const active = kind === '权限' ? access : orgReady
  active.value = false
  expect(vm.selectionReady).toBe(false)
  expect(vm.canSelectAll).toBe(false)
  expect(vm.assetTargetList).toEqual([])
  expect(vm.isSelectingAllAssets).toBe(false)
  await vm.selectAllAssets()
  expect(request.post).toHaveBeenCalledTimes(2)
  active.value = true
  pending.resolve(fullReceipt())
  await selecting
  expect(vm.form.assetIds).toEqual(kind === '权限' ? [] : ['1'])
  expect(vm.selectionReady).toBe(false)
  expect(feedback.success).not.toHaveBeenCalled()
})

test('单页的已核对记录不需要跨页回执', async () => {
  const vm = inventory()
  request.post.mockResolvedValue(page(assets.slice(0, 2), 2))
  await vm.loadAssetTargets()
  await vm.selectAllAssets()
  expect(vm.form.assetIds).toEqual(['1', '2'])
  expect(vm.selectionReady).toBe(true)
})

test('完整组织核对仅需一次请求且保持唯一 ID', async () => {
  const vm = inventory()
  const reviewedIds = assets.map(row => row.id)
  request.post.mockResolvedValueOnce(page(assets.slice(0, 20)))
    .mockResolvedValueOnce({ ...page(assets.slice(0, 100)), reviewedIds })
  await vm.loadAssetTargets()
  await vm.selectAllAssets()
  expect(vm.form.assetIds).toEqual(reviewedIds)
  expect(request.post).toHaveBeenCalledTimes(2)
  expect(request.post).toHaveBeenLastCalledWith('/asset/target/list', { page: 1, pageSize: 100, orgId: 'A', reviewTotal: 101 })
})

test.each([null, assets.slice(1), [...assets.slice(0, 100), assets[0]], [...assets.slice(1), { id: 'other' }]])(
  '完整核对回执存在缺失、重复或与第一页不符时，不按全选保存 %#', async rows => {
    const vm = inventory()
    request.post.mockResolvedValueOnce(page(assets.slice(0, 20)))
      .mockResolvedValueOnce({ ...page(assets.slice(0, 100)), reviewedIds: rows?.map(row => row.id) ?? null })
    await vm.loadAssetTargets()
    vm.handleAssetSelectionChange([vm.assetTargetList[0]])
    await vm.selectAllAssets()
    expect(vm.form.assetIds).toEqual(['1'])
    expect(vm.selectionReady).toBe(false)
    expect(feedback.success).not.toHaveBeenCalled()
  })

test('切换组织清空选择，忽略迟到回执。未限定时保留手选，未确认时禁止批量操作', async () => {
  const vm = inventory()
  const older = Promise.withResolvers()
  request.post.mockReturnValueOnce(older.promise)
    .mockResolvedValueOnce(page([{ id: 'b', orgId: 'B' }], 1, 'B'))
    .mockResolvedValueOnce(page(assets.slice(0,20)))
    .mockResolvedValueOnce(page(assets.slice(0,20)))
  vm.form.assetIds = ['1']
  const pending = vm.loadAssetTargets()
  vm.form.orgId = 'B'
  await flushPromises()
  older.resolve(page(assets.slice(0,20)))
  await pending
  expect(vm.assetTargetList.map(row => row.id)).toEqual(['b'])
  expect(vm.form.assetIds).toEqual([])
  expect(request.post.mock.calls[1][1].orgId).toBe('B')
  vm.form.orgId = ''
  await flushPromises()
  vm.handleAssetSelectionChange([vm.assetTargetList[0]])
  expect(vm.form.assetIds).toEqual(['1'])
  expect(vm.canSelectAll).toBe(false)
  vm.form.orgId = 'B'
  await flushPromises()
  expect(vm.selectionReady).toBe(false)
  expect(vm.assetTargetList).toEqual([])
})

test('更改关键词后先提示搜索。已选条目的归属不再成立时保留选择并阻止确认', async () => {
  const vm = inventory()
  request.post.mockResolvedValueOnce(page(assets.slice(0, 20)))
    .mockResolvedValueOnce({ ...page([], 0), selectionVerified: false })
  await vm.loadAssetTargets()
  vm.handleAssetSelectionChange([vm.assetTargetList[0]])
  vm.assetTargetFilter.keyword = 'changed'
  expect(vm.selectionIssue).toBe(zh.task.scopeQueryChanged)
  expect(vm.canSelectAll).toBe(false)
  await vm.reloadScope()
  expect(request.post).toHaveBeenLastCalledWith('/asset/target/list', {
    page: 1, pageSize: 20, query: 'changed', reviewIds: ['1'], orgId: 'A'
  })
  expect(vm.selectionReady).toBe(false)
  expect(vm.selectionIssue).toBe(zh.task.scopeBlocked)
  expect(vm.form.assetIds).toEqual(['1'])
})

test.each([Plans, SpacePlans])('受限计划不缓存原文，刷新失败时也不恢复编辑入口 %#', async view => {
  const load = view === Plans ? api.getCronTaskList : api.getSpaceEngineCronTaskList
  const hidden = {
    id: 'old', restricted: true, name: 'private-name', query: 'private-query', target: 'private-target',
    config: 'private-settings', editRevision: 'private-revision'
  }
  load.mockResolvedValueOnce({ code: 0, list: [hidden], total: 1 }).mockResolvedValueOnce({ code: 500 })
  wrapper = mount(view, options)
  await flushPromises()
  const vm = wrapper.vm
  expect(wrapper.text()).toContain(zh.task.restrictedRecord)
  expect(JSON.stringify(vm.snapshot)).not.toContain('private-')
  expect(JSON.stringify(vm.tableData)).not.toContain('private-')
  if (view === SpacePlans) await vm.handleEdit(vm.tableData[0])
  else vm.goEdit(vm.tableData[0])
  expect(api.getCronTaskDetail).not.toHaveBeenCalled()
  await vm.loadData()
  expect(vm.readOnly).toBe(true)
  expect(JSON.stringify(vm.tableData)).not.toContain('private-')
})

test('空间计划详情受限时拒绝回填，列表变更为受限时关闭旧编辑窗口', async () => {
  const hidden = { ...record, restricted: true, query: 'private-value' }
  api.getSpaceEngineCronTaskList.mockResolvedValueOnce(list('old'))
    .mockResolvedValueOnce({ code: 0, list: [hidden], total: 1 })
  api.getCronTaskDetail.mockResolvedValueOnce({ code: 0, data: hidden })
    .mockResolvedValueOnce({ code: 0, data: { ...record, query: 'previous' } })
  wrapper = shallowMount(SpacePlans, options)
  await flushPromises()
  const vm = wrapper.vm
  await vm.handleEdit(vm.tableData[0])
  expect(vm.dialogVisible).toBe(false)
  expect(vm.form.query).toBe('')
  await vm.handleEdit(vm.tableData[0])
  expect(vm.form.query).toBe('previous')
  const check = Promise.withResolvers()
  vm.formRef = { validate: vi.fn().mockReturnValue(check.promise) }
  vm.form.name = '新名称'
  const pending = vm.handleSubmit()
  await vm.loadData()
  check.resolve(true)
  await pending
  expect(vm.dialogVisible).toBe(false)
  expect(vm.form.query).toBe('')
  expect(api.updateSpacePlan).not.toHaveBeenCalled()
})

test('搜索 B 的回执先到，A 不覆盖，C 失败后不能操作旧行', async () => {
  const old = Promise.withResolvers()
  api.getSpaceEngineCronTaskList.mockResolvedValueOnce(list()).mockReturnValueOnce(old.promise)
    .mockResolvedValueOnce(list('B')).mockResolvedValueOnce({ code: 500 }).mockResolvedValueOnce({ code: 500 })
  wrapper = mount(SpacePlans, options)
  const vm = wrapper.vm
  await flushPromises()
  vm.pagination.keyword = 'A'
  const pending = vm.handleSearch()
  vm.pagination.keyword = 'B'
  await vm.handleSearch()
  old.resolve(list('A'))
  await pending
  expect(vm.tableData.map(row => row.id)).toEqual(['B'])
  await vm.loadData()
  expect(vm.readOnly).toBe(true)
  expect(wrapper.get('.read-alert').text()).toContain('只读')
  vm.pagination.keyword = 'C'
  await vm.handleSearch()
  expect(vm.tableData).toEqual([])
  expect(vm.readOnly).toBe(true)
  expect(wrapper.get('.read-alert').text()).toContain('加载失败')
})

test.each([['zh-CN', /每次最多导入\s*100\s*条/], ['en-US', /at most 100 records per run/]])(
  '仅在新建窗口说明本表单的导入上限 · %s', async (locale, limit) => {
    api.getSpaceEngineCronTaskList.mockResolvedValueOnce(list('old'))
    api.getCronTaskDetail.mockResolvedValueOnce({ code: 0, data: record })
    const messages = createI18n({ legacy: false, locale, messages: { 'zh-CN': zh, 'en-US': en } })
    wrapper = mount(SpacePlans, { global: {
      plugins: [messages, ElementPlus],
      stubs: { AppDrawer: { props: ['modelValue'], template: '<section v-if="modelValue" class="dialog"><slot /></section>' } }
    } })
    await flushPromises()
    const vm = wrapper.vm
    vm.showCreateDialog()
    await flushPromises()
    expect(wrapper.get('.dialog').text()).toMatch(limit)
    vm.dialogVisible = false
    await flushPromises()
    await vm.handleEdit(vm.tableData[0])
    await flushPromises()
    expect(vm.isEdit).toBe(true)
    expect(wrapper.get('.dialog').text()).not.toMatch(limit)
    expect(api.saveSpaceEngineCronTask).not.toHaveBeenCalled()
    expect(api.updateSpacePlan).not.toHaveBeenCalled()
  })

test('快速切换计划后仅使用最后打开的详情。旧周期预览不得覆盖新输入', async () => {
  const first = Promise.withResolvers()
  const preview = Promise.withResolvers()
  api.getSpaceEngineCronTaskList.mockResolvedValueOnce(list('old', 'new'))
  api.getCronTaskDetail.mockReturnValueOnce(first.promise)
    .mockResolvedValueOnce({ code: 0, data: { ...record, id: 'new', name: '新记录', scheduleType: 'cron', cronSpec: 'old' } })
  api.validateCronSpec.mockReturnValueOnce(preview.promise)
  wrapper = shallowMount(SpacePlans, options)
  await flushPromises()
  const vm = wrapper.vm
  const older = vm.handleEdit(vm.tableData[0])
  await vm.handleEdit(vm.tableData[1])
  first.resolve({ code: 0, data: record })
  await older
  expect(vm.form.id).toBe('new')
  expect(vm.form.name).toBe('新记录')
  const pending = vm.validateCron()
  vm.form.cronSpec = 'new'
  preview.resolve({ code: 0, data: { valid: true, nextTimes: ['obsolete'] } })
  await pending
  expect(vm.cronValidation).toEqual({ valid: false, error: '', nextTimes: [] })
  expect(vm.validatingCron).toBe(false)
})

test('空间计划改名只传记录ID、版本和名称，冲突后保留只读输入', async () => {
  api.getSpaceEngineCronTaskList.mockResolvedValueOnce(list('old'))
  api.getCronTaskDetail.mockResolvedValueOnce({ code: 0, data: record })
  api.updateSpacePlan.mockResolvedValueOnce({ code: 409 })
  wrapper = shallowMount(SpacePlans, options)
  const vm = wrapper.vm
  await flushPromises()
  await vm.handleEdit(vm.tableData[0])
  vm.formRef = { validate: vi.fn().mockResolvedValue(true) }
  vm.form.name = '新名称'
  await vm.handleSubmit()
  expect(api.updateSpacePlan).toHaveBeenCalledWith({ id: 'old', editRevision: record.editRevision, name: '新名称' })
  expect(vm.form.name).toBe('新名称')
  expect(vm.saveIssue).toBe('task.reviewConflict')
  await vm.handleSubmit()
  expect(api.updateSpacePlan).toHaveBeenCalledOnce()
  expect(api.saveSpaceEngineCronTask).not.toHaveBeenCalled()
})

test('定时记录删除授权撤销后，即使立即恢复也不能继续使用旧确认', async () => {
  const user = useUserStore()
  user.manage = true
  user.canAccess = (path, admin) => path === '/cron-task' && (!admin || user.manage)
  api.getCronTaskList.mockResolvedValueOnce(list('first', 'second'))
  const confirm = Promise.withResolvers()
  vi.spyOn(ElMessageBox, 'confirm').mockReturnValueOnce(confirm.promise)
  wrapper = shallowMount(Plans, options)
  await flushPromises()
  const vm = wrapper.vm
  vm.handleCronSelectionChange(vm.tableData)
  const pending = vm.handleBatchDelete()
  expect(ElMessageBox.confirm).toHaveBeenCalledOnce()
  user.manage = false
  expect(vm.selectedRows).toEqual([])
  expect(vm.canDelete).toBe(false)
  user.manage = true
  vm.handleCronSelectionChange(vm.tableData)
  confirm.resolve('confirm')
  await pending
  expect(api.batchDeleteCronTask).not.toHaveBeenCalled()
  expect(vm.tableData).toHaveLength(2)
  expect(vm.canDelete).toBe(true)
})

test.each([Plans, SpacePlans])('仅有定时列表读取权限时不显示删除入口，直接调用也不弹窗或提交 %#', async view => {
  const load = view === Plans ? api.getCronTaskList : api.getSpaceEngineCronTaskList
  const path = view === Plans ? '/cron-task' : '/space-engine/cron-task'
  const user = useUserStore()
  user.canAccess = vi.fn((menu, admin) => menu === path && !admin)
  load.mockResolvedValueOnce(list('readable'))
  vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  wrapper = mount(view, options)
  await flushPromises()
  const vm = wrapper.vm
  expect(user.canAccess).toHaveBeenCalledWith(path, true)
  expect(vm.tableData).toHaveLength(1)
  expect(wrapper.findAll('button').some(button => button.text().includes(zh.common.delete))).toBe(false)
  vm.handleCronSelectionChange(vm.tableData)
  expect(vm.selectedRows).toEqual([])
  await vm.handleDelete(vm.tableData[0])
  await vm.handleBatchDelete()
  expect(ElMessageBox.confirm).not.toHaveBeenCalled()
  expect(api.deleteCronTask).not.toHaveBeenCalled()
  expect(api.batchDeleteCronTask).not.toHaveBeenCalled()
})

test('定时记录删除前后核对编号和选择，拒绝重复项、旧行和过期确认', async () => {
  api.getCronTaskList.mockResolvedValueOnce(list('first', 'second'))
  const single = Promise.withResolvers()
  const batch = Promise.withResolvers()
  vi.spyOn(ElMessageBox, 'confirm').mockReturnValueOnce(single.promise).mockReturnValueOnce(batch.promise)
  wrapper = shallowMount(Plans, options)
  await flushPromises()
  const vm = wrapper.vm
  const [first, second] = vm.tableData
  for (const invalid of [[first, first], [first, { ...second }]]) {
    vm.handleCronSelectionChange(invalid)
    await vm.handleBatchDelete()
    expect(vm.selectedRows).toEqual([])
  }
  first.id = 'changed'
  await vm.handleDelete(first)
  expect(ElMessageBox.confirm).not.toHaveBeenCalled()
  first.id = 'first'
  const earlier = vm.handleDelete(first)
  await vm.handleDelete(second)
  expect(ElMessageBox.confirm).toHaveBeenCalledOnce()
  first.id = 'changed'
  single.resolve('confirm')
  await earlier
  first.id = 'first'
  vm.handleCronSelectionChange([second])
  const later = vm.handleBatchDelete()
  vm.handleCronSelectionChange([first])
  vm.handleCronSelectionChange([second])
  batch.resolve('confirm')
  await later
  expect(ElMessageBox.confirm).toHaveBeenCalledTimes(2)
  expect(api.deleteCronTask).not.toHaveBeenCalled()
  expect(api.batchDeleteCronTask).not.toHaveBeenCalled()
})

test.each([Plans, SpacePlans])('定时记录删除兼容启用、停用及旧版编号，受限内容不进入确认或请求 %#', async view => {
  const load = view === Plans ? api.getCronTaskList : api.getSpaceEngineCronTaskList
  const rows = [{ id: 'a', status: 'enable' }, { id: 'b', status: 'disable' }, { id: 'c' },
    { id: 'd', restricted: true, name: 'private-name', query: 'private-query', config: 'private-value' }]
  load.mockResolvedValueOnce({ code: 0, list: rows, total: 4 }).mockResolvedValueOnce(list())
  api.batchDeleteCronTask.mockResolvedValueOnce({ code: 0, data: { requested: 4, deleted: 4, missing: 0, failed: 0 } })
  vi.spyOn(ElMessageBox, 'confirm').mockResolvedValueOnce('confirm')
  wrapper = shallowMount(view, options)
  await flushPromises()
  const vm = wrapper.vm
  vm.handleCronSelectionChange(vm.tableData)
  await vm.handleBatchDelete()
  expect(JSON.stringify(ElMessageBox.confirm.mock.calls)).not.toContain('private-')
  expect(api.batchDeleteCronTask).toHaveBeenCalledExactlyOnceWith({ ids: ['a', 'b', 'c', 'd'] })
  expect(feedback.success).toHaveBeenCalledExactlyOnceWith(zh.cronTask.deleteSuccess)
})

test.each([
  { code: 0, data: { requested: 1, deleted: 0, missing: 1, failed: 0 } },
  { code: 409, data: { requested: 1, deleted: 1, missing: 0, failed: 0 } },
  { code: 409, data: { requested: 1, deleted: 0, missing: 1, failed: 1 } },
  { code: 500, data: { requested: 1, deleted: 1, missing: 0, failed: 0 } },
  { code: 0, data: { requested: 1, deleted: 1, missing: 0, failed: 0, success: false } }
])('删除状态码与计数冲突时只提示结果未确认并重新读取 %#', async receipt => {
  api.getCronTaskList.mockResolvedValueOnce(list('first')).mockResolvedValueOnce(list())
  api.deleteCronTask.mockResolvedValueOnce(receipt)
  vi.spyOn(ElMessageBox, 'confirm').mockResolvedValueOnce('confirm')
  wrapper = shallowMount(Plans, options)
  await flushPromises()
  await wrapper.vm.handleDelete(wrapper.vm.tableData[0])
  expect(api.deleteCronTask).toHaveBeenCalledExactlyOnceWith({ id: 'first' })
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.warning).toHaveBeenCalledExactlyOnceWith(zh.task.deleteUnconfirmed)
  expect(api.getCronTaskList).toHaveBeenCalledTimes(2)
})

test('空间定时记录删除请求发出后失去管理权限，忽略旧回执且保留只读列表', async () => {
  const user = useUserStore()
  user.manage = true
  user.canAccess = (path, admin) => path === '/space-engine/cron-task' && (!admin || user.manage)
  api.getSpaceEngineCronTaskList.mockResolvedValueOnce(list('first'))
  const receipt = Promise.withResolvers()
  api.deleteCronTask.mockReturnValueOnce(receipt.promise)
  vi.spyOn(ElMessageBox, 'confirm').mockResolvedValueOnce('confirm')
  wrapper = shallowMount(SpacePlans, options)
  await flushPromises()
  const vm = wrapper.vm
  const pending = vm.handleDelete(vm.tableData[0])
  await flushPromises()
  expect(api.deleteCronTask).toHaveBeenCalledOnce()
  user.manage = false
  receipt.resolve({ code: 0, data: { requested: 1, deleted: 1, missing: 0, failed: 0 } })
  await pending
  expect(vm.canDelete).toBe(false)
  expect(feedback.success).not.toHaveBeenCalled()
  expect(api.getSpaceEngineCronTaskList).toHaveBeenCalledOnce()
  expect(vm.tableData).toHaveLength(1)
})

test.each([Plans, SpacePlans])('同一用户重新登录，旧会话的删除确认不得在新会话发出 %#', async view => {
  const load = view === Plans ? api.getCronTaskList : api.getSpaceEngineCronTaskList
  load.mockResolvedValue(list('old'))
  const confirm = Promise.withResolvers()
  vi.spyOn(ElMessageBox, 'confirm').mockReturnValueOnce(confirm.promise)
  wrapper = shallowMount(view, options)
  await flushPromises()
  const vm = wrapper.vm
  vm.handleCronSelectionChange(vm.tableData)
  const pending = vm.handleBatchDelete()
  useUserStore().loginRevision++
  confirm.resolve('confirm')
  await pending
  expect(api.batchDeleteCronTask).not.toHaveBeenCalled()
  expect(vm.tableData).toEqual([])
  expect(vm.readOnly).toBe(true)
})

test('内层权限失败附带旧列表不能恢复可写状态', async () => {
  api.getCronTaskList.mockResolvedValueOnce(list('old'))
    .mockResolvedValueOnce({ code: 0, data: { ...list('old').data, code: 403 } })
  wrapper = shallowMount(Plans, options)
  await flushPromises()
  await wrapper.vm.loadData()
  expect(wrapper.vm.blocked).toBe(true)
  expect(wrapper.vm.tableData).toEqual([])
})

test('另一标签登录时本页尚未收到身份事件也不能提交旧选择', async () => {
  api.getCronTaskList.mockResolvedValueOnce(list('old'))
  const confirm = Promise.withResolvers()
  vi.spyOn(ElMessageBox, 'confirm').mockReturnValueOnce(confirm.promise)
  const user = useUserStore()
  user.isCurrentLogin = vi.fn().mockReturnValue(true)
  wrapper = shallowMount(Plans, options)
  await flushPromises()
  const vm = wrapper.vm
  const pending = vm.handleDelete(vm.tableData[0])
  user.isCurrentLogin.mockReturnValue(false)
  confirm.resolve('confirm')
  await pending
  expect(api.deleteCronTask).not.toHaveBeenCalled()
  expect(vm.tableData).toEqual([])
  expect(vm.blocked).toBe(true)
})

test.each(['拒绝', '业务', '内层'])('删除回执权限失效 %s 清空旧记录且不再次读取', async kind => {
  api.getCronTaskList.mockResolvedValue(list('old'))
  vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  if (kind === '拒绝') api.deleteCronTask.mockRejectedValueOnce({ response: { status: 403 } })
  else if (kind === '业务') api.deleteCronTask.mockResolvedValueOnce({ code: 403 })
  else api.deleteCronTask.mockResolvedValueOnce({
    code: 0, data: { code: 403, requested: 1, deleted: 1, missing: 0, failed: 0 }
  })
  wrapper = shallowMount(Plans, options)
  await flushPromises()
  await wrapper.vm.handleDelete(wrapper.vm.tableData[0])
  expect(api.getCronTaskList).toHaveBeenCalledOnce()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(wrapper.vm.blocked).toBe(true)
  expect(wrapper.vm.tableData).toEqual([])
})

test.each([['任务计划', Plans], ['导入计划', SpacePlans]])('删除前固定选择，回执缺一项时展示实数并重新读取 %s', async (_, view) => {
  const load = view === Plans ? api.getCronTaskList : api.getSpaceEngineCronTaskList
  load.mockResolvedValueOnce(list('a','b','c')).mockResolvedValueOnce(list())
  const confirm = Promise.withResolvers()
  vi.spyOn(ElMessageBox, 'confirm').mockReturnValueOnce(confirm.promise).mockResolvedValueOnce('confirm')
  wrapper = shallowMount(view, options)
  await flushPromises()
  const vm = wrapper.vm
  vm.handleCronSelectionChange(vm.tableData.slice(0,1))
  const pending = vm.handleBatchDelete()
  vm.handleCronSelectionChange(vm.tableData.slice(1))
  confirm.resolve('confirm')
  await pending
  expect(api.batchDeleteCronTask).not.toHaveBeenCalled()
  api.batchDeleteCronTask.mockResolvedValueOnce({ code: 409, data: { requested: 3, deleted: 2, missing: 1, failed: 0 } })
  vm.handleCronSelectionChange(vm.tableData)
  await vm.handleBatchDelete()
  expect(api.batchDeleteCronTask).toHaveBeenCalledWith({ ids: ['a','b','c'] })
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.warning).toHaveBeenCalledWith(expect.stringContaining('已删除 2 条，原已不存在 1 条'))
  expect(load).toHaveBeenCalledTimes(2)
  expect(vm.tableData).toEqual([])
})

test('旧的同名组织按大小写、全半角和空白归一后附短编号，后缀重复时改用完整编号', async () => {
  const list = [
    { id: '0000abcdef', name: 'Team  Ａ', status: 'enable' },
    { id: '0001abcdef', name: 'team a', status: 'enable' },
    { id: '0002abcdef', name: '全角', status: 'enable' },
    { id: '0003abcdee', name: ' 全角 ', status: 'enable' },
    { id: '0004abcdee', name: '不同', status: 'enable' }
  ]
  request.post.mockResolvedValue({ code: 0, list, total: list.length })
  wrapper = mount({ setup: useRecordOrganizations, template: '<div />' })
  await wrapper.vm.loadOrganizations()
  expect(wrapper.vm.organizations.map(item => item.name)).toEqual([
    'Team  Ａ · 0000abcdef', 'team a · 0001abcdef', '全角 · abcdef', ' 全角  · abcdee', '不同'
  ])
  expect(wrapper.vm.organizations.map(item => item.id)).toEqual(list.map(item => item.id))
})
