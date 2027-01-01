import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import ElementPlus from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import ScanTemplate from '@/views/ScanTemplate.vue'
import ScanTemplateSelect from '@/components/ScanTemplateSelect.vue'
import { getScanTemplateList, saveScanTemplate, useScanTemplate, exportScanTemplates } from '@/api/task'

vi.mock('@/api/task', () => ({
  getScanTemplateList: vi.fn(), saveScanTemplate: vi.fn(), useScanTemplate: vi.fn(), exportScanTemplates: vi.fn(),
  deleteScanTemplate: vi.fn(), importScanTemplates: vi.fn()
}))

const item = { name: '示例', description: '', tags: null, category: 'custom', config: '{"label":"example"}' }
const normal = { ...item, id: 'normal', isBuiltin: false }
const hidden = { ...normal, id: 'hidden', restricted: true, name: 'private-name', config: '{"label":"private-value"}' }
const page = (...list) => ({ code: 0, list, total: list.length })
const receipt = { code: 0, data: JSON.stringify([item]) }
let view

async function open(component, ...rows) {
  getScanTemplateList.mockResolvedValueOnce(page(...rows))
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } })
  view = shallowMount(component, { global: { plugins: [i18n, ElementPlus] } })
  if (component === ScanTemplateSelect) view.vm.showTemplateDialog()
  await flushPromises()
  return view.vm
}

beforeEach(() => {
  vi.resetAllMocks()
  for (const method of ['error', 'success', 'announce']) vi.spyOn(feedback, method).mockImplementation(() => {})
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:fixture')
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
})
afterEach(() => {
  view?.unmount()
  vi.restoreAllMocks()
})

test('受限标记、缺失配置与错误类型的模板只保留占位，禁止查看、修改和混合导出', async () => {
  const vm = await open(ScanTemplate, normal, hidden, { id: 'legacy', name: 'private-name' },
    { ...hidden, id: 'wrong', restricted: 'false' }, { ...normal, id: 'missing', config: '' })
  expect(JSON.stringify(vm.templateList)).not.toContain('private-')
  expect(vm.canExport).toBe(false)
  await vm.handleExport()
  for (const row of vm.templateList.slice(1)) {
    vm.showDetailDialog(row)
    vm.showEditDialog(row)
    expect(vm.detailDialogVisible).toBe(false)
    expect(vm.editDialogVisible).toBe(false)
    vm.handleSelectionChange([vm.templateList[0], row])
    await vm.handleExport()
  }
  expect(exportScanTemplates).not.toHaveBeenCalled()
  vm.handleSelectionChange([vm.templateList[0]])
  exportScanTemplates.mockResolvedValueOnce(receipt)
  await vm.handleExport()
  expect(exportScanTemplates).toHaveBeenCalledExactlyOnceWith({ ids: [normal.id] })
  expect(URL.createObjectURL).toHaveBeenCalledOnce()
  expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:fixture')
})

test('模板重新读取为受限时清除旧详情、终止待校验的修改并忽略迟到的导出', async () => {
  const vm = await open(ScanTemplate, normal)
  const row = vm.templateList[0]
  const validation = Promise.withResolvers()
  const download = Promise.withResolvers()
  exportScanTemplates.mockReturnValueOnce(download.promise)
  vm.showDetailDialog(row)
  vm.showEditDialog(row)
  expect(vm.detailData.id).toBe(normal.id)
  expect(JSON.parse(vm.editForm.config)).toEqual({ label: 'example' })
  vm.editFormRef = { validate: vi.fn().mockReturnValue(validation.promise) }
  const writing = vm.handleSave()
  const exporting = vm.handleExport()
  expect(exportScanTemplates).toHaveBeenCalledExactlyOnceWith({ ids: undefined })
  getScanTemplateList.mockResolvedValueOnce({ code: 0, data: page({ ...hidden, id: normal.id }) })
  await vm.loadTemplates()
  validation.resolve(true)
  download.resolve(receipt)
  await Promise.all([writing, exporting])
  vm.showEditDialog(row)
  expect(vm.editDialogVisible).toBe(false)
  expect(vm.detailData).toEqual({})
  expect(vm.editForm.config).toBe('')
  expect(saveScanTemplate).not.toHaveBeenCalled()
  expect(URL.createObjectURL).not.toHaveBeenCalled()
})

test('普通模板可编辑，服务端撤销权限后不保留可再次提交的旧内容', async () => {
  const vm = await open(ScanTemplate, { ...normal, restricted: false })
  vm.showEditDialog(vm.templateList[0])
  vm.editFormRef = { validate: vi.fn().mockResolvedValue(true) }
  vm.editForm.name = '新名称'
  saveScanTemplate.mockResolvedValueOnce({ code: 403, msg: 'private-message' })
  await vm.handleSave()
  expect(saveScanTemplate).toHaveBeenCalledWith(expect.objectContaining({ id: normal.id, name: '新名称' }))
  expect(vm.editDialogVisible).toBe(false)
  expect(vm.editForm.config).toBe('')
  expect(vm.templateList).toEqual([])
  expect(JSON.stringify(feedback.error.mock.calls)).not.toContain('private-')
  await vm.handleSave()
  expect(saveScanTemplate).toHaveBeenCalledOnce()
})

test.each([
  { code: 403, msg: 'private-message' },
  { response: { status: 403 } },
  { code: 0, data: { code: 403, msg: 'private-message' } },
  { code: 0, data: JSON.stringify([{ ...item, restricted: true }]) },
  { code: 0, data: JSON.stringify([{ ...item, config: '' }]) }
])('拒绝或不完整的导出回执不触发下载 %#', async result => {
  const vm = await open(ScanTemplate, normal)
  vm.showDetailDialog(vm.templateList[0])
  if (result.response) exportScanTemplates.mockRejectedValueOnce(result)
  else exportScanTemplates.mockResolvedValueOnce(result)
  await vm.handleExport()
  expect(URL.createObjectURL).not.toHaveBeenCalled()
  expect(feedback.success).not.toHaveBeenCalled()
  expect(JSON.stringify(feedback.error.mock.calls)).not.toContain('private-')
  if (result.response || result.code === 403 || result.data?.code === 403) {
    expect(vm.detailData).toEqual({})
    expect(vm.templateList).toEqual([])
    expect(vm.ready).toBe(false)
  }
})

test.each([
  { code: 403 }, { code: 0, data: { code: 403, ...normal } }, { code: 0, data: { id: normal.id } },
  { code: 0, data: { ...hidden, id: normal.id } }, { code: 0, data: { ...normal, id: 'other' } }
])('模板选择器拒绝受限行，授权回执异常时不回退到列表配置 %#', async response => {
  const vm = await open(ScanTemplateSelect, normal, hidden)
  await vm.confirmSelect(vm.templateList[1])
  expect(useScanTemplate).not.toHaveBeenCalled()
  useScanTemplate.mockResolvedValueOnce(response)
  await vm.confirmSelect(vm.templateList[0])
  expect(useScanTemplate).toHaveBeenCalledExactlyOnceWith({ id: normal.id })
  expect(view.emitted('select')).toBeUndefined()
  expect(view.emitted('configLoaded')).toBeUndefined()
  expect(vm.templateList).toEqual([])
})

test('仅当前弹窗内最后一次有效选择可以应用回执中的配置', async () => {
  const vm = await open(ScanTemplateSelect, normal)
  const old = Promise.withResolvers()
  const confirmed = { ...normal, config: '{"label":"new"}' }
  useScanTemplate.mockReturnValueOnce(old.promise).mockResolvedValueOnce({ code: 0, data: confirmed })
  const pending = vm.confirmSelect(vm.templateList[0])
  vm.dialogVisible = false
  getScanTemplateList.mockResolvedValueOnce(page(normal))
  vm.showTemplateDialog()
  await flushPromises()
  old.resolve({ code: 0, data: normal })
  await pending
  expect(view.emitted('select')).toBeUndefined()
  await vm.confirmSelect(vm.templateList[0])
  expect(view.emitted('select')).toEqual([[confirmed]])
  expect(view.emitted('configLoaded')).toEqual([[{ label: 'new' }]])
})
